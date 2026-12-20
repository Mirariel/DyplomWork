package services

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"time"

	"github.com/okochadmytro/tradetracker/internal/models"
	"github.com/okochadmytro/tradetracker/internal/services/exchange"
)

// orderTimeout — скільки ручний ордер може чекати біржу. Разом із перепитуванням
// (findPlaced, до 10 с) менше за 30 с gateway і nginx: інакше користувач побачив
// би «upstream unavailable» і надіслав ордер ще раз.
const orderTimeout = 18 * time.Second

// InputError — запит неможливо виконати через його зміст (а не через збій).
type InputError struct{ Msg string }

func (e *InputError) Error() string { return e.Msg }

func inputErr(format string, args ...interface{}) error {
	return &InputError{Msg: fmt.Sprintf(format, args...)}
}

// OrderInput — ручний ордер користувача.
type OrderInput struct {
	CredentialID int64
	Symbol       string
	Side         string
	Type         string // market | limit
	Category     string
	Leverage     string
	MarginMode   string
	ReduceOnly   bool
	Quantity     float64 // у монетах
	AmountPct    float64 // замість Quantity: % балансу акаунту
	Price        float64
	TakeProfit   float64 // прикріплені TP/SL; 0 — немає
	StopLoss     float64
}

// OrderService розміщує й скасовує ручні ордери.
type OrderService struct {
	orders    *models.OrderRepository
	smart     *models.SmartOrderRepository
	portfolio *models.PortfolioRepository
	price     *PriceService
	enc       *EncryptionService
	exchanges map[string]exchange.Exchange
	logger    *slog.Logger
}

func NewOrderService(
	orders *models.OrderRepository,
	smart *models.SmartOrderRepository,
	portfolio *models.PortfolioRepository,
	price *PriceService,
	enc *EncryptionService,
	logger *slog.Logger,
) *OrderService {
	return &OrderService{
		orders: orders, smart: smart, portfolio: portfolio, price: price, enc: enc,
		exchanges: exchange.Registry(), logger: logger,
	}
}

// Place перевіряє і розміщує ордер. Помилки: *InputError, ResolveTrader,
// exchange.ErrOutcomeUnknown (ордер повертається зі статусом unknown) або відмова біржі.
func (s *OrderService) Place(ctx context.Context, userID int64, in OrderInput) (*models.Order, error) {
	ctx, cancel := context.WithTimeout(ctx, orderTimeout)
	defer cancel()

	in.Symbol = exchange.BaseSymbol(in.Symbol)
	if in.Category != string(exchange.OrderCategoryFutures) {
		in.Leverage, in.MarginMode, in.ReduceOnly = "", "", false
	}
	if in.ReduceOnly && (in.TakeProfit > 0 || in.StopLoss > 0) {
		return nil, inputErr("a reduce-only order closes a position, TP/SL cannot be attached to it")
	}

	at, err := ResolveTrader(s.portfolio, s.enc, s.exchanges, userID, &in.CredentialID)
	if err != nil {
		return nil, err
	}

	if in.TakeProfit > 0 || in.StopLoss > 0 {
		entry := in.Price
		if in.Type == string(exchange.OrderTypeMarket) {
			entry = s.price.LivePriceFor(at.Exchange, in.Symbol)
		}
		if err := checkProtection(opposite(in.Side), in.TakeProfit, in.StopLoss, entry); err != nil {
			return nil, err
		}
	}

	quantity := in.Quantity
	if in.AmountPct > 0 {
		if quantity, err = pctQuantity(ctx, at, in); err != nil {
			return nil, err
		}
	}

	leverage := models.NewNullLeverage(in.Leverage)
	order := &models.Order{
		UserID:       userID,
		CredentialID: &in.CredentialID,
		Exchange:     at.Exchange,
		Symbol:       in.Symbol,
		Side:         in.Side,
		Type:         in.Type,
		Category:     in.Category,
		Leverage:     leverage,
		Quantity:     quantity,
		Price:        in.Price,
	}
	attached := attachedOrders(order, in)
	if len(attached) > 0 {
		// TP/SL зберігаються до ордера: якщо сервіс упаде одразу після нього,
		// захист однаково увімкнеться (SyncAttached)
		if err := createOrderRow(s.orders, order); err != nil {
			return nil, err
		}
		for _, a := range attached {
			a.OrderID = &order.ID
		}
		if err := s.smart.CreateGroup(attached); err != nil {
			_ = s.orders.MarkFailed(order.ID, "tp/sl could not be saved")
			return nil, fmt.Errorf("%w: save attached tp/sl: %w", errOrderDB, err)
		}
	}

	placed, err := placeOrder(ctx, s.orders, at.Trader, at.Creds, order, exchange.PlaceOrderRequest{
		Symbol:     in.Symbol,
		Side:       exchange.OrderSide(in.Side),
		Type:       exchange.OrderType(in.Type),
		Category:   exchange.OrderCategory(in.Category),
		Quantity:   quantity,
		Price:      in.Price,
		Leverage:   leverageOf(leverage),
		MarginMode: in.MarginMode,
		ReduceOnly: in.ReduceOnly,
	})
	if len(attached) > 0 {
		if err == nil && in.Type == string(exchange.OrderTypeMarket) && !IsFinalOrderStatus(placed.Status) {
			// OKX і Bybit відповідають до виконання; питаємо раз, щоб захист
			// увімкнувся одразу, а не за 20 с
			s.refresh(ctx, at, order)
		}
		if serr := s.smart.SyncAttached(); serr != nil {
			s.logger.Error("order: sync attached tp/sl failed", "order_id", order.ID, "error", serr)
		}
	}
	if errors.Is(err, exchange.ErrOutcomeUnknown) {
		return order, err
	}
	if err != nil {
		return nil, err
	}
	return order, nil
}

