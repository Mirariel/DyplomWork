package models

import (
	"errors"
	"strings"
	"time"

	"github.com/go-sql-driver/mysql"
	"github.com/jmoiron/sqlx"
)

// ApiCredential — зашифровані API-ключі одного біржового акаунту
// (таблиця api_credentials, колишня external_api_credentials).
type ApiCredential struct {
	ID                  int64      `db:"id"                    json:"id"`
	UserID              int64      `db:"user_id"               json:"user_id"`
	Exchange            string     `db:"exchange"              json:"exchange"`
	Label               string     `db:"label"                 json:"label"`
	ApiKeyHint          string     `db:"api_key_hint"          json:"api_key_hint"`
	ApiKeyEncrypted     string     `db:"api_key_encrypted"     json:"-"`
	ApiSecretEncrypted  string     `db:"api_secret_encrypted"  json:"-"`
	PassphraseEncrypted *string    `db:"passphrase_encrypted"  json:"-"`
	HasPassphrase       bool       `db:"-"                     json:"has_passphrase"`
	IsDemo              bool       `db:"is_demo"               json:"is_demo"` // Demo Trading біржі
	IsActive            bool       `db:"is_active"             json:"is_active"`
	LastSyncAt          *time.Time `db:"last_sync_at"          json:"last_sync_at"`
	LastSyncError       *string    `db:"last_sync_error"       json:"last_sync_error"`
	CreatedAt           time.Time  `db:"created_at"            json:"created_at"`
	UpdatedAt           time.Time  `db:"updated_at"            json:"updated_at"`
}

// CredentialColumns — явний список колонок api_credentials.
const CredentialColumns = `id, user_id, exchange, label, api_key_hint, api_key_encrypted,
	api_secret_encrypted, passphrase_encrypted, is_demo, is_active, last_sync_at, last_sync_error,
	created_at, updated_at`

// BalanceView — спот-баланс одного акаунту (balances) у форматі відповіді
// GET /api/portfolio (поля колишнього user_portfolios збережені; quantity =
// free + locked). Нові поля: credential_id, free, locked.
type BalanceView struct {
	ID           int64     `db:"id"            json:"id"`
	UserID       int64     `db:"user_id"       json:"user_id"`
	CredentialID int64     `db:"credential_id" json:"credential_id"`
	AssetID      int64     `db:"asset_id"      json:"asset_id"`
	Exchange     string    `db:"exchange"      json:"exchange"`
	Free         float64   `db:"free"          json:"free"`
	Locked       float64   `db:"locked"        json:"locked"`
	Quantity     float64   `db:"quantity"      json:"quantity"`
	AvgBuyPrice  float64   `db:"avg_buy_price" json:"avg_buy_price"`
	ManuallySet  bool      `db:"manually_set"  json:"manually_set"`
	UpdatedAt    time.Time `db:"updated_at"    json:"updated_at"`
	Symbol       string    `db:"symbol"        json:"symbol"`
	CurrentPrice float64   `db:"current_price" json:"current_price"`
}

// OpenPositionView — відкрита позиція (positions.status='open') у форматі
// колишнього open_positions (pnl = unrealized_pnl, trade_size = notional_usd).
type OpenPositionView struct {
	ID           int64     `db:"id"            json:"id"`
	UserID       int64     `db:"user_id"       json:"user_id"`
	CredentialID int64     `db:"credential_id" json:"credential_id"`
	MarketID     int64     `db:"market_id"     json:"market_id"`
	AssetID      int64     `db:"asset_id"      json:"asset_id"`
	Symbol       string    `db:"symbol"        json:"symbol"`
	Exchange     string    `db:"exchange"      json:"exchange"`
	Side         string    `db:"side"          json:"side"`
	MarginMode   string    `db:"margin_mode"   json:"margin_mode"`
	EntryPrice   float64   `db:"entry_price"   json:"entry_price"`
	MarkPrice    float64   `db:"mark_price"    json:"mark_price"`
	Quantity     float64   `db:"quantity"      json:"quantity"`
	PnL          float64   `db:"pnl"           json:"pnl"`
	Leverage     Leverage  `db:"leverage"      json:"leverage"`
	LiqPrice     float64   `db:"liq_price"     json:"liq_price"`
	Margin       float64   `db:"margin"        json:"margin"`
	TradeSize    float64   `db:"trade_size"    json:"trade_size"`
	Comment      *string   `db:"comment"       json:"comment"`
	UpdatedAt    time.Time `db:"updated_at"    json:"updated_at"`
}

