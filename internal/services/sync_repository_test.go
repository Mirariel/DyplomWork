package services

import (
	"database/sql"
	"os"
	"path/filepath"
	"testing"
	"time"

	_ "github.com/go-sql-driver/mysql"
	"github.com/golang-migrate/migrate/v4"
	_ "github.com/golang-migrate/migrate/v4/database/mysql"
	_ "github.com/golang-migrate/migrate/v4/source/file"
	"github.com/jmoiron/sqlx"
	"github.com/okochadmytro/tradetracker/internal/models"
)

// Smoke-тест синк-репозиторію на схемі v4 (інтеграційний, потрібна MySQL:
// TEST_ADMIN_DSN, як у internal/datamigrate). Головний сценарій
// рефакторингу: ДВА ключі однієї біржі в одного користувача.

const syncTestDB = "tradetracker_sync_test"

func syncTestDSN(t *testing.T) (admin *sql.DB, dsn string) {
	t.Helper()
	a := os.Getenv("TEST_ADMIN_DSN")
	if a == "" {
		a = "root:@tcp(127.0.0.1:3306)/?parseTime=true&charset=utf8mb4"
	}
	db, err := sql.Open("mysql", a)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Ping(); err != nil {
		t.Skipf("MySQL unavailable (%v) — set TEST_ADMIN_DSN", err)
	}
	// "user:pass@tcp(h:p)/?params" → "user:pass@tcp(h:p)/<db>?params&multiStatements=true"
	i := len(a)
	for k := 0; k+1 < len(a); k++ {
		if a[k] == ')' && a[k+1] == '/' {
			i = k + 2
			break
		}
	}
	rest := a[i:]
	params := "?multiStatements=true"
	if len(rest) > 0 && rest[0] == '?' {
		params = rest + "&multiStatements=true"
	}
	return db, a[:i] + syncTestDB + params
}

