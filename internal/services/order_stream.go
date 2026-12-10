package services

// OrderStreamManager тримає приватні потоки ордерів для акаунтів, на яких
// працюють grid-боти, і будить BotService, коли біржа повідомила про зміну.
//
// Потік нічого не виконує сам: перевірку й обробку виконання робить лише
// задача grid-bots (під блокуванням), тож подвійної обробки бути не може.
// Якщо потоку немає або він упав — боти опитуються раз на botCheckEvery, як і раніше.

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"time"

	"github.com/okochadmytro/tradetracker/internal/models"
	"github.com/okochadmytro/tradetracker/internal/services/exchange"
)

const (
	orderStreamBackoffMax = 2 * time.Minute
	// orderStreamAuthRetry — пауза після відхиленого логіну (ключ відкликано
	// чи без прав): частіше пробувати немає сенсу.
	orderStreamAuthRetry = 30 * time.Minute
)

type OrderStreamManager struct {
	bots   *BotService
	logger *slog.Logger

	mu      sync.Mutex
	running map[int64]context.CancelFunc // credential_id → зупинка потоку
}

func NewOrderStreamManager(bots *BotService, logger *slog.Logger) *OrderStreamManager {
	return &OrderStreamManager{bots: bots, logger: logger, running: map[int64]context.CancelFunc{}}
}

// Sync запускає потоки для ключів із запущеними ботами і зупиняє зайві.
// Викликається періодично (задача order-streams у trading).
func (m *OrderStreamManager) Sync(ctx context.Context) {
	running, err := m.bots.bots.ListRunning()
	if err != nil {
		m.logger.Error("order streams: list bots failed", "error", err)
		return
	}
	want := map[int64]models.Bot{}
	for _, b := range running {
		if b.CredentialID != nil {
			want[*b.CredentialID] = b
		}
	}

	m.mu.Lock()
	defer m.mu.Unlock()
	for credID, stop := range m.running {
		if _, ok := want[credID]; !ok {
			stop()
			delete(m.running, credID)
		}
	}
	for credID, bot := range want {
		if _, ok := m.running[credID]; ok {
			continue
		}
		at, err := ResolveTrader(m.bots.portfolio, m.bots.enc, m.bots.exchanges, bot.UserID, bot.CredentialID)
		if err != nil {
			continue // checkBot сам зупинить бота з поясненням
		}
		streamer, ok := at.Ex.(exchange.OrderEventStreamer)
		if !ok {
			continue // біржа без приватного потоку — лише опитування
		}
		sctx, cancel := context.WithCancel(ctx)
		m.running[credID] = cancel
		go m.run(sctx, credID, at.Exchange, at.Creds, streamer)
	}
}

// Active — кількість відкритих потоків (для логів і тестів).
func (m *OrderStreamManager) Active() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.running)
}

// forget прибирає потік зі списку, щоб наступний Sync створив його заново.
func (m *OrderStreamManager) forget(credID int64) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if stop, ok := m.running[credID]; ok {
		stop()
		delete(m.running, credID)
	}
}

func (m *OrderStreamManager) run(ctx context.Context, credID int64, exName string, creds exchange.Credentials, st exchange.OrderEventStreamer) {
	backoff := time.Second
	for ctx.Err() == nil {
		started := time.Now()
		m.logger.Info("order stream: connecting", "exchange", exName, "credential_id", credID)
		err := st.StreamOrderEvents(ctx, creds, func(ev exchange.OrderEvent) {
			m.logger.Debug("order stream: event", "credential_id", credID,
				"order_id", ev.OrderID, "status", ev.Status)
			m.bots.Wake(credID)
		})
		if ctx.Err() != nil {
			return
		}
		// Після розриву могли пропустити події — перевірити ботів одразу.
		m.bots.Wake(credID)

		if errors.Is(err, exchange.ErrStreamAuth) {
			// Ключ відхилено: чекаємо і виходимо — наступний Sync візьме з БД
			// свіжі ключі (користувач міг їх замінити).
			m.logger.Warn("order stream: login rejected", "exchange", exName,
				"credential_id", credID, "retry_in", orderStreamAuthRetry, "error", err)
			select {
			case <-ctx.Done():
			case <-time.After(orderStreamAuthRetry):
			}
			m.forget(credID)
			return
		}
		wait := backoff
		if time.Since(started) > 2*orderStreamBackoffMax {
			wait, backoff = time.Second, time.Second
		}
		m.logger.Warn("order stream: reconnecting", "exchange", exName,
			"credential_id", credID, "in", wait, "error", err)
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
		backoff = min(backoff*2, orderStreamBackoffMax)
	}
}
