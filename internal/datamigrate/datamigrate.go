// Package datamigrate — неоднозначна частина backfill схеми v4 (крок b).
//
// Стара схема прив'язувала історію до (user_id, exchange). Нова вимагає
// конкретний api_credentials.id. Правило:
//
//   - рівно ОДИН ключ користувача на цій біржі → credential_id однозначний;
//   - нуль або кілька ключів → НЕ вгадуємо: рядок переноситься з
//     credential_id = NULL і записується в _migration_manual_review
//     з переліком кандидатів. Людина проставляє resolved_credential_id,
//     після чого ApplyResolved переносить рішення в цільову таблицю.
//
// Кандидатами вважаються ВСІ ключі користувача на біржі, а не лише активні:
// історична угода могла бути зроблена старим (деактивованим) ключем, тож
// "один активний + один неактивний" — теж неоднозначність.
//
// Run ідемпотентний: кожна нова таблиця має legacy_* колонку з id рядка
// старої таблиці, а in-place таблиці обробляються лише поки market_id IS NULL.
// Усе виконується в одній транзакції.
package datamigrate

import (
	"database/sql"
	"errors"
	"fmt"
	"io"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/jmoiron/sqlx"
)

// TableStats — підсумок по одній старій таблиці.
type TableStats struct {
	Source  string // стара таблиця
	Target  string // нова таблиця
	Auto    int    // credential_id визначено автоматично
	Review  int    // пішло на ручний розгляд (credential_id = NULL)
	Skipped int    // свідомо не перенесено (див. Note)
	Note    string
}

// Stats — підсумок усього прогону.
type Stats struct {
	Tables []*TableStats
}

func (s *Stats) table(source, target string) *TableStats {
	t := &TableStats{Source: source, Target: target}
	s.Tables = append(s.Tables, t)
	return t
}

// TotalReview — кількість рядків, відправлених на ручний розгляд цим прогоном.
func (s *Stats) TotalReview() int {
	n := 0
	for _, t := range s.Tables {
		n += t.Review
	}
	return n
}

// Print виводить таблицю статистики.
func (s *Stats) Print(w io.Writer) {
	fmt.Fprintf(w, "%-22s %-18s %8s %8s %8s  %s\n", "source", "target", "auto", "review", "skipped", "note")
	fmt.Fprintln(w, strings.Repeat("-", 90))
	for _, t := range s.Tables {
		fmt.Fprintf(w, "%-22s %-18s %8d %8d %8d  %s\n", t.Source, t.Target, t.Auto, t.Review, t.Skipped, t.Note)
	}
}

// ---------------------------------------------------------------------

type credKey struct {
	userID   int64
	exchange string
}

type resolver struct {
	byKey map[credKey][]int64
	byID  map[int64]credKey
}

func loadResolver(tx *sqlx.Tx) (*resolver, error) {
	type row struct {
		ID       int64  `db:"id"`
		UserID   int64  `db:"user_id"`
		Exchange string `db:"exchange"`
	}
	var rows []row
	if err := tx.Select(&rows, `SELECT id, user_id, exchange FROM api_credentials ORDER BY id`); err != nil {
		return nil, err
	}
	r := &resolver{byKey: map[credKey][]int64{}, byID: map[int64]credKey{}}
	for _, c := range rows {
		k := credKey{c.UserID, strings.ToLower(c.Exchange)}
		r.byKey[k] = append(r.byKey[k], c.ID)
		r.byID[c.ID] = k
	}
	return r, nil
}

// resolve повертає credential_id, якщо він однозначний, інакше nil + кандидатів.
func (r *resolver) resolve(userID int64, exchange string) (*int64, []int64) {
	ids := r.byKey[credKey{userID, strings.ToLower(exchange)}]
	if len(ids) == 1 {
		id := ids[0]
		return &id, ids
	}
	return nil, ids
}

func joinIDs(ids []int64) string {
	parts := make([]string, len(ids))
	for i, id := range ids {
		parts[i] = strconv.FormatInt(id, 10)
	}
	return strings.Join(parts, ",")
}

