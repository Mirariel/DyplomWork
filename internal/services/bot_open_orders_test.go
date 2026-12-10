package services

import (
	"context"
	"errors"
	"log/slog"
	"testing"

	"github.com/okochadmytro/tradetracker/internal/models"
	"github.com/okochadmytro/tradetracker/internal/services/exchange"
)

type listingTrader struct {
	fakeTrader
	ids   map[string]bool
	err   error
	calls int
}

func (l *listingTrader) OpenOrderIDs(context.Context, exchange.Credentials, string, exchange.OrderCategory) (map[string]bool, error) {
	l.calls++
	return l.ids, l.err
}

func TestOpenOrderIDs(t *testing.T) {
	s := &BotService{logger: slog.Default()}
	bot := &models.Bot{ID: 1, Symbol: "BTC", Category: "spot"}
	id := func(v string) *string { return &v }
	grids := []models.BotGrid{{ExchangeOrderID: id("a")}, {ExchangeOrderID: id("b")}, {}}

	// біржа вміє — один запит, результат повертається
	lt := &listingTrader{ids: map[string]bool{"a": true}}
	got := s.openOrderIDs(context.Background(), bot, exchange.Credentials{}, lt, grids)
	if lt.calls != 1 || !got["a"] || got["b"] {
		t.Fatalf("calls=%d ids=%v", lt.calls, got)
	}

	// список обрізаний / помилка — nil (перевірка по одному)
	lt = &listingTrader{err: exchange.ErrOpenOrdersTruncated}
	if got := s.openOrderIDs(context.Background(), bot, exchange.Credentials{}, lt, grids); got != nil {
		t.Fatalf("truncated: want nil, got %v", got)
	}
	lt = &listingTrader{err: errors.New("boom")}
	if got := s.openOrderIDs(context.Background(), bot, exchange.Credentials{}, lt, grids); got != nil {
		t.Fatalf("error: want nil, got %v", got)
	}

	// один ордер — запит не робимо
	lt = &listingTrader{ids: map[string]bool{}}
	if got := s.openOrderIDs(context.Background(), bot, exchange.Credentials{}, lt, grids[:1]); got != nil || lt.calls != 0 {
		t.Fatalf("single order: calls=%d got=%v", lt.calls, got)
	}

	// Trader без OpenOrderIDs — nil
	if got := s.openOrderIDs(context.Background(), bot, exchange.Credentials{}, &fakeTrader{}, grids); got != nil {
		t.Fatalf("plain trader: want nil, got %v", got)
	}
}
