package models

import (
	"time"

	"github.com/jmoiron/sqlx"
)

// Order — ордер (намір). Фактичні виконання — у trades.
//
// Власні колонки orders (v4): credential_id, market_id, bot_id,
// client_order_id, pos_side, leverage, archived_at.
// UserID / Exchange / Symbol / Category — з JOIN api_credentials і markets;
// при Create вони використовуються лише для пошуку/створення market_id.
// JSON-формат відповіді збережено (нові поля — додаткові).
type Order struct {
	ID              int64        `db:"id"                json:"id"`
	CredentialID    *int64       `db:"credential_id"     json:"credential_id,omitempty"`
	MarketID        int64        `db:"market_id"         json:"market_id"`
	BotID           *int64       `db:"bot_id"            json:"bot_id,omitempty"`
	ExchangeOrderID string       `db:"exchange_order_id" json:"exchange_order_id"`
	ClientOrderID   *string      `db:"client_order_id"   json:"client_order_id,omitempty"`
	Side            string       `db:"side"              json:"side"`
	PosSide         *PosSide     `db:"pos_side"          json:"pos_side,omitempty"`
	Type            string       `db:"type"              json:"type"`
	Leverage        NullLeverage `db:"leverage"          json:"leverage"`
	Quantity        float64      `db:"quantity"          json:"quantity"`
	Price           float64      `db:"price"             json:"price"`
	FilledQty       float64      `db:"filled_qty"        json:"filled_qty"`
	AvgPrice        float64      `db:"avg_price"         json:"avg_price"`
	Status          string       `db:"status"            json:"status"`
	ErrorMessage    *string      `db:"error_message"     json:"error_message,omitempty"`
	ArchivedAt      *time.Time   `db:"archived_at"       json:"archived_at,omitempty"`
	CreatedAt       time.Time    `db:"created_at"        json:"created_at"`
	UpdatedAt       time.Time    `db:"updated_at"        json:"updated_at"`

	// JOIN api_credentials / markets
	UserID   int64  `db:"user_id"  json:"-"`
	Exchange string `db:"exchange" json:"exchange"`
	Symbol   string `db:"symbol"   json:"symbol"`
	Category string `db:"category" json:"category"`
}

const orderSelect = `
	SELECT o.id, o.credential_id, o.market_id, o.bot_id, COALESCE(o.exchange_order_id, '') AS exchange_order_id,
	       o.client_order_id, o.side, o.pos_side, o.type, o.leverage, o.quantity, o.price, o.filled_qty,
	       o.avg_price, o.status, o.error_message, o.archived_at, o.created_at, o.updated_at,
	       c.user_id, c.exchange, m.symbol, m.market_type AS category
	FROM orders o
	JOIN api_credentials c ON c.id = o.credential_id
	JOIN markets m         ON m.id = o.market_id`

// OrderRepository — всі DB-операції для ордерів.
type OrderRepository struct {
	db *sqlx.DB
}

func NewOrderRepository(db *sqlx.DB) *OrderRepository {
	return &OrderRepository{db: db}
}

