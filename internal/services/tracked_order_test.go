package services

import (
	"context"
	"errors"
	"testing"

	"github.com/okochadmytro/tradetracker/internal/models"
	"github.com/okochadmytro/tradetracker/internal/services/exchange"
)

type fakeTrader struct {
	lastReq exchange.PlaceOrderRequest
	fail    error
}

func (f *fakeTrader) PlaceOrder(_ context.Context, _ exchange.Credentials, req exchange.PlaceOrderRequest) (exchange.PlacedOrder, error) {
	f.lastReq = req
	if f.fail != nil {
		return exchange.PlacedOrder{}, f.fail
	}
	return exchange.PlacedOrder{OrderID: "ex-1", Status: exchange.OrderStatusNew}, nil
}
func (f *fakeTrader) CancelOrder(context.Context, exchange.Credentials, exchange.CancelOrderRequest) error {
	return nil
}
func (f *fakeTrader) GetOrderStatus(context.Context, exchange.Credentials, exchange.CancelOrderRequest) (exchange.PlacedOrder, error) {
	return exchange.PlacedOrder{}, nil
}

// Ордери ботів пишуться в orders з bot_id і client_order_id (той самий id
// іде на біржу); виконання / скасування оновлює рядок за exchange_order_id.
func TestPlaceTrackedOrder(t *testing.T) {
	db, up := migrateTestDB(t, 21)
	up()
	orders := models.NewOrderRepository(db)

	user := mustExec(t, db, `INSERT INTO users (username, email, password) VALUES ('u','u@t','x')`)
	cred := mustExec(t, db, `INSERT INTO api_credentials (user_id, exchange, label, api_key_hint, api_key_encrypted, api_secret_encrypted) VALUES (?, 'binance', '', '', 'e', 'e')`, user)
	market, err := models.GetOrCreateMarket(db, "binance", "BTC", "spot")
	if err != nil {
		t.Fatal(err)
	}
	bot := mustExec(t, db, `INSERT INTO bots (credential_id, market_id, bot_type) VALUES (?, ?, 'grid')`, cred, market)
	b := botOrder{BotID: bot, CredentialID: &cred, MarketID: market}

	ft := &fakeTrader{}
	if _, err := placeTrackedOrder(context.Background(), orders, ft, exchange.Credentials{}, b, exchange.PlaceOrderRequest{
		Symbol: "BTC", Side: exchange.OrderSideBuy, Type: exchange.OrderTypeLimit, Category: exchange.OrderCategorySpot,
		Quantity: 0.1, Price: 50000,
	}); err != nil {
		t.Fatal(err)
	}
	var row struct {
		BotID    int64  `db:"bot_id"`
		ClientID string `db:"client_order_id"`
		ExID     string `db:"exchange_order_id"`
		Status   string `db:"status"`
	}
	if err := db.Get(&row, `SELECT bot_id, client_order_id, exchange_order_id, status FROM orders`); err != nil {
		t.Fatal(err)
	}
	if row.BotID != bot || row.ClientID == "" || row.ClientID != ft.lastReq.ClientOrderID || row.ExID != "ex-1" || row.Status != "new" {
		t.Errorf("order row %+v, sent client id %q", row, ft.lastReq.ClientOrderID)
	}

	syncTrackedOrder(orders, &cred, "ex-1", "filled", 0.1, 50000)
	var status string
	var filled float64
	_ = db.QueryRow(`SELECT status, filled_qty FROM orders WHERE exchange_order_id = 'ex-1'`).Scan(&status, &filled)
	if status != "filled" || filled != 0.1 {
		t.Errorf("after fill: %s %v", status, filled)
	}

	// Помилка біржі — рядок rejected з повідомленням
	ft.fail = errors.New("insufficient balance")
	if _, err := placeTrackedOrder(context.Background(), orders, ft, exchange.Credentials{}, b, exchange.PlaceOrderRequest{
		Symbol: "BTC", Side: exchange.OrderSideSell, Type: exchange.OrderTypeLimit, Quantity: 0.1, Price: 60000,
	}); err == nil {
		t.Fatal("expected error")
	}
	var msg string
	_ = db.QueryRow(`SELECT status, COALESCE(error_message,'') FROM orders WHERE side = 'sell'`).Scan(&status, &msg)
	if status != "rejected" || msg != "insufficient balance" {
		t.Errorf("failed order: %s %q", status, msg)
	}
}