func addReview(tx *sqlx.Tx, source string, sourceID int64, target string, targetID int64,
	userID int64, exchange string, candidates []int64, note string) error {
	var notePtr *string
	if note != "" {
		notePtr = &note
	}
	_, err := tx.Exec(`
		INSERT INTO _migration_manual_review
		    (source_table, source_id, target_table, target_id, user_id, exchange, candidate_credential_ids, resolution_note)
		VALUES (?, ?, ?, NULLIF(?, 0), ?, ?, ?, ?)
		ON DUPLICATE KEY UPDATE target_id = VALUES(target_id), candidate_credential_ids = VALUES(candidate_credential_ids)`,
		source, sourceID, target, targetID, userID, exchange, joinIDs(candidates), notePtr)
	return err
}

func reviewReason(candidates []int64) string {
	if len(candidates) == 0 {
		return "no api_credentials for (user_id, exchange)"
	}
	return fmt.Sprintf("%d api_credentials for (user_id, exchange) - ambiguous", len(candidates))
}

// ParseLeverage: "10x" → 10, "2.5x" → 2.5, "0x"/"" /некоректне → 0.
func ParseLeverage(s string) float64 {
	v, err := strconv.ParseFloat(strings.TrimSuffix(strings.TrimSpace(strings.ToLower(s)), "x"), 64)
	if err != nil || v < 0 {
		return 0
	}
	return v
}

// NormalizeMarginMode зводить довільний рядок до ENUM('cross','isolated').
func NormalizeMarginMode(s string) string {
	if strings.EqualFold(strings.TrimSpace(s), "isolated") {
		return "isolated"
	}
	return "cross"
}

func marketID(tx *sqlx.Tx, cache map[string]int64, exchange, symbol, marketType string) (int64, error) {
	key := exchange + "|" + symbol + "|" + marketType
	if id, ok := cache[key]; ok {
		return id, nil
	}
	var id int64
	err := tx.Get(&id, `SELECT id FROM markets WHERE exchange = ? AND symbol = ? AND market_type = ?`,
		exchange, symbol, marketType)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, fmt.Errorf("market not found for (%s, %s, %s) — was 000019 applied?", exchange, symbol, marketType)
	}
	if err != nil {
		return 0, err
	}
	cache[key] = id
	return id, nil
}

// ---------------------------------------------------------------------

