package models

import "time"

// Застарілі структури схеми v3. Не використовуються — видаляються
// окремим комітом після переходу всіх репозиторіїв на v4.

// UserPortfolio — спот-баланс користувача на конкретній біржі
type UserPortfolio struct {
	ID          int64     `db:"id"            json:"id"`
	UserID      int64     `db:"user_id"       json:"user_id"`
	AssetID     int64     `db:"asset_id"      json:"asset_id"`
	Exchange    string    `db:"exchange"      json:"exchange"`
	Quantity    float64   `db:"quantity"      json:"quantity"`
	AvgBuyPrice float64   `db:"avg_buy_price" json:"avg_buy_price"`
	ManuallySet bool      `db:"manually_set"  json:"manually_set"`
	UpdatedAt   time.Time `db:"updated_at"    json:"updated_at"`

	// Joined з assets
	Symbol       string  `db:"symbol"        json:"symbol"`
	CurrentPrice float64 `db:"current_price" json:"current_price"`
}

// OpenPosition — відкрита ф'ючерсна/маржинальна позиція
type OpenPosition struct {
	ID         int64     `db:"id"          json:"id"`
	UserID     int64     `db:"user_id"     json:"user_id"`
	AssetID    int64     `db:"asset_id"    json:"asset_id"`
	Symbol     string    `db:"symbol"      json:"symbol"`
	Exchange   string    `db:"exchange"    json:"exchange"`
	Side       string    `db:"side"        json:"side"`
	MarginMode string    `db:"margin_mode" json:"margin_mode"`
	EntryPrice float64   `db:"entry_price" json:"entry_price"`
	MarkPrice  float64   `db:"mark_price"  json:"mark_price"`
	Quantity   float64   `db:"quantity"    json:"quantity"`
	PnL        float64   `db:"pnl"         json:"pnl"`
	Leverage   string    `db:"leverage"    json:"leverage"`  // "10x"
	LiqPrice   float64   `db:"liq_price"   json:"liq_price"`
	Margin     float64   `db:"margin"      json:"margin"`
	TradeSize  float64   `db:"trade_size"  json:"trade_size"`
	Comment    *string   `db:"comment"     json:"comment"`
	UpdatedAt  time.Time `db:"updated_at"  json:"updated_at"`
}

// PositionHistory — закрита угода (архів)
type PositionHistory struct {
	ID          int64    `db:"id"           json:"id"`
	UserID      int64    `db:"user_id"      json:"user_id"`
	Symbol      string   `db:"symbol"       json:"symbol"`
	Exchange    string   `db:"exchange"     json:"exchange"`
	Side        string   `db:"side"         json:"side"`
	MarginMode  string   `db:"margin_mode"  json:"margin_mode"`
	Leverage    string   `db:"leverage"     json:"leverage"`
	EntryPrice  float64  `db:"entry_price"  json:"entry_price"`
	ExitPrice   float64  `db:"exit_price"   json:"exit_price"`
	Quantity    float64  `db:"quantity"     json:"quantity"`
	RealizedPnl float64  `db:"realized_pnl" json:"realized_pnl"`
	Fee         float64  `db:"fee"          json:"fee"`
	MaxSize     float64  `db:"max_size"     json:"max_size"`
	Margin      float64  `db:"margin"       json:"margin"`
	OpenedAt    *string  `db:"opened_at"    json:"opened_at"`
	ClosedAt    *string  `db:"closed_at"    json:"closed_at"`
	Comment     *string  `db:"comment"      json:"comment"`
	CreatedAt   string   `db:"created_at"   json:"created_at"`
}

// ExternalApiCredential — зашифровані API-ключі біржі
type ExternalApiCredential struct {
	ID                  int64      `db:"id"                    json:"id"`
	UserID              int64      `db:"user_id"               json:"user_id"`
	Exchange            string     `db:"exchange"              json:"exchange"`
	Label               string     `db:"label"                 json:"label"`
	ApiKeyHint          string     `db:"api_key_hint"          json:"api_key_hint"`
	ApiKeyEncrypted     string     `db:"api_key_encrypted"     json:"-"`
	ApiSecretEncrypted  string     `db:"api_secret_encrypted"  json:"-"`
	PassphraseEncrypted *string    `db:"passphrase_encrypted"  json:"-"`
	HasPassphrase       bool       `db:"has_passphrase"        json:"has_passphrase"`
	IsActive            bool       `db:"is_active"             json:"is_active"`
	LastSyncAt          *time.Time `db:"last_sync_at"          json:"last_sync_at"`
	LastSyncError       *string    `db:"last_sync_error"       json:"last_sync_error"`
	CreatedAt           time.Time  `db:"created_at"            json:"created_at"`
	UpdatedAt           time.Time  `db:"updated_at"            json:"updated_at"`
}
