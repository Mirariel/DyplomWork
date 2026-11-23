package services

import (
	"time"

	"github.com/jmoiron/sqlx"
	"github.com/okochadmytro/tradetracker/internal/models"
)

// syncRepository — всі DB-операції потрібні для синку.
// Окремий тип щоб не змішувати з SyncService логікою.
//
// Схема v4: кожна операція прив'язана до конкретного біржового акаунту
// (credential_id), а не до пари (user_id, exchange) — два ключі однієї
// біржі більше не перезаписують і не видаляють дані один одного.
type syncRepository struct {
	db *sqlx.DB
}

func newSyncRepository(db *sqlx.DB) *syncRepository {
	return &syncRepository{db: db}
}

// --- Assets / markets ---

// getOrCreateAsset повертає asset_id, створюючи запис якщо його немає.
func (r *syncRepository) getOrCreateAsset(symbol string) (int64, error) {
	return models.GetOrCreateAsset(r.db, symbol)
}

// getOrCreateMarket повертає market_id для (exchange, symbol, spot|futures).
func (r *syncRepository) getOrCreateMarket(exchange, symbol, marketType string) (int64, error) {
	return models.GetOrCreateMarket(r.db, exchange, symbol, marketType)
}

// --- Balances ---

// upsertBalance — upsert балансу акаунту. Біржі віддають загальну кількість
// (free + locked), тому вона пишеться в free (як колишнє quantity).
func (r *syncRepository) upsertBalance(credentialID, assetID int64, qty float64) error {
	_, err := r.db.Exec(`
		INSERT INTO balances (credential_id, asset_id, free, updated_at)
		VALUES (?, ?, ?, NOW())
		ON DUPLICATE KEY UPDATE free = VALUES(free), updated_at = NOW()
	`, credentialID, assetID, qty)
	return err
}

// deleteStaleBalances — видаляє баланси акаунту, які не оновились під час поточного синку.
func (r *syncRepository) deleteStaleBalances(credentialID int64, syncStart time.Time) error {
	_, err := r.db.Exec(
		"DELETE FROM balances WHERE credential_id = ? AND updated_at < ?",
		credentialID, syncStart,
	)
	return err
}

// --- Positions ---

// upsertPosition — upsert відкритої позиції (UNIQUE open_dedup_key =
// credential_id-market_id-side серед status='open').
func (r *syncRepository) upsertPosition(p positionRow) error {
	_, err := r.db.NamedExec(`
		INSERT INTO positions
			(credential_id, market_id, side, margin_mode, entry_price, mark_price, quantity,
			 unrealized_pnl, leverage, liq_price, margin, notional_usd, status, updated_at)
		VALUES
			(:credential_id, :market_id, :side, :margin_mode, :entry_price, :mark_price, :quantity,
			 :unrealized_pnl, :leverage, :liq_price, :margin, :notional_usd, 'open', NOW())
		ON DUPLICATE KEY UPDATE
			margin_mode    = VALUES(margin_mode),
			entry_price    = VALUES(entry_price),
			mark_price     = VALUES(mark_price),
			quantity       = VALUES(quantity),
			unrealized_pnl = VALUES(unrealized_pnl),
			leverage       = VALUES(leverage),
			liq_price      = VALUES(liq_price),
			margin         = VALUES(margin),
			notional_usd   = VALUES(notional_usd),
			updated_at     = NOW()
	`, p)
	return err
}

// transferMarginToHistory — переносить маржу з відкритої позиції, що
// закривається (не оновилась під час синку), у найновіший закритий запис того
// ж акаунту/ринку/сторони, якщо в ньому margin = 0 (біржа не віддала плече).
//
// P-SYNC-MARGIN: у v3 SQL був некоректний (WHERE перед SET → 1064), помилку
// ігнорували, і маржа ніколи не переносилась. Derived table `last` з GROUP BY
// MySQL матеріалізує, тож self-join на positions не дає помилки 1093.
func (r *syncRepository) transferMarginToHistory(credentialID int64, syncStart time.Time) error {
	_, err := r.db.Exec(`
		UPDATE positions ph
		JOIN positions op
		  ON op.credential_id = ph.credential_id AND op.market_id = ph.market_id
		 AND op.side = ph.side AND op.status = 'open'
		JOIN (
			SELECT credential_id, market_id, side, MAX(closed_at) AS mc
			FROM positions
			WHERE status = 'closed' AND credential_id = ?
			GROUP BY credential_id, market_id, side
		) last
		  ON last.credential_id = ph.credential_id AND last.market_id = ph.market_id
		 AND last.side = ph.side AND last.mc = ph.closed_at
		SET ph.margin = op.margin
		WHERE ph.status = 'closed' AND ph.margin = 0 AND op.margin > 0
		  AND op.credential_id = ? AND op.updated_at < ?`,
		credentialID, credentialID, syncStart)
	return err
}

