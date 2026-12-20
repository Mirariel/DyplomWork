package services

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/okochadmytro/tradetracker/internal/models"
	"github.com/okochadmytro/tradetracker/internal/services/exchange"
)

// errOrderDB — ордер не записано в БД, тож на біржу його не надсилали.
var errOrderDB = errors.New("db create order")

// IsDatabaseError — ордер не записано в БД (і не надіслано).
func IsDatabaseError(err error) bool { return errors.Is(err, errOrderDB) }

// resolveDelays — коли перепитувати біржу про ордер, відповіді на який немає.
// Далі цим займається OrderStatusService у фоні.
var resolveDelays = []time.Duration{time.Second, 2 * time.Second}

// unresolvedGraceSec — скільки чекати, перш ніж вірити відповіді біржі «такого
// ордера немає»: запит міг затриматись у дорозі. Підписані запити біржі самі
// відхиляють за 5–30 с після часу в підписі.
const unresolvedGraceSec = 60

// placeOrder — єдиний шлях ордера на біржу: ручні, умовні, grid і DCA.
//
// Порядок: рядок orders з client_order_id (ДО звернення до біржі) → біржа →
// статус. Відмова біржі → rejected. Немає відповіді → перепитуємо за
// client_order_id; не з'ясували → статус unknown і помилка ErrOutcomeUnknown:
// ордер може бути живим, тож викликач не повинен ставити другий.
//
// order з ID != 0 уже записаний (до нього прикріплено TP/SL).
func placeOrder(ctx context.Context,
	orders *models.OrderRepository, trader exchange.Trader, creds exchange.Credentials,
	order *models.Order, req exchange.PlaceOrderRequest,
) (exchange.PlacedOrder, error) {
	if order.ID == 0 {
		if err := createOrderRow(orders, order); err != nil {
			return exchange.PlacedOrder{}, err
		}
	}
	req.ClientOrderID = *order.ClientOrderID

	placed, err := trader.PlaceOrder(ctx, creds, req)
	if errors.Is(err, exchange.ErrOutcomeUnknown) {
		if found, ok := findPlaced(ctx, trader, creds, req); ok {
			placed, err = found, nil
		} else {
			order.Status = "unknown"
			msg := err.Error()
			order.ErrorMessage = &msg
			if dbErr := orders.MarkUnknown(order.ID, msg); dbErr != nil {
				// рядок лишився new без exchange_order_id — його теж підхопить ListUnresolved
				slog.Error("order: mark unknown failed", "order_id", order.ID, "error", dbErr)
			}
			return exchange.PlacedOrder{}, err
		}
	}
	if err != nil {
		order.Status = "rejected"
		_ = orders.MarkFailed(order.ID, err.Error())
		return placed, err
	}

	// Помилка запису тут не втрачає ордер: рядок без exchange_order_id
	// підхопить OrderStatusService (ListUnresolved).
	_ = orders.UpdateStatus(order.ID, placed.OrderID, string(placed.Status), placed.FilledQty, placed.AvgPrice)
	_ = orders.SetPlacedQtyPrice(order.ID, placed.Quantity, placed.Price)
	order.ExchangeOrderID = placed.OrderID
	order.Status = string(placed.Status)
	order.FilledQty, order.AvgPrice = placed.FilledQty, placed.AvgPrice
	if placed.Quantity > 0 {
		order.Quantity = placed.Quantity
	}
	if placed.Price > 0 {
		order.Price = placed.Price
	}
	return placed, nil
}

func createOrderRow(orders *models.OrderRepository, order *models.Order) error {
	if order.ClientOrderID == nil {
		id := NewClientOrderID()
		order.ClientOrderID = &id
	}
	order.Status = "new"
	if err := orders.Create(order); err != nil {
		return fmt.Errorf("%w: %w", errOrderDB, err)
	}
	return nil
}

// findPlaced шукає ордер за client_order_id після обірваного запиту. Працює і
// тоді, коли ctx запиту вже скасовано.
func findPlaced(ctx context.Context, trader exchange.Trader, creds exchange.Credentials, req exchange.PlaceOrderRequest) (exchange.PlacedOrder, bool) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	for _, d := range resolveDelays {
		if err := sleepCtx(ctx, d); err != nil {
			break
		}
		o, err := trader.GetOrderStatus(ctx, creds, exchange.CancelOrderRequest{
			Symbol: req.Symbol, Category: req.Category, ClientOrderID: req.ClientOrderID,
		})
		if err == nil && o.OrderID != "" {
			return o, true
		}
	}
	return exchange.PlacedOrder{}, false
}

// isTemporary — ордер не розміщено, але не через відмову біржі: вона недоступна
// або не записалась БД. Спробу варто повторити.
func isTemporary(err error) bool {
	return errors.Is(err, errOrderDB) || exchange.IsUnavailable(err)
}

// SupportsTrading — чи вміє застосунок торгувати на біржі (Gate, Kraken, KuCoin —
// лише читання).
func SupportsTrading(exchangeName string) bool {
	_, ok := exchange.Registry()[exchangeName].(exchange.Trader)
	return ok
}

// leverageOf — поле моделі → параметр біржі.
func leverageOf(l models.NullLeverage) int {
	if !l.Valid {
		return 0
	}
	return int(l.Leverage)
}
