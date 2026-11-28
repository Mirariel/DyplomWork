package models

import (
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
	Side            string     `db:"side"              json:"side"`
	ExchangeOrderID *string    `db:"exchange_order_id" json:"exchange_order_id,omitempty"`
	Status          string     `db:"status"            json:"status"`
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
	JOIN markets m          ON m.id = b.market_id`

const botGridColumns = `id, bot_id, level, price, side, exchange_order_id, status, filled_at, created_at, updated_at`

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
	err := r.db.Get(&b, gridBotSelect+" WHERE b.id = ? AND c.user_id = ?", id, userID)
	return &b, err
}

// ListByUser повертає всі боти користувача.
func (r *BotRepository) ListByUser(userID int64) ([]Bot, error) {
	bots := make([]Bot, 0)
	err := r.db.Select(&bots,
		gridBotSelect+" WHERE c.user_id = ? ORDER BY b.created_at DESC", userID)
	return bots, err
}

// ListRunning повертає всі запущені боти (для фонового сервісу).
func (r *BotRepository) ListRunning() ([]Bot, error) {
	var bots []Bot
	err := r.db.Select(&bots, gridBotSelect+" WHERE b.status = 'running'")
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
			INSERT INTO bot_grids (bot_id, level, price, side, exchange_order_id, status)
			VALUES (?, ?, ?, ?, ?, ?)`,
			grids[i].BotID, grids[i].Level, grids[i].Price,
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
