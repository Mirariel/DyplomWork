package models

import (
	"errors"
	"time"

	"github.com/jmoiron/sqlx"
)

// Bot — grid-бот: bots (bot_type='grid') + grid_bot_configs.
// UserID / Exchange / Symbol / Category — з JOIN api_credentials і markets
// (при Create Exchange/Symbol/Category використовуються для market_id).
// JSON-формат відповіді збережено ("grids" = grid_bot_configs.grids_count).
type Bot struct {
	ID           int64     `db:"id"            json:"id"`
	CredentialID *int64    `db:"credential_id" json:"credential_id,omitempty"`
	MarketID     int64     `db:"market_id"     json:"market_id"`
	BotType      string    `db:"bot_type"      json:"bot_type"`
	PriceLow     float64   `db:"price_low"     json:"price_low"`
	PriceHigh    float64   `db:"price_high"    json:"price_high"`
	Grids        int       `db:"grids"         json:"grids"`
	QtyPerGrid   float64   `db:"qty_per_grid"  json:"qty_per_grid"`
	Status       string    `db:"status"        json:"status"`
	TotalProfit  float64   `db:"total_profit"  json:"total_profit"`
	ErrorMessage *string   `db:"error_message" json:"error_message,omitempty"`
	CreatedAt    time.Time `db:"created_at"    json:"created_at"`
	UpdatedAt    time.Time `db:"updated_at"    json:"updated_at"`

	// JOIN api_credentials / markets
	UserID   int64  `db:"user_id"  json:"-"`
	Exchange string `db:"exchange" json:"exchange"`
	Symbol   string `db:"symbol"   json:"symbol"`
	Category string `db:"category" json:"category"`
}

// BotGrid — один рівень цінової сітки бота.
type BotGrid struct {
	ID              int64      `db:"id"                json:"id"`
	BotID           int64      `db:"bot_id"            json:"bot_id"`
	Level           int        `db:"level"             json:"level"`
	Price           float64    `db:"price"             json:"price"`
	EntryPrice      *float64   `db:"entry_price"       json:"entry_price,omitempty"` // sell: ціна купівлі, з якої він виставлений
	Side            string     `db:"side"              json:"side"`
	ExchangeOrderID *string    `db:"exchange_order_id" json:"exchange_order_id,omitempty"`
	Status          string     `db:"status"            json:"status"`
	Attempts        int        `db:"attempts"          json:"attempts"`
	LastError       *string    `db:"last_error"        json:"last_error,omitempty"`
	FilledAt        *time.Time `db:"filled_at"         json:"filled_at,omitempty"`
	CreatedAt       time.Time  `db:"created_at"        json:"created_at"`
	UpdatedAt       time.Time  `db:"updated_at"        json:"updated_at"`
}

const gridBotSelect = `
	SELECT b.id, b.credential_id, b.market_id, b.bot_type,
	       g.price_low, g.price_high, g.grids_count AS grids, g.qty_per_grid,
	       b.status, b.total_profit, b.error_message, b.created_at, b.updated_at,
	       c.user_id, c.exchange, m.symbol, m.market_type AS category
	FROM bots b
	JOIN grid_bot_configs g ON g.bot_id = b.id
	JOIN api_credentials c  ON c.id = b.credential_id
	JOIN markets m          ON m.id = b.market_id
	WHERE b.deleted_at IS NULL`

const botGridColumns = `id, bot_id, level, price, entry_price, side, exchange_order_id, status, attempts, last_error, filled_at, created_at, updated_at`

// BotRepository — DB-операції для grid-ботів.
type BotRepository struct {
	db *sqlx.DB
}

func NewBotRepository(db *sqlx.DB) *BotRepository {
	return &BotRepository{db: db}
}