// refresh оновлює щойно розміщений ордер станом з біржі.
func (s *OrderService) refresh(ctx context.Context, at AccountTrader, o *models.Order) {
	live, err := at.Trader.GetOrderStatus(ctx, at.Creds, cancelRequest(o))
	if err != nil || live.Status == "" {
		return // фонова задача order-status оновить пізніше
	}
	if err := s.orders.UpdateStatus(o.ID, o.ExchangeOrderID, string(live.Status), live.FilledQty, live.AvgPrice); err != nil {
		s.logger.Error("order: status update failed", "order_id", o.ID, "error", err)
		return
	}
	o.Status, o.FilledQty, o.AvgPrice = string(live.Status), live.FilledQty, live.AvgPrice
}

// Cancel скасовує ордер на біржі й записує, скільки він устиг виконатися.
// Повертає підсумковий статус: filled, якщо ордер виконався раніше за скасування.
func (s *OrderService) Cancel(ctx context.Context, o *models.Order) (string, error) {
	at, err := ResolveTrader(s.portfolio, s.enc, s.exchanges, o.UserID, o.CredentialID)
	if err != nil {
		return "", err
	}
	live, err := cancelOnExchange(ctx, at, o)
	if err != nil {
		return "", err
	}
	if err := s.orders.UpdateStatus(o.ID, o.ExchangeOrderID, string(live.Status), live.FilledQty, live.AvgPrice); err != nil {
		s.logger.Error("order: cancelled on exchange but DB update failed", "order_id", o.ID, "error", err)
	}
	if err := s.smart.SyncAttached(); err != nil {
		s.logger.Error("order: sync attached tp/sl failed", "order_id", o.ID, "error", err)
	}
	return string(live.Status), nil
}

func cancelRequest(o *models.Order) exchange.CancelOrderRequest {
	return exchange.CancelOrderRequest{
		OrderID: o.ExchangeOrderID, Symbol: o.Symbol, Category: exchange.OrderCategory(o.Category),
	}
}

// cancelOnExchange скасовує ордер і повертає його кінцевий стан на біржі.
// Помилка — ордер, можливо, досі живий.
func cancelOnExchange(ctx context.Context, at AccountTrader, o *models.Order) (exchange.PlacedOrder, error) {
	cancelErr := at.Trader.CancelOrder(ctx, at.Creds, cancelRequest(o))
	live, err := at.Trader.GetOrderStatus(ctx, at.Creds, cancelRequest(o))
	if err == nil && IsFinalOrderStatus(live.Status) {
		return live, nil
	}
	if cancelErr != nil {
		return exchange.PlacedOrder{}, cancelErr
	}
	if err != nil || live.FilledQty < o.FilledQty {
		live.FilledQty, live.AvgPrice = o.FilledQty, o.AvgPrice
	}
	live.Status = exchange.OrderStatusCancelled // скасування прийнято, статус ще оновлюється
	return live, nil
}

