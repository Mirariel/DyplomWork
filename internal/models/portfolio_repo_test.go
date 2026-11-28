package models_test

import (
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/okochadmytro/tradetracker/internal/models"
)

// Multi-account сценарій — головна причина рефакторингу v4: у користувача
// два ключі Binance; дані кожного акаунту мають жити окремо.

type multiAccount struct {
	user     *models.User
	binanceA int64
	binanceB int64
	okx      int64
}

func setupMultiAccount(t *testing.T, suffix string) multiAccount {
	t.Helper()
	truncateAll(t)
	u := createTestUser(t, suffix)
	return multiAccount{
		user:     u,
		binanceA: createTestCredential(t, u.ID, "binance", "main"),
		binanceB: createTestCredential(t, u.ID, "binance", "hedge"),
		okx:      createTestCredential(t, u.ID, "okx", ""),
	}
}

func exec(t *testing.T, q string, args ...interface{}) int64 {
	t.Helper()
	res, err := testDB.Exec(q, args...)
	if err != nil {
		t.Fatalf("%s: %v", q, err)
	}
	id, _ := res.LastInsertId()
	return id
}

func market(t *testing.T, exchange, symbol, typ string) int64 {
	t.Helper()
	id, err := models.GetOrCreateMarket(testDB, exchange, symbol, typ)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func TestPortfolio_BalancesPerAccount(t *testing.T) {
	ma := setupMultiAccount(t, "pb1")
	repo := models.NewPortfolioRepository(testDB)

	btc, _ := models.GetOrCreateAsset(testDB, "BTC")
	m := market(t, "binance", "BTC", "spot")
	exec(t, `UPDATE markets SET current_price = 50000 WHERE id = ?`, m)
	exec(t, `INSERT INTO balances (credential_id, asset_id, free) VALUES (?, ?, 1)`, ma.binanceA, btc)
	exec(t, `INSERT INTO balances (credential_id, asset_id, free, locked) VALUES (?, ?, 2, 0.5)`, ma.binanceB, btc)

	assets, err := repo.GetUserAssets(ma.user.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(assets) != 2 {
		t.Fatalf("assets = %d, want 2 (one row per binance account)", len(assets))
	}
	byCred := map[int64]models.BalanceView{}
	for _, a := range assets {
		byCred[a.CredentialID] = a
	}
	if b := byCred[ma.binanceB]; b.Quantity != 2.5 || b.CurrentPrice != 50000 || b.Exchange != "binance" || b.Symbol != "BTC" {
		t.Errorf("account B balance = %+v", b)
	}
	if b := byCred[ma.binanceA]; b.Quantity != 1 {
		t.Errorf("account A quantity = %v, want 1", b.Quantity)
	}
	// найдорожчий перший (ORDER BY quantity * price DESC)
	if assets[0].CredentialID != ma.binanceB {
		t.Errorf("sort order: first = cred %d, want %d", assets[0].CredentialID, ma.binanceB)
	}

	// UpdateAssetPrice — лише свій рядок
	if err := repo.UpdateAssetPrice(byCred[ma.binanceA].ID, ma.user.ID, 42000, true); err != nil {
		t.Fatal(err)
	}
	other := createTestUser(t, "pb1-other")
	_ = repo.UpdateAssetPrice(byCred[ma.binanceB].ID, other.ID, 1, true) // чужий user — без ефекту
	assets, _ = repo.GetUserAssets(ma.user.ID)
	for _, a := range assets {
		if a.CredentialID == ma.binanceA && (a.AvgBuyPrice != 42000 || !a.ManuallySet) {
			t.Errorf("A after UpdateAssetPrice = %+v", a)
		}
		if a.CredentialID == ma.binanceB && a.ManuallySet {
			t.Error("another user changed B's balance")
		}
	}
}

func TestPortfolio_PositionsAndHistoryPerAccount(t *testing.T) {
	ma := setupMultiAccount(t, "pp1")
	repo := models.NewPortfolioRepository(testDB)
	fut := market(t, "binance", "ETH", "futures")
	okxFut := market(t, "okx", "ETH", "futures")

	// Обидва binance-акаунти мають LONG ETH одночасно — у v3 це був один рядок
	exec(t, `INSERT INTO positions (credential_id, market_id, side, leverage, quantity, unrealized_pnl, notional_usd, status)
	          VALUES (?, ?, 'LONG', 10, 1, 5, 3000, 'open')`, ma.binanceA, fut)
	exec(t, `INSERT INTO positions (credential_id, market_id, side, leverage, quantity, unrealized_pnl, notional_usd, status)
	          VALUES (?, ?, 'LONG', 2.5, 2, 7, 6000, 'open')`, ma.binanceB, fut)
	// Другий open LONG на тому ж акаунті/ринку заборонений (open_dedup_key)
	if _, err := testDB.Exec(`INSERT INTO positions (credential_id, market_id, side, status) VALUES (?, ?, 'LONG', 'open')`,
		ma.binanceA, fut); err == nil {
		t.Error("expected UNIQUE violation for a second open LONG on the same account/market")
	}

	exec(t, `INSERT INTO positions (credential_id, market_id, side, leverage, realized_pnl, notional_usd, status, closed_at)
	          VALUES (?, ?, 'SHORT', 0, -3, 1000, 'closed', '2026-10-01 10:00:00')`, ma.binanceA, fut)
	exec(t, `INSERT INTO positions (credential_id, market_id, side, leverage, realized_pnl, status, closed_at)
	          VALUES (?, ?, 'LONG', 3, 9, 'closed', '2026-10-02 10:00:00')`, ma.okx, okxFut)

	open, err := repo.GetOpenPositions(ma.user.ID)
	if err != nil || len(open) != 2 {
		t.Fatalf("open = %d (%v), want 2", len(open), err)
	}
	for _, p := range open {
		if p.CredentialID == ma.binanceB {
			if p.PnL != 7 || p.TradeSize != 6000 || p.Symbol != "ETH" || p.Exchange != "binance" {
				t.Errorf("B position = %+v", p)
			}
			js, _ := json.Marshal(p)
			var m map[string]interface{}
			_ = json.Unmarshal(js, &m)
			if m["leverage"] != "2.5x" {
				t.Errorf(`JSON leverage = %v, want "2.5x" (HTTP contract)`, m["leverage"])
			}
		}
	}

	hist, err := repo.GetHistoryFiltered(ma.user.ID, 10, 0, "", "", "binance")
	if err != nil || len(hist) != 1 || hist[0].MaxSize != 1000 {
		t.Fatalf("binance history = %+v (%v)", hist, err)
	}
	js, _ := json.Marshal(hist[0])
	var m map[string]interface{}
	_ = json.Unmarshal(js, &m)
	if m["leverage"] != "0x" {
		t.Errorf(`unknown leverage JSON = %v, want "0x"`, m["leverage"])
	}
	if n, _ := repo.GetHistoryFilteredCount(ma.user.ID, "2026-10-02", "", ""); n != 1 {
		t.Errorf("history count from 2026-10-02 = %d, want 1", n)
	}
	if n, _ := repo.GetHistoryCount(ma.user.ID); n != 2 {
		t.Errorf("history count = %d, want 2", n)
	}

	// Коментар: open-ендпоінт не чіпає closed і навпаки
	c := "note"
	_ = repo.UpdateHistoryComment(open[0].ID, ma.user.ID, &c)
	open, _ = repo.GetOpenPositions(ma.user.ID)
	for _, p := range open {
		if p.Comment != nil {
			t.Error("UpdateHistoryComment modified an open position")
		}
	}
}

// Схема v4: api_credentials → історія з ON DELETE RESTRICT (у v3 ключ
// видалявся, а історія, прив'язана до user_id, лишалась "нічиєю").
// Тест явно перевіряє, що видалення ключа більше не стирає історію каскадом.
func TestPortfolio_DeleteCredential_RestrictKeepsHistory(t *testing.T) {
	ma := setupMultiAccount(t, "dc1")
	repo := models.NewPortfolioRepository(testDB)
	fut := market(t, "binance", "BTC", "futures")
	btc, _ := models.GetOrCreateAsset(testDB, "BTC")

	exec(t, `INSERT INTO balances (credential_id, asset_id, free) VALUES (?, ?, 1)`, ma.binanceA, btc)
	exec(t, `INSERT INTO positions (credential_id, market_id, side, status) VALUES (?, ?, 'LONG', 'open')`, ma.binanceA, fut)
	closedID := exec(t, `INSERT INTO positions (credential_id, market_id, side, realized_pnl, status, closed_at)
	                      VALUES (?, ?, 'LONG', 5, 'closed', '2026-10-01 00:00:00')`, ma.binanceA, fut)

	// Сирий DELETE заборонений FK RESTRICT
	if _, err := testDB.Exec(`DELETE FROM api_credentials WHERE id = ?`, ma.binanceA); err == nil {
		t.Fatal("expected FK RESTRICT error deleting a credential with history")
	}

	// Репозиторій: деактивує ключ, явно прибирає поточний стан, історія лишається
	if err := repo.DeleteCredential(ma.binanceA, ma.user.ID); err != nil {
		t.Fatalf("DeleteCredential: %v", err)
	}
	var active bool
	if err := testDB.Get(&active, `SELECT is_active FROM api_credentials WHERE id = ?`, ma.binanceA); err != nil || active {
		t.Errorf("credential should be kept and deactivated (active=%v, err=%v)", active, err)
	}
	var n int
	_ = testDB.Get(&n, `SELECT COUNT(*) FROM balances WHERE credential_id = ?`, ma.binanceA)
	if n != 0 {
		t.Error("balances of deleted credential not removed")
	}
	_ = testDB.Get(&n, `SELECT COUNT(*) FROM positions WHERE credential_id = ? AND status = 'open'`, ma.binanceA)
	if n != 0 {
		t.Error("open positions of deleted credential not removed")
	}
	_ = testDB.Get(&n, `SELECT COUNT(*) FROM positions WHERE id = ?`, closedID)
	if n != 1 {
		t.Error("history was deleted together with the credential")
	}
	creds, _ := repo.GetCredentials(ma.user.ID)
	for _, c := range creds {
		if c.ID == ma.binanceA {
			t.Error("deactivated credential still listed")
		}
	}

	// Ключ без історії видаляється фізично; інший акаунт тієї ж біржі не зачеплено
	if err := repo.DeleteCredential(ma.okx, ma.user.ID); err != nil {
		t.Fatal(err)
	}
	_ = testDB.Get(&n, `SELECT COUNT(*) FROM api_credentials WHERE id = ?`, ma.okx)
	if n != 0 {
		t.Error("credential without history should be hard-deleted")
	}
	_ = testDB.Get(&n, `SELECT COUNT(*) FROM api_credentials WHERE id = ? AND is_active = 1`, ma.binanceB)
	if n != 1 {
		t.Error("other binance account affected")
	}

	// Чужий користувач не може видалити ключ
	other := createTestUser(t, "dc1-other")
	_ = repo.DeleteCredential(ma.binanceB, other.ID)
	_ = testDB.Get(&n, `SELECT COUNT(*) FROM api_credentials WHERE id = ? AND is_active = 1`, ma.binanceB)
	if n != 1 {
		t.Error("credential deleted/deactivated by another user")
	}
}

func TestResolveCredentialID(t *testing.T) {
	ma := setupMultiAccount(t, "rc1")

	if id, err := models.ResolveCredentialID(testDB, ma.user.ID, "okx", 0); err != nil || id != ma.okx {
		t.Errorf("single key: id=%d err=%v", id, err)
	}
	if _, err := models.ResolveCredentialID(testDB, ma.user.ID, "binance", 0); !errors.Is(err, models.ErrCredentialAmbiguous) {
		t.Errorf("two keys without credential_id: err=%v, want ErrCredentialAmbiguous", err)
	}
	if id, err := models.ResolveCredentialID(testDB, ma.user.ID, "binance", ma.binanceB); err != nil || id != ma.binanceB {
		t.Errorf("explicit credential: id=%d err=%v", id, err)
	}
	if _, err := models.ResolveCredentialID(testDB, ma.user.ID, "binance", ma.okx); !errors.Is(err, models.ErrCredentialNotFound) {
		t.Errorf("credential of another exchange: err=%v", err)
	}
	other := createTestUser(t, "rc1-other")
	if _, err := models.ResolveCredentialID(testDB, other.ID, "binance", ma.binanceA); !errors.Is(err, models.ErrCredentialNotFound) {
		t.Errorf("credential of another user: err=%v", err)
	}
}

func TestOrders_ListByCredentialIDs_IsolatesAccounts(t *testing.T) {
	ma := setupMultiAccount(t, "oc1")
	repo := models.NewOrderRepository(testDB)
	for _, c := range []int64{ma.binanceA, ma.binanceB, ma.binanceB} {
		cid := c
		if err := repo.Create(&models.Order{CredentialID: &cid, Exchange: "binance", Symbol: "BTC",
			Category: "spot", Side: "buy", Type: "market", Quantity: 1, Status: "new"}); err != nil {
			t.Fatal(err)
		}
	}
	got, err := repo.ListByCredentialIDs(ma.user.ID, []int64{ma.binanceB})
	if err != nil || len(got) != 2 {
		t.Fatalf("orders of account B = %d (%v), want 2", len(got), err)
	}
	for _, o := range got {
		if *o.CredentialID != ma.binanceB || o.Exchange != "binance" || o.Symbol != "BTC" || o.Category != "spot" {
			t.Errorf("order = %+v", o)
		}
	}
	// client_order_id унікальний у межах акаунту
	if _, err := testDB.Exec(`UPDATE orders SET client_order_id = 'dup' WHERE credential_id = ?`, ma.binanceB); err == nil {
		t.Error("expected UNIQUE (credential_id, client_order_id) violation")
	}
}

func TestLeverageJSON(t *testing.T) {
	cases := map[models.Leverage]string{10: `"10x"`, 2.5: `"2.5x"`, 0: `"0x"`}
	for l, want := range cases {
		b, _ := json.Marshal(l)
		if string(b) != want {
			t.Errorf("Marshal(%v) = %s, want %s", float64(l), b, want)
		}
	}
	var l models.Leverage
	for in, want := range map[string]models.Leverage{`"10x"`: 10, `"2.5x"`: 2.5, `7`: 7, `""`: 0} {
		if err := json.Unmarshal([]byte(in), &l); err != nil || l != want {
			t.Errorf("Unmarshal(%s) = %v, %v; want %v", in, l, err, want)
		}
	}
	b, _ := json.Marshal(models.NullLeverage{})
	if string(b) != `""` {
		t.Errorf(`NULL leverage JSON = %s, want "" (spot orders, as before)`, b)
	}
	if models.NormalizeMarginMode("ISOLATED") != models.MarginIsolated || models.NormalizeMarginMode("") != models.MarginCross {
		t.Error("NormalizeMarginMode")
	}
}

// P-HAS-PASS: has_passphrase обчислюється з passphrase_encrypted (раніше завжди false).
func TestPortfolio_HasPassphrase(t *testing.T) {
	ma := setupMultiAccount(t, "pass")
	repo := models.NewPortfolioRepository(testDB)
	exec(t, `UPDATE api_credentials SET passphrase_encrypted = 'enc' WHERE id = ?`, ma.okx)

	creds, err := repo.GetCredentials(ma.user.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range creds {
		if want := c.ID == ma.okx; c.HasPassphrase != want {
			t.Errorf("cred %d (%s): has_passphrase=%v, want %v", c.ID, c.Exchange, c.HasPassphrase, want)
		}
	}
	one, err := repo.GetCredentialByID(ma.okx, ma.user.ID)
	if err != nil || !one.HasPassphrase {
		t.Errorf("GetCredentialByID: has_passphrase=%v err=%v, want true", one.HasPassphrase, err)
	}
	byIDs, err := repo.GetCredentialsByIDs([]int64{ma.okx, ma.binanceA}, ma.user.ID)
	if err != nil || len(byIDs) != 2 {
		t.Fatalf("GetCredentialsByIDs: %v %v", byIDs, err)
	}
	for _, c := range byIDs {
		if c.HasPassphrase != (c.ID == ma.okx) {
			t.Errorf("GetCredentialsByIDs cred %d: has_passphrase=%v", c.ID, c.HasPassphrase)
		}
	}
}

// P-SPOT-JSON: GET /api/spot-trades віддає snake_case-ключі, як чекає api.ts.
func TestTrades_SpotViewJSON(t *testing.T) {
	ma := setupMultiAccount(t, "spot")
	m := market(t, "binance", "BTC", "spot")
	exec(t, `INSERT INTO trades (credential_id, market_id, side, execution_price, executed_qty, fee, fee_asset, executed_at)
		VALUES (?, ?, 'buy', 100, 0.5, 0.1, 'USDT', '2026-10-01 10:00:00')`, ma.binanceA, m)

	rows, err := models.NewTradeRepository(testDB).GetSpotByUser(ma.user.ID, "")
	if err != nil || len(rows) != 1 {
		t.Fatalf("GetSpotByUser: %v %v", rows, err)
	}
	raw, _ := json.Marshal(rows[0])
	var got map[string]interface{}
	_ = json.Unmarshal(raw, &got)
	for _, k := range []string{"id", "user_id", "exchange", "symbol", "side", "quantity", "price", "fee", "fee_asset", "traded_at"} {
		if _, ok := got[k]; !ok {
			t.Errorf("missing key %q in %s", k, raw)
		}
	}
	if len(got) != 10 {
		t.Errorf("unexpected keys in %s", raw)
	}
	if got["traded_at"].(float64) <= 0 || got["symbol"] != "BTC" || got["quantity"].(float64) != 0.5 {
		t.Errorf("values: %s", raw)
	}
}

// Fill, імпортований з біржі, прив'язується до власного ордера за
// exchange_order_id того ж акаунту; чужий акаунт не прив'язується.
func TestTrades_InsertImportedLinksOrder(t *testing.T) {
	ma := setupMultiAccount(t, "link")
	repo := models.NewTradeRepository(testDB)
	m := market(t, "binance", "ETH", "spot")
	orderID := exec(t, `INSERT INTO orders (credential_id, market_id, exchange_order_id, side, type, quantity, status)
		VALUES (?, ?, '777', 'buy', 'market', 1, 'filled')`, ma.binanceA, m)

	tid := "t-1"
	tr := &models.Trade{CredentialID: ma.binanceA, MarketID: m, Side: "buy", ExecutionPrice: 10, ExecutedQty: 1,
		ExecutedAt: time.Date(2026, 10, 1, 10, 0, 0, 0, time.UTC), ExchangeTradeID: &tid}
	ok, err := repo.InsertImported(tr, "777")
	if err != nil || !ok {
		t.Fatalf("insert: ok=%v err=%v", ok, err)
	}
	// той самий order id на іншому акаунті — без прив'язки
	other := *tr
	other.CredentialID = ma.binanceB
	if _, err := repo.InsertImported(&other, "777"); err != nil {
		t.Fatal(err)
	}
	fills, err := repo.ListByOrder(orderID)
	if err != nil || len(fills) != 1 || fills[0].CredentialID != ma.binanceA || fills[0].ExchangeTradeID == nil {
		t.Fatalf("ListByOrder: %+v %v", fills, err)
	}

	// Повторний імпорт без order id — не дубль і прив'язка не губиться;
	// раніше імпортована угода без прив'язки отримує її пізніше.
	if ok, _ := repo.InsertImported(tr, ""); ok {
		t.Error("duplicate reported as inserted")
	}
	var n int
	_ = testDB.Get(&n, `SELECT COUNT(*) FROM trades WHERE order_id = ?`, orderID)
	if n != 1 {
		t.Errorf("linked trades = %d, want 1", n)
	}
	exec(t, `UPDATE orders SET exchange_order_id = '888' WHERE id = ?`, orderID)
	if _, err := repo.InsertImported(&other, "999"); err != nil {
		t.Fatal(err)
	}
	_ = testDB.Get(&n, `SELECT COUNT(*) FROM trades WHERE credential_id = ? AND order_id IS NULL`, ma.binanceB)
	if n != 1 {
		t.Errorf("account B trade must stay unlinked, got %d unlinked", n)
	}
}