// Create зберігає нового бота (bots + grid_bot_configs в одній транзакції).
// Потрібен b.CredentialID; market_id шукається/створюється за Exchange/Symbol/Category.
func (r *BotRepository) Create(b *Bot) error {
	tx, err := r.db.Beginx()
	if err != nil {
		return err
	}
	defer tx.Rollback() //nolint:errcheck

	if b.MarketID == 0 {
		mID, err := GetOrCreateMarket(tx, b.Exchange, b.Symbol, b.Category)
		if err != nil {
			return err
		}
		b.MarketID = mID
	}
	res, err := tx.Exec(`
		INSERT INTO bots (credential_id, market_id, bot_type) VALUES (?, ?, 'grid')`,
		b.CredentialID, b.MarketID,
	)
	if err != nil {
		return err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return err
	}
	if _, err := tx.Exec(`
		INSERT INTO grid_bot_configs (bot_id, price_low, price_high, grids_count, qty_per_grid)
		VALUES (?, ?, ?, ?, ?)`,
		id, b.PriceLow, b.PriceHigh, b.Grids, b.QtyPerGrid,
	); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	b.ID = id
	b.BotType = "grid"
	return nil
}

// GetByID повертає бота що належить user.
func (r *BotRepository) GetByID(id, userID int64) (*Bot, error) {
	var b Bot
	err := r.db.Get(&b, gridBotSelect+" AND b.id = ? AND c.user_id = ?", id, userID)
	return &b, err
}

// ListByUser повертає всі боти користувача.
func (r *BotRepository) ListByUser(userID int64) ([]Bot, error) {
	bots := make([]Bot, 0)
	err := r.db.Select(&bots,
		gridBotSelect+" AND c.user_id = ? ORDER BY b.created_at DESC", userID)
	return bots, err
}

// ListRunning повертає всі запущені боти (для фонового сервісу).
func (r *BotRepository) ListRunning() ([]Bot, error) {
	var bots []Bot
	err := r.db.Select(&bots, gridBotSelect+" AND b.status = 'running'")
	return bots, err
}

// SetStatus оновлює статус бота.
func (r *BotRepository) SetStatus(id int64, status string, errMsg *string) error {
	_, err := r.db.Exec(
		"UPDATE bots SET status = ?, error_message = ? WHERE id = ?",
		status, errMsg, id,
	)
	return err
}

// AddProfit додає суму до total_profit.
func (r *BotRepository) AddProfit(id int64, profit float64) error {
	_, err := r.db.Exec(
		"UPDATE bots SET total_profit = total_profit + ? WHERE id = ?",
		profit, id,
	)
	return err
}

// CreateGrids зберігає рівні сітки (batch insert).
func (r *BotRepository) CreateGrids(grids []BotGrid) error {
	for i := range grids {
		res, err := r.db.Exec(`
			INSERT INTO bot_grids (bot_id, level, price, entry_price, side, exchange_order_id, status)
			VALUES (?, ?, ?, ?, ?, ?, ?)`,
			grids[i].BotID, grids[i].Level, grids[i].Price, grids[i].EntryPrice,
			grids[i].Side, grids[i].ExchangeOrderID, grids[i].Status,
		)
		if err != nil {
			return err
		}
		id, err := res.LastInsertId()
		if err == nil && id > 0 {
			grids[i].ID = id
		}
	}
	return nil
}

// ListOpenGrids повертає рівні сітки зі статусом 'open'.
func (r *BotRepository) ListOpenGrids(botID int64) ([]BotGrid, error) {
	grids := make([]BotGrid, 0)
	err := r.db.Select(&grids,
		"SELECT "+botGridColumns+" FROM bot_grids WHERE bot_id = ? AND status = 'open' ORDER BY level",
		botID)
	return grids, err
}

// ListAllGrids повертає всі рівні сітки бота.
func (r *BotRepository) ListAllGrids(botID int64) ([]BotGrid, error) {
	grids := make([]BotGrid, 0)
	err := r.db.Select(&grids,
		"SELECT "+botGridColumns+" FROM bot_grids WHERE bot_id = ? ORDER BY level",
		botID)
	return grids, err
}

