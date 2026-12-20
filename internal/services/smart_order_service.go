package services

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"sync"
	"time"

	"github.com/jmoiron/sqlx"
	"github.com/okochadmytro/tradetracker/internal/models"
	"github.com/okochadmytro/tradetracker/internal/notify"
	"github.com/okochadmytro/tradetracker/internal/services/exchange"
)

// SmartOrderService перевіряє активні умовні ордери і тригерить market-ордери.
// Викликати CheckAndTrigger через scheduler кожні 5 секунд.
type SmartOrderService struct {
	smartOrders *models.SmartOrderRepository
	orders      *models.OrderRepository
	portfolio   *models.PortfolioRepository
	price       *PriceService
	enc         *EncryptionService
	exchanges   map[string]exchange.Exchange
	notifier    *notify.Notifier
	logger      *slog.Logger

	mu      sync.Mutex
	delayed map[int64]time.Time // ордери, які не вдалося надіслати: коли повторити
}

// smartRetryAfter — пауза перед повтором, коли біржа або БД недоступна.
const smartRetryAfter = 30 * time.Second

func NewSmartOrderService(
	db *sqlx.DB,
	smartOrders *models.SmartOrderRepository,
	orders *models.OrderRepository,
	portfolio *models.PortfolioRepository,
	price *PriceService,
	enc *EncryptionService,
	notifier *notify.Notifier,
	logger *slog.Logger,
) *SmartOrderService {
	return &SmartOrderService{
		smartOrders: smartOrders,
		orders:      orders,
		portfolio:   portfolio,
		price:       price,
		enc:         enc,
		exchanges:   exchange.Registry(),
		notifier:    notifier,
		logger:      logger,
		delayed:     make(map[int64]time.Time),
	}
}

// NewSmartOrders перевіряє запит і будує ордери для запису: один або пару TP + SL
// (o.Type == "tp_sl"). price — поточна ціна, 0 — невідома. Помилка — *InputError.
func NewSmartOrders(o models.SmartOrder, takeProfit, stopLoss, price float64) ([]*models.SmartOrder, error) {
	if o.Category != string(exchange.OrderCategoryFutures) {
		o.Leverage, o.ReduceOnly, o.MarginMode = models.NewNullLeverage(""), false, nil
	}
	o.MarginMode = optString(deref(o.MarginMode))

	switch o.Type {
	case "tp_sl":
		if takeProfit <= 0 && stopLoss <= 0 {
			return nil, inputErr("take_profit or stop_loss is required")
		}
		if err := checkProtection(o.Side, takeProfit, stopLoss, price); err != nil {
			return nil, err
		}
		o.ReduceOnly = o.Category == string(exchange.OrderCategoryFutures)
		return protectionPair(o, takeProfit, stopLoss), nil
	case "stop_loss", "take_profit":
		if o.TriggerPrice <= 0 {
			return nil, inputErr("trigger_price is required for %s", o.Type)
		}
		if fired, _ := checkTrigger(o, price); fired && price > 0 {
			return nil, inputErr("the order would trigger immediately: the current price is %s", trimPrice(price))
		}
	case "trailing_stop":
		if o.CallbackRate <= 0 || o.CallbackRate > 50 {
			return nil, inputErr("callback_rate must be between 0.01 and 50 (percent)")
		}
	}
	return []*models.SmartOrder{&o}, nil
}

// CheckAndTrigger — перевіряє всі активні smart orders і тригерить ті що спрацювали.
// Використовується фоновим scheduler'ом.
func (s *SmartOrderService) CheckAndTrigger(ctx context.Context) {
	active, err := s.smartOrders.ListActive()
	if err != nil || len(active) == 0 {
		return
	}

	// Усі ціни одним батчем (з кешу); тригер — за ціною біржі ордера
	allPrices := s.price.LivePricesAll()

	for _, o := range active {
		select {
		case <-ctx.Done():
			return
		default:
		}

		currentPrice := marketPrice(o.Exchange, o.Symbol, allPrices)
		if currentPrice <= 0 {
			continue
		}

		triggered, newPeak := checkTrigger(o, currentPrice)

		// Оновлюємо peak для trailing stop (навіть якщо ще не тригернули)
		if o.Type == "trailing_stop" && newPeak != o.PeakPrice {
			if err := s.smartOrders.UpdatePeak(o.ID, newPeak); err != nil {
				s.logger.Error("smart_order: update peak failed", "id", o.ID, "error", err)
			}
			o.PeakPrice = newPeak
		}

		if !triggered {
			continue
		}

		s.logger.Info("smart_order: triggered",
			"id", o.ID, "type", o.Type, "symbol", o.Symbol,
			"side", o.Side, "price", currentPrice)

		s.executeOrder(ctx, o)
	}
}

