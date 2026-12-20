// trading owns all trading operations: portfolio, orders, smart orders, bots, DCA.
//
// Responsibilities:
//   - REST handlers for portfolio / orders / smart-orders / bots / dca
//   - Schedulers: smart-orders fallback (30 s), grid-bots (2 s tick, 10 s per bot or on order-stream event),
//     order-streams (30 s), order-status (20 s),
//     DCA (5 min), metrics (30 s)
//     (portfolio snapshots belong to the analytics service)
//   - Subscribes to NATS market.prices.updated → triggers smart-order checks
//
// Auth: trusts X-Internal-User-ID header set by api-gateway (InternalAuth middleware).
package main

import (
	"context"
	"encoding/json"
	"time"

	"github.com/okochadmytro/tradetracker/internal/app"
	"github.com/okochadmytro/tradetracker/internal/handlers"
	"github.com/okochadmytro/tradetracker/internal/metrics"
	"github.com/okochadmytro/tradetracker/internal/middleware"
	"github.com/okochadmytro/tradetracker/internal/models"
	natspkg "github.com/okochadmytro/tradetracker/internal/nats"
	"github.com/okochadmytro/tradetracker/internal/notify"
	"github.com/okochadmytro/tradetracker/internal/scheduler"
	"github.com/okochadmytro/tradetracker/internal/services"
)

