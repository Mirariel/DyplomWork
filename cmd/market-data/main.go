// market-data owns exchange integration: price fetching and portfolio sync.
//
// Responsibilities:
//   - REST handlers for /api/sync/* (proxied from api-gateway)
//   - 30-second price scheduler → updates Redis + publishes NATS market.prices.updated
//   - 15-minute full user sync scheduler
//
// Auth: trusts X-Internal-User-ID header set by api-gateway (InternalAuth middleware).
package main

import (
	"context"
	"encoding/json"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gofiber/fiber/v2"

	"github.com/okochadmytro/tradetracker/internal/app"
	"github.com/okochadmytro/tradetracker/internal/handlers"
	"github.com/okochadmytro/tradetracker/internal/middleware"
	"github.com/okochadmytro/tradetracker/internal/models"
	natspkg "github.com/okochadmytro/tradetracker/internal/nats"
	"github.com/okochadmytro/tradetracker/internal/scheduler"
	"github.com/okochadmytro/tradetracker/internal/services"
)

func main() {
	svc := app.New("market-data", "8081")
	cfg, logger := svc.Cfg, svc.Logger

	db := svc.ConnectDB()
	defer db.Close()
	enc := svc.Encryption()
	redisClient := svc.Redis()
	priceStore := svc.PriceStore(redisClient) // без Redis ціни не дійдуть до WS api-gateway

	topSvc := services.NewTopSymbolsService(redisClient, logger)

	portfolioRepo := models.NewPortfolioRepository(db)
	syncService := services.NewSyncService(db, enc, logger)
	priceService := services.NewPriceService(db, priceStore, logger)
	snapshotRepo := models.NewSnapshotRepository(db)
	analyticsService := services.NewAnalyticsService(db, snapshotRepo, priceService, logger)

	// NATS — publish price updates so trading can trigger smart-order checks
	bus, err := natspkg.Connect(cfg.NatsURL, logger)
	if err != nil {
		svc.Fatal("NATS connection failed", err)
	}
	defer bus.Close()

	// ── Handlers ──────────────────────────────────────────────────────────────
	syncHandler := handlers.NewSyncHandler(syncService, priceService, portfolioRepo, analyticsService)

	// Підтягнути топ символи одразу при старті (не чекати першу годину)
	go topSvc.FetchTopSymbols()

	// ── Active users registry (populated via NATS from api-gateway) ──────────
	var activeUsersMu sync.RWMutex
	activeUserIDs := make([]int64, 0)

	if _, err := bus.Subscribe(natspkg.SubjActiveUsers, func(data []byte) {
		var msg natspkg.ActiveUsersMsg
		if err := json.Unmarshal(data, &msg); err != nil {
			return
		}
		activeUsersMu.Lock()
		activeUserIDs = msg.UserIDs
		activeUsersMu.Unlock()
	}); err != nil {
		logger.Warn("nats: subscribe active-users failed", "error", err)
	}

	getActiveUserIDs := func() []int64 {
		activeUsersMu.RLock()
		defer activeUsersMu.RUnlock()
		cp := make([]int64, len(activeUserIDs))
		copy(cp, activeUserIDs)
		return cp
	}

	// publishPrices — NATS-подія для trading (перевірка смарт-ордерів).
	// Потоки цін викликають її щосекунди, тож шлемо не частіше pricesPublishMin.
	const pricesPublishMin = 2 * time.Second
	var lastPricesPublish atomic.Int64
	publishPrices := func() {
		now := time.Now()
		if now.UnixNano()-lastPricesPublish.Load() < int64(pricesPublishMin) {
			return
		}
		lastPricesPublish.Store(now.UnixNano())
		if err := bus.Publish(natspkg.SubjPricesUpdated, natspkg.PricesMsg{
			Prices: priceService.GetLivePrices(nil),
			At:     now,
		}); err != nil {
			logger.Warn("nats: publish prices failed", "error", err)
		}
	}

	// ── Scheduler ─────────────────────────────────────────────────────────────
	sched := scheduler.New(logger).WithLocker(svc.Locker(redisClient), "market-data")
	sched.Register(
		scheduler.Job{
			Name:     "prices",
			Interval: 30 * time.Second,
			Fn: func(ctx context.Context) {
				if err := priceService.UpdateAllAssets(); err != nil {
					logger.Error("scheduler: update prices failed", "error", err)
					return
				}
				publishPrices()
			},
		},
		// sync-live: lightweight sync (positions + balances) for users with active WS
		scheduler.Job{
			Name:      "sync-live",
			Interval:  cfg.SyncLiveInterval,
			Exclusive: true,
			Fn: func(ctx context.Context) {
				ids := getActiveUserIDs()
				if len(ids) == 0 {
					return
				}
				logger.Debug("sync-live: starting", "users", len(ids))
				var wg sync.WaitGroup
				for _, id := range ids {
					wg.Add(1)
					go func(userID int64) {
						defer wg.Done()
						if err := syncService.SyncPositions(ctx, userID); err != nil {
							logger.Error("sync-live: positions failed", "user_id", userID, "error", err)
						}
						if err := syncService.SyncBalances(ctx, userID); err != nil {
							logger.Error("sync-live: balances failed", "user_id", userID, "error", err)
						}
						// Notify user via NATS → WS
						_ = bus.Publish(natspkg.SubjPortfolioSynced, natspkg.PortfolioSyncedMsg{
							UserID: userID,
							Kind:   "live",
						})
					}(id)
				}
				wg.Wait()
				logger.Debug("sync-live: done", "users", len(ids))
			},
		},
		// sync-deep: full sync (history + spot trades) for ALL users with credentials
		scheduler.Job{
			Name:      "sync-deep",
			Interval:  cfg.SyncDeepInterval,
			Exclusive: true,
			Fn: func(ctx context.Context) {
				syncService.SyncAllUsers(ctx)
				// Notify each synced user
				ids := getActiveUserIDs()
				for _, id := range ids {
					_ = bus.Publish(natspkg.SubjPortfolioSynced, natspkg.PortfolioSyncedMsg{
						UserID: id,
						Kind:   "deep",
					})
				}
			},
		},
		scheduler.Job{
			Name:     "top-symbols-refresh",
			Interval: 1 * time.Hour,
			Fn: func(ctx context.Context) {
				topSvc.FetchTopSymbols()
			},
		},
	)

	ctx, cancel := context.WithCancel(context.Background())
	sched.Start(ctx)

	// WebSocket-потоки цін: кеш оновлюється щосекунди замість раз на 30 с.
	// REST-задача "prices" лишається — пише markets.current_price і підхоплює,
	// якщо потоки впали (кеш протермінується через 30 с).
	if cfg.PriceStreams {
		go services.NewPriceStreamer(priceService, logger, publishPrices).Run(ctx)
	}

	// ── Fiber app ─────────────────────────────────────────────────────────────
	srv := svc.NewFiber()

	api := srv.Group("/api", middleware.InternalAuth())
	syncGroup := api.Group("/sync")
	syncGroup.Post("/full", syncHandler.FullSync)
	syncGroup.Post("/positions", syncHandler.SyncPositions)
	syncGroup.Post("/history", syncHandler.SyncHistory)
	syncGroup.Get("/prices", syncHandler.UpdatePrices)

	// Топ символи по 24h об'єму (публічні ринкові дані)
	api.Get("/market/top-symbols", func(c *fiber.Ctx) error {
		symbols := topSvc.GetTopSymbols()
		if symbols == nil {
			symbols = []string{}
		}
		return c.JSON(symbols)
	})

	svc.Run(srv, cancel)
}