// checkTrigger повертає (triggered bool, newPeakPrice float64).
func checkTrigger(o models.SmartOrder, price float64) (bool, float64) {
	switch o.Type {
	case "stop_loss":
		// sell stop-loss (захист лонгу): тригер коли ціна <= trigger_price
		if o.Side == "sell" {
			return price <= o.TriggerPrice, o.PeakPrice
		}
		// buy stop-loss (захист шорту): тригер коли ціна >= trigger_price
		return price >= o.TriggerPrice, o.PeakPrice

	case "take_profit":
		// sell take-profit (фіксація прибутку лонгу): тригер коли ціна >= trigger_price
		if o.Side == "sell" {
			return price >= o.TriggerPrice, o.PeakPrice
		}
		// buy take-profit (фіксація прибутку шорту): тригер коли ціна <= trigger_price
		return price <= o.TriggerPrice, o.PeakPrice

	case "trailing_stop":
		return checkTrailing(o, price)
	}
	return false, o.PeakPrice
}

// checkTrailing обраховує trailing stop логіку і повертає (triggered, newPeak).
func checkTrailing(o models.SmartOrder, price float64) (bool, float64) {
	if o.CallbackRate <= 0 {
		return false, o.PeakPrice
	}

	if o.Side == "sell" {
		// Захист лонгу: відстежуємо максимум, тригер коли падіння >= callback_rate%
		peak := o.PeakPrice
		if price > peak {
			peak = price
		}
		if peak > 0 {
			dropPct := (peak - price) / peak * 100
			if dropPct >= o.CallbackRate {
				return true, peak
			}
		}
		return false, peak
	}

	// Захист шорту: відстежуємо мінімум, тригер коли зростання >= callback_rate%
	peak := o.PeakPrice
	if peak == 0 || price < peak {
		peak = price
	}
	if peak > 0 {
		risePct := (price - peak) / peak * 100
		if risePct >= o.CallbackRate {
			return true, peak
		}
	}
	return false, peak
}

// executeOrder розміщує market ордер на біржі і оновлює статус smart order.
//
// Відмова біржі чи акаунту → failed і сповіщення. Біржа або БД недоступна → ордер
// лишається активним, повтор за smartRetryAfter. Немає відповіді → triggered; якщо
// згодом з'ясується, що біржа ордера не отримала, OrderStatusService поверне його
// в роботу (Reactivate).
func (s *SmartOrderService) executeOrder(ctx context.Context, o models.SmartOrder) {
	if s.isDelayed(o.ID) {
		return
	}
	// Список прочитано на початку проходу: пара TP/SL могла щойно спрацювати
	if active, err := s.smartOrders.IsActive(o.ID); err != nil || !active {
		return
	}

	at, err := ResolveTrader(s.portfolio, s.enc, s.exchanges, o.UserID, o.CredentialID)
	if err != nil {
		if IsAccountSetupError(err) {
			s.fail(o, err)
		} else {
			s.delay(o, err)
		}
		return
	}

	qty, err := s.quantityToClose(ctx, at, o)
	if err != nil {
		s.delay(o, err)
		return
	}

	order := &models.Order{
		UserID:       o.UserID,
		CredentialID: o.CredentialID,
		Exchange:     o.Exchange,
		Symbol:       o.Symbol,
		Side:         o.Side,
		Type:         "market",
		Category:     o.Category,
		Leverage:     o.Leverage,
		Quantity:     qty,
	}
	placed, err := placeOrder(ctx, s.orders, at.Trader, at.Creds, order, exchange.PlaceOrderRequest{
		Symbol:     o.Symbol,
		Side:       exchange.OrderSide(o.Side),
		Type:       exchange.OrderTypeMarket,
		Category:   exchange.OrderCategory(o.Category),
		Quantity:   qty,
		Leverage:   leverageOf(o.Leverage),
		MarginMode: deref(o.MarginMode),
		ReduceOnly: o.ReduceOnly,
	})
	unknown := errors.Is(err, exchange.ErrOutcomeUnknown)
	switch {
	case err == nil || unknown:
	case isTemporary(err):
		s.delay(o, err)
		return
	default:
		s.fail(o, err)
		return
	}

	s.clearDelay(o.ID)
	if err := s.smartOrders.MarkTriggered(o.ID, order.ID); err != nil {
		s.logger.Error("smart_order: mark triggered failed", "id", o.ID, "error", err)
	}
	if o.OCOGroup != nil {
		if err := s.smartOrders.CancelPeers(*o.OCOGroup, o.ID); err != nil {
			s.logger.Error("smart_order: cancel linked orders failed", "id", o.ID, "error", err)
		}
	}
	if unknown {
		s.logger.Warn("smart_order: outcome unknown", "smart_id", o.ID, "order_id", order.ID, "error", err)
		s.notifier.OrderUnknown("Smart order "+o.Type, o.Symbol, o.Exchange)
		return
	}

	s.logger.Info("smart_order: executed",
		"smart_id", o.ID, "order_id", order.ID,
		"exchange", o.Exchange, "symbol", o.Symbol, "side", o.Side)
	s.notifier.SmartOrderTriggered(o.Type, o.Symbol, o.Exchange, placed.AvgPrice)
}

