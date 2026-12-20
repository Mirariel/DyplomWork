package models

import (
	"time"

	"github.com/jmoiron/sqlx"
)

// DCABot — Dollar Cost Averaging бот: bots (bot_type='dca') + dca_bot_configs.
// Купує фіксовану суму USD на вказаний символ кожні interval_hours годин.
// UserID / Exchange / Symbol / Category — з JOIN api_credentials і markets.
//
// NB: при міграції DCA-боти отримали НОВІ id у bots (старий id —
// dca_bot_configs.legacy_dca_bot_id), бо id з dca_bots конфліктували б
// з grid-ботами.
type DCABot struct {
	ID            int64     `db:"id"             json:"id"`
	CredentialID  *int64    `db:"credential_id"  json:"credential_id,omitempty"`
	MarketID      int64     `db:"market_id"      json:"market_id"`
	AmountUSD     float64   `db:"amount_usd"     json:"amount_usd"`
	IntervalHours int       `db:"interval_hours" json:"interval_hours"`
	NextBuyAt     time.Time `db:"next_buy_at"    json:"next_buy_at"`
	Status        string    `db:"status"         json:"status"`
	TotalInvested float64   `db:"total_invested" json:"total_invested"`
	TotalQuantity float64   `db:"total_quantity" json:"total_quantity"`
	OrdersPlaced  int       `db:"orders_placed"  json:"orders_placed"`
	ErrorMessage  *string   `db:"error_message"  json:"error_message,omitempty"`
	CreatedAt     time.Time `db:"created_at"     json:"created_at"`
	UpdatedAt     time.Time `db:"updated_at"     json:"updated_at"`

	// JOIN api_credentials / markets
	UserID   int64  `db:"user_id"  json:"-"`
	Exchange string `db:"exchange" json:"exchange"`
	Symbol   string `db:"symbol"   json:"symbol"`
	Category string `db:"category" json:"category"`
}

const dcaBotSelect = `
	SELECT b.id, b.credential_id, b.market_id, d.amount_usd, d.interval_hours, d.next_buy_at,
	       b.status, d.total_invested, d.total_quantity, d.orders_placed, b.error_message,
	       b.created_at, b.updated_at,
	       c.user_id, c.exchange, m.symbol, m.market_type AS category
	FROM bots b
	JOIN dca_bot_configs d ON d.bot_id = b.id
	JOIN api_credentials c ON c.id = b.credential_id
	JOIN markets m         ON m.id = b.market_id
	WHERE b.deleted_at IS NULL`

// DCABotRepository — DB-операції для DCA ботів.
type DCABotRepository struct {
	db *sqlx.DB
}

func NewDCABotRepository(db *sqlx.DB) *DCABotRepository {
	return &DCABotRepository{db: db}
}

// Create зберігає нового DCA бота (bots + dca_bot_configs в одній транзакції).
func (r *DCABotRepository) Create(b *DCABot) error {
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
	res, err := tx.Exec(`INSERT INTO bots (credential_id, market_id, bot_type) VALUES (?, ?, 'dca')`,
		b.CredentialID, b.MarketID)
	if err != nil {
		return err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return err
	}
	if _, err := tx.Exec(`
		INSERT INTO dca_bot_configs (bot_id, amount_usd, interval_hours, next_buy_at)
		VALUES (?, ?, ?, ?)`,
		id, b.AmountUSD, b.IntervalHours, b.NextBuyAt,
	); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	b.ID = id
	return nil
}

// GetByID повертає DCA бота що належить user.
func (r *DCABotRepository) GetByID(id, userID int64) (*DCABot, error) {
	var b DCABot
	err := r.db.Get(&b, dcaBotSelect+" AND b.id = ? AND c.user_id = ?", id, userID)
	return &b, err
}

// ListByUser повертає всі DCA боти користувача.
func (r *DCABotRepository) ListByUser(userID int64) ([]DCABot, error) {
	bots := make([]DCABot, 0)
	err := r.db.Select(&bots,
		dcaBotSelect+" AND c.user_id = ? ORDER BY b.created_at DESC", userID)
	return bots, err
}

// ListDue повертає всі запущені боти у яких час наступної покупки вже настав.
func (r *DCABotRepository) ListDue() ([]DCABot, error) {
	var bots []DCABot
	err := r.db.Select(&bots,
		dcaBotSelect+" AND b.status = 'running' AND d.next_buy_at <= NOW()")
	return bots, err
}

// SetStatus оновлює статус бота.
func (r *DCABotRepository) SetStatus(id int64, status string, errMsg *string) error {
	_, err := r.db.Exec(
		"UPDATE bots SET status = ?, error_message = ? WHERE id = ? AND bot_type = 'dca'",
		status, errMsg, id,
	)
	return err
}

// RecordBuy оновлює статистику після успішної покупки і планує наступну.
func (r *DCABotRepository) RecordBuy(id int64, qty, amountUSD float64, nextBuyAt time.Time) error {
	tx, err := r.db.Beginx()
	if err != nil {
		return err
	}
	defer tx.Rollback() //nolint:errcheck
	if _, err := tx.Exec(`
		UPDATE dca_bot_configs
		SET total_invested = total_invested + ?,
		    total_quantity = total_quantity + ?,
		    orders_placed  = orders_placed + 1,
		    next_buy_at    = ?
		WHERE bot_id = ?`,
		amountUSD, qty, nextBuyAt, id,
	); err != nil {
		return err
	}
	if _, err := tx.Exec(`UPDATE bots SET error_message = NULL WHERE id = ?`, id); err != nil {
		return err
	}
	return tx.Commit()
}

// ScheduleNext переносить наступну покупку, не змінюючи статистики. errMsg —
// пояснення для користувача (nil — стерти).
func (r *DCABotRepository) ScheduleNext(id int64, nextBuyAt time.Time, errMsg *string) error {
	if _, err := r.db.Exec("UPDATE dca_bot_configs SET next_buy_at = ? WHERE bot_id = ?", nextBuyAt, id); err != nil {
		return err
	}
	return r.SetErrorMessage(id, errMsg)
}

// SetErrorMessage — попередження без зміни статусу.
func (r *DCABotRepository) SetErrorMessage(id int64, errMsg *string) error {
	_, err := r.db.Exec("UPDATE bots SET error_message = ? WHERE id = ? AND bot_type = 'dca'", errMsg, id)
	return err
}

// ConfirmBuy додає до статистики покупку, яку біржа підтвердила із запізненням.
// Для grid-бота нічого не робить (немає dca_bot_configs).
func (r *DCABotRepository) ConfirmBuy(id int64, qty, amountUSD float64) error {
	if _, err := r.db.Exec(`
		UPDATE dca_bot_configs
		SET total_invested = total_invested + ?, total_quantity = total_quantity + ?, orders_placed = orders_placed + 1
		WHERE bot_id = ?`, amountUSD, qty, id); err != nil {
		return err
	}
	return r.SetErrorMessage(id, nil)
}

// ResolveCredential — див. ResolveCredentialID.
func (r *DCABotRepository) ResolveCredential(userID int64, exchange string, requested int64) (int64, error) {
	return ResolveCredentialID(r.db, userID, exchange, requested)
}

// Delete позначає DCA-бота видаленим (див. BotRepository.Delete).
func (r *DCABotRepository) Delete(id int64) error { return deleteBot(r.db, id) }
