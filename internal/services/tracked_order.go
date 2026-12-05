package services

import (
	"context"
	"fmt"

	"github.com/okochadmytro/tradetracker/internal/models"
	"github.com/okochadmytro/tradetracker/internal/services/exchange"
)

// botOrder — що потрібно знати про бота, щоб записати його ордер у orders.
type botOrder struct {
	BotID        int64
	CredentialID *int64
	MarketID     int64
}

// placeTrackedOrder розміщує ордер бота так само, як ручні та смарт-ордери:
// спершу рядок orders з client_order_id і bot_id (ДО звернення до біржі —
// той самий id не дасть біржі створити дубль при ретраї), потім біржа,
// потім статус і fill-дані. Помилка біржі зберігається в orders (rejected).
//
// orders == nil — ордер розміщується без запису (зворотна сумісність).
func placeTrackedOrder(ctx context.Context,
	orders *models.OrderRepository, trader exchange.Trader, creds exchange.Credentials,
	b botOrder, req exchange.PlaceOrderRequest,
) (exchange.PlacedOrder, error) {
	if orders == nil {
		return trader.PlaceOrder(ctx, creds, req)
	}

	clientOrderID := NewClientOrderID()
	req.ClientOrderID = clientOrderID
	botID := b.BotID
	dbOrder := &models.Order{
		CredentialID:  b.CredentialID,
		MarketID:      b.MarketID,
		BotID:         &botID,
		ClientOrderID: &clientOrderID,
		Side:          string(req.Side),
		Type:          string(req.Type),
		Quantity:      req.Quantity,
		Price:         req.Price,
		Status:        "new",
	}
	if err := orders.Create(dbOrder); err != nil {
		return exchange.PlacedOrder{}, fmt.Errorf("db create order: %w", err)
	}

	placed, err := trader.PlaceOrder(ctx, creds, req)
	if err != nil {
		_ = orders.MarkFailed(dbOrder.ID, err.Error())
		return placed, err
	}
	_ = orders.UpdateStatus(dbOrder.ID, placed.OrderID, string(placed.Status), placed.FilledQty, placed.AvgPrice)
	_ = orders.SetPlacedQtyPrice(dbOrder.ID, placed.Quantity, placed.Price)
	return placed, nil
}

// syncTrackedOrder оновлює рядок orders бота за id біржового ордера
// (виконання / скасування сітки). Немає рядка — нічого не робить.
func syncTrackedOrder(orders *models.OrderRepository, credentialID *int64, exchangeOrderID, status string, filledQty, avgPrice float64) {
	if orders == nil || credentialID == nil || exchangeOrderID == "" {
		return
	}
	_ = orders.UpdateStatusByExchangeID(*credentialID, exchangeOrderID, status, filledQty, avgPrice)
}
