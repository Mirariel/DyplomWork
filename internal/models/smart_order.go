package models

import (
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/jmoiron/sqlx"
)

// SmartOrder — умовний ордер (SL/TP/Trailing Stop) що зберігається в БД.
// Перевіряється фоновим SmartOrderService кожні 5 секунд.
//
// v4: прив'язаний до credential_id + market_id; може контролювати
// конкретний ордер (order_id) або позицію (position_id) — обидва nullable.
//
// Прикріплений TP/SL має статус waiting, поки ордер order_id не виконається
// (SyncAttached), і oco_group: спрацював один — інший скасовується.
// UserID / Exchange / Symbol / Category — з JOIN api_credentials і markets.
type SmartOrder struct {
	ID               int64        `db:"id"                  json:"id"`
	CredentialID     *int64       `db:"credential_id"       json:"credential_id,omitempty"`
	MarketID         int64        `db:"market_id"           json:"market_id"`
	OrderID          *int64       `db:"order_id"            json:"order_id,omitempty"`
	PositionID       *int64       `db:"position_id"         json:"position_id,omitempty"`
	OCOGroup         *string      `db:"oco_group"           json:"oco_group,omitempty"`
	Side             string       `db:"side"                json:"side"`
	Leverage         NullLeverage `db:"leverage"            json:"leverage"`
	ReduceOnly       bool         `db:"reduce_only"         json:"reduce_only"`
	MarginMode       *string      `db:"margin_mode"         json:"margin_mode,omitempty"`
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
	SELECT s.id, s.credential_id, s.market_id, s.order_id, s.position_id, s.oco_group, s.side, s.leverage,
	       s.reduce_only, s.margin_mode, s.quantity, s.type, s.trigger_price, s.callback_rate, s.peak_price, s.status, s.triggered_order_id,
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
func (r *SmartOrderRepository) Create(o *SmartOrder) error { return createSmartOrder(r.db, o) }

// CreateGroup зберігає пов'язані ордери (TP і SL) разом: або всі, або жодного.
func (r *SmartOrderRepository) CreateGroup(orders []*SmartOrder) error {
	tx, err := r.db.Beginx()
	if err != nil {
		return err
	}
	defer tx.Rollback() //nolint:errcheck
	for _, o := range orders {
		if err := createSmartOrder(tx, o); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func createSmartOrder(db execer, o *SmartOrder) error {
	if o.Status == "" {
		o.Status = "active"
	}
	if o.MarketID == 0 {
		mID, err := GetOrCreateMarket(db, o.Exchange, o.Symbol, o.Category)
		if err != nil {
			return err
		}
		o.MarketID = mID
	}
	res, err := db.Exec(`
		INSERT INTO smart_orders
		    (credential_id, market_id, order_id, position_id, oco_group, side, leverage, reduce_only,
		     margin_mode, quantity, type, trigger_price, callback_rate, peak_price, status)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		o.CredentialID, o.MarketID, o.OrderID, o.PositionID, o.OCOGroup, o.Side, o.Leverage, o.ReduceOnly,
		o.MarginMode, o.Quantity, o.Type, o.TriggerPrice, o.CallbackRate, o.PeakPrice, o.Status,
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
		WHERE s.id = ? AND c.user_id = ? AND s.status IN ('active', 'waiting')`,
		id, userID,
	)
	return err
}

// IsActive — чи ордер досі чекає ціни (міг бути скасований після ListActive).
func (r *SmartOrderRepository) IsActive(id int64) (bool, error) {
	var n int
	err := r.db.Get(&n, "SELECT COUNT(*) FROM smart_orders WHERE id = ? AND status = 'active'", id)
	return n > 0, err
}

// SyncAttached узгоджує прикріплені TP/SL з їхнім ордером:
//   - ордер (частково) виконано → захист активний рівно на виконану кількість;
//   - ордер скасовано або відхилено без виконання → захист скасовано.
func (r *SmartOrderRepository) SyncAttached() error {
	if _, err := r.db.Exec(`
		UPDATE smart_orders s JOIN orders o ON o.id = s.order_id
		SET s.quantity = IF(o.filled_qty > 0, o.filled_qty, o.quantity), s.status = 'active'
		WHERE s.oco_group IS NOT NULL AND s.status IN ('waiting', 'active')
		  AND (o.filled_qty > 0 OR o.status = 'filled')
		  AND (s.status = 'waiting' OR s.quantity < o.filled_qty)`); err != nil {
		return err
	}
	_, err := r.db.Exec(`
		UPDATE smart_orders s JOIN orders o ON o.id = s.order_id
		SET s.status = 'cancelled', s.error_message = 'the order was not filled'
		WHERE s.oco_group IS NOT NULL AND s.status = 'waiting'
		  AND o.status IN ('cancelled', 'rejected') AND o.filled_qty = 0`)
	return err
}

// ocoClosedBy — позначка на ордері, який скасовано через спрацювання пов'язаного.
func ocoClosedBy(id int64) string { return fmt.Sprintf("closed by smart order #%d", id) }

// CancelPeers скасовує решту групи після спрацювання ордера id.
func (r *SmartOrderRepository) CancelPeers(group string, id int64) error {
	_, err := r.db.Exec(`
		UPDATE smart_orders SET status = 'cancelled', error_message = ?
		WHERE oco_group = ? AND id <> ? AND status IN ('active', 'waiting')`, ocoClosedBy(id), group, id)
	return err
}

// Reactivate повертає в роботу умовний ордер, чий біржовий ордер orderID так і не
// дійшов до біржі, — разом зі скасованою ним парою. Інакше позиція лишилась би
// без захисту.
func (r *SmartOrderRepository) Reactivate(orderID int64) error {
	var o struct {
		ID    int64   `db:"id"`
		Group *string `db:"oco_group"`
	}
	err := r.db.Get(&o, "SELECT id, oco_group FROM smart_orders WHERE triggered_order_id = ? AND status = 'triggered' LIMIT 1", orderID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if _, err := r.db.Exec("UPDATE smart_orders SET status = 'active', triggered_order_id = NULL WHERE id = ?", o.ID); err != nil {
		return err
	}
	if o.Group == nil {
		return nil
	}
	_, err = r.db.Exec(`
		UPDATE smart_orders SET status = 'active', error_message = NULL
		WHERE oco_group = ? AND status = 'cancelled' AND error_message = ?`, *o.Group, ocoClosedBy(o.ID))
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
