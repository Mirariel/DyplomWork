package models

import (
	"database/sql"
	"errors"
	"strings"
	"time"

	"github.com/jmoiron/sqlx"
)

// Asset — довідник символів (схема v4: без цін — ціни в markets).
type Asset struct {
	ID     int64  `db:"id"     json:"id"`
	Symbol string `db:"symbol" json:"symbol"`
	Name   string `db:"name"   json:"name"`
	Type   string `db:"type"   json:"type"`
}

// Market — торгова пара на конкретній біржі.
// Symbol — канонічний тікер застосунку ("BTC"), quote — USDT.
type Market struct {
	ID                 int64      `db:"id"                  json:"id"`
	Exchange           string     `db:"exchange"            json:"exchange"`
	Symbol             string     `db:"symbol"              json:"symbol"`
	BaseAssetID        int64      `db:"base_asset_id"       json:"base_asset_id"`
	QuoteAssetID       int64      `db:"quote_asset_id"      json:"quote_asset_id"`
	MarketType         string     `db:"market_type"         json:"market_type"`
	TickSize           float64    `db:"tick_size"           json:"tick_size"`
	MinNotional        float64    `db:"min_notional"        json:"min_notional"`
	ContractMultiplier float64    `db:"contract_multiplier" json:"contract_multiplier"`
	CurrentPrice       float64    `db:"current_price"       json:"current_price"`
	PriceUpdatedAt     *time.Time `db:"price_updated_at"    json:"price_updated_at"`
}

// QuoteAsset — котирувальний актив усіх ринків застосунку.
const QuoteAsset = "USDT"

// execer — спільне для *sqlx.DB і *sqlx.Tx.
type execer interface {
	sqlx.Execer
	sqlx.Queryer
	Get(dest interface{}, query string, args ...interface{}) error
}

// GetOrCreateAsset повертає assets.id для символу, створюючи запис за потреби.
func GetOrCreateAsset(db execer, symbol string) (int64, error) {
	symbol = strings.TrimSpace(symbol)
	var id int64
	err := db.Get(&id, "SELECT id FROM assets WHERE symbol = ? LIMIT 1", symbol)
	if err == nil {
		return id, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return 0, err
	}
	// Не INSERT IGNORE: він мовчки обрізав би задовгий символ (STRICT-помилка
	// має дійти до викликача, а не загубити угоду).
	if _, err := db.Exec("INSERT INTO assets (symbol, name) VALUES (?, ?) ON DUPLICATE KEY UPDATE id = id", symbol, symbol); err != nil {
		return 0, err
	}
	err = db.Get(&id, "SELECT id FROM assets WHERE symbol = ? LIMIT 1", symbol)
	return id, err
}

// GetOrCreateMarket повертає markets.id для (exchange, symbol, marketType),
// створюючи ринок (і активи) за потреби. marketType: "spot" | "futures".
func GetOrCreateMarket(db execer, exchange, symbol, marketType string) (int64, error) {
	if marketType == "" {
		marketType = "spot"
	}
	var id int64
	err := db.Get(&id,
		"SELECT id FROM markets WHERE exchange = ? AND symbol = ? AND market_type = ?",
		exchange, symbol, marketType)
	if err == nil {
		return id, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return 0, err
	}
	baseID, err := GetOrCreateAsset(db, symbol)
	if err != nil {
		return 0, err
	}
	quoteID, err := GetOrCreateAsset(db, QuoteAsset)
	if err != nil {
		return 0, err
	}
	if _, err := db.Exec(`
		INSERT IGNORE INTO markets (exchange, symbol, base_asset_id, quote_asset_id, market_type)
		VALUES (?, ?, ?, ?, ?)`, exchange, symbol, baseID, quoteID, marketType); err != nil {
		return 0, err
	}
	err = db.Get(&id,
		"SELECT id FROM markets WHERE exchange = ? AND symbol = ? AND market_type = ?",
		exchange, symbol, marketType)
	return id, err
}

// MarketRepository — DB-операції для markets.
type MarketRepository struct {
	db *sqlx.DB
}

func NewMarketRepository(db *sqlx.DB) *MarketRepository {
	return &MarketRepository{db: db}
}

// GetOrCreate — див. GetOrCreateMarket.
func (r *MarketRepository) GetOrCreate(exchange, symbol, marketType string) (int64, error) {
	return GetOrCreateMarket(r.db, exchange, symbol, marketType)
}

// GetByID повертає ринок.
func (r *MarketRepository) GetByID(id int64) (*Market, error) {
	var m Market
	err := r.db.Get(&m, `
		SELECT id, exchange, symbol, base_asset_id, quote_asset_id, market_type, tick_size,
		       min_notional, contract_multiplier, current_price, price_updated_at
		FROM markets WHERE id = ?`, id)
	return &m, err
}
