// analytics owns trade analytics, portfolio snapshots, and arbitrage scanning.
//
// Responsibilities:
//   - REST handlers for /api/analytics/*
//
// Auth: trusts X-Internal-User-ID header set by api-gateway (InternalAuth middleware).
package main

import (
	"context"
	"time"

	"github.com/okochadmytro/tradetracker/internal/app"
	"github.com/okochadmytro/tradetracker/internal/handlers"
	"github.com/okochadmytro/tradetracker/internal/middleware"
	"github.com/okochadmytro/tradetracker/internal/models"
	"github.com/okochadmytro/tradetracker/internal/scheduler"
	"github.com/okochadmytro/tradetracker/internal/services"
)

func main() {
	svc := app.New("analytics", "8083")
	cfg, logger := svc.Cfg, svc.Logger

	db := svc.ConnectDB()
	defer db.Close()

	// PriceService — живі ціни для snapshots і арбітражу: з Redis (туди їх пише
	// market-data потоками щосекунди), без Redis — власний кеш у пам'яті з REST.
	redisClient := svc.Redis()
	priceService := services.NewPriceService(db, svc.PriceStore(redisClient), logger)

	snapshotRepo := models.NewSnapshotRepository(db)
	tokenIDRepo := models.NewTokenIdentityRepository(db)
	tokenIDs := services.NewTokenIdentityService(tokenIDRepo, cfg.CoinGeckoKey, logger)
	analyticsService := services.NewAnalyticsService(db, snapshotRepo, priceService, logger).
		WithTokenIdentities(tokenIDRepo)
	analyticsHandler := handlers.NewAnalyticsHandler(analyticsService, snapshotRepo)
	aiHandler := handlers.NewAIHandler(db, cfg.AnthropicKey)

	// ── Snapshot scheduler ────────────────────────────────────────────────────
	// Записує snapshot вартості портфеля щохвилини (графік вартості на сторінці Analytics).
	// Це єдиний планувальник знімків: trading їх не пише.
	// При першому запуску — одразу, без очікування першого тіку.
	ctx, cancel := context.WithCancel(context.Background())
	locker := svc.Locker(redisClient)
	sched := scheduler.New(logger).WithLocker(locker, "analytics")
	sched.Register(
		scheduler.Job{
			Name:      "snapshots",
			Interval:  1 * time.Minute,
			Exclusive: true,
			Fn: func(c context.Context) {
				analyticsService.TakeAllSnapshots(c)
			},
		},
		// Довідник токенів для арбітражу (P-066): щогодини перевіряє вік,
		// оновлює біржі, старші за добу. Повне оновлення — кілька хвилин
		// через ліміти безкоштовного CoinGecko.
		scheduler.Job{
			Name:      "token-identities",
			Interval:  1 * time.Hour,
			Exclusive: true,
			Fn:        tokenIDs.RefreshStale,
		},
	)
	sched.Start(ctx)

	// Знімок одразу при старті (щоб графік відображав хоча б поточний стан)
	go analyticsService.TakeAllSnapshots(ctx)
	// Довідник токенів — теж при старті (той самий lock, що й у задачі)
	go func() {
		if _, err := locker.TryRun(ctx, "tt:job:analytics:token-identities", 0, tokenIDs.RefreshStale); err != nil {
			logger.Warn("token ids: startup refresh lock failed", "error", err)
		}
	}()

	// ── Fiber app ─────────────────────────────────────────────────────────────
	srv := svc.NewFiber()

	api := srv.Group("/api", middleware.InternalAuth())
	analyticsGroup := api.Group("/analytics")
	analyticsGroup.Get("/summary", analyticsHandler.Summary)
	analyticsGroup.Get("/coins", analyticsHandler.Coins)
	analyticsGroup.Get("/snapshots", analyticsHandler.Snapshots)
	analyticsGroup.Get("/chart", analyticsHandler.Chart)
	analyticsGroup.Post("/snapshot", analyticsHandler.TakeSnapshot)
	analyticsGroup.Get("/arbitrage", analyticsHandler.Arbitrage)

	api.Post("/ai/ask", aiHandler.Ask)

	svc.Run(srv, cancel)
}
