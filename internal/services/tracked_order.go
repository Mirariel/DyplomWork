package services

import (
	"context"

	"github.com/okochadmytro/tradetracker/internal/models"
	"github.com/okochadmytro/tradetracker/internal/services/exchange"
)

// botOrder — що потрібно знати про бота, щоб записати його ордер у orders.
type botOrder struct {
	BotID        int64
	CredentialID *int64
	MarketID     int64
}

// placeTrackedOrder розміщує ордер бота через placeOrder, із прив'язкою до bot_id.
// req.ClientOrderID, якщо заданий, стає client_order_id рядка (grid-бот запам'ятовує
// його у рівні до запиту).
//
// orders == nil — ордер розміщується без запису (зворотна сумісність).
func placeTrackedOrder(ctx context.Context,
	orders *models.OrderRepository, trader exchange.Trader, creds exchange.Credentials,
	b botOrder, req exchange.PlaceOrderRequest,
) (exchange.PlacedOrder, error) {
	if orders == nil {
		return trader.PlaceOrder(ctx, creds, req)
	}
	botID := b.BotID
	order := &models.Order{
		CredentialID: b.CredentialID,
		MarketID:     b.MarketID,
		BotID:        &botID,
		Side:         string(req.Side),
		Type:         string(req.Type),
		Quantity:     req.Quantity,
		Price:        req.Price,
	}
	if req.ClientOrderID != "" {
		order.ClientOrderID = &req.ClientOrderID
	}
	return placeOrder(ctx, orders, trader, creds, order, req)
}

// syncTrackedOrder оновлює рядок orders бота за id біржового ордера
// (виконання / скасування сітки). Немає рядка — нічого не робить.
func syncTrackedOrder(orders *models.OrderRepository, credentialID *int64, exchangeOrderID, status string, filledQty, avgPrice float64) {
	if orders == nil || credentialID == nil || exchangeOrderID == "" {
		return
	}
	_ = orders.UpdateStatusByExchangeID(*credentialID, exchangeOrderID, status, filledQty, avgPrice)
}