// quantityToClose — скільки насправді закривати.
//   - Прикріплений TP/SL: основний ордер ще може довиконуватись — спершу скасувати
//     його залишок, інакше нова частина позиції лишилась би без захисту.
//   - Спотовий продаж: комісію за купівлю біржа бере монетою, тож на балансі трохи
//     менше, ніж куплено. Продаємо не більше, ніж є, — інакше біржа відхилить усе.
func (s *SmartOrderService) quantityToClose(ctx context.Context, at AccountTrader, o models.SmartOrder) (float64, error) {
	qty := o.Quantity
	if o.OrderID != nil && o.OCOGroup != nil {
		parent, err := s.orders.GetByID(*o.OrderID, o.UserID)
		if err != nil {
			return 0, fmt.Errorf("load parent order: %w", err)
		}
		if !IsFinalOrderStatus(exchange.OrderStatus(parent.Status)) && parent.ExchangeOrderID != "" {
			live, err := cancelOnExchange(ctx, at, parent)
			if err != nil {
				return 0, fmt.Errorf("cancel the rest of order %d: %w", parent.ID, err)
			}
			if err := s.orders.UpdateStatus(parent.ID, parent.ExchangeOrderID, string(live.Status), live.FilledQty, live.AvgPrice); err != nil {
				s.logger.Error("smart_order: parent update failed", "order_id", parent.ID, "error", err)
			}
			qty = math.Max(qty, live.FilledQty)
		}
	}
	if o.Side == string(exchange.OrderSideSell) && o.Category != string(exchange.OrderCategoryFutures) {
		balances, err := at.Ex.GetBalances(ctx, at.Creds)
		if err != nil {
			// Захист важливіший: пробуємо на повну кількість
			s.logger.Warn("smart_order: balance unavailable", "id", o.ID, "error", err)
			return qty, nil
		}
		for _, b := range balances {
			if exchange.BaseSymbol(b.Symbol) == exchange.BaseSymbol(o.Symbol) && b.Quantity > 0 {
				return math.Min(qty, b.Quantity), nil
			}
		}
	}
	return qty, nil
}

// fail — повтор не допоможе: ордер знято, користувача сповіщено.
func (s *SmartOrderService) fail(o models.SmartOrder, err error) {
	s.logger.Error("smart_order: failed", "id", o.ID, "exchange", o.Exchange, "error", err)
	s.clearDelay(o.ID)
	if err := s.smartOrders.MarkFailed(o.ID, err.Error()); err != nil {
		s.logger.Error("smart_order: mark failed", "id", o.ID, "error", err)
	}
	s.notifier.SmartOrderFailed(o.ID, o.Symbol, o.Exchange, err.Error())
}

// delay — тимчасова проблема: ордер лишається активним. Сповіщення — лише про першу.
func (s *SmartOrderService) delay(o models.SmartOrder, err error) {
	s.logger.Warn("smart_order: delayed", "id", o.ID, "exchange", o.Exchange, "error", err)
	s.mu.Lock()
	_, again := s.delayed[o.ID]
	s.delayed[o.ID] = time.Now().Add(smartRetryAfter)
	s.mu.Unlock()
	if !again {
		s.notifier.SmartOrderDelayed(o.ID, o.Symbol, o.Exchange, err.Error())
	}
}

func (s *SmartOrderService) isDelayed(id int64) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return time.Now().Before(s.delayed[id])
}

func (s *SmartOrderService) clearDelay(id int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.delayed, id)
}