func main() {
	svc := app.New("trading", "8082")
	cfg, logger := svc.Cfg, svc.Logger

	db := svc.ConnectDB()
	defer db.Close()
	enc := svc.Encryption()
	redisClient := svc.Redis()
	priceStore := svc.PriceStore(redisClient)
	locker := svc.Locker(redisClient)

	// Repositories
	portfolioRepo := models.NewPortfolioRepository(db)
	orderRepo := models.NewOrderRepository(db)
	smartOrderRepo := models.NewSmartOrderRepository(db)
	botRepo := models.NewBotRepository(db)
	dcaBotRepo := models.NewDCABotRepository(db)
	tradeRepo := models.NewTradeRepository(db)
	credGroupRepo := models.NewCredentialGroupRepository(db)

	notifier := notify.New(cfg.TelegramToken, cfg.TelegramChatID, logger)
	priceService := services.NewPriceService(db, priceStore, logger)

	smartOrderService := services.NewSmartOrderService(db, smartOrderRepo, orderRepo, portfolioRepo, priceService, enc, notifier, logger)
	botService := services.NewBotService(botRepo, orderRepo, portfolioRepo, enc, logger).WithNotifier(notifier)
	orderStreams := services.NewOrderStreamManager(botService, logger)
	dcaService := services.NewDCAService(dcaBotRepo, orderRepo, portfolioRepo, priceService, enc, notifier, logger)

	syncService := services.NewSyncService(db, enc, logger)
	orderStatusService := services.NewOrderStatusService(orderRepo, smartOrderRepo, dcaBotRepo, portfolioRepo, enc, logger)
	orderService := services.NewOrderService(orderRepo, smartOrderRepo, portfolioRepo, priceService, enc, logger)

	// Контекст сервісу: скасовується при зупинці (svc.Run) і перериває фонові
	// задачі та їхні запити до бірж.
	ctx, cancel := context.WithCancel(context.Background())

	// Handlers
	portfolioHandler := handlers.NewPortfolioHandler(portfolioRepo, enc)
	portfolioHandler.SetCredentialHook(func(userID int64) {
		if err := syncService.SyncPositions(ctx, userID); err != nil {
			logger.Error("auto-discovery: positions sync failed", "user_id", userID, "error", err)
		}
	})
	orderHandler := handlers.NewOrderHandler(orderRepo, orderService, portfolioRepo, enc, logger)
	smartOrderHandler := handlers.NewSmartOrderHandler(smartOrderRepo, portfolioRepo, priceService)
	botHandler := handlers.NewBotHandler(botRepo, botService, priceService)
	dcaHandler := handlers.NewDCAHandler(dcaBotRepo, dcaService)
	futuresHandler := handlers.NewFuturesHandler(portfolioRepo)
	spotTradesHandler := handlers.NewSpotTradesHandler(tradeRepo)
	credGroupHandler := handlers.NewCredentialGroupHandler(credGroupRepo)

	// ── NATS: subscribe to price updates → trigger smart-order checks ─────────
	bus, err := natspkg.Connect(cfg.NatsURL, logger)
	if err != nil {
		// Non-fatal: fall back to timer-based check
		logger.Warn("NATS unavailable, smart-order checks will use fallback timer", "error", err)
		bus = nil
	} else {
		defer bus.Close()
	}

	// ── Scheduler ─────────────────────────────────────────────────────────────
	sched := scheduler.New(logger).WithLocker(locker, "trading")

	// Смарт-ордери перевіряються і з NATS (кожне оновлення цін), і резервним таймером:
	// один lock на обидва шляхи, щоб той самий ордер не спрацював двічі.
	runSmartOrders := func(ctx context.Context) {
		if _, err := locker.TryRun(ctx, "tt:job:trading:smart-orders", 0, smartOrderService.CheckAndTrigger); err != nil {
			logger.Warn("smart-orders: lock failed", "error", err)
		}
	}

	// Smart orders: event-driven via NATS; timer is a safety fallback
	sched.Register(scheduler.Job{
		Name:     "smart-orders-fallback",
		Interval: 30 * time.Second,
		Fn:       runSmartOrders,
	})

	sched.Register(
		scheduler.Job{
			// Такт 2 с, але кожен бот іде на біржу раз на 10 с — або одразу
			// після події з приватного потоку ордерів (OKX).
			Name:      "grid-bots",
			Interval:  services.BotTickInterval,
			Fn:        botService.CheckBots,
			Exclusive: true,
		},
		scheduler.Job{
			// Приватні WS-потоки ордерів для ключів із запущеними ботами.
			// Не Exclusive: потоки живуть у процесі, що їх відкрив.
			Name:     "order-streams",
			Interval: 30 * time.Second,
			Fn:       func(context.Context) { orderStreams.Sync(ctx) },
		},
		scheduler.Job{
			Name:      "order-status",
			Interval:  20 * time.Second,
			Fn:        orderStatusService.Run,
			Exclusive: true,
		},
		scheduler.Job{
			Name:      "dca-bots",
			Interval:  5 * time.Minute,
			Fn:        dcaService.CheckAndBuy,
			Exclusive: true,
		},
		scheduler.Job{
			Name:     "metrics-update",
			Interval: 30 * time.Second,
			Fn: func(_ context.Context) {
				// Gauge оновлюється лише після успішного запиту: при помилці БД
				// лишається попереднє значення, а не хибний нуль.
				gauges := []struct {
					name  string
					query string
					set   func(float64)
				}{
					{"grid_bots", `SELECT COUNT(*) FROM bots WHERE status = 'running' AND bot_type = 'grid'`, metrics.ActiveGridBots.Set},
					{"dca_bots", `SELECT COUNT(*) FROM bots WHERE status = 'running' AND bot_type = 'dca'`, metrics.ActiveDCABots.Set},
					{"smart_orders", `SELECT COUNT(*) FROM smart_orders WHERE status = 'active'`, metrics.ActiveSmartOrders.Set},
				}
				for _, g := range gauges {
					var n int64
					if err := db.Get(&n, g.query); err != nil {
						logger.Warn("metrics-update: query failed", "gauge", g.name, "error", err)
						continue
					}
					g.set(float64(n))
				}
			},
		},
	)

	sched.Start(ctx)

	// Subscribe to NATS price updates for instant smart-order evaluation
	if bus != nil {
		if _, err := bus.Subscribe(natspkg.SubjPricesUpdated, func(data []byte) {
			var msg natspkg.PricesMsg
			if err := json.Unmarshal(data, &msg); err != nil {
				return
			}
			logger.Debug("trading: prices updated, checking smart orders",
				"symbols", len(msg.Prices))
			runSmartOrders(ctx)
		}); err != nil {
			logger.Warn("NATS subscribe failed", "error", err)
		}
	}

	// ── Fiber app ─────────────────────────────────────────────────────────────
	srv := svc.NewFiber()

	api := srv.Group("/api", middleware.InternalAuth())

	// Portfolio
	portfolio := api.Group("/portfolio")
	portfolio.Get("/", portfolioHandler.GetPortfolio)
	portfolio.Get("/history", portfolioHandler.GetHistory)
	portfolio.Get("/credentials", portfolioHandler.GetCredentials)
	portfolio.Post("/credentials", portfolioHandler.AddCredential)
	portfolio.Delete("/credentials/:id", portfolioHandler.DeleteCredential)

	api.Patch("/positions/:id/comment", portfolioHandler.UpdatePositionComment)
	api.Patch("/history/:id/comment", portfolioHandler.UpdateHistoryComment)
	api.Patch("/portfolio/assets/:id/price", portfolioHandler.UpdateAssetPrice)

	// Orders
	api.Post("/orders", orderHandler.PlaceOrder)
	api.Get("/orders", orderHandler.ListOrders)
	api.Get("/orders/:id", orderHandler.GetOrder)
	api.Delete("/orders/:id", orderHandler.CancelOrder)

	// Smart Orders
	api.Post("/smart-orders", smartOrderHandler.Create)
	api.Get("/smart-orders", smartOrderHandler.List)
	api.Get("/smart-orders/:id", smartOrderHandler.Get)
	api.Delete("/smart-orders/:id", smartOrderHandler.Cancel)

	// Credential Groups
	api.Post("/credential-groups", credGroupHandler.Create)
	api.Get("/credential-groups", credGroupHandler.List)
	api.Delete("/credential-groups/:id", credGroupHandler.Delete)
	api.Put("/credential-groups/:id/members", credGroupHandler.SetMembers)

	// Grid Bots
	api.Post("/bots", botHandler.Create)
	api.Get("/bots", botHandler.List)
	api.Get("/bots/:id", botHandler.Get)
	api.Post("/bots/:id/start", botHandler.Start)
	api.Post("/bots/:id/stop", botHandler.Stop)
	api.Delete("/bots/:id", botHandler.Delete)

	// DCA Bots
	api.Post("/dca", dcaHandler.Create)
	api.Get("/dca", dcaHandler.List)
	api.Get("/dca/:id", dcaHandler.Get)
	api.Post("/dca/:id/start", dcaHandler.Start)
	api.Post("/dca/:id/stop", dcaHandler.Stop)
	api.Delete("/dca/:id", dcaHandler.Delete)

	// Futures Positions
	api.Get("/futures/positions", futuresHandler.GetPositions)

	// Spot Trades
	api.Get("/spot-trades", spotTradesHandler.GetTrades)

	svc.Run(srv, cancel)
}
