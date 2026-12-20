package exchange

import "context"

// Trader — необов'язковий інтерфейс для бірж що підтримують торгівлю.
//
// Не всі біржі реалізують Trader. Перевіряти через type assertion:
//
//	if t, ok := ex.(exchange.Trader); ok {
//	    order, err := t.PlaceOrder(ctx, creds, req)
//	}
//
// Зараз реалізовано: Binance, OKX, Bybit.
// Gate.io / Kraken / KuCoin — в майбутніх фазах.

// OrderSide — напрям ордеру
type OrderSide string

const (
	OrderSideBuy  OrderSide = "buy"
	OrderSideSell OrderSide = "sell"
)

// OrderType — тип ордеру
type OrderType string

const (
	OrderTypeMarket OrderType = "market"
	OrderTypeLimit  OrderType = "limit"
)

// OrderCategory — ринок де розміщується ордер
type OrderCategory string

const (
	OrderCategorySpot    OrderCategory = "spot"
	OrderCategoryFutures OrderCategory = "futures"
)

// OrderStatus — нормалізований статус ордеру (незалежно від біржі)
type OrderStatus string

const (
	OrderStatusNew       OrderStatus = "new"
	OrderStatusPartial   OrderStatus = "partial"
	OrderStatusFilled    OrderStatus = "filled"
	OrderStatusCancelled OrderStatus = "cancelled"
	OrderStatusRejected  OrderStatus = "rejected"
)

// PlaceOrderRequest — параметри ордеру у внутрішньому форматі.
// Symbol — базовий тікер без quote ("BTC", "ETH") — адаптер конвертує сам.
type PlaceOrderRequest struct {
	Symbol   string        // "BTC", "ETH", "SOL" ...
	Side     OrderSide     // buy | sell
	Type     OrderType     // market | limit
	Category OrderCategory // spot | futures
	Quantity float64       // кількість базового активу
	Price    float64       // ціна для limit ордеру; 0 для market
	Leverage int           // плече для futures; 0 = не змінювати

	// MarginMode — futures: MarginCross | MarginIsolated; "" = cross для OKX,
	// на інших біржах не змінювати.
	MarginMode string
	// ReduceOnly — futures: лише зменшити позицію, ніколи не відкрити нову.
	ReduceOnly bool

	// QuoteAmount — лише spot market buy: купити на цю суму в USDT (Quantity
	// ігнорується). Біржа сама рахує кількість і округлює її до кроку лоту.
	// Binance: quoteOrderQty, OKX: tgtCcy=quote_ccy, Bybit: marketUnit=quoteCoin.
	QuoteAmount float64

	// ClientOrderID — ідемпотентний ID, згенерований бекендом ДО виклику біржі
	// (orders.client_order_id). Біржа відхиляє дублікат з тим самим ID, тож
	// ретрай після мережевого таймауту не створить другий ордер.
	// Формат сумісний з усіма адаптерами: до 32 символів [a-z0-9].
	// Binance: newClientOrderId, OKX: clOrdId, Bybit: orderLinkId.
	ClientOrderID string

	// Заповнює applyRules: правила інструмента й кількість в одиницях ордера
	// (контракти для OKX swap). nil — ордер не підганявся.
	rules    *InstrumentRules
	orderQty float64
}

// CancelOrderRequest — параметри для скасування ордеру.
type CancelOrderRequest struct {
	OrderID  string        // ID ордеру на біржі
	Symbol   string        // базовий символ ("BTC")
	Category OrderCategory // spot | futures

	// ClientOrderID — лише для GetOrderStatus, коли OrderID невідомий: відповідь
	// на розміщення не надійшла (ErrOutcomeUnknown).
	ClientOrderID string
}

// PlacedOrder — результат розміщення або стан ордеру.
type PlacedOrder struct {
	OrderID   string // ID ордеру на біржі
	Symbol    string // базовий символ
	Side      OrderSide
	Type      OrderType
	Category  OrderCategory
	Quantity  float64
	Price     float64 // ціна з ордеру (для market — 0 або avg fill price)
	FilledQty float64 // вже виконана кількість
	AvgPrice  float64 // середня ціна виконання
	Status    OrderStatus
}

// Trader — інтерфейс торгівлі.
// Реалізується поверх Exchange адаптерів для бірж що підтримують API-торгівлю.
type Trader interface {
	// PlaceOrder розміщує новий ордер. Повертає PlacedOrder з OrderID.
	// ErrOutcomeUnknown — відповіді немає, ордер може бути живим.
	PlaceOrder(ctx context.Context, creds Credentials, req PlaceOrderRequest) (PlacedOrder, error)

	// CancelOrder скасовує ордер за Exchange Order ID.
	CancelOrder(ctx context.Context, creds Credentials, req CancelOrderRequest) error

	// GetOrderStatus повертає поточний стан ордеру за OrderID або, якщо він
	// порожній, за ClientOrderID. Біржа не знає такого ордера — ErrOrderNotFound.
	GetOrderStatus(ctx context.Context, creds Credentials, req CancelOrderRequest) (PlacedOrder, error)
}

// IsQuoteBuy — чи купувати за сумою в quote (USDT): spot market buy з QuoteAmount > 0.
func (r PlaceOrderRequest) IsQuoteBuy() bool {
	return r.QuoteAmount > 0 && r.Type == OrderTypeMarket && r.Side == OrderSideBuy && r.Category != OrderCategoryFutures
}
