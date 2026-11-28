package datamigrate_test

import (
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	_ "github.com/go-sql-driver/mysql"
	"github.com/golang-migrate/migrate/v4"
	_ "github.com/golang-migrate/migrate/v4/database/mysql"
	_ "github.com/golang-migrate/migrate/v4/source/file"
	"github.com/jmoiron/sqlx"
	"github.com/okochadmytro/tradetracker/internal/datamigrate"
)

// Інтеграційний smoke-тест повного шляху v3 → v4 на синтетичних даних
// (cmd/migrate-data/testdata/legacy_seed.sql). Потрібна MySQL:
//   TEST_ADMIN_DSN (default root:@tcp(127.0.0.1:3306)/) — без імені БД.
// Тест створює і видаляє власну БД tradetracker_dm_test.

const testDBName = "tradetracker_dm_test"

func adminDSN() string {
	if v := os.Getenv("TEST_ADMIN_DSN"); v != "" {
		return v
	}
	return "root:@tcp(127.0.0.1:3306)/?parseTime=true&charset=utf8mb4"
}

// dsnFor підставляє ім'я БД у admin DSN ("user:pass@tcp(h:p)/?x" → ".../db?x").
func dsnFor(db string) string {
	a := adminDSN()
	i := strings.Index(a, ")/")
	rest := a[i+2:]
	params := ""
	if j := strings.Index(rest, "?"); j >= 0 {
		params = rest[j:]
	}
	if !strings.Contains(params, "multiStatements") {
		if params == "" {
			params = "?multiStatements=true"
		} else {
			params += "&multiStatements=true"
		}
	}
	return a[:i+2] + db + params
}

func projectRoot(t *testing.T) string {
	wd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	return filepath.Join(wd, "..", "..")
}

