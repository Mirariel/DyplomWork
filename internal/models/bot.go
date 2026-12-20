package models

import (
	"errors"
	"fmt"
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
	ClientOrderID   *string    `db:"client_order_id"   json:"-"` // спроба, на яку біржа ще не відповіла (pending)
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

const botGridColumns = `id, bot_id, level, price, entry_price, side, exchange_order_id, client_order_id, status, attempts, last_error, filled_at, created_at, updated_at`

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
		if err := insertGrid(r.db, &grids[i]); err != nil {
			return err
		}
	}
	return nil
}

func insertGrid(db execer, g *BotGrid) error {
	res, err := db.Exec(`
		INSERT INTO bot_grids (bot_id, level, price, entry_price, side, exchange_order_id, status)
		VALUES (?, ?, ?, ?, ?, ?, ?)`,
		g.BotID, g.Level, g.Price, g.EntryPrice, g.Side, g.ExchangeOrderID, g.Status,
	)
	if err != nil {
		return err
	}
	g.ID, err = res.LastInsertId()
	return err
}

// ListOpenGrids повертає рівні сітки зі статусом 'open'.
func (r *BotRepository) ListOpenGrids(botID int64) ([]BotGrid, error) {
	grids := make([]BotGrid, 0)
	err := r.db.Select(&grids,
		"SELECT "+botGridColumns+" FROM bot_grids WHERE bot_id = ? AND status = 'open' ORDER BY level",
		botID)
	return grids, err
}

// ListLiveGrids — рівні, ордери яких можуть стояти на біржі: open або pending зі
// спробою без відповіді (client_order_id).
func (r *BotRepository) ListLiveGrids(botID int64) ([]BotGrid, error) {
	grids := make([]BotGrid, 0)
	err := r.db.Select(&grids,
		"SELECT "+botGridColumns+" FROM bot_grids WHERE bot_id = ? AND"+liveGridCond+" ORDER BY level",
		botID)
	return grids, err
}

const liveGridCond = ` (status = 'open' OR (status = 'pending' AND client_order_id IS NOT NULL))`