// UpdateGrid оновлює стан рівня сітки.
func (r *BotRepository) UpdateGrid(id int64, exchangeOrderID, status string) error {
	_, err := r.db.Exec(`
		UPDATE bot_grids SET exchange_order_id = ?, status = ?,
		filled_at = IF(? = 'filled', NOW(), filled_at)
		WHERE id = ?`,
		exchangeOrderID, status, status, id,
	)
	return err
}

// ListRetryGrids — рівні в статусі pending (ордер не виставлено), остання спроба
// яких була щонайменше retryAfterSec секунд тому.
func (r *BotRepository) ListRetryGrids(botID int64, retryAfterSec int) ([]BotGrid, error) {
	grids := make([]BotGrid, 0)
	err := r.db.Select(&grids,
		"SELECT "+botGridColumns+` FROM bot_grids
		 WHERE bot_id = ? AND status = 'pending' AND updated_at <= NOW() - INTERVAL ? SECOND
		 ORDER BY level`,
		botID, retryAfterSec)
	return grids, err
}

// MarkGridAttemptFailed — спроба виставити ордер рівня не вдалася.
func (r *BotRepository) MarkGridAttemptFailed(id int64, errMsg string) error {
	if len(errMsg) > 500 {
		errMsg = errMsg[:500]
	}
	_, err := r.db.Exec(
		"UPDATE bot_grids SET attempts = attempts + 1, last_error = ?, updated_at = NOW() WHERE id = ?",
		errMsg, id)
	return err
}

// SetGridStatus змінює лише статус рівня (напр. pending → cancelled після ліміту спроб).
func (r *BotRepository) SetGridStatus(id int64, status string) error {
	_, err := r.db.Exec("UPDATE bot_grids SET status = ? WHERE id = ?", status, id)
	return err
}

// HasActiveGrid — чи є на рівні ордер, що чекає (pending) або висить на біржі (open).
func (r *BotRepository) HasActiveGrid(botID int64, level int) (bool, error) {
	var n int
	err := r.db.Get(&n,
		"SELECT COUNT(*) FROM bot_grids WHERE bot_id = ? AND level = ? AND status IN ('pending','open')",
		botID, level)
	return n > 0, err
}

// SetErrorMessage — попередження для користувача, статус бота не змінюється
// (напр. рівень сітки не вдалося виставити). nil очищає.
func (r *BotRepository) SetErrorMessage(id int64, msg *string) error {
	_, err := r.db.Exec("UPDATE bots SET error_message = ? WHERE id = ?", msg, id)
	return err
}

// CancelAllGrids скасовує всі open рівні сітки.
func (r *BotRepository) CancelAllGrids(botID int64) error {
	_, err := r.db.Exec(
		"UPDATE bot_grids SET status = 'cancelled' WHERE bot_id = ? AND status IN ('pending','open')",
		botID,
	)
	return err
}

// ResolveCredential — див. ResolveCredentialID.
func (r *BotRepository) ResolveCredential(userID int64, exchange string, requested int64) (int64, error) {
	return ResolveCredentialID(r.db, userID, exchange, requested)
}

// ErrBotRunning — запущеного бота не можна видалити: спершу Stop.
var ErrBotRunning = errors.New("stop the bot before deleting")

// Delete позначає бота видаленим (deleted_at). Ордери бота лишаються в історії
// (orders.bot_id), рівні й конфіг теж — бот лише зникає зі списків і вибірок.
func (r *BotRepository) Delete(id int64) error { return deleteBot(r.db, id) }

func deleteBot(db *sqlx.DB, id int64) error {
	res, err := db.Exec(`
		UPDATE bots SET deleted_at = NOW()
		WHERE id = ? AND deleted_at IS NULL AND status <> 'running'`, id)
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err != nil {
		return err
	} else if n == 1 {
		return nil
	}
	var status string
	if err := db.Get(&status, `SELECT status FROM bots WHERE id = ? AND deleted_at IS NULL`, id); err != nil {
		return err // sql.ErrNoRows — вже видалений або не існує
	}
	return ErrBotRunning
}