// ClosedPositionView — закрита угода (positions.status='closed') у форматі
// колишнього position_history (max_size = notional_usd).
type ClosedPositionView struct {
	ID           int64    `db:"id"            json:"id"`
	UserID       int64    `db:"user_id"       json:"user_id"`
	CredentialID int64    `db:"credential_id" json:"credential_id"`
	MarketID     int64    `db:"market_id"     json:"market_id"`
	Symbol       string   `db:"symbol"        json:"symbol"`
	Exchange     string   `db:"exchange"      json:"exchange"`
	Side         string   `db:"side"          json:"side"`
	MarginMode   string   `db:"margin_mode"   json:"margin_mode"`
	Leverage     Leverage `db:"leverage"      json:"leverage"`
	EntryPrice   float64  `db:"entry_price"   json:"entry_price"`
	ExitPrice    float64  `db:"exit_price"    json:"exit_price"`
	Quantity     float64  `db:"quantity"      json:"quantity"`
	RealizedPnl  float64  `db:"realized_pnl"  json:"realized_pnl"`
	Fee          float64  `db:"fee"           json:"fee"`
	MaxSize      float64  `db:"max_size"      json:"max_size"`
	Margin       float64  `db:"margin"        json:"margin"`
	OpenedAt     *string  `db:"opened_at"     json:"opened_at"`
	ClosedAt     *string  `db:"closed_at"     json:"closed_at"`
	Comment      *string  `db:"comment"       json:"comment"`
	CreatedAt    string   `db:"created_at"    json:"created_at"`
}

const openPositionSelect = `
	SELECT p.id, c.user_id, p.credential_id, p.market_id, m.base_asset_id AS asset_id,
	       m.symbol, c.exchange, p.side, p.margin_mode, p.entry_price, p.mark_price,
	       p.quantity, p.unrealized_pnl AS pnl, p.leverage, p.liq_price, p.margin,
	       p.notional_usd AS trade_size, p.comment, p.updated_at
	FROM positions p
	JOIN api_credentials c ON c.id = p.credential_id
	JOIN markets m         ON m.id = p.market_id`

const closedPositionSelect = `
	SELECT p.id, c.user_id, p.credential_id, p.market_id, m.symbol, c.exchange, p.side,
	       p.margin_mode, p.leverage, p.entry_price, p.exit_price, p.quantity, p.realized_pnl,
	       p.fee, p.notional_usd AS max_size, p.margin, p.opened_at, p.closed_at, p.comment,
	       p.created_at
	FROM positions p
	JOIN api_credentials c ON c.id = p.credential_id
	JOIN markets m         ON m.id = p.market_id`

// --- Repositories ---

type PortfolioRepository struct {
	db *sqlx.DB
}

func NewPortfolioRepository(db *sqlx.DB) *PortfolioRepository {
	return &PortfolioRepository{db: db}
}

// GetUserAssets — ненульові баланси всіх акаунтів користувача.
// Ціна — з spot-ринку цього активу на біржі акаунту (раніше assets.current_price).
func (r *PortfolioRepository) GetUserAssets(userID int64) ([]BalanceView, error) {
	items := make([]BalanceView, 0)
	err := r.db.Select(&items, `
		SELECT
			b.id, c.user_id, b.credential_id, b.asset_id, c.exchange,
			b.free, b.locked, (b.free + b.locked) AS quantity,
			b.avg_buy_price, b.manually_set, b.updated_at,
			a.symbol, COALESCE(m.current_price, 0) AS current_price
		FROM balances b
		JOIN api_credentials c ON c.id = b.credential_id
		JOIN assets a          ON a.id = b.asset_id
		LEFT JOIN markets m    ON m.exchange = c.exchange AND m.base_asset_id = b.asset_id AND m.market_type = 'spot'
		WHERE c.user_id = ? AND (b.free + b.locked) > 0
		ORDER BY ((b.free + b.locked) * COALESCE(m.current_price, 0)) DESC
	`, userID)
	return items, err
}

// UpdateAssetPrice оновлює середню ціну входу для балансу.
// ManuallySet = true забороняє перезапис при автосинку.
func (r *PortfolioRepository) UpdateAssetPrice(id int64, userID int64, avgBuyPrice float64, manuallySet bool) error {
	_, err := r.db.Exec(`
		UPDATE balances b
		JOIN api_credentials c ON c.id = b.credential_id
		SET b.avg_buy_price = ?, b.manually_set = ?
		WHERE b.id = ? AND c.user_id = ?`,
		avgBuyPrice, manuallySet, id, userID,
	)
	return err
}

func (r *PortfolioRepository) GetOpenPositions(userID int64) ([]OpenPositionView, error) {
	items := make([]OpenPositionView, 0)
	err := r.db.Select(&items,
		openPositionSelect+` WHERE c.user_id = ? AND p.status = 'open' ORDER BY p.updated_at DESC`,
		userID)
	return items, err
}

