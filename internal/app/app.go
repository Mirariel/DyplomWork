// Package app — спільний запуск мікросервісів TradeTracker (cmd/*):
// конфігурація, логер, підключення до БД / Redis, шифрування ключів,
// Fiber з однаковими middleware, /health і /metrics, graceful shutdown.
//
// Типовий main:
//
//	svc := app.New("trading", "8082")
//	db := svc.ConnectDB()
//	defer db.Close()
//	...
//	srv := svc.NewFiber()
//	// маршрути
//	svc.Run(srv, cancel)
package app

import (
	"context"
	"log/slog"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/gofiber/adaptor/v2"
	"github.com/gofiber/fiber/v2"
	"github.com/gofiber/fiber/v2/middleware/recover"
	"github.com/jmoiron/sqlx"
	"github.com/prometheus/client_golang/prometheus/promhttp"
	goredis "github.com/redis/go-redis/v9"

	"github.com/okochadmytro/tradetracker/internal/cache"
	"github.com/okochadmytro/tradetracker/internal/config"
	"github.com/okochadmytro/tradetracker/internal/database"
	"github.com/okochadmytro/tradetracker/internal/lock"
	"github.com/okochadmytro/tradetracker/internal/metrics"
	"github.com/okochadmytro/tradetracker/internal/services"
)

// shutdownTimeout — скільки чекати завершення активних запитів при зупинці.
const shutdownTimeout = 5 * time.Second

// Service — конфігурація і логер одного мікросервісу.
type Service struct {
	Name   string
	Cfg    *config.Config
	Logger *slog.Logger
}

// New читає конфігурацію і створює логер. defaultPort застосовується, якщо
// APP_PORT не задано (у config він за замовчуванням "8080" — порт api-gateway).
func New(name, defaultPort string) *Service {
	cfg := config.Load()
	if cfg.AppPort == "8080" && defaultPort != "" {
		cfg.AppPort = defaultPort
	}
	return &Service{Name: name, Cfg: cfg, Logger: NewLogger(cfg.AppDebug)}
}

// NewLogger — текстовий лог з debug-рівнем у режимі налагодження, JSON — інакше.
func NewLogger(debug bool) *slog.Logger {
	if debug {
		return slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelDebug}))
	}
	return slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo}))
}

// Fatal логує помилку і завершує процес (до запуску сервера).
func (s *Service) Fatal(msg string, err error) {
	s.Logger.Error(msg, "service", s.Name, "error", err)
	os.Exit(1)
}

// ConnectDB підключається до MySQL або завершує процес.
func (s *Service) ConnectDB() *sqlx.DB {
	db, err := database.Connect(s.Cfg)
	if err != nil {
		s.Fatal("DB connection failed", err)
	}
	return db
}

// Encryption — шифрування API-ключів (APP_KEY) або завершення процесу.
func (s *Service) Encryption() *services.EncryptionService {
	enc, err := services.NewEncryptionService(s.Cfg.EncryptionKey)
	if err != nil {
		s.Fatal("encryption init failed", err)
	}
	return enc
}

// Redis — клієнт Redis або nil, якщо REDIS_URL не задано.
func (s *Service) Redis() *goredis.Client {
	if s.Cfg.RedisURL == "" {
		return nil
	}
	return goredis.NewClient(&goredis.Options{Addr: s.Cfg.RedisURL})
}

// PriceStore — кеш цін у Redis (спільний для сервісів) або в пам'яті процесу.
func (s *Service) PriceStore(redis *goredis.Client) cache.PriceStorer {
	if redis != nil {
		s.Logger.Info("price cache: Redis", "url", s.Cfg.RedisURL)
		return cache.NewRedisPriceStore(redis)
	}
	s.Logger.Info("price cache: in-memory (not shared between services)")
	return cache.NewMemoryPriceStore()
}

// Locker — lock фонових задач: Redis (кілька копій сервісу) або в пам'яті.
func (s *Service) Locker(redis *goredis.Client) lock.Locker {
	if redis != nil {
		return lock.NewRedis(redis)
	}
	s.Logger.Warn("job lock: in-memory, run a single instance of " + s.Name)
	return lock.NewLocal()
}

// NewFiber — Fiber з помилками у форматі API ({"error": ...}), recover і метриками.
func (s *Service) NewFiber() *fiber.App {
	srv := fiber.New(fiber.Config{
		ErrorHandler: func(c *fiber.Ctx, err error) error {
			code := fiber.StatusInternalServerError
			if e, ok := err.(*fiber.Error); ok {
				code = e.Code
			}
			return c.Status(code).JSON(fiber.Map{"error": err.Error()})
		},
	})
	srv.Use(recover.New())
	srv.Use(metrics.Middleware())
	return srv
}

// Run додає /health і /metrics, запускає сервер і чекає SIGINT / SIGTERM.
// Потім скасовує контекст фонових задач (cancel) і зупиняє сервер.
func (s *Service) Run(srv *fiber.App, cancel context.CancelFunc) {
	srv.Get("/health", func(c *fiber.Ctx) error {
		return c.JSON(fiber.Map{"status": "ok", "service": s.Name})
	})
	srv.Get("/metrics", adaptor.HTTPHandler(promhttp.Handler()))

	quit := make(chan os.Signal, 1)
	signal.Notify(quit, os.Interrupt, syscall.SIGTERM)

	go func() {
		s.Logger.Info(s.Name+" starting", "port", s.Cfg.AppPort)
		if err := srv.Listen(":" + s.Cfg.AppPort); err != nil {
			s.Logger.Error("server error", "error", err)
		}
	}()

	<-quit
	s.Logger.Info(s.Name + " shutting down")
	if cancel != nil {
		cancel()
	}
	if err := srv.ShutdownWithTimeout(shutdownTimeout); err != nil {
		s.Logger.Error("shutdown error", "error", err)
	}
}
