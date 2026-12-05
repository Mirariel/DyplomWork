package exchange

import (
	"context"
	"errors"
	"time"
)

// ErrNoCredentials повертається коли не знайдено активних credentials для біржі.
var ErrNoCredentials = errors.New("no active credentials found for exchange")

// Credentials містить дані доступу до біржі
type Credentials struct {
	APIKey     string
	APISecret  string
	Passphrase string // тільки для OKX
	// Demo — ключ Demo Trading: запити з ключем ідуть на демо-сервер біржі
	// (Binance demo-api / demo-fapi, Bybit api-demo, OKX — заголовок x-simulated-trading).
	Demo bool
}

// Balance — спот-баланс одного активу
type Balance struct {
	Symbol   string
	Quantity float64
}

// Position — відкрита ф'ючерсна/маржинальна позиція
type Position struct {
	Symbol           string
	Side             string // "LONG" | "SHORT"
	Quantity         float64
	EntryPrice       float64
	MarkPrice        float64
	Leverage         int
	PnL              float64
	MarginType       string  // "cross" | "isolated"
	Margin           float64 // реальна маржа з біржі (фактична, може включати долиту маржу)
	InitialMargin    float64 // initial margin requirement (imr) з біржі
	NotionalEntryUsd float64 // notional at entry = qty_base × entry_price (для OKX: qty_contracts × ctVal × entry)
}

// ClosedTrade — закрита угода з PnL
type ClosedTrade struct {
	Symbol           string
	Side             string
	Quantity         float64
	EntryPrice       float64
	ClosePrice       float64
	PnL              float64
	Leverage         int     // кредитне плече (0 = невідомо / спот)
	Fee              float64 // комісія (абсолютне значення USDT)
	NotionalUsd      float64 // повний розмір позиції в USD (з API; 0 = використати qty×entry)
	NotionalEntryUsd float64 // notional at entry price = qty_base × entry (для OKX: qty_contracts × ctVal × entry)
	MarginMode       string  // "cross" | "isolated" (порожнє = невідомо, фолбек "cross")
	OpenedAt         int64   // Unix timestamp ms, 0 = невідомо
	ClosedAt         int64   // Unix timestamp ms
}

// SpotTrade — одна спот-угода (buy/sell)
type SpotTrade struct {
	Symbol   string
	Side     string // "buy" | "sell"
	Quantity float64
	Price    float64
	Fee      float64
	FeeAsset string
	TradedAt int64 // Unix timestamp ms

	// Ідентифікатори біржі (порожньо, якщо біржа не віддала): id ордера —
	// для прив'язки fill до рядка orders; id угоди — trades.exchange_trade_id.
	ExchangeOrderID string
	ExchangeTradeID string
}

// SpotTrader — опціональний інтерфейс для отримання спот-угод.
// Перевіряти через type assertion: if st, ok := ex.(exchange.SpotTrader); ok { ... }
// Реалізовано: Binance, OKX, Bybit.
type SpotTrader interface {
	GetRecentTrades(ctx context.Context, creds Credentials, startMs, endMs int64) ([]SpotTrade, error)
}

// Exchange — інтерфейс, який мають реалізувати всі адаптери бірж
type Exchange interface {
	Name() string
	GetBalances(ctx context.Context, creds Credentials) ([]Balance, error)
	GetOpenPositions(ctx context.Context, creds Credentials) ([]Position, error)
	GetClosedTrades(ctx context.Context, creds Credentials, startMs, endMs int64) ([]ClosedTrade, error)
	GetPrices(ctx context.Context, symbols []string) (map[string]float64, error)
}

// DefaultHistoryLookback — глибина історії закритих угод при повному синку
// для бірж без власного HistoryLookback.
const DefaultHistoryLookback = 90 * 24 * time.Hour

// HistoryLookback — опційний інтерфейс: наскільки далеко в минуле біржа
// здатна віддати закриті угоди (GetClosedTrades) при повному синку.
// Реалізують лише адаптери, що коректно пагінують довгі діапазони.
type HistoryLookback interface {
	HistoryLookback() time.Duration
}

// HistoryStartMs — початок вікна закритих угод для повного синку.
func HistoryStartMs(ex Exchange, now time.Time) int64 {
	lb := DefaultHistoryLookback
	if h, ok := ex.(HistoryLookback); ok && h.HistoryLookback() > 0 {
		lb = h.HistoryLookback()
	}
	return now.Add(-lb).UnixMilli()
}