// Create зберігає новий ордер. Заповнює o.ID (і o.MarketID, якщо 0 —
// шукає/створює ринок за Exchange/Symbol/Category).
func (r *OrderRepository) Create(o *Order) error {
	if o.MarketID == 0 {
		mID, err := GetOrCreateMarket(r.db, o.Exchange, o.Symbol, o.Category)
		if err != nil {
			return err
		}
		o.MarketID = mID
	}
	var exchangeOrderID *string
	if o.ExchangeOrderID != "" {
		exchangeOrderID = &o.ExchangeOrderID
	}
	res, err := r.db.Exec(`
		INSERT INTO orders
		    (credential_id, market_id, bot_id, exchange_order_id, client_order_id, side, pos_side, type,
		     leverage, quantity, price, filled_qty, avg_price, status, error_message)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		o.CredentialID, o.MarketID, o.BotID, exchangeOrderID, o.ClientOrderID, o.Side, o.PosSide, o.Type,
		o.Leverage, o.Quantity, o.Price, o.FilledQty, o.AvgPrice, o.Status, o.ErrorMessage,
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

// GetByID повертає ордер за ID що належить user.
func (r *OrderRepository) GetByID(id, userID int64) (*Order, error) {
	var o Order
	err := r.db.Get(&o, orderSelect+" WHERE o.id = ? AND c.user_id = ?", id, userID)
	return &o, err
}

// ListByUser повертає ордери користувача. status="" — всі, інакше фільтрує.
func (r *OrderRepository) ListByUser(userID int64, status string) ([]Order, error) {
	orders := make([]Order, 0)
	var err error
	if status != "" {
		err = r.db.Select(&orders,
			orderSelect+" WHERE c.user_id = ? AND o.status = ? ORDER BY o.created_at DESC LIMIT 100",
			userID, status)
	} else {
		err = r.db.Select(&orders,
			orderSelect+" WHERE c.user_id = ? ORDER BY o.created_at DESC LIMIT 100",
			userID)
	}
	return orders, err
}

// UpdateStatus оновлює статус, exchange_order_id та fill-дані після відповіді біржі.
// filled_qty/avg_price лишаються агрегатом на ордері; детальні fills — у trades.
func (r *OrderRepository) UpdateStatus(id int64, exchangeOrderID, status string, filledQty, avgPrice float64) error {
	_, err := r.db.Exec(`
		UPDATE orders
		SET exchange_order_id = ?, status = COALESCE(NULLIF(?, ''), status), filled_qty = ?, avg_price = ?
		WHERE id = ?`,
		exchangeOrderID, status, filledQty, avgPrice, id,
	)
	return err
}

// SetPlacedQtyPrice — кількість і ціна, як їх прийняла біржа (після округлення
// до кроку лоту / ціни). Нулі не перезаписують збережене.
func (r *OrderRepository) SetPlacedQtyPrice(id int64, quantity, price float64) error {
	_, err := r.db.Exec(`
		UPDATE orders
		SET quantity = IF(? > 0, ?, quantity), price = IF(? > 0, ?, price)
		WHERE id = ?`,
		quantity, quantity, price, price, id,
	)
	return err
}

// UpdateStatusByExchangeID — оновлення ордера акаунту за id біржового ордера
// (ордери ботів: статус дізнаємось опитуванням біржі). filled_qty / avg_price
// не перезаписуються нулями, якщо біржа їх не віддала.
func (r *OrderRepository) UpdateStatusByExchangeID(credentialID int64, exchangeOrderID, status string, filledQty, avgPrice float64) error {
	_, err := r.db.Exec(`
		UPDATE orders
		SET status     = COALESCE(NULLIF(?, ''), status),
		    filled_qty = IF(? > 0, ?, filled_qty),
		    avg_price  = IF(? > 0, ?, avg_price)
		WHERE credential_id = ? AND exchange_order_id = ?`,
		status, filledQty, filledQty, avgPrice, avgPrice, credentialID, exchangeOrderID,
	)
	return err
}

// openOrderCond — ордер «висить» на біржі: біржа його прийняла (є exchange_order_id),
// він ще не виконаний і не скасований, а акаунт не архівовано. Відхилені біржею
// (rejected, без exchange_order_id) лишаються в БД для історії, але відкритими не є.
const openOrderCond = ` o.status IN ('new', 'partial')
	AND o.exchange_order_id IS NOT NULL AND o.exchange_order_id <> ''
	AND o.archived_at IS NULL`

// shownOpenCond — що показувати серед відкритих: ще й ордери, про які біржа не
// відповіла (unknown), — вони можуть бути живими.
const shownOpenCond = ` ((` + openOrderCond + `) OR (o.status = 'unknown' AND o.archived_at IS NULL))`

// ListOpenByUser повертає відкриті ордери користувача; credIDs != nil — лише цих акаунтів.
func (r *OrderRepository) ListOpenByUser(userID int64, credIDs []int64) ([]Order, error) {
	orders := make([]Order, 0)
	if credIDs == nil {
		err := r.db.Select(&orders,
			orderSelect+" WHERE c.user_id = ? AND"+shownOpenCond+" ORDER BY o.created_at DESC LIMIT 200",
			userID)
		return orders, err
	}
	if len(credIDs) == 0 {
		return orders, nil
	}
	query, args, err := sqlx.In(
		orderSelect+" WHERE c.user_id = ? AND o.credential_id IN (?) AND"+shownOpenCond+" ORDER BY o.created_at DESC LIMIT 200",
		userID, credIDs)
	if err != nil {
		return nil, err
	}
	err = r.db.Select(&orders, r.db.Rebind(query), args...)
	return orders, err
}

// ListOpenManual повертає відкриті ручні ордери всіх користувачів (без bot_id) —
// для фонового оновлення статусів. Ордери ботів оновлює сам бот.
func (r *OrderRepository) ListOpenManual(limit int) ([]Order, error) {
	orders := make([]Order, 0)
	err := r.db.Select(&orders,
		orderSelect+" WHERE o.bot_id IS NULL AND"+openOrderCond+" ORDER BY o.id LIMIT ?",
		limit)
	return orders, err
}

// ---- ордери без відповіді біржі (P-068) ----

// MarkUnknown — біржа не відповіла, чи прийняла ордер. Статус з'ясовує
// OrderStatusService за client_order_id.
func (r *OrderRepository) MarkUnknown(id int64, errMsg string) error {
	_, err := r.db.Exec("UPDATE orders SET status = 'unknown', error_message = ? WHERE id = ?", errMsg, id)
	return err
}

// ListUnresolved — ордери, доля яких на біржі невідома: unknown або рядок new без
// exchange_order_id (сервіс зупинився між запитом і записом відповіді).
func (r *OrderRepository) ListUnresolved(limit int) ([]Order, error) {
	orders := make([]Order, 0)
	err := r.db.Select(&orders, orderSelect+`
		WHERE o.client_order_id IS NOT NULL AND o.archived_at IS NULL
		  AND (o.status = 'unknown'
		       OR (o.status = 'new' AND COALESCE(o.exchange_order_id, '') = ''
		           AND o.created_at BETWEEN NOW() - INTERVAL 7 DAY AND NOW() - INTERVAL 1 MINUTE))
		ORDER BY o.id LIMIT ?`, limit)
	return orders, err
}

// Resolve записує знайдений на біржі ордер у рядок, що чекав відповіді.
func (r *OrderRepository) Resolve(id int64, exchangeOrderID, status string, filledQty, avgPrice float64) error {
	_, err := r.db.Exec(`
		UPDATE orders SET exchange_order_id = ?, status = ?, filled_qty = ?, avg_price = ?, error_message = NULL
		WHERE id = ? AND (status = 'unknown' OR COALESCE(exchange_order_id, '') = '')`,
		exchangeOrderID, status, filledQty, avgPrice, id)
	return err
}

// ResolveByClientID — Resolve для рядка, відомого лише за client_order_id.
func (r *OrderRepository) ResolveByClientID(credentialID int64, clientOrderID, exchangeOrderID, status string, filledQty, avgPrice float64) error {
	var id int64
	if err := r.db.Get(&id, `SELECT id FROM orders WHERE credential_id = ? AND client_order_id = ?`, credentialID, clientOrderID); err != nil {
		return err
	}
	return r.Resolve(id, exchangeOrderID, status, filledQty, avgPrice)
}

// RejectUnresolved позначає ордер відхиленим, якщо біржа його не знає і минуло
// minAgeSec: до того запит ще міг бути в дорозі. true — позначено.
func (r *OrderRepository) RejectUnresolved(id int64, minAgeSec int, errMsg string) (bool, error) {
	res, err := r.db.Exec(`
		UPDATE orders SET status = 'rejected', error_message = ?
		WHERE id = ? AND status IN ('unknown', 'new') AND COALESCE(exchange_order_id, '') = ''
		  AND created_at <= NOW() - INTERVAL ? SECOND`, errMsg, id, minAgeSec)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

// MarkFailed зберігає помилку розміщення.
func (r *OrderRepository) MarkFailed(id int64, errMsg string) error {
	_, err := r.db.Exec(
		"UPDATE orders SET status = 'rejected', error_message = ? WHERE id = ?",
		errMsg, id,
	)
	return err
}

// ListByCredentialIDs повертає ордери за переліком credential_id.
func (r *OrderRepository) ListByCredentialIDs(userID int64, credIDs []int64) ([]Order, error) {
	if len(credIDs) == 0 {
		return nil, nil
	}
	query, args, err := sqlx.In(
		orderSelect+` WHERE c.user_id = ? AND o.credential_id IN (?) ORDER BY o.created_at DESC LIMIT 100`,
		userID, credIDs)
	if err != nil {
		return nil, err
	}
	query = r.db.Rebind(query)
	orders := make([]Order, 0)
	err = r.db.Select(&orders, query, args...)
	return orders, err
}
