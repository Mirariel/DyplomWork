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

// SpotTradeView — формат відповіді GET /api/spot-trades.
// Поля і їхні JSON-ключі збережені 1:1 зі старою models.SpotTrade, яка не
// мала json-тегів (ключі в PascalCase: "ID", "TradedAt", ...).
// NB: фронтенд (api.ts SpotTrade) очікує snake_case — це наявний баг
// контракту, винесений у TODO (див. PR), а не виправлений мовчки тут.
type SpotTradeView struct {
	ID        int64     `db:"id"`
	UserID    int64     `db:"user_id"`
	Exchange  string    `db:"exchange"`
	Symbol    string    `db:"symbol"`
	Side      string    `db:"side"`
	Quantity  float64   `db:"quantity"`
	Price     float64   `db:"price"`
	Fee       float64   `db:"fee"`
	FeeAsset  string    `db:"fee_asset"`
	TradedAt  int64     `db:"-"`
	CreatedAt time.Time `db:"-"` // завжди нульове, як у старій структурі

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

// InsertImported — угода, імпортована з біржі (order_id = NULL); дублікати
// ігноруються (UNIQUE credential_id, market_id, side, executed_at, executed_qty).
// Повертає true, якщо рядок вставлено.
func (r *TradeRepository) InsertImported(t *Trade) (bool, error) {
	res, err := r.db.Exec(`
		INSERT IGNORE INTO trades
			(credential_id, market_id, order_id, side, execution_price, executed_qty, fee, fee_asset, executed_at)
		VALUES (?, ?, NULL, ?, ?, ?, ?, ?, ?)`,
		t.CredentialID, t.MarketID, t.Side, t.ExecutionPrice, t.ExecutedQty, t.Fee, t.FeeAsset, t.ExecutedAt,
	)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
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
