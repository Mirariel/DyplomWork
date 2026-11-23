package models

import (
	"time"

	"github.com/jmoiron/sqlx"
)

// SmartOrder — умовний ордер (SL/TP/Trailing Stop) що зберігається в БД.
// Перевіряється фоновим SmartOrderService кожні 5 секунд.
//
// v4: прив'язаний до credential_id + market_id; може контролювати
// конкретний ордер (order_id) або позицію (position_id) — обидва nullable.
// UserID / Exchange / Symbol / Category — з JOIN api_credentials і markets.
type SmartOrder struct {
	ID               int64        `db:"id"                  json:"id"`
	CredentialID     *int64       `db:"credential_id"       json:"credential_id,omitempty"`
	MarketID         int64        `db:"market_id"           json:"market_id"`
	OrderID          *int64       `db:"order_id"            json:"order_id,omitempty"`
	PositionID       *int64       `db:"position_id"         json:"position_id,omitempty"`
	Side             string       `db:"side"                json:"side"`
	Leverage         NullLeverage `db:"leverage"            json:"leverage"`
	Quantity         float64      `db:"quantity"            json:"quantity"`
	Type             string       `db:"type"                json:"type"`
	TriggerPrice     float64      `db:"trigger_price"       json:"trigger_price"`
	CallbackRate     float64      `db:"callback_rate"       json:"callback_rate"`
	PeakPrice        float64      `db:"peak_price"          json:"peak_price"`
	Status           string       `db:"status"              json:"status"`
	TriggeredOrderID *int64       `db:"triggered_order_id"  json:"triggered_order_id,omitempty"`
	ErrorMessage     *string      `db:"error_message"       json:"error_message,omitempty"`
	CreatedAt        time.Time    `db:"created_at"          json:"created_at"`
	UpdatedAt        time.Time    `db:"updated_at"          json:"updated_at"`

	// JOIN api_credentials / markets
	UserID   int64  `db:"user_id"  json:"-"`
	Exchange string `db:"exchange" json:"exchange"`
	Symbol   string `db:"symbol"   json:"symbol"`
	Category string `db:"category" json:"category"`
}

const smartOrderSelect = `
	SELECT s.id, s.credential_id, s.market_id, s.order_id, s.position_id, s.side, s.leverage, s.quantity,
	       s.type, s.trigger_price, s.callback_rate, s.peak_price, s.status, s.triggered_order_id,
	       s.error_message, s.created_at, s.updated_at,
	       c.user_id, c.exchange, m.symbol, m.market_type AS category
	FROM smart_orders s
	JOIN api_credentials c ON c.id = s.credential_id
	JOIN markets m         ON m.id = s.market_id`

// SmartOrderRepository — всі DB-операції для умовних ордерів.
type SmartOrderRepository struct {
	db *sqlx.DB
}

func NewSmartOrderRepository(db *sqlx.DB) *SmartOrderRepository {
	return &SmartOrderRepository{db: db}
}

// Create зберігає новий умовний ордер. Заповнює o.ID (і o.MarketID за
// Exchange/Symbol/Category, якщо 0).
func (r *SmartOrderRepository) Create(o *SmartOrder) error {
	if o.MarketID == 0 {
		mID, err := GetOrCreateMarket(r.db, o.Exchange, o.Symbol, o.Category)
		if err != nil {
			return err
		}
		o.MarketID = mID
	}
	res, err := r.db.Exec(`
		INSERT INTO smart_orders
		    (credential_id, market_id, order_id, position_id, side, leverage, quantity,
		     type, trigger_price, callback_rate, peak_price, status)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 'active')`,
		o.CredentialID, o.MarketID, o.OrderID, o.PositionID, o.Side, o.Leverage, o.Quantity,
		o.Type, o.TriggerPrice, o.CallbackRate, o.PeakPrice,
	)
	if err != nil {
		return err
	}
	id, err := res.LastInsertId()
	if err == nil && id > 0 {
		o.ID = id
	}
	return nil
}

// ListActive повертає всі активні умовні ордери (для фонового сервісу).
// Ордери без credential_id (на ручному розборі міграції) не виконуються.
func (r *SmartOrderRepository) ListActive() ([]SmartOrder, error) {
	var orders []SmartOrder
	err := r.db.Select(&orders, smartOrderSelect+" WHERE s.status = 'active' ORDER BY s.id")
	return orders, err
}

// ListByUser повертає умовні ордери конкретного користувача.
func (r *SmartOrderRepository) ListByUser(userID int64) ([]SmartOrder, error) {
	orders := make([]SmartOrder, 0)
	err := r.db.Select(&orders,
		smartOrderSelect+" WHERE c.user_id = ? ORDER BY s.created_at DESC LIMIT 100",
		userID)
	return orders, err
}

// GetByID повертає умовний ордер за ID що належить user.
func (r *SmartOrderRepository) GetByID(id, userID int64) (*SmartOrder, error) {
	var o SmartOrder
	err := r.db.Get(&o, smartOrderSelect+" WHERE s.id = ? AND c.user_id = ?", id, userID)
	return &o, err
}

// Cancel встановлює статус 'cancelled'.
func (r *SmartOrderRepository) Cancel(id, userID int64) error {
	_, err := r.db.Exec(`
		UPDATE smart_orders s
		JOIN api_credentials c ON c.id = s.credential_id
		SET s.status = 'cancelled'
		WHERE s.id = ? AND c.user_id = ? AND s.status = 'active'`,
		id, userID,
	)
	return err
}

// MarkTriggered оновлює статус на 'triggered' і зберігає ID ордеру що виконав умову.
func (r *SmartOrderRepository) MarkTriggered(id, orderID int64) error {
	_, err := r.db.Exec(
		"UPDATE smart_orders SET status = 'triggered', triggered_order_id = ? WHERE id = ?",
		orderID, id,
	)
	return err
}

// MarkFailed зберігає помилку виконання.
func (r *SmartOrderRepository) MarkFailed(id int64, errMsg string) error {
	_, err := r.db.Exec(
		"UPDATE smart_orders SET status = 'failed', error_message = ? WHERE id = ?",
		errMsg, id,
	)
	return err
}

// UpdatePeak оновлює peak_price для trailing stop ордерів.
func (r *SmartOrderRepository) UpdatePeak(id int64, peakPrice float64) error {
	_, err := r.db.Exec(
		"UPDATE smart_orders SET peak_price = ? WHERE id = ?",
		peakPrice, id,
	)
	return err
}