// ListStoppedWithOrders — зупинені боти, чиї ордери біржа ще не скасувала.
func (r *BotRepository) ListStoppedWithOrders() ([]Bot, error) {
	var bots []Bot
	err := r.db.Select(&bots, gridBotSelect+` AND b.status = 'stopped'
		AND EXISTS (SELECT 1 FROM bot_grids WHERE bot_id = b.id AND`+liveGridCond+`)`)
	return bots, err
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

// FillGrid — рівень виконано: статус, прибуток і зустрічний рівень (nil — немає)
// записуються разом, щоб збій між ними не загубив зустрічний ордер.
func (r *BotRepository) FillGrid(g BotGrid, profit float64, counter *BotGrid) error {
	tx, err := r.db.Beginx()
	if err != nil {
		return err
	}
	defer tx.Rollback() //nolint:errcheck
	res, err := tx.Exec(`
		UPDATE bot_grids SET status = 'filled', filled_at = NOW() WHERE id = ? AND status <> 'filled'`, g.ID)
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err != nil {
		return err
	} else if n == 0 {
		return fmt.Errorf("grid %d is already filled", g.ID)
	}
	if profit != 0 {
		if _, err := tx.Exec("UPDATE bots SET total_profit = total_profit + ? WHERE id = ?", profit, g.BotID); err != nil {
			return err
		}
	}
	if counter != nil {
		if err := insertGrid(tx, counter); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// SetGridClientID запам'ятовує id спроби ДО запиту на біржу.
func (r *BotRepository) SetGridClientID(id int64, clientOrderID string) error {
	_, err := r.db.Exec("UPDATE bot_grids SET client_order_id = ?, updated_at = NOW() WHERE id = ?", clientOrderID, id)
	return err
}

// DelayGrid відкладає рівень без втрати спроби: біржа недоступна, а не відмовила.
// keepClientID — ордер міг дійти, наступного разу спершу шукаємо його.
func (r *BotRepository) DelayGrid(id int64, errMsg string, keepClientID bool) error {
	_, err := r.db.Exec(`
		UPDATE bot_grids SET last_error = ?, updated_at = NOW(), client_order_id = IF(?, client_order_id, NULL)
		WHERE id = ?`, cutError(errMsg), keepClientID, id)
	return err
}

// ClearLostAttempt забуває спробу, якої біржа не знає, якщо від неї минуло
// щонайменше minAgeSec. false — ще зарано.
func (r *BotRepository) ClearLostAttempt(id int64, minAgeSec int) (bool, error) {
	res, err := r.db.Exec(`
		UPDATE bot_grids SET client_order_id = NULL
		WHERE id = ? AND status = 'pending' AND updated_at <= NOW() - INTERVAL ? SECOND`, id, minAgeSec)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

// cutError вміщує текст помилки в last_error VARCHAR(500), не розрізаючи символ.
func cutError(msg string) string {
	if r := []rune(msg); len(r) > 500 {
		return string(r[:500])
	}
	return msg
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
	_, err := r.db.Exec(
		"UPDATE bot_grids SET attempts = attempts + 1, last_error = ?, client_order_id = NULL, updated_at = NOW() WHERE id = ?",
		cutError(errMsg), id)
	return err
}

// SetGridStatus змінює лише статус рівня (напр. pending → cancelled після ліміту спроб).
func (r *BotRepository) SetGridStatus(id int64, status string) error {
	_, err := r.db.Exec("UPDATE bot_grids SET status = ? WHERE id = ?", status, id)
	return err
}

// HasActiveGrid — чи є на рівні інший (не exceptID) ордер, що чекає (pending) або
// висить на біржі (open).
func (r *BotRepository) HasActiveGrid(botID int64, level int, exceptID int64) (bool, error) {
	var n int
	err := r.db.Get(&n,
		"SELECT COUNT(*) FROM bot_grids WHERE bot_id = ? AND level = ? AND id <> ? AND status IN ('pending','open')",
		botID, level, exceptID)
	return n > 0, err
}

// SetErrorMessage — попередження для користувача, статус бота не змінюється
// (напр. рівень сітки не вдалося виставити). nil очищає.
func (r *BotRepository) SetErrorMessage(id int64, msg *string) error {
	_, err := r.db.Exec("UPDATE bots SET error_message = ? WHERE id = ?", msg, id)
	return err
}

// CancelUnplacedGrids скасовує рівні, ордерів яких на біржі точно немає.
func (r *BotRepository) CancelUnplacedGrids(botID int64) error {
	_, err := r.db.Exec(
		"UPDATE bot_grids SET status = 'cancelled' WHERE bot_id = ? AND status = 'pending' AND client_order_id IS NULL",
		botID)
	return err
}

// CancelAllGrids позначає скасованими всі рівні. Лише коли біржу вже не спитати
// (ключ видалено): ордери при цьому можуть лишитися живими.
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

var (
	// ErrBotRunning — запущеного бота (або бота з помилкою) спершу треба зупинити.
	ErrBotRunning = errors.New("stop the bot before deleting")
	// ErrBotHasOrders — біржа ще не скасувала ордери зупиненого бота.
	ErrBotHasOrders = errors.New("the bot still has orders on the exchange, try again when they are cancelled")
)

// Delete позначає бота видаленим (deleted_at). Ордери бота лишаються в історії
// (orders.bot_id), рівні й конфіг теж — бот лише зникає зі списків і вибірок.
func (r *BotRepository) Delete(id int64) error { return deleteBot(r.db, id) }

func deleteBot(db *sqlx.DB, id int64) error {
	res, err := db.Exec(`
		UPDATE bots SET deleted_at = NOW()
		WHERE id = ? AND deleted_at IS NULL AND status = 'stopped'
		  AND NOT EXISTS (SELECT 1 FROM bot_grids WHERE bot_id = bots.id AND`+liveGridCond+`)`, id)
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
	if status == "stopped" {
		return ErrBotHasOrders
	}
	return ErrBotRunning
}