func setup(t *testing.T) (*sqlx.DB, *migrate.Migrate) {
	t.Helper()
	admin, err := sql.Open("mysql", adminDSN())
	if err != nil {
		t.Fatal(err)
	}
	if err := admin.Ping(); err != nil {
		t.Skipf("MySQL unavailable (%v) — set TEST_ADMIN_DSN", err)
	}
	for _, q := range []string{
		"DROP DATABASE IF EXISTS " + testDBName,
		"CREATE DATABASE " + testDBName + " CHARACTER SET utf8mb4 COLLATE utf8mb4_unicode_ci",
	} {
		if _, err := admin.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() {
		_, _ = admin.Exec("DROP DATABASE IF EXISTS " + testDBName)
		admin.Close()
	})

	root := projectRoot(t)
	m, err := migrate.New("file://"+filepath.ToSlash(filepath.Join(root, "migrations")), "mysql://"+dsnFor(testDBName))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { m.Close() })

	// Стара схема (v3) + легасі-дані
	if err := m.Migrate(17); err != nil {
		t.Fatalf("migrate 17: %v", err)
	}
	db, err := sqlx.Connect("mysql", dsnFor(testDBName))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	seed, err := os.ReadFile(filepath.Join(root, "cmd", "migrate-data", "testdata", "legacy_seed.sql"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(string(seed)); err != nil {
		t.Fatalf("seed: %v", err)
	}
	return db, m
}

func count(t *testing.T, db *sqlx.DB, q string, args ...interface{}) int {
	t.Helper()
	var n int
	if err := db.Get(&n, q, args...); err != nil {
		t.Fatalf("%s: %v", q, err)
	}
	return n
}

func TestBackfill_FullPathV3toV4(t *testing.T) {
	db, m := setup(t)

	// a + b(SQL)
	if err := m.Migrate(19); err != nil {
		t.Fatalf("migrate 19: %v", err)
	}
	// b(Go)
	st, err := datamigrate.Run(db)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	want := map[string][2]int{ // source → {auto, review}
		"user_portfolios":   {3, 2},
		"spot_trades":       {3, 1},
		"open_positions":    {2, 1},
		"position_history":  {4, 1}, // +1: довгий символ OKX (assets.symbol 30)
		"orders":            {3, 1},
		"smart_orders":      {2, 1},
		"bots(grid)":        {1, 1},
		"dca_bots":          {1, 1},
		"futures_positions": {0, 0},
	}
	for _, ts := range st.Tables {
		w, ok := want[ts.Source]
		if !ok {
			continue
		}
		if ts.Auto != w[0] || ts.Review != w[1] {
			t.Errorf("%s: auto=%d review=%d, want auto=%d review=%d", ts.Source, ts.Auto, ts.Review, w[0], w[1])
		}
	}
	if got := st.TotalReview(); got != 9 {
		t.Errorf("TotalReview = %d, want 9", got)
	}

	// c — constraints мають пройти на backfill'нутих даних
	if err := m.Up(); err != nil && err != migrate.ErrNoChange {
		t.Fatalf("migrate up (constraints): %v", err)
	}

	// multi-account: жоден рядок bob'а на binance (ключі 3 і 4) не отримав
	// "вгаданий" credential_id
	if n := count(t, db, `SELECT COUNT(*) FROM positions WHERE credential_id IN (3,4)`); n != 0 {
		t.Errorf("positions guessed for ambiguous binance keys: %d", n)
	}
	// ...а bybit (один ключ) — так
	if n := count(t, db, `SELECT COUNT(*) FROM positions WHERE credential_id = 5`); n != 1 {
		t.Errorf("bybit positions = %d, want 1", n)
	}
	// orders.credential_id=4, проставлений ще до v4, зберігається
	if n := count(t, db, `SELECT COUNT(*) FROM orders WHERE id = 4 AND credential_id = 4`); n != 1 {
		t.Error("pre-existing orders.credential_id was lost")
	}
	// довгий символ біржі (28 симв.) не обрізаний при backfill...
	if n := count(t, db, `SELECT COUNT(*) FROM assets WHERE symbol = 'GRAM-USDT-SWAP-OFF20260616-2'`); n != 1 {
		t.Errorf("long-symbol asset rows = %d, want 1", n)
	}
	// ...а угода делістингованого інструменту після 000021 — під базовим ринком GRAM
	if n := count(t, db, `SELECT COUNT(*) FROM positions p JOIN markets m ON m.id = p.market_id
		JOIN assets a ON a.id = m.base_asset_id
		WHERE m.symbol = 'GRAM' AND a.symbol = 'GRAM' AND m.symbol NOT LIKE '%-OFF%'`); n != 1 {
		t.Errorf("delisted-instrument history rows under GRAM = %d, want 1", n)
	}
	// leverage string → DECIMAL
	var lev float64
	if err := db.Get(&lev, `SELECT leverage FROM positions WHERE legacy_source='position_history' AND legacy_id=4`); err != nil || lev != 2.5 {
		t.Errorf("leverage 2.5x → %v (err %v)", lev, err)
	}
	// DCA-боти не перетерли grid-боти з тими самими id, bot_grids на місці
	if n := count(t, db, `SELECT COUNT(*) FROM bots WHERE bot_type='grid'`); n != 2 {
		t.Errorf("grid bots = %d, want 2", n)
	}
	if n := count(t, db, `SELECT COUNT(*) FROM bot_grids g JOIN bots b ON b.id=g.bot_id AND b.bot_type='grid'`); n != 3 {
		t.Errorf("bot_grids attached to grid bots = %d, want 3", n)
	}

	// Ідемпотентність
	st2, err := datamigrate.Run(db)
	if err != nil {
		t.Fatalf("second Run: %v", err)
	}
	for _, ts := range st2.Tables {
		if ts.Auto != 0 || ts.Review != 0 {
			t.Errorf("second run %s: auto=%d review=%d, want 0/0", ts.Source, ts.Auto, ts.Review)
		}
	}

	// Ручне рішення: позиція bob'а на binance → ключ 4
	if _, err := db.Exec(`UPDATE _migration_manual_review SET resolved_credential_id = 4
	                     WHERE source_table = 'open_positions'`); err != nil {
		t.Fatal(err)
	}
	n, err := datamigrate.ApplyResolved(db)
	if err != nil || n != 1 {
		t.Fatalf("ApplyResolved = %d, %v", n, err)
	}
	if c := count(t, db, `SELECT COUNT(*) FROM positions WHERE legacy_source='open_positions' AND legacy_id=2 AND credential_id=4`); c != 1 {
		t.Error("resolved credential not applied")
	}
	// Ключ чужого користувача відхиляється
	if _, err := db.Exec(`UPDATE _migration_manual_review SET resolved_credential_id = 1
	                     WHERE source_table = 'spot_trades'`); err != nil {
		t.Fatal(err)
	}
	if _, err := datamigrate.ApplyResolved(db); err == nil {
		t.Error("ApplyResolved accepted a credential of another user")
	}

	rows, err := datamigrate.Review(db)
	if err != nil {
		t.Fatal(err)
	}
	pending := 0
	for _, r := range rows {
		pending += r.Pending
	}
	if pending != 8 {
		t.Errorf("pending = %d, want 8", pending)
	}

	// down до v3 має відпрацювати
	if err := m.Migrate(17); err != nil {
		t.Fatalf("down to 17: %v", err)
	}
	if n := count(t, db, `SELECT COUNT(*) FROM information_schema.tables WHERE table_schema = ? AND table_name = 'external_api_credentials'`, testDBName); n != 1 {
		t.Error("external_api_credentials not restored by down")
	}
	fmt.Fprintln(os.Stderr, "v3 → v4 → v3 ok")
}
