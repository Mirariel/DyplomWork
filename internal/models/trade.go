package models

import (
	"time"

	"github.com/jmoiron/sqlx"
)

// Trade — фактичне виконання (fill). order_id = NULL — угода, імпортована
// з біржі без власного ордера (колишні spot_trades).
type Trade struct {
	ID              int64     `db:"id"                json:"id"`
	CredentialID    int64     `db:"credential_id"     json:"credential_id"`
	MarketID        int64     `db:"market_id"         json:"market_id"`
	OrderID         *int64    `db:"order_id"          json:"order_id,omitempty"`
	ExchangeTradeID *string   `db:"exchange_trade_id" json:"exchange_trade_id,omitempty"`
	Side            string    `db:"side"              json:"side"`
	ExecutionPrice  float64   `db:"execution_price"   json:"execution_price"`
	ExecutedQty     float64   `db:"executed_qty"      json:"executed_qty"`
	Fee             float64   `db:"fee"               json:"fee"`
	FeeAsset        string    `db:"fee_asset"         json:"fee_asset"`
	ExecutedAt      time.Time `db:"executed_at"       json:"executed_at"`
}

// SpotTradeView — формат відповіді GET /api/spot-trades: snake_case-ключі,
// як очікує frontend/src/api.ts (SpotTrade). traded_at — Unix ms.
type SpotTradeView struct {
	ID       int64   `db:"id"        json:"id"`
	UserID   int64   `db:"user_id"   json:"user_id"`
	Exchange string  `db:"exchange"  json:"exchange"`
	Symbol   string  `db:"symbol"    json:"symbol"`
	Side     string  `db:"side"      json:"side"`
	Quantity float64 `db:"quantity"  json:"quantity"`
	Price    float64 `db:"price"     json:"price"`
	Fee      float64 `db:"fee"       json:"fee"`
	FeeAsset string  `db:"fee_asset" json:"fee_asset"`
	TradedAt int64   `db:"-"         json:"traded_at"`

	ExecutedAt time.Time `db:"executed_at" json:"-"`
}

const tradeColumns = `id, credential_id, market_id, order_id, exchange_trade_id, side,
	execution_price, executed_qty, fee, fee_asset, executed_at`

// TradeRepository — DB-операції для trades.
type TradeRepository struct {
	db *sqlx.DB
}

func NewTradeRepository(db *sqlx.DB) *TradeRepository {
	return &TradeRepository{db: db}
}

// InsertImported — угода, імпортована з біржі. Якщо біржа віддала id свого
// ордера (exchangeOrderID) і цей ордер створено через застосунок (рядок у
// orders того ж акаунту), угода прив'язується до нього (order_id); інакше
// order_id = NULL. Дублікати (UNIQUE credential_id, market_id, side,
// executed_at, executed_qty) не вставляються, але отримують order_id /
// exchange_trade_id, якщо їх ще не було.
// Повертає true, якщо вставлено новий рядок.
func (r *TradeRepository) InsertImported(t *Trade, exchangeOrderID string) (bool, error) {
	res, err := r.db.Exec(`
		INSERT INTO trades
			(credential_id, market_id, order_id, exchange_trade_id, side, execution_price, executed_qty, fee, fee_asset, executed_at)
		VALUES (?, ?,
			(SELECT o.id FROM orders o
			 WHERE o.credential_id = ? AND o.exchange_order_id = ? AND o.exchange_order_id != ''
			 ORDER BY o.id DESC LIMIT 1),
			?, ?, ?, ?, ?, ?, ?)
		ON DUPLICATE KEY UPDATE
			order_id          = COALESCE(order_id, VALUES(order_id)),
			exchange_trade_id = COALESCE(exchange_trade_id, VALUES(exchange_trade_id))`,
		t.CredentialID, t.MarketID, t.CredentialID, exchangeOrderID,
		t.ExchangeTradeID, t.Side, t.ExecutionPrice, t.ExecutedQty, t.Fee, t.FeeAsset, t.ExecutedAt,
	)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n == 1, nil
}

// InsertFill — виконання власного ордера (order_id заповнений).
func (r *TradeRepository) InsertFill(t *Trade) error {
	res, err := r.db.Exec(`
		INSERT IGNORE INTO trades
			(credential_id, market_id, order_id, exchange_trade_id, side, execution_price, executed_qty, fee, fee_asset, executed_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		t.CredentialID, t.MarketID, t.OrderID, t.ExchangeTradeID, t.Side, t.ExecutionPrice, t.ExecutedQty,
		t.Fee, t.FeeAsset, t.ExecutedAt,
	)
	if err != nil {
		return err
	}
	if id, err := res.LastInsertId(); err == nil && id > 0 {
		t.ID = id
	}
	return nil
}

// ListByOrder — усі fills конкретного ордера.
func (r *TradeRepository) ListByOrder(orderID int64) ([]Trade, error) {
	rows := make([]Trade, 0)
	err := r.db.Select(&rows, `SELECT `+tradeColumns+` FROM trades WHERE order_id = ? ORDER BY executed_at`, orderID)
	return rows, err
}

// GetSpotByUser — спот-угоди користувача (усі акаунти), опційно з фільтром
// біржі; найновіші першими, ліміт 500 (як було для spot_trades).
// Тепер включає і fills власних ордерів — одна таблиця trades.
func (r *TradeRepository) GetSpotByUser(userID int64, exchange string) ([]SpotTradeView, error) {
	query := `
		SELECT t.id, c.user_id, c.exchange, m.symbol, t.side, t.executed_qty AS quantity,
		       t.execution_price AS price, t.fee, t.fee_asset, t.executed_at
		FROM trades t
		JOIN api_credentials c ON c.id = t.credential_id
		JOIN markets m         ON m.id = t.market_id
		WHERE c.user_id = ? AND m.market_type = 'spot'`
	args := []interface{}{userID}
	if exchange != "" {
		query += ` AND c.exchange = ?`
		args = append(args, exchange)
	}
	query += ` ORDER BY t.executed_at DESC LIMIT 500`
	var rows []SpotTradeView
	if err := r.db.Select(&rows, query, args...); err != nil {
		return nil, err
	}
	for i := range rows {
		rows[i].TradedAt = rows[i].ExecutedAt.UnixMilli()
	}
	return rows, nil
}
