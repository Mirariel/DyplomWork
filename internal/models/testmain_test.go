package models_test

import (
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	_ "github.com/go-sql-driver/mysql"
	"github.com/golang-migrate/migrate/v4"
	_ "github.com/golang-migrate/migrate/v4/database/mysql"
	_ "github.com/golang-migrate/migrate/v4/source/file"
	"github.com/jmoiron/sqlx"
	"github.com/okochadmytro/tradetracker/internal/models"
)

// testDB — shared connection used by all integration tests in this package.
var testDB *sqlx.DB

func TestMain(m *testing.M) {
	dsn := os.Getenv("TEST_DB_DSN")
	if dsn == "" {
		dsn = "root:@tcp(127.0.0.1:3306)/tradetracker_test?parseTime=true&charset=utf8mb4&collation=utf8mb4_unicode_ci"
	}

	// Create the test database if it does not exist yet.
	if err := ensureDatabase(dsn); err != nil {
		fmt.Fprintf(os.Stderr, "ensure test DB: %v\n", err)
		os.Exit(1)
	}

	db, err := sqlx.Connect("mysql", dsn)
	if err != nil {
		fmt.Fprintf(os.Stderr, "connect test DB: %v\n", err)
		os.Exit(1)
	}
	testDB = db

	if err := applyMigrations(dsn); err != nil {
		fmt.Fprintf(os.Stderr, "migrate: %v\n", err)
		os.Exit(1)
	}

	code := m.Run()
	_ = db.Close()
	os.Exit(code)
}

// ensureDatabase creates tradetracker_test if it doesn't exist.
func ensureDatabase(dsn string) error {
	// Connect without a database name.
	adminDSN := "root:@tcp(127.0.0.1:3306)/?parseTime=true&charset=utf8mb4"
	if v := os.Getenv("TEST_ADMIN_DSN"); v != "" {
		adminDSN = v
	}

	db, err := sql.Open("mysql", adminDSN)
	if err != nil {
		return err
	}
	defer db.Close()

	_, err = db.Exec("CREATE DATABASE IF NOT EXISTS tradetracker_test CHARACTER SET utf8mb4 COLLATE utf8mb4_unicode_ci")
	return err
}

// applyMigrations runs all pending UP migrations on the test database.
func applyMigrations(dsn string) error {
	wd, err := os.Getwd() // internal/models/
	if err != nil {
		return err
	}
	// Go up two levels to reach project root, then into migrations/.
	migDir := filepath.ToSlash(filepath.Join(wd, "..", "..", "migrations"))
	sourceURL := "file://" + migDir

	// golang-migrate MySQL URL uses tcp() notation.
	dbURL := "mysql://" + dsn

	mig, err := migrate.New(sourceURL, dbURL)
	if err != nil {
		return fmt.Errorf("migrate.New: %w", err)
	}
	defer mig.Close()

	// Схема v4. Тестова БД порожня, тож Go-backfill (datamigrate) між
	// 000019 і 000020 тут нічого не робить — його покриває
	// internal/datamigrate/datamigrate_test.go.
	if err := mig.Up(); err != nil && err != migrate.ErrNoChange {
		return fmt.Errorf("migrate up: %w", err)
	}
	return nil
}

// truncateAll removes all test data while respecting FK order.
// Call at the start of each test function to guarantee a clean slate.
func truncateAll(t *testing.T) {
	t.Helper()
	_, err := testDB.Exec("SET FOREIGN_KEY_CHECKS = 0")
	if err != nil {
		t.Fatalf("disable FK checks: %v", err)
	}
	tables := []string{
		"bot_grids", "grid_bot_configs", "dca_bot_configs",
		"smart_orders", "trades", "orders", "bots",
		"positions", "balances",
		"portfolio_snapshots",
		"credential_group_members", "credential_groups",
		"api_credentials",
		"markets",
		"_migration_manual_review",
		"users",
	}
	for _, tbl := range tables {
		if _, err := testDB.Exec("DELETE FROM " + tbl); err != nil {
			t.Fatalf("truncate %s: %v", tbl, err)
		}
	}
	_, _ = testDB.Exec("SET FOREIGN_KEY_CHECKS = 1")
}

// createTestUser inserts a user and returns it.
func createTestUser(t *testing.T, suffix string) *models.User {
	t.Helper()
	repo := models.NewUserRepository(testDB)
	u, err := repo.Create("user_"+suffix, "user_"+suffix+"@test.com", "password123")
	if err != nil {
		t.Fatalf("createTestUser: %v", err)
	}
	return u
}

// credentialFor повертає id API-ключа користувача на біржі, створюючи його
// за потреби (один ключ на (user, exchange) — "одноакаунтний" сценарій).
// Схема v4: вся торгова активність прив'язана до credential_id.
func credentialFor(t *testing.T, userID int64, exchange string) *int64 {
	t.Helper()
	var id int64
	err := testDB.Get(&id, `SELECT id FROM api_credentials WHERE user_id = ? AND exchange = ? ORDER BY id LIMIT 1`, userID, exchange)
	if err == nil {
		return &id
	}
	id = createTestCredential(t, userID, exchange, "")
	return &id
}

// createTestCredential завжди створює НОВИЙ ключ (для multi-account тестів).
func createTestCredential(t *testing.T, userID int64, exchange, label string) int64 {
	t.Helper()
	repo := models.NewPortfolioRepository(testDB)
	c := &models.ApiCredential{
		UserID: userID, Exchange: exchange, Label: label,
		ApiKeyHint: "test••••", ApiKeyEncrypted: "enc", ApiSecretEncrypted: "enc", IsActive: true,
	}
	if err := repo.UpsertCredential(c); err != nil {
		t.Fatalf("createTestCredential: %v", err)
	}
	return c.ID
}
