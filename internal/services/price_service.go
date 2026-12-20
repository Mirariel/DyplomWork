package services

import (
	"context"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/jmoiron/sqlx"
	"github.com/okochadmytro/tradetracker/internal/cache"
	"github.com/okochadmytro/tradetracker/internal/services/exchange"
)

const priceTTL = 30 * time.Second

// priceFetchTimeout — скільки чекати цін однієї біржі, перш ніж віддати порожні.
const priceFetchTimeout = 10 * time.Second

// PriceService — отримує актуальні ціни з бірж і оновлює markets.current_price.
// Ціни кешуються через cache.PriceStorer (memory або Redis — залежить від DI).
type PriceService struct {
	db        *sqlx.DB
	exchanges map[string]exchange.Exchange
	cache     cache.PriceStorer
	logger    *slog.Logger
}

func NewPriceService(db *sqlx.DB, store cache.PriceStorer, logger *slog.Logger) *PriceService {
	return &PriceService{
		db:        db,
		exchanges: exchange.Registry(),
		cache:     store,
		logger:    logger,
	}
}

// UpdatePrices оновлює markets.current_price для ринків переданих символів.
// Кожен ринок отримує ціну СВОЄЇ біржі (markets.exchange); якщо ця біржа
// символ не котирує — загальну ціну з пріоритетом Binance → OKX → Bybit.
func (ps *PriceService) UpdatePrices(symbols []string) error {
	if len(symbols) == 0 {
		return nil
	}

	allPrices := ps.fetchAllPrices()

	query, args, err := sqlx.In(`
		SELECT m.id, m.exchange, a.symbol
		FROM markets m JOIN assets a ON a.id = m.base_asset_id
		WHERE a.symbol IN (?)`, symbols)
	if err != nil {
		return err
	}
	var markets []struct {
		ID       int64  `db:"id"`
		Exchange string `db:"exchange"`
		Symbol   string `db:"symbol"`
	}
	if err := ps.db.Select(&markets, ps.db.Rebind(query), args...); err != nil {
		return err
	}

	stmt, err := ps.db.Prepare(`UPDATE markets SET current_price = ?, price_updated_at = NOW() WHERE id = ?`)
	if err != nil {
		return err
	}
	defer stmt.Close()

	for _, m := range markets {
		price := marketPrice(m.Exchange, m.Symbol, allPrices)
		if price <= 0 {
			continue
		}
		if _, err := stmt.Exec(price, m.ID); err != nil {
			ps.logger.Error("prices: update failed", "market_id", m.ID, "exchange", m.Exchange, "symbol", m.Symbol, "error", err)
		}
	}
	return nil
}

// stableSymbols — ціна завжди 1 USD.
var stableSymbols = map[string]bool{
	"USDT": true, "USDC": true, "DAI": true, "FDUSD": true, "BUSD": true, "USD": true,
}

// marketPrice — ціна символу на конкретній біржі; fallback — пріоритет бірж.
func marketPrice(exchangeName, symbol string, all map[string]map[string]float64) float64 {
	// BaseSymbol: форма ордера передає "BTC-USDT-SWAP", а ключі цін — "BTC" / "BTCUSDT"
	search := exchange.BaseSymbol(symbol)
	if stableSymbols[search] {
		return 1.0
	}
	if p := priceOn(all[exchangeName], search); p > 0 {
		return p
	}
	return resolvePriceIn(search, all)
}

// priceOn — ціна символу в мапі однієї біржі ("BTCUSDT" або "BTC").
func priceOn(prices map[string]float64, symbol string) float64 {
	if p, ok := prices[symbol+"USDT"]; ok && p > 0 {
		return p
	}
	if p, ok := prices[symbol]; ok && p > 0 {
		return p
	}
	return 0
}

// UpdateAllAssets оновлює ціни для всіх символів, що мають ринок у markets.
// Використовується фоновим scheduler'ом.
func (ps *PriceService) UpdateAllAssets() error {
	var symbols []string
	if err := ps.db.Select(&symbols,
		"SELECT DISTINCT a.symbol FROM markets m JOIN assets a ON a.id = m.base_asset_id"); err != nil {
		return err
	}
	return ps.UpdatePrices(symbols)
}