func (r *PortfolioRepository) GetHistory(userID int64, limit, offset int) ([]ClosedPositionView, error) {
	items := make([]ClosedPositionView, 0)
	err := r.db.Select(&items,
		closedPositionSelect+` WHERE c.user_id = ? AND p.status = 'closed' ORDER BY p.closed_at DESC LIMIT ? OFFSET ?`,
		userID, limit, offset)
	return items, err
}

func (r *PortfolioRepository) GetHistoryCount(userID int64) (int, error) {
	var count int
	err := r.db.Get(&count, `
		SELECT COUNT(*) FROM positions p
		JOIN api_credentials c ON c.id = p.credential_id
		WHERE c.user_id = ? AND p.status = 'closed'`, userID)
	return count, err
}

// historyFilters — спільні фільтри історії: дати (YYYY-MM-DD) та біржі ("okx,binance").
func historyFilters(userID int64, from, to, exchanges string) (string, []interface{}) {
	where := ` WHERE c.user_id = ? AND p.status = 'closed'`
	args := []interface{}{userID}
	if from != "" {
		where += ` AND p.closed_at >= ?`
		args = append(args, from)
	}
	if to != "" {
		where += ` AND p.closed_at < DATE_ADD(?, INTERVAL 1 DAY)`
		args = append(args, to)
	}
	if exchanges != "" {
		exList := splitExchanges(exchanges)
		q, a, _ := sqlx.In(` AND c.exchange IN (?)`, exList)
		where += q
		args = append(args, a...)
	}
	return where, args
}

// GetHistoryFiltered — з опціональним фільтром дат (from/to у форматі YYYY-MM-DD або порожній)
// та фільтром бірж (exchanges = "okx,binance" або порожнє = всі).
func (r *PortfolioRepository) GetHistoryFiltered(userID int64, limit, offset int, from, to, exchanges string) ([]ClosedPositionView, error) {
	where, args := historyFilters(userID, from, to, exchanges)
	query := r.db.Rebind(closedPositionSelect + where + ` ORDER BY p.closed_at DESC LIMIT ? OFFSET ?`)
	args = append(args, limit, offset)
	items := make([]ClosedPositionView, 0)
	err := r.db.Select(&items, query, args...)
	return items, err
}

func (r *PortfolioRepository) GetHistoryFilteredCount(userID int64, from, to, exchanges string) (int, error) {
	where, args := historyFilters(userID, from, to, exchanges)
	query := r.db.Rebind(`SELECT COUNT(*) FROM positions p JOIN api_credentials c ON c.id = p.credential_id` + where)
	var count int
	err := r.db.Get(&count, query, args...)
	return count, err
}

// splitExchanges розділяє "okx,binance" → []interface{}{"okx", "binance"}
func splitExchanges(s string) []interface{} {
	parts := strings.Split(s, ",")
	result := make([]interface{}, 0, len(parts))
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p != "" {
			result = append(result, p)
		}
	}
	return result
}

// fillHasPassphrase обчислює похідне поле HasPassphrase (db:"-").
func fillHasPassphrase(items []ApiCredential) {
	for i := range items {
		items[i].HasPassphrase = items[i].PassphraseEncrypted != nil && *items[i].PassphraseEncrypted != ""
	}
}

func (r *PortfolioRepository) GetCredentials(userID int64) ([]ApiCredential, error) {
	items := make([]ApiCredential, 0)
	err := r.db.Select(&items,
		`SELECT `+CredentialColumns+` FROM api_credentials WHERE user_id = ? AND is_active = 1`,
		userID)
	fillHasPassphrase(items)
	return items, err
}

// GetCredentialByID повертає конкретний API-ключ за ID що належить user.
func (r *PortfolioRepository) GetCredentialByID(id, userID int64) (*ApiCredential, error) {
	var c ApiCredential
	err := r.db.Get(&c,
		`SELECT `+CredentialColumns+` FROM api_credentials WHERE id = ? AND user_id = ? AND is_active = 1`,
		id, userID)
	c.HasPassphrase = c.PassphraseEncrypted != nil && *c.PassphraseEncrypted != ""
	return &c, err
}

// GetCredentialsByIDs повертає кілька API-ключів за переліком ID.
func (r *PortfolioRepository) GetCredentialsByIDs(ids []int64, userID int64) ([]ApiCredential, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	query, args, err := sqlx.In(
		`SELECT `+CredentialColumns+` FROM api_credentials WHERE id IN (?) AND user_id = ? AND is_active = 1`,
		ids, userID)
	if err != nil {
		return nil, err
	}
	query = r.db.Rebind(query)
	items := make([]ApiCredential, 0, len(ids))
	err = r.db.Select(&items, query, args...)
	fillHasPassphrase(items)
	return items, err
}