func newSyncTestRepo(t *testing.T) (*syncRepository, *sqlx.DB) {
	t.Helper()
	admin, dsn := syncTestDSN(t)
	for _, q := range []string{"DROP DATABASE IF EXISTS " + syncTestDB, "CREATE DATABASE " + syncTestDB + " CHARACTER SET utf8mb4 COLLATE utf8mb4_unicode_ci"} {
		if _, err := admin.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() { _, _ = admin.Exec("DROP DATABASE IF EXISTS " + syncTestDB); admin.Close() })

	wd, _ := os.Getwd()
	m, err := migrate.New("file://"+filepath.ToSlash(filepath.Join(wd, "..", "..", "migrations")), "mysql://"+dsn)
	if err != nil {
		t.Fatal(err)
	}
	if err := m.Up(); err != nil && err != migrate.ErrNoChange {
		t.Fatalf("migrate up: %v", err)
	}
	m.Close()

	db, err := sqlx.Connect("mysql", dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return newSyncRepository(db), db
}

func mustExec(t *testing.T, db *sqlx.DB, q string, args ...interface{}) int64 {
	t.Helper()
	res, err := db.Exec(q, args...)
	if err != nil {
		t.Fatalf("%s: %v", q, err)
	}
	id, _ := res.LastInsertId()
	return id
}

func TestSyncRepository_TwoKeysSameExchange(t *testing.T) {
	repo, db := newSyncTestRepo(t)

	user := mustExec(t, db, `INSERT INTO users (username, email, password) VALUES ('u','u@t','x')`)
	credA := mustExec(t, db, `INSERT INTO api_credentials (user_id, exchange, label, api_key_hint, api_key_encrypted, api_secret_encrypted) VALUES (?, 'binance', 'main', '', 'e', 'e')`, user)
	credB := mustExec(t, db, `INSERT INTO api_credentials (user_id, exchange, label, api_key_hint, api_key_encrypted, api_secret_encrypted) VALUES (?, 'binance', 'hedge', '', 'e', 'e')`, user)

	btc, err := repo.getOrCreateAsset("BTC")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := repo.getOrCreateMarket("binance", "BTC", "spot"); err != nil {
		t.Fatal(err)
	}
	fut, err := repo.getOrCreateMarket("binance", "BTC", "futures")
	if err != nil {
		t.Fatal(err)
	}
	// довгий символ делістингованого інструменту OKX (28 симв.) — регресія v4:
	// assets.symbol був VARCHAR(20), INSERT IGNORE обрізав символ і угода губилась
	if _, err := repo.getOrCreateMarket("okx", "GRAM-USDT-SWAP-OFF20260616-2", "futures"); err != nil {
		t.Fatalf("long symbol market: %v", err)
	}

	// Обидва акаунти мають BTC — у v3 це був ОДИН рядок user_portfolios
	if err := repo.upsertBalance(credA, btc, 1.0); err != nil {
		t.Fatal(err)
	}
	if err := repo.upsertBalance(credB, btc, 2.0); err != nil {
		t.Fatal(err)
	}
	// LONG BTC на обох акаунтах — у v3 конфліктували по (user, symbol, side, exchange)
	for _, c := range []int64{credA, credB} {
		if err := repo.upsertPosition(positionRow{CredentialID: c, MarketID: fut, Side: "LONG",
			MarginMode: models.MarginCross, EntryPrice: 100, Quantity: 1, Leverage: 10}); err != nil {
			t.Fatal(err)
		}
	}

	var n int
	_ = db.Get(&n, `SELECT COUNT(*) FROM balances`)
	if n != 2 {
		t.Errorf("balances = %d, want 2 (one per account)", n)
	}
	_ = db.Get(&n, `SELECT COUNT(*) FROM positions WHERE status='open'`)
	if n != 2 {
		t.Errorf("open positions = %d, want 2 (one per account)", n)
	}

	// Повторний upsert того ж акаунту — оновлення, не новий рядок (open_dedup_key)
	if err := repo.upsertPosition(positionRow{CredentialID: credA, MarketID: fut, Side: "LONG",
		MarginMode: models.MarginIsolated, EntryPrice: 101, Quantity: 3, Leverage: 5}); err != nil {
		t.Fatal(err)
	}
	_ = db.Get(&n, `SELECT COUNT(*) FROM positions WHERE status='open'`)
	if n != 2 {
		t.Errorf("open positions after re-upsert = %d, want 2", n)
	}

	// Stale cleanup акаунту B не чіпає акаунт A (у v3 — DELETE по user+exchange)
	time.Sleep(1100 * time.Millisecond) // TIMESTAMP має секундну точність
	syncStart := time.Now()
	if err := repo.upsertBalance(credA, btc, 1.5); err != nil {
		t.Fatal(err)
	}
	if err := repo.deleteStaleBalances(credB, syncStart); err != nil {
		t.Fatal(err)
	}
	if err := repo.deleteStalePositions(credB, syncStart); err != nil {
		t.Fatal(err)
	}
	var free float64
	if err := db.Get(&free, `SELECT free FROM balances WHERE credential_id = ?`, credA); err != nil || free != 1.5 {
		t.Errorf("account A balance = %v (err %v), want 1.5", free, err)
	}
	_ = db.Get(&n, `SELECT COUNT(*) FROM balances WHERE credential_id = ?`, credB)
	if n != 0 {
		t.Errorf("account B stale balance not removed")
	}
	_ = db.Get(&n, `SELECT COUNT(*) FROM positions WHERE credential_id = ? AND status='open'`, credA)
	if n != 1 {
		t.Errorf("account A position removed by B's cleanup")
	}

	// Закрита угода: ідемпотентна вставка; leverage=0 не перетирає відоме.
	// Символ ETH — без відкритої позиції, щоб не спрацював "патч" плеча.
	ethFut, err := repo.getOrCreateMarket("binance", "ETH", "futures")
	if err != nil {
		t.Fatal(err)
	}
	h := historyRow{CredentialID: credA, MarketID: ethFut, Symbol: "ETH", Side: "LONG", Leverage: 10,
		MarginMode: models.MarginCross, EntryPrice: 100, ExitPrice: 110, Quantity: 1, RealizedPnl: 10,
		MaxSize: 100, ClosedAt: "2026-10-01 10:00:00"}
	if err := repo.insertHistory(h); err != nil {
		t.Fatal(err)
	}
	h.Leverage = 0
	h.Fee = 0.5
	if err := repo.insertHistory(h); err != nil {
		t.Fatal(err)
	}
	var lev, fee, margin float64
	_ = db.QueryRow(`SELECT leverage, fee, margin FROM positions WHERE status='closed' AND market_id=?`, ethFut).Scan(&lev, &fee, &margin)
	_ = db.Get(&n, `SELECT COUNT(*) FROM positions WHERE status='closed'`)
	if n != 1 || lev != 10 || fee != 0.5 || margin != 10 {
		t.Errorf("closed: count=%d lev=%v fee=%v margin=%v, want 1/10/0.5/10", n, lev, fee, margin)
	}

	// Невідоме плече (0) береться з відкритої позиції того ж акаунту і ринку
	// (BTC на акаунті A — 5x).
	hb := historyRow{CredentialID: credA, MarketID: fut, Symbol: "BTC", Side: "LONG", Leverage: 0,
		MarginMode: models.MarginCross, EntryPrice: 100, ExitPrice: 90, Quantity: 1, RealizedPnl: -10,
		MaxSize: 100, ClosedAt: "2026-10-02 10:00:00"}
	if err := repo.insertHistory(hb); err != nil {
		t.Fatal(err)
	}
	_ = db.QueryRow(`SELECT leverage, margin FROM positions WHERE status='closed' AND market_id=?`, fut).Scan(&lev, &margin)
	if lev != 5 || margin != 20 {
		t.Errorf("leverage patch from open position: lev=%v margin=%v, want 5/20", lev, margin)
	}

	// Завантажена історія НІКОЛИ не видаляється синком: навіть коли біржа
	// перестала її віддавати (OKX тримає positions-history обмежений час),
	// stale-cleanup чіпає лише status='open'.
	var closedBefore, closedAfter int
	_ = db.Get(&closedBefore, `SELECT COUNT(*) FROM positions WHERE credential_id = ? AND status = 'closed'`, credA)
	if err := repo.deleteStalePositions(credA, time.Now().Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	_ = db.Get(&closedAfter, `SELECT COUNT(*) FROM positions WHERE credential_id = ? AND status = 'closed'`, credA)
	if closedBefore == 0 || closedAfter != closedBefore {
		t.Errorf("closed history %d -> %d after stale cleanup; must be kept", closedBefore, closedAfter)
	}
	// відновлюємо відкриту позицію A для перевірки переносу коментаря нижче
	if err := repo.upsertPosition(positionRow{CredentialID: credA, MarketID: fut, Side: "LONG",
		MarginMode: models.MarginCross, EntryPrice: 100, Quantity: 1, Leverage: 10}); err != nil {
		t.Fatal(err)
	}

	// Коментар відкритої позиції, що закривається, переходить у історію
	mustExec(t, db, `UPDATE positions SET comment='keep' WHERE credential_id=? AND status='open'`, credA)
	time.Sleep(1100 * time.Millisecond)
	if err := repo.transferCommentsToHistory(credA, time.Now()); err != nil {
		t.Fatal(err)
	}
	var comment sql.NullString
	_ = db.Get(&comment, `SELECT comment FROM positions WHERE status='closed' AND market_id=?`, fut)
	if comment.String != "keep" {
		t.Errorf("comment transfer: got %q", comment.String)
	}

	if err := repo.updateSyncStatus(credA, nil); err != nil {
		t.Fatal(err)
	}
}

// P-SYNC-LEV: невідоме плече закритої угоди береться лише з відкритої позиції
// того ж акаунту і ринку, а не з будь-якої біржі користувача з тим символом.
// P-SYNC-MARGIN: маржа відкритої позиції, що закрилась, переходить у
// найновіший закритий запис з margin = 0 (у v3 SQL падав з 1064).
func TestSyncRepository_LeverageAndMarginTransfer(t *testing.T) {
	repo, db := newSyncTestRepo(t)

	user := mustExec(t, db, `INSERT INTO users (username, email, password) VALUES ('u','u@t','x')`)
	bin := mustExec(t, db, `INSERT INTO api_credentials (user_id, exchange, label, api_key_hint, api_key_encrypted, api_secret_encrypted) VALUES (?, 'binance', 'b', '', 'e', 'e')`, user)
	okx := mustExec(t, db, `INSERT INTO api_credentials (user_id, exchange, label, api_key_hint, api_key_encrypted, api_secret_encrypted) VALUES (?, 'okx', 'o', '', 'e', 'e')`, user)

	binFut, err := repo.getOrCreateMarket("binance", "BTC", "futures")
	if err != nil {
		t.Fatal(err)
	}
	okxFut, err := repo.getOrCreateMarket("okx", "BTC", "futures")
	if err != nil {
		t.Fatal(err)
	}

	// Відкрита BTC 20x на Binance — не має впливати на закриту угоду OKX
	if err := repo.upsertPosition(positionRow{CredentialID: bin, MarketID: binFut, Side: "LONG",
		MarginMode: models.MarginCross, EntryPrice: 100, Quantity: 1, Leverage: 20, Margin: 5}); err != nil {
		t.Fatal(err)
	}
	h := historyRow{CredentialID: okx, MarketID: okxFut, Symbol: "BTC", Side: "LONG", Leverage: 0,
		MarginMode: models.MarginCross, EntryPrice: 100, ExitPrice: 110, Quantity: 1, RealizedPnl: 10,
		MaxSize: 100, ClosedAt: "2026-10-01 10:00:00"}
	if err := repo.insertHistory(h); err != nil {
		t.Fatal(err)
	}
	var lev, margin float64
	_ = db.QueryRow(`SELECT leverage, margin FROM positions WHERE status='closed' AND credential_id=?`, okx).Scan(&lev, &margin)
	if lev != 0 || margin != 0 {
		t.Errorf("OKX closed trade took leverage from Binance: lev=%v margin=%v, want 0/0", lev, margin)
	}

	// Відкрита позиція OKX тієї ж сторони, маржа 25; дві закриті угоди з margin=0
	if err := repo.upsertPosition(positionRow{CredentialID: okx, MarketID: okxFut, Side: "LONG",
		MarginMode: models.MarginCross, EntryPrice: 100, Quantity: 1, Leverage: 1, Margin: 25}); err != nil {
		t.Fatal(err)
	}
	h.ClosedAt = "2026-10-05 10:00:00"
	h.RealizedPnl = 3
	if err := repo.insertHistory(h); err != nil {
		t.Fatal(err)
	}

	time.Sleep(1100 * time.Millisecond) // TIMESTAMP має секундну точність
	syncStart := time.Now()
	// Binance-позиція оновилась у цьому синку — її маржа не переноситься
	if err := repo.upsertPosition(positionRow{CredentialID: bin, MarketID: binFut, Side: "LONG",
		MarginMode: models.MarginCross, EntryPrice: 100, Quantity: 1, Leverage: 20, Margin: 5}); err != nil {
		t.Fatal(err)
	}
	if err := repo.transferMarginToHistory(okx, syncStart); err != nil {
		t.Fatalf("transferMarginToHistory: %v", err)
	}
	var latest, older float64
	_ = db.Get(&latest, `SELECT margin FROM positions WHERE status='closed' AND credential_id=? AND closed_at='2026-10-05 10:00:00'`, okx)
	_ = db.Get(&older, `SELECT margin FROM positions WHERE status='closed' AND credential_id=? AND closed_at='2026-10-01 10:00:00'`, okx)
	if latest != 25 || older != 0 {
		t.Errorf("margin transfer: latest=%v older=%v, want 25/0", latest, older)
	}

	// Повторний виклик не перетирає вже заповнену маржу
	mustExec(t, db, `UPDATE positions SET margin = 99 WHERE credential_id=? AND status='open'`, okx)
	mustExec(t, db, `UPDATE positions SET updated_at = updated_at - INTERVAL 1 HOUR WHERE credential_id=? AND status='open'`, okx)
	if err := repo.transferMarginToHistory(okx, syncStart); err != nil {
		t.Fatal(err)
	}
	_ = db.Get(&latest, `SELECT margin FROM positions WHERE status='closed' AND credential_id=? AND closed_at='2026-10-05 10:00:00'`, okx)
	if latest != 25 {
		t.Errorf("margin overwritten on repeat: %v, want 25", latest)
	}
}