// GetLivePrices повертає поточні ціни для набору символів без запису в БД.
// Якщо symbols порожній або nil — повертає всі ціни з кешу (для WS broadcast).
// Використовується для WebSocket real-time оновлень.
func (ps *PriceService) GetLivePrices(symbols []string) map[string]float64 {
	allPrices := ps.fetchAllPrices()

	stables := map[string]bool{
		"USDT": true, "USDC": true, "DAI": true, "FDUSD": true, "BUSD": true,
	}

	// Якщо символи не задані — повертаємо всі доступні ціни з кешу
	if len(symbols) == 0 {
		result := make(map[string]float64)
		for _, prices := range allPrices {
			for sym, price := range prices {
				if price > 0 && !stables[sym] {
					result[sym] = price
				}
			}
		}
		return result
	}

	result := make(map[string]float64, len(symbols))
	for _, sym := range symbols {
		search := strings.ReplaceAll(sym, "-", "")
		if stables[search] {
			result[sym] = 1.0
			continue
		}
		if p := ps.resolvePrice(search, allPrices); p > 0 {
			result[sym] = p
		}
	}
	return result
}

// GetLivePricesByExchange повертає ціни згруповані по біржах (без stables).
// Використовується для WS broadcast з фільтрацією по біржі.
func (ps *PriceService) GetLivePricesByExchange() map[string]map[string]float64 {
	allPrices := ps.fetchAllPrices()
	stables := map[string]bool{
		"USDT": true, "USDC": true, "DAI": true, "FDUSD": true, "BUSD": true,
	}
	result := make(map[string]map[string]float64, len(allPrices))
	for exName, prices := range allPrices {
		filtered := make(map[string]float64)
		for sym, price := range prices {
			if price > 0 && !stables[sym] {
				filtered[sym] = price
			}
		}
		if len(filtered) > 0 {
			result[exName] = filtered
		}
	}
	return result
}

// fetchAllPrices — паралельно отримує ціни з усіх бірж через cache.PriceStorer.
// Повертає map[exchangeName]map[symbol]price.
//
// Без ctx у параметрах: ціни потрібні звідусіль (хендлери, WS, задачі), а запит
// публічний і короткий — його обмежує priceFetchTimeout, а не життя виклику.
func (ps *PriceService) fetchAllPrices() map[string]map[string]float64 {
	ctx, cancel := context.WithTimeout(context.Background(), priceFetchTimeout)
	defer cancel()

	type result struct {
		name   string
		prices map[string]float64
	}

	ch := make(chan result, len(ps.exchanges))
	var wg sync.WaitGroup

	for name, ex := range ps.exchanges {
		if cached, ok := ps.cache.Get(name); ok {
			ch <- result{name: name, prices: cached}
			continue
		}

		wg.Add(1)
		go func(name string, ex exchange.Exchange) {
			defer wg.Done()
			prices, err := ex.GetPrices(ctx, nil)
			if err != nil {
				ps.logger.Error("prices: fetch error", "exchange", name, "error", err)
				prices = make(map[string]float64)
			}
			ps.cache.Set(name, prices, priceTTL)
			ch <- result{name: name, prices: prices}
		}(name, ex)
	}

	wg.Wait()
	close(ch)

	all := make(map[string]map[string]float64)
	for r := range ch {
		all[r.name] = r.prices
	}
	return all
}

// resolvePrice — пріоритет Binance → OKX → Bybit.
func (ps *PriceService) resolvePrice(symbol string, all map[string]map[string]float64) float64 {
	return resolvePriceIn(symbol, all)
}

func resolvePriceIn(symbol string, all map[string]map[string]float64) float64 {
	for _, name := range []string{"binance", "okx", "bybit"} {
		if p := priceOn(all[name], symbol); p > 0 {
			return p
		}
	}
	return 0
}

// LivePriceFor — поточна ціна символу на конкретній біржі (з кешу),
// fallback — пріоритет бірж. 0 — ціни немає.
func (ps *PriceService) LivePriceFor(exchangeName, symbol string) float64 {
	return marketPrice(exchangeName, symbol, ps.fetchAllPrices())
}

// LivePricesAll — ціни всіх бірж (exchange → symbol → price) з кешу.
func (ps *PriceService) LivePricesAll() map[string]map[string]float64 {
	return ps.fetchAllPrices()
}