// pctQuantity — кількість монет на AmountPct % вартості акаунту.
func pctQuantity(ctx context.Context, at AccountTrader, in OrderInput) (float64, error) {
	balances, err := at.Ex.GetBalances(ctx, at.Creds)
	if err != nil {
		return 0, fmt.Errorf("failed to fetch balance: %w", err)
	}
	symbols := make([]string, 0, len(balances)+1)
	for _, b := range balances {
		symbols = append(symbols, b.Symbol)
	}
	prices, err := at.Ex.GetPrices(ctx, append(symbols, in.Symbol))
	if err != nil {
		return 0, fmt.Errorf("failed to fetch prices: %w", err)
	}
	totalUSD := 0.0
	for _, b := range balances {
		price := priceOn(prices, b.Symbol)
		if stableSymbols[b.Symbol] { // USDT біржі не котирують до USDT
			price = 1
		}
		totalUSD += b.Quantity * price
	}
	if totalUSD <= 0 {
		return 0, inputErr("balance is zero")
	}
	price := in.Price
	if price <= 0 {
		price = priceOn(prices, in.Symbol)
	}
	if price <= 0 {
		return 0, inputErr("cannot determine current price for %% calculation")
	}
	return totalUSD * in.AmountPct / 100 / price, nil
}

// ---- TP/SL ----

func opposite(side string) string {
	if side == string(exchange.OrderSideBuy) {
		return string(exchange.OrderSideSell)
	}
	return string(exchange.OrderSideBuy)
}

// checkProtection — чи на правильному боці від ціни входу стоять TP і SL ордера,
// що закриває позицію стороною side. price 0 — невідома: перевіряється лише їхній
// взаємний порядок. Без цього переплутані поля закрили б позицію миттєво.
func checkProtection(side string, takeProfit, stopLoss, price float64) error {
	if !validPrice(takeProfit) || !validPrice(stopLoss) {
		return inputErr("take profit and stop loss must be positive prices")
	}
	above, below, aboveName, belowName := takeProfit, stopLoss, "take profit", "stop loss"
	if side == string(exchange.OrderSideBuy) { // закриття шорту
		above, below, aboveName, belowName = stopLoss, takeProfit, "stop loss", "take profit"
	}
	if above > 0 && below > 0 && above <= below {
		return inputErr("%s must be above %s", aboveName, belowName)
	}
	if price <= 0 {
		return nil
	}
	if above > 0 && above <= price {
		return inputErr("%s must be above the price %s", aboveName, trimPrice(price))
	}
	if below > 0 && below >= price {
		return inputErr("%s must be below the price %s", belowName, trimPrice(price))
	}
	return nil
}

func validPrice(p float64) bool { return p >= 0 && !math.IsInf(p, 0) && !math.IsNaN(p) }

// protectionPair — пов'язані TP і SL з полями base; спрацював один — інший скасовується.
func protectionPair(base models.SmartOrder, takeProfit, stopLoss float64) []*models.SmartOrder {
	group := NewClientOrderID()
	if len(group) > 32 {
		group = group[:32]
	}
	var out []*models.SmartOrder
	add := func(kind string, price float64) {
		if price <= 0 {
			return
		}
		o := base
		o.Type, o.TriggerPrice, o.OCOGroup = kind, price, &group
		out = append(out, &o)
	}
	add("take_profit", takeProfit)
	add("stop_loss", stopLoss)
	return out
}

func attachedOrders(o *models.Order, in OrderInput) []*models.SmartOrder {
	return protectionPair(models.SmartOrder{
		UserID: o.UserID, CredentialID: o.CredentialID, Exchange: o.Exchange, Symbol: o.Symbol,
		Side: opposite(o.Side), Category: o.Category, Leverage: o.Leverage, Quantity: o.Quantity,
		ReduceOnly: o.Category == string(exchange.OrderCategoryFutures), MarginMode: optString(in.MarginMode),
		Status: "waiting",
	}, in.TakeProfit, in.StopLoss)
}

func optString(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}