// Run виконує backfill в одній транзакції і повертає статистику.
func Run(db *sqlx.DB) (*Stats, error) {
	tx, err := db.Beginx()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback() //nolint:errcheck

	res, err := loadResolver(tx)
	if err != nil {
		return nil, fmt.Errorf("load credentials: %w", err)
	}
	st := &Stats{}
	mc := map[string]int64{}

	steps := []func(*sqlx.Tx, *resolver, map[string]int64, *Stats) error{
		migrateBalances,
		migrateSpotTrades,
		migrateOpenPositions,
		migratePositionHistory,
		reportFuturesPositions,
		migrateOrders,
		migrateSmartOrders,
		migrateGridBots,
		migrateDCABots,
		reportTransactions,
	}
	for _, step := range steps {
		if err := step(tx, res, mc, st); err != nil {
			return nil, err
		}
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return st, nil
}

func migrateBalances(tx *sqlx.Tx, r *resolver, _ map[string]int64, st *Stats) error {
	t := st.table("user_portfolios", "balances")
	type row struct {
		ID          int64     `db:"id"`
		UserID      int64     `db:"user_id"`
		AssetID     int64     `db:"asset_id"`
		Exchange    string    `db:"exchange"`
		Quantity    float64   `db:"quantity"`
		AvgBuyPrice float64   `db:"avg_buy_price"`
		ManuallySet bool      `db:"manually_set"`
		UpdatedAt   time.Time `db:"updated_at"`
	}
	var rows []row
	if err := tx.Select(&rows, `
		SELECT up.id, up.user_id, up.asset_id, up.exchange, up.quantity, up.avg_buy_price, up.manually_set, up.updated_at
		FROM user_portfolios up
		LEFT JOIN balances b ON b.legacy_portfolio_id = up.id
		WHERE b.id IS NULL ORDER BY up.id`); err != nil {
		return fmt.Errorf("user_portfolios: %w", err)
	}
	for _, p := range rows {
		credID, cands := r.resolve(p.UserID, p.Exchange)
		// Синк завжди писав total (free+locked) у quantity — переносимо в free.
		resIns, err := tx.Exec(`
			INSERT INTO balances (credential_id, asset_id, free, locked, avg_buy_price, manually_set, updated_at, legacy_portfolio_id)
			VALUES (?, ?, ?, 0, ?, ?, ?, ?)`,
			credID, p.AssetID, p.Quantity, p.AvgBuyPrice, p.ManuallySet, p.UpdatedAt, p.ID)
		if err != nil {
			return fmt.Errorf("balances insert (user_portfolios.id=%d): %w", p.ID, err)
		}
		if credID != nil {
			t.Auto++
			continue
		}
		newID, _ := resIns.LastInsertId()
		if err := addReview(tx, "user_portfolios", p.ID, "balances", newID, p.UserID, p.Exchange, cands, reviewReason(cands)); err != nil {
			return err
		}
		t.Review++
	}
	return nil
}

func migrateSpotTrades(tx *sqlx.Tx, r *resolver, mc map[string]int64, st *Stats) error {
	t := st.table("spot_trades", "trades")
	type row struct {
		ID       int64   `db:"id"`
		UserID   int64   `db:"user_id"`
		Exchange string  `db:"exchange"`
		Symbol   string  `db:"symbol"`
		Side     string  `db:"side"`
		Quantity float64 `db:"quantity"`
		Price    float64 `db:"price"`
		Fee      float64 `db:"fee"`
		FeeAsset string  `db:"fee_asset"`
		TradedAt int64   `db:"traded_at"`
	}
	var rows []row
	if err := tx.Select(&rows, `
		SELECT s.id, s.user_id, s.exchange, s.symbol, s.side, s.quantity, s.price, s.fee, s.fee_asset, s.traded_at
		FROM spot_trades s
		LEFT JOIN trades tr ON tr.legacy_spot_trade_id = s.id
		WHERE tr.id IS NULL ORDER BY s.id`); err != nil {
		return fmt.Errorf("spot_trades: %w", err)
	}
	for _, s := range rows {
		mID, err := marketID(tx, mc, s.Exchange, s.Symbol, "spot")
		if err != nil {
			return err
		}
		credID, cands := r.resolve(s.UserID, s.Exchange)
		executedAt := time.UnixMilli(s.TradedAt).UTC()
		resIns, err := tx.Exec(`
			INSERT INTO trades (credential_id, market_id, order_id, side, execution_price, executed_qty, fee, fee_asset, executed_at, legacy_spot_trade_id)
			VALUES (?, ?, NULL, ?, ?, ?, ?, ?, ?, ?)`,
			credID, mID, s.Side, s.Price, s.Quantity, s.Fee, s.FeeAsset, executedAt, s.ID)
		if err != nil {
			return fmt.Errorf("trades insert (spot_trades.id=%d): %w", s.ID, err)
		}
		if credID != nil {
			t.Auto++
			continue
		}
		newID, _ := resIns.LastInsertId()
		if err := addReview(tx, "spot_trades", s.ID, "trades", newID, s.UserID, s.Exchange, cands, reviewReason(cands)); err != nil {
			return err
		}
		t.Review++
	}
	return nil
}

func migrateOpenPositions(tx *sqlx.Tx, r *resolver, mc map[string]int64, st *Stats) error {
	t := st.table("open_positions", "positions(open)")
	type row struct {
		ID         int64     `db:"id"`
		UserID     int64     `db:"user_id"`
		Symbol     string    `db:"symbol"`
		Exchange   string    `db:"exchange"`
		Side       string    `db:"side"`
		MarginMode string    `db:"margin_mode"`
		EntryPrice float64   `db:"entry_price"`
		MarkPrice  float64   `db:"mark_price"`
		Quantity   float64   `db:"quantity"`
		PnL        float64   `db:"pnl"`
		Leverage   string    `db:"leverage"`
		LiqPrice   float64   `db:"liq_price"`
		Margin     float64   `db:"margin"`
		TradeSize  float64   `db:"trade_size"`
		Comment    *string   `db:"comment"`
		UpdatedAt  time.Time `db:"updated_at"`
	}
	var rows []row
	if err := tx.Select(&rows, `
		SELECT op.id, op.user_id, op.symbol, op.exchange, op.side, op.margin_mode, op.entry_price, op.mark_price,
		       op.quantity, op.pnl, op.leverage, op.liq_price, op.margin, op.trade_size, op.comment, op.updated_at
		FROM open_positions op
		LEFT JOIN positions p ON p.legacy_source = 'open_positions' AND p.legacy_id = op.id
		WHERE p.id IS NULL ORDER BY op.id`); err != nil {
		return fmt.Errorf("open_positions: %w", err)
	}
	for _, p := range rows {
		mID, err := marketID(tx, mc, p.Exchange, p.Symbol, "futures")
		if err != nil {
			return err
		}
		credID, cands := r.resolve(p.UserID, p.Exchange)
		resIns, err := tx.Exec(`
			INSERT INTO positions
			    (credential_id, market_id, side, margin_mode, leverage, entry_price, mark_price, liq_price,
			     quantity, notional_usd, margin, unrealized_pnl, status, comment, updated_at, legacy_source, legacy_id)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 'open', ?, ?, 'open_positions', ?)`,
			credID, mID, p.Side, NormalizeMarginMode(p.MarginMode), ParseLeverage(p.Leverage),
			p.EntryPrice, p.MarkPrice, p.LiqPrice, p.Quantity, p.TradeSize, p.Margin, p.PnL,
			p.Comment, p.UpdatedAt, p.ID)
		if err != nil {
			return fmt.Errorf("positions insert (open_positions.id=%d): %w", p.ID, err)
		}
		if credID != nil {
			t.Auto++
			continue
		}
		newID, _ := resIns.LastInsertId()
		if err := addReview(tx, "open_positions", p.ID, "positions", newID, p.UserID, p.Exchange, cands, reviewReason(cands)); err != nil {
			return err
		}
		t.Review++
	}
	return nil
}

func migratePositionHistory(tx *sqlx.Tx, r *resolver, mc map[string]int64, st *Stats) error {
	t := st.table("position_history", "positions(closed)")
	type row struct {
		ID          int64      `db:"id"`
		UserID      int64      `db:"user_id"`
		Symbol      string     `db:"symbol"`
		Exchange    string     `db:"exchange"`
		Side        string     `db:"side"`
		MarginMode  string     `db:"margin_mode"`
		Leverage    string     `db:"leverage"`
		EntryPrice  float64    `db:"entry_price"`
		ExitPrice   float64    `db:"exit_price"`
		Quantity    float64    `db:"quantity"`
		RealizedPnl float64    `db:"realized_pnl"`
		Fee         float64    `db:"fee"`
		MaxSize     float64    `db:"max_size"`
		Margin      float64    `db:"margin"`
		OpenedAt    *time.Time `db:"opened_at"`
		ClosedAt    *time.Time `db:"closed_at"`
		Comment     *string    `db:"comment"`
		CreatedAt   time.Time  `db:"created_at"`
	}
	var rows []row
	if err := tx.Select(&rows, `
		SELECT ph.id, ph.user_id, ph.symbol, ph.exchange, ph.side, ph.margin_mode, ph.leverage, ph.entry_price,
		       ph.exit_price, ph.quantity, ph.realized_pnl, ph.fee, ph.max_size, ph.margin, ph.opened_at,
		       ph.closed_at, ph.comment, ph.created_at
		FROM position_history ph
		LEFT JOIN positions p ON p.legacy_source = 'position_history' AND p.legacy_id = ph.id
		WHERE p.id IS NULL ORDER BY ph.id`); err != nil {
		return fmt.Errorf("position_history: %w", err)
	}
	for _, h := range rows {
		mID, err := marketID(tx, mc, h.Exchange, h.Symbol, "futures")
		if err != nil {
			return err
		}
		credID, cands := r.resolve(h.UserID, h.Exchange)
		resIns, err := tx.Exec(`
			INSERT INTO positions
			    (credential_id, market_id, side, margin_mode, leverage, entry_price, exit_price, quantity,
			     notional_usd, margin, realized_pnl, fee, status, comment, opened_at, closed_at, created_at,
			     legacy_source, legacy_id)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 'closed', ?, ?, ?, ?, 'position_history', ?)`,
			credID, mID, h.Side, NormalizeMarginMode(h.MarginMode), ParseLeverage(h.Leverage),
			h.EntryPrice, h.ExitPrice, h.Quantity, h.MaxSize, h.Margin, h.RealizedPnl, h.Fee,
			h.Comment, h.OpenedAt, h.ClosedAt, h.CreatedAt, h.ID)
		if err != nil {
			return fmt.Errorf("positions insert (position_history.id=%d): %w", h.ID, err)
		}
		if credID != nil {
			t.Auto++
			continue
		}
		newID, _ := resIns.LastInsertId()
		if err := addReview(tx, "position_history", h.ID, "positions", newID, h.UserID, h.Exchange, cands, reviewReason(cands)); err != nil {
			return err
		}
		t.Review++
	}
	return nil
}

// futures_positions не має жодного писача в коді (ендпоінт /futures/positions
// давно читає open_positions) — це застиглий знімок старих відкритих позицій.
// Перенесення створило б "фантомні" відкриті позиції, тому рядки НЕ
// переносяться; таблиця лишається до ручного кроку d.
func reportFuturesPositions(tx *sqlx.Tx, _ *resolver, _ map[string]int64, st *Stats) error {
	t := st.table("futures_positions", "-")
	if err := tx.Get(&t.Skipped, `SELECT COUNT(*) FROM futures_positions`); err != nil {
		return fmt.Errorf("futures_positions: %w", err)
	}
	t.Note = "dead table (no writers); stale duplicate of open_positions — not migrated"
	return nil
}

// inPlace — спільна логіка для orders / smart_orders: проставити market_id,
// credential_id (якщо порожній або битий) та leverage DECIMAL.
func migrateInPlace(tx *sqlx.Tx, r *resolver, mc map[string]int64, st *Stats, table string) error {
	t := st.table(table, table)
	type row struct {
		ID             int64   `db:"id"`
		UserID         int64   `db:"user_id"`
		CredentialID   *int64  `db:"credential_id"`
		Exchange       string  `db:"exchange"`
		Symbol         string  `db:"symbol"`
		Category       string  `db:"category"`
		LeverageLegacy *string `db:"leverage_legacy"`
	}
	var rows []row
	if err := tx.Select(&rows, `
		SELECT id, user_id, credential_id, exchange, symbol, category, leverage_legacy
		FROM `+table+` WHERE market_id IS NULL ORDER BY id`); err != nil {
		return fmt.Errorf("%s: %w", table, err)
	}
	for _, o := range rows {
		mID, err := marketID(tx, mc, o.Exchange, o.Symbol, o.Category)
		if err != nil {
			return err
		}
		var lev *float64
		if o.LeverageLegacy != nil && strings.TrimSpace(*o.LeverageLegacy) != "" {
			v := ParseLeverage(*o.LeverageLegacy)
			lev = &v
		}

		credID := o.CredentialID
		var cands []int64
		note := ""
		if credID != nil {
			// credential_id був проставлений ще з 000014 — перевіряємо, що ключ існує
			// і належить тому ж користувачу/біржі (FK раніше не було).
			k, ok := r.byID[*credID]
			if !ok || k.userID != o.UserID || k.exchange != strings.ToLower(o.Exchange) {
				note = fmt.Sprintf("credential_id=%d dangling or belongs to another user/exchange", *credID)
				credID = nil
				_, cands = r.resolve(o.UserID, o.Exchange)
			}
		} else {
			credID, cands = r.resolve(o.UserID, o.Exchange)
			if credID == nil {
				note = reviewReason(cands)
			}
		}

		if _, err := tx.Exec(`UPDATE `+table+` SET market_id = ?, credential_id = ?, leverage = ? WHERE id = ?`,
			mID, credID, lev, o.ID); err != nil {
			return fmt.Errorf("%s update id=%d: %w", table, o.ID, err)
		}
		if credID != nil {
			t.Auto++
			continue
		}
		if err := addReview(tx, table, o.ID, table, o.ID, o.UserID, o.Exchange, cands, note); err != nil {
			return err
		}
		t.Review++
	}
	return nil
}

func migrateOrders(tx *sqlx.Tx, r *resolver, mc map[string]int64, st *Stats) error {
	return migrateInPlace(tx, r, mc, st, "orders")
}

func migrateSmartOrders(tx *sqlx.Tx, r *resolver, mc map[string]int64, st *Stats) error {
	if err := migrateInPlace(tx, r, mc, st, "smart_orders"); err != nil {
		return err
	}
	// smart_orders.order_id: якщо смарт-ордер уже спрацював, він "контролював"
	// символ, а не конкретний ордер — order_id лишаємо NULL (див. 000020).
	return nil
}

func migrateGridBots(tx *sqlx.Tx, r *resolver, mc map[string]int64, st *Stats) error {
	t := st.table("bots(grid)", "bots+grid_bot_configs")
	type row struct {
		ID         int64   `db:"id"`
		UserID     int64   `db:"user_id"`
		Exchange   string  `db:"exchange"`
		Symbol     string  `db:"symbol"`
		Category   string  `db:"category"`
		PriceLow   float64 `db:"price_low"`
		PriceHigh  float64 `db:"price_high"`
		Grids      int     `db:"grids"`
		QtyPerGrid float64 `db:"qty_per_grid"`
	}
	var rows []row
	if err := tx.Select(&rows, `
		SELECT id, user_id, exchange, symbol, category, price_low, price_high, grids, qty_per_grid
		FROM bots WHERE market_id IS NULL AND bot_type = 'grid' AND price_low IS NOT NULL ORDER BY id`); err != nil {
		return fmt.Errorf("bots: %w", err)
	}
	for _, b := range rows {
		mID, err := marketID(tx, mc, b.Exchange, b.Symbol, b.Category)
		if err != nil {
			return err
		}
		credID, cands := r.resolve(b.UserID, b.Exchange)
		if _, err := tx.Exec(`UPDATE bots SET market_id = ?, credential_id = ? WHERE id = ?`, mID, credID, b.ID); err != nil {
			return fmt.Errorf("bots update id=%d: %w", b.ID, err)
		}
		if _, err := tx.Exec(`
			INSERT IGNORE INTO grid_bot_configs (bot_id, price_low, price_high, grids_count, qty_per_grid)
			VALUES (?, ?, ?, ?, ?)`, b.ID, b.PriceLow, b.PriceHigh, b.Grids, b.QtyPerGrid); err != nil {
			return fmt.Errorf("grid_bot_configs id=%d: %w", b.ID, err)
		}
		if credID != nil {
			t.Auto++
			continue
		}
		if err := addReview(tx, "bots", b.ID, "bots", b.ID, b.UserID, b.Exchange, cands, reviewReason(cands)); err != nil {
			return err
		}
		t.Review++
	}
	return nil
}

// DCA-боти отримують НОВІ id у bots (id з dca_bots конфліктували б з grid-ботами).
// Старий id зберігається в dca_bot_configs.legacy_dca_bot_id.
// Legacy-колонки bots (user_id/exchange/symbol/category) теж заповнюються —
// для ручного розбору і для down-міграції.
func migrateDCABots(tx *sqlx.Tx, r *resolver, mc map[string]int64, st *Stats) error {
	t := st.table("dca_bots", "bots+dca_bot_configs")
	type row struct {
		ID            int64     `db:"id"`
		UserID        int64     `db:"user_id"`
		Exchange      string    `db:"exchange"`
		Symbol        string    `db:"symbol"`
		Category      string    `db:"category"`
		AmountUSD     float64   `db:"amount_usd"`
		IntervalHours int       `db:"interval_hours"`
		NextBuyAt     time.Time `db:"next_buy_at"`
		Status        string    `db:"status"`
		TotalInvested float64   `db:"total_invested"`
		TotalQuantity float64   `db:"total_quantity"`
		OrdersPlaced  int       `db:"orders_placed"`
		ErrorMessage  *string   `db:"error_message"`
		CreatedAt     time.Time `db:"created_at"`
		UpdatedAt     time.Time `db:"updated_at"`
	}
	var rows []row
	if err := tx.Select(&rows, `
		SELECT d.id, d.user_id, d.exchange, d.symbol, d.category, d.amount_usd, d.interval_hours, d.next_buy_at,
		       d.status, d.total_invested, d.total_quantity, d.orders_placed, d.error_message, d.created_at, d.updated_at
		FROM dca_bots d
		LEFT JOIN dca_bot_configs c ON c.legacy_dca_bot_id = d.id
		WHERE c.bot_id IS NULL ORDER BY d.id`); err != nil {
		return fmt.Errorf("dca_bots: %w", err)
	}
	for _, d := range rows {
		mID, err := marketID(tx, mc, d.Exchange, d.Symbol, d.Category)
		if err != nil {
			return err
		}
		credID, cands := r.resolve(d.UserID, d.Exchange)
		resIns, err := tx.Exec(`
			INSERT INTO bots (credential_id, market_id, bot_type, status, total_profit, error_message,
			                  user_id, exchange, symbol, category, created_at, updated_at)
			VALUES (?, ?, 'dca', ?, 0, ?, ?, ?, ?, ?, ?, ?)`,
			credID, mID, d.Status, d.ErrorMessage, d.UserID, d.Exchange, d.Symbol, d.Category, d.CreatedAt, d.UpdatedAt)
		if err != nil {
			return fmt.Errorf("bots insert (dca_bots.id=%d): %w", d.ID, err)
		}
		botID, _ := resIns.LastInsertId()
		if _, err := tx.Exec(`
			INSERT INTO dca_bot_configs (bot_id, amount_usd, interval_hours, next_buy_at, total_invested, total_quantity, orders_placed, legacy_dca_bot_id)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
			botID, d.AmountUSD, d.IntervalHours, d.NextBuyAt, d.TotalInvested, d.TotalQuantity, d.OrdersPlaced, d.ID); err != nil {
			return fmt.Errorf("dca_bot_configs (dca_bots.id=%d): %w", d.ID, err)
		}
		if credID != nil {
			t.Auto++
			continue
		}
		if err := addReview(tx, "dca_bots", d.ID, "bots", botID, d.UserID, d.Exchange, cands, reviewReason(cands)); err != nil {
			return err
		}
		t.Review++
	}
	return nil
}

// transactions: таблицю ніхто не пише (insertTransaction у sync_repository
// ніде не викликається), лише читає формула avg_buy_price. Біржі в рядку
// немає, тож однозначно ні credential_id, ні market_id не визначити:
// кожен рядок (якщо є) іде на ручний розгляд з усіма ключами юзера.
func reportTransactions(tx *sqlx.Tx, r *resolver, _ map[string]int64, st *Stats) error {
	t := st.table("transactions", "trades")
	type row struct {
		ID     int64 `db:"id"`
		UserID int64 `db:"user_id"`
	}
	var rows []row
	if err := tx.Select(&rows, `
		SELECT t.id, t.user_id FROM transactions t
		LEFT JOIN _migration_manual_review r ON r.source_table = 'transactions' AND r.source_id = t.id
		WHERE r.id IS NULL ORDER BY t.id`); err != nil {
		return fmt.Errorf("transactions: %w", err)
	}
	for _, x := range rows {
		var cands []int64
		for k, ids := range r.byKey {
			if k.userID == x.UserID {
				cands = append(cands, ids...)
			}
		}
		sort.Slice(cands, func(i, j int) bool { return cands[i] < cands[j] })
		if err := addReview(tx, "transactions", x.ID, "trades", 0, x.UserID, "", cands,
			"transactions row has no exchange; decide whether to import as trade or drop"); err != nil {
			return err
		}
		t.Review++
	}
	t.Note = "never written by code; rows (if any) need a human decision"
	return nil
}
