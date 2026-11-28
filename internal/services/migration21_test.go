package services

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/golang-migrate/migrate/v4"
	"github.com/jmoiron/sqlx"
)

// migrateTestDB створює чисту БД syncTestDB, мігрує до version і повертає
// підключення та функцію, що доводить міграції до останньої версії.
func migrateTestDB(t *testing.T, version uint) (*sqlx.DB, func()) {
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
	t.Cleanup(func() { m.Close() })
	if err := m.Migrate(version); err != nil {
		t.Fatalf("migrate %d: %v", version, err)
	}
	db, err := sqlx.Connect("mysql", dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return db, func() {
		if err := m.Up(); err != nil && err != migrate.ErrNoChange {
			t.Fatalf("migrate up: %v", err)
		}
	}
}

func TestMigration21_MergeOKXDelistedMarkets(t *testing.T) {
	db, up := migrateTestDB(t, 20)
	repo := newSyncRepository(db)

	user := mustExec(t, db, `INSERT INTO users (username, email, password) VALUES ('u','u@t','x')`)
	cred := mustExec(t, db, `INSERT INTO api_credentials (user_id, exchange, label, api_key_hint, api_key_encrypted, api_secret_encrypted) VALUES (?, 'okx', '', '', 'e', 'e')`, user)
	oldM, err := repo.getOrCreateMarket("okx", "GRAM-USDT-SWAP-OFF20260616-2", "futures")
	if err != nil {
		t.Fatal(err)
	}
	baseM, err := repo.getOrCreateMarket("okx", "GRAM", "futures")
	if err != nil {
		t.Fatal(err)
	}
	// Та сама угода під обома ринками (дубль) + унікальна лише під старим
	ins := `INSERT INTO positions (credential_id, market_id, side, status, realized_pnl, closed_at, comment) VALUES (?, ?, 'LONG', 'closed', ?, ?, ?)`
	mustExec(t, db, ins, cred, baseM, 5, "2026-06-01 10:00:00", nil)
	mustExec(t, db, ins, cred, oldM, 5, "2026-06-01 10:00:00", "note")
	mustExec(t, db, ins, cred, oldM, -2, "2026-06-02 10:00:00", nil)
	mustExec(t, db, `INSERT INTO trades (credential_id, market_id, side, execution_price, executed_qty, executed_at) VALUES (?, ?, 'buy', 1, 1, '2026-06-01 09:00:00')`, cred, oldM)

	up()

	var n int
	_ = db.Get(&n, `SELECT COUNT(*) FROM markets WHERE symbol LIKE '%-OFF%'`)
	if n != 0 {
		t.Errorf("delisted markets left: %d", n)
	}
	_ = db.Get(&n, `SELECT COUNT(*) FROM positions WHERE market_id = ?`, baseM)
	if n != 2 {
		t.Errorf("positions under GRAM = %d, want 2 (duplicate dropped, unique moved)", n)
	}
	var comment string
	_ = db.Get(&comment, `SELECT COALESCE(comment,'') FROM positions WHERE market_id = ? AND realized_pnl = 5`, baseM)
	if comment != "note" {
		t.Errorf("comment of duplicate not kept: %q", comment)
	}
	_ = db.Get(&n, `SELECT COUNT(*) FROM trades WHERE market_id = ?`, baseM)
	if n != 1 {
		t.Errorf("trades under GRAM = %d, want 1", n)
	}
}

// 000022: довільні старі статуси зводяться до ENUM, ALTER не падає.
func TestMigration22_OrdersStatusEnum(t *testing.T) {
	db, up := migrateTestDB(t, 21)
	user := mustExec(t, db, `INSERT INTO users (username, email, password) VALUES ('u','u@t','x')`)
	cred := mustExec(t, db, `INSERT INTO api_credentials (user_id, exchange, label, api_key_hint, api_key_encrypted, api_secret_encrypted) VALUES (?, 'okx', '', '', 'e', 'e')`, user)
	for _, s := range []string{"new", "FILLED", "canceled", "partially_filled", "live", "", "weird"} {
		mustExec(t, db, `INSERT INTO orders (credential_id, side, type, quantity, status) VALUES (?, 'buy', 'market', 1, ?)`, cred, s)
	}

	up()

	rows := map[string]int{}
	var list []struct {
		Status string `db:"status"`
		Msg    string `db:"msg"`
	}
	if err := db.Select(&list, `SELECT status, COALESCE(error_message,'') AS msg FROM orders`); err != nil {
		t.Fatal(err)
	}
	for _, r := range list {
		rows[r.Status]++
		if r.Status == "rejected" && r.Msg != "unknown status: weird" {
			t.Errorf("rejected row message %q", r.Msg)
		}
	}
	want := map[string]int{"new": 3, "filled": 1, "cancelled": 1, "partial": 1, "rejected": 1}
	for k, v := range want {
		if rows[k] != v {
			t.Errorf("status %s: %d, want %d (all: %v)", k, rows[k], v, rows)
		}
	}
	if _, err := db.Exec(`UPDATE orders SET status = 'bogus' LIMIT 1`); err == nil {
		t.Error("ENUM must reject unknown status")
	}
}
