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
	"github.com/okochadmytro/tradetracker/internal/cache"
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

	// PriceService для live цін при розрахунку snapshots (читає з Redis якщо доступний)
	var priceService *services.PriceService
	redisClient := svc.Redis()
	if redisClient != nil {
		priceService = services.NewPriceService(db, cache.NewRedisPriceStore(redisClient), logger)
		logger.Info("analytics: price cache via Redis", "url", cfg.RedisURL)
	} else {
		logger.Info("analytics: no Redis — snapshots use DB current_price")
	}

	snapshotRepo := models.NewSnapshotRepository(db)
	analyticsService := services.NewAnalyticsService(db, snapshotRepo, priceService, logger)
	analyticsHandler := handlers.NewAnalyticsHandler(analyticsService, snapshotRepo)
	aiHandler := handlers.NewAIHandler(db, cfg.AnthropicKey)

	// ── Snapshot scheduler ────────────────────────────────────────────────────
	// Записує snapshot вартості портфеля щохвилини (графік вартості на сторінці Analytics).
	// Це єдиний планувальник знімків: trading їх не пише.
	// При першому запуску — одразу, без очікування першого тіку.
	ctx, cancel := context.WithCancel(context.Background())
	sched := scheduler.New(logger).WithLocker(svc.Locker(redisClient), "analytics")
	sched.Register(scheduler.Job{
		Name:      "snapshots",
		Interval:  1 * time.Minute,
		Exclusive: true,
		Fn: func(c context.Context) {
			analyticsService.TakeAllSnapshots(c)
		},
	})
	sched.Start(ctx)

	// Знімок одразу при старті (щоб графік відображав хоча б поточний стан)
	go analyticsService.TakeAllSnapshots(ctx)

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