// deleteStalePositions — видаляє відкриті позиції акаунту, що не оновились під
// час синку (закриті на біржі). Історія (status='closed') не чіпається.
// Посилання smart_orders.position_id на них обнуляються (FK RESTRICT).
func (r *syncRepository) deleteStalePositions(credentialID int64, syncStart time.Time) error {
	if _, err := r.db.Exec(`
		UPDATE smart_orders so
		JOIN positions p ON p.id = so.position_id
		SET so.position_id = NULL
		WHERE p.credential_id = ? AND p.status = 'open' AND p.updated_at < ?`,
		credentialID, syncStart); err != nil {
		return err
	}
	_, err := r.db.Exec(
		"DELETE FROM positions WHERE credential_id = ? AND status = 'open' AND updated_at < ?",
		credentialID, syncStart,
	)
	return err
}

// transferCommentsToHistory — копіює коментарі із відкритих позицій (що закриваються)
// у відповідний найновіший закритий запис того ж акаунту/ринку/сторони.
func (r *syncRepository) transferCommentsToHistory(credentialID int64, syncStart time.Time) error {
	type stalePos struct {
		MarketID int64  `db:"market_id"`
		Side     string `db:"side"`
		Comment  string `db:"comment"`
	}
	var stale []stalePos
	err := r.db.Select(&stale, `
		SELECT market_id, side, comment
		FROM positions
		WHERE credential_id = ? AND status = 'open' AND updated_at < ?
		  AND comment IS NOT NULL AND comment != ''
	`, credentialID, syncStart)
	if err != nil || len(stale) == 0 {
		return err
	}

	for _, p := range stale {
		if _, err := r.db.Exec(`
			UPDATE positions
			SET comment = ?
			WHERE credential_id = ? AND market_id = ? AND side = ? AND status = 'closed'
			  AND (comment IS NULL OR comment = '')
			ORDER BY closed_at DESC
			LIMIT 1
		`, p.Comment, credentialID, p.MarketID, p.Side); err != nil {
			return err
		}
	}
	return nil
}

// --- History ---

// insertHistory — вставляє закриту угоду (status='closed'); при конфлікті
// (UNIQUE credential_id, market_id, closed_at, realized_pnl — як колишній
// uq_pos_hist) оновлює leverage/fee/margin.
// leverage = 0 — невідомий (OKX повернув 0/порожньо); не перезаписуємо реальне
// значення нулем. Якщо невідомий — намагається взяти з відкритої позиції.
func (r *syncRepository) insertHistory(h historyRow) error {
	if h.Leverage == 0 {
		// P-SYNC-LEV: плече беремо лише з відкритої позиції ТОГО Ж акаунту і
		// ринку (у v3 — будь-яка біржа користувача з тим самим символом).
		// Позиція тієї ж сторони — пріоритетна (hedge mode).
		var lev float64
		if err := r.db.Get(&lev, `
			SELECT leverage FROM positions
			WHERE credential_id = ? AND market_id = ? AND status = 'open'
			ORDER BY (side = ?) DESC
			LIMIT 1`,
			h.CredentialID, h.MarketID, h.Side); err == nil && lev != 0 && lev != 1 {
			h.Leverage = models.Leverage(lev)
		}
	}

	// Перерахувати маржу після патчу leverage (BUG 2 fix)
	if h.Margin == 0 && h.Leverage > 0 {
		h.Margin = h.MaxSize / float64(h.Leverage)
	}

	_, err := r.db.NamedExec(`
		INSERT INTO positions
			(credential_id, market_id, side, leverage, margin_mode,
			 entry_price, exit_price, quantity, realized_pnl,
			 fee, notional_usd, margin, opened_at, closed_at, status)
		VALUES
			(:credential_id, :market_id, :side, :leverage, :margin_mode,
			 :entry_price, :exit_price, :quantity, :realized_pnl,
			 :fee, :notional_usd, :margin, :opened_at, :closed_at, 'closed')
		ON DUPLICATE KEY UPDATE
			leverage     = IF(VALUES(leverage) != 0, VALUES(leverage), leverage),
			margin_mode  = VALUES(margin_mode),
			fee          = IF(VALUES(fee) > 0,      VALUES(fee),      fee),
			margin       = IF(VALUES(margin) > 0,   VALUES(margin),   margin),
			opened_at    = IF(opened_at IS NULL AND VALUES(opened_at) IS NOT NULL, VALUES(opened_at), opened_at),
			notional_usd = VALUES(notional_usd)
	`, h)
	return err
}

