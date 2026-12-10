package models

import (
	"database/sql"
	"time"

	"github.com/jmoiron/sqlx"
)

// TokenIdentity — який саме токен стоїть за тікером на біржі (P-066).
type TokenIdentity struct {
	Exchange  string    `db:"exchange"   json:"exchange"`
	Symbol    string    `db:"symbol"     json:"symbol"`
	CoinID    *string   `db:"coin_id"    json:"coin_id,omitempty"`
	CoinName  string    `db:"coin_name"  json:"coin_name"`
	Chain     *string   `db:"chain"      json:"chain,omitempty"`
	Contract  *string   `db:"contract"   json:"contract,omitempty"`
	Source    string    `db:"source"     json:"source"`
	UpdatedAt time.Time `db:"updated_at" json:"updated_at"`
}

type TokenIdentityRepository struct{ db *sqlx.DB }

func NewTokenIdentityRepository(db *sqlx.DB) *TokenIdentityRepository {
	return &TokenIdentityRepository{db: db}
}

// ReplaceExchange атомарно замінює всі записи біржі новим набором.
// Порожній набір нічого не змінює: збій джерела не має стирати довідник.
func (r *TokenIdentityRepository) ReplaceExchange(exchange string, items []TokenIdentity) error {
	if len(items) == 0 {
		return nil
	}
	tx, err := r.db.Beginx()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	if _, err := tx.Exec(`DELETE FROM token_identities WHERE exchange = ?`, exchange); err != nil {
		return err
	}
	const batch = 500
	for i := 0; i < len(items); i += batch {
		end := min(i+batch, len(items))
		rows := items[i:end]
		for j := range rows {
			rows[j].Exchange = exchange
		}
		if _, err := tx.NamedExec(`
			INSERT INTO token_identities (exchange, symbol, coin_id, coin_name, chain, contract, source, updated_at)
			VALUES (:exchange, :symbol, :coin_id, :coin_name, :chain, :contract, :source, NOW())`, rows); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// All — увесь довідник: біржа → тікер → ідентичність.
func (r *TokenIdentityRepository) All() (map[string]map[string]TokenIdentity, error) {
	var rows []TokenIdentity
	if err := r.db.Select(&rows, `
		SELECT exchange, symbol, coin_id, coin_name, chain, contract, source, updated_at
		FROM token_identities`); err != nil {
		return nil, err
	}
	out := make(map[string]map[string]TokenIdentity)
	for _, t := range rows {
		if out[t.Exchange] == nil {
			out[t.Exchange] = make(map[string]TokenIdentity)
		}
		out[t.Exchange][t.Symbol] = t
	}
	return out, nil
}

// LastUpdated — час останнього оновлення біржі; нульовий, якщо записів немає.
func (r *TokenIdentityRepository) LastUpdated(exchange string) (time.Time, error) {
	var t sql.NullTime
	err := r.db.Get(&t, `SELECT MAX(updated_at) FROM token_identities WHERE exchange = ?`, exchange)
	if err != nil || !t.Valid {
		return time.Time{}, err
	}
	return t.Time, nil
}