func (r *PortfolioRepository) UpsertCredential(cred *ApiCredential) error {
	res, err := r.db.NamedExec(`
		INSERT INTO api_credentials
			(user_id, exchange, label, api_key_hint, api_key_encrypted, api_secret_encrypted, passphrase_encrypted, is_demo, is_active)
		VALUES
			(:user_id, :exchange, :label, :api_key_hint, :api_key_encrypted, :api_secret_encrypted, :passphrase_encrypted, :is_demo, :is_active)
	`, cred)
	if err != nil {
		return err
	}
	id, _ := res.LastInsertId()
	if id > 0 {
		cred.ID = id
	}
	return nil
}

// DeleteCredential видаляє API-ключ користувача.
//
// Схема v4: історія (orders/trades/positions/bots/smart_orders) посилається
// на ключ з ON DELETE RESTRICT — видалення ключа більше не може стерти
// історію. Якщо історія є, ключ ДЕАКТИВУЄТЬСЯ (is_active = 0, зникає з
// усіх списків і синку), а поточний стан акаунту — баланси та відкриті
// позиції — видаляється явно. Історія лишається.
func (r *PortfolioRepository) DeleteCredential(id, userID int64) error {
	_, err := r.db.Exec("DELETE FROM api_credentials WHERE id = ? AND user_id = ?", id, userID)
	if err == nil {
		return nil
	}
	var myErr *mysql.MySQLError
	if !errors.As(err, &myErr) || myErr.Number != 1451 { // ER_ROW_IS_REFERENCED_2
		return err
	}

	tx, err := r.db.Beginx()
	if err != nil {
		return err
	}
	defer tx.Rollback() //nolint:errcheck
	var owned int
	if err := tx.Get(&owned, "SELECT COUNT(*) FROM api_credentials WHERE id = ? AND user_id = ?", id, userID); err != nil || owned == 0 {
		return err
	}
	if _, err := tx.Exec("DELETE FROM balances WHERE credential_id = ?", id); err != nil {
		return err
	}
	if _, err := tx.Exec(`
		DELETE p FROM positions p
		LEFT JOIN smart_orders so ON so.position_id = p.id
		WHERE p.credential_id = ? AND p.status = 'open' AND so.id IS NULL`, id); err != nil {
		return err
	}
	if _, err := tx.Exec("UPDATE api_credentials SET is_active = 0 WHERE id = ?", id); err != nil {
		return err
	}
	return tx.Commit()
}

func (r *PortfolioRepository) UpdatePositionComment(id, userID int64, comment *string) error {
	_, err := r.db.Exec(`
		UPDATE positions p
		JOIN api_credentials c ON c.id = p.credential_id
		SET p.comment = ?
		WHERE p.id = ? AND c.user_id = ? AND p.status = 'open'`,
		comment, id, userID,
	)
	return err
}

func (r *PortfolioRepository) UpdateHistoryComment(id, userID int64, comment *string) error {
	_, err := r.db.Exec(`
		UPDATE positions p
		JOIN api_credentials c ON c.id = p.credential_id
		SET p.comment = ?
		WHERE p.id = ? AND c.user_id = ? AND p.status = 'closed'`,
		comment, id, userID,
	)
	return err
}

// ErrCredentialAmbiguous — у користувача кілька активних ключів на біржі,
// а конкретний credential_id не вказано. Вгадувати не можна.
var ErrCredentialAmbiguous = errors.New("several API keys for this exchange: credential_id is required")

// ErrCredentialNotFound — немає активного ключа (або ключ чужий/іншої біржі).
var ErrCredentialNotFound = errors.New("credentials not found or inactive")

// ResolveCredentialID повертає id активного ключа користувача для біржі.
// requested > 0 — перевіряє, що ключ належить користувачу і цій біржі.
// requested == 0 — бере єдиний активний ключ біржі; якщо їх кілька —
// ErrCredentialAmbiguous.
func ResolveCredentialID(db execer, userID int64, exchange string, requested int64) (int64, error) {
	var ids []int64
	var err error
	if requested > 0 {
		err = sqlx.Select(db, &ids,
			`SELECT id FROM api_credentials WHERE id = ? AND user_id = ? AND exchange = ? AND is_active = 1`,
			requested, userID, exchange)
	} else {
		err = sqlx.Select(db, &ids,
			`SELECT id FROM api_credentials WHERE user_id = ? AND exchange = ? AND is_active = 1`,
			userID, exchange)
	}
	if err != nil {
		return 0, err
	}
	switch len(ids) {
	case 0:
		return 0, ErrCredentialNotFound
	case 1:
		return ids[0], nil
	default:
		return 0, ErrCredentialAmbiguous
	}
}