// --- Average buy price ---

// updateAverageBuyPrices — перераховує avg_buy_price для всіх балансів
// користувача на основі спот-купівель у trades (раніше: spot_trades +
// transactions; transactions ніколи не заповнювалась кодом).
// Як і в v3, середня рахується по ВСІХ акаунтах/біржах користувача для
// символу. Тільки якщо manually_set = 0.
func (r *syncRepository) updateAverageBuyPrices(userID int64) error {
	_, err := r.db.Exec(`
		UPDATE balances b
		JOIN api_credentials c ON c.id = b.credential_id
		JOIN assets a          ON a.id = b.asset_id
		SET b.avg_buy_price = (
			SELECT SUM(t.executed_qty * t.execution_price) / NULLIF(SUM(t.executed_qty), 0)
			FROM trades t
			JOIN api_credentials tc ON tc.id = t.credential_id
			JOIN markets tm         ON tm.id = t.market_id
			WHERE tc.user_id = c.user_id
			  AND tm.symbol = a.symbol
			  AND tm.market_type = 'spot'
			  AND t.side = 'buy'
		)
		WHERE c.user_id = ?
		  AND b.manually_set = 0
		  AND EXISTS (
			SELECT 1 FROM trades t
			JOIN api_credentials tc ON tc.id = t.credential_id
			JOIN markets tm         ON tm.id = t.market_id
			WHERE tc.user_id = c.user_id AND tm.symbol = a.symbol
			  AND tm.market_type = 'spot' AND t.side = 'buy'
		  )
	`, userID)
	return err
}

// --- Credentials ---

func (r *syncRepository) updateSyncStatus(credID int64, syncErr *string) error {
	_, err := r.db.Exec(
		"UPDATE api_credentials SET last_sync_at = NOW(), last_sync_error = ? WHERE id = ?",
		syncErr, credID,
	)
	return err
}

// --- Row types ---

type positionRow struct {
	CredentialID  int64             `db:"credential_id"`
	MarketID      int64             `db:"market_id"`
	Side          string            `db:"side"`
	MarginMode    models.MarginMode `db:"margin_mode"`
	EntryPrice    float64           `db:"entry_price"`
	MarkPrice     float64           `db:"mark_price"`
	Quantity      float64           `db:"quantity"`
	UnrealizedPnl float64           `db:"unrealized_pnl"`
	Leverage      models.Leverage   `db:"leverage"`
	LiqPrice      float64           `db:"liq_price"`
	Margin        float64           `db:"margin"`
	NotionalUsd   float64           `db:"notional_usd"`
}

type historyRow struct {
	CredentialID int64             `db:"credential_id"`
	MarketID     int64             `db:"market_id"`
	Symbol       string            `db:"-"`
	Side         string            `db:"side"`
	Leverage     models.Leverage   `db:"leverage"`
	MarginMode   models.MarginMode `db:"margin_mode"`
	EntryPrice   float64           `db:"entry_price"`
	ExitPrice    float64           `db:"exit_price"`
	Quantity     float64           `db:"quantity"`
	RealizedPnl  float64           `db:"realized_pnl"`
	Fee          float64           `db:"fee"`
	MaxSize      float64           `db:"notional_usd"`
	Margin       float64           `db:"margin"`
	OpenedAt     *string           `db:"opened_at"`
	ClosedAt     string            `db:"closed_at"`
}

// oldestClosedMs — час найстарішої збереженої закритої угоди (Unix ms)
// акаунту (credential_id); 0 — угод ще немає.
func (r *syncRepository) oldestClosedMs(credentialID int64) (int64, error) {
	var ms *int64
	err := r.db.Get(&ms, `
		SELECT CAST(UNIX_TIMESTAMP(MIN(closed_at)) * 1000 AS SIGNED)
		FROM positions WHERE credential_id = ? AND status = 'closed' AND closed_at IS NOT NULL`,
		credentialID)
	if err != nil || ms == nil {
		return 0, err
	}
	return *ms, nil
}
