package services

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"strconv"
	"testing"

	"github.com/okochadmytro/tradetracker/internal/models"
	"github.com/okochadmytro/tradetracker/internal/services/exchange"
)

// ---- чисті функції ----

func TestInitialGrids_NearestLevelEmpty(t *testing.T) {
	levels := calcLevels(100, 140, 4) // 100 110 120 130 140
	grids := initialGrids(1, levels, 123)
	if len(grids) != 4 {
		t.Fatalf("want 4 grids, got %d", len(grids))
	}
	want := map[int]string{0: "buy", 1: "buy", 3: "sell", 4: "sell"} // рівень 2 (120) порожній
	for _, g := range grids {
		if want[g.Level] != g.Side || g.Price != levels[g.Level] || g.Status != "pending" {
			t.Errorf("grid %+v", g)
		}
	}
}

func TestCounterGrid(t *testing.T) {
	levels := calcLevels(100, 140, 4)
	bot := &models.Bot{ID: 7}

	// buy на 110 (L1) → sell на 120 (L2) з entry_price = фактична ціна купівлі
	c, ok := counterGrid(bot, models.BotGrid{Level: 1, Price: 110, Side: "buy"}, 109.9, levels)
	if !ok || c.Level != 2 || c.Price != 120 || c.Side != "sell" || c.EntryPrice == nil || *c.EntryPrice != 109.9 {
		t.Errorf("buy counter: %+v", c)
	}
	// sell на 130 (L3) → buy на 120 (L2), без entry_price
	c, ok = counterGrid(bot, models.BotGrid{Level: 3, Price: 130, Side: "sell"}, 130, levels)
	if !ok || c.Level != 2 || c.Price != 120 || c.Side != "buy" || c.EntryPrice != nil {
		t.Errorf("sell counter: %+v", c)
	}
	// рядок старої версії: level = виконаного рівня, ціна — сусідня; рівень беремо за ціною
	c, _ = counterGrid(bot, models.BotGrid{Level: 1, Price: 120, Side: "sell"}, 120, levels)
	if c.Level != 1 || c.Price != 110 {
		t.Errorf("legacy row counter: %+v", c)
	}
	// краї сітки
	if _, ok := counterGrid(bot, models.BotGrid{Price: 140, Side: "buy"}, 140, levels); ok {
		t.Error("buy at top level must have no counter")
	}
	if _, ok := counterGrid(bot, models.BotGrid{Price: 100, Side: "sell"}, 100, levels); ok {
		t.Error("sell at bottom level must have no counter")
	}
}

func TestGridProfit(t *testing.T) {
	entry := 110.0
	cases := []struct {
		name string
		g    models.BotGrid
		want float64
	}{
		{"buy", models.BotGrid{Side: "buy", Price: 110}, 0},
		{"initial sell", models.BotGrid{Side: "sell", Price: 130}, 0},
		{"counter sell", models.BotGrid{Side: "sell", Price: 120, EntryPrice: &entry}, 5},
	}
	for _, c := range cases {
		if got := gridProfit(c.g, 120, 0.5); got != c.want {
			t.Errorf("%s: %v, want %v", c.name, got, c.want)
		}
	}
}

// ---- повний цикл на тестовій БД ----

// gridFake — біржа: ордери живуть у пам'яті, тест керує їх виконанням.
type gridFake struct {
	exchange.Exchange // не використовується
	seq               int
	orders            map[string]exchange.PlacedOrder
	failNext          error
	cancelled         []string
}

func (f *gridFake) PlaceOrder(_ context.Context, _ exchange.Credentials, req exchange.PlaceOrderRequest) (exchange.PlacedOrder, error) {
	if f.failNext != nil {
		err := f.failNext
		f.failNext = nil
		return exchange.PlacedOrder{}, err
	}
	f.seq++
	o := exchange.PlacedOrder{OrderID: "g" + strconv.Itoa(f.seq), Side: req.Side, Price: req.Price, Quantity: req.Quantity, Status: exchange.OrderStatusNew}
	f.orders[o.OrderID] = o
	return o, nil
}
func (f *gridFake) CancelOrder(_ context.Context, _ exchange.Credentials, req exchange.CancelOrderRequest) error {
	f.cancelled = append(f.cancelled, req.OrderID)
	return nil
}
func (f *gridFake) GetOrderStatus(_ context.Context, _ exchange.Credentials, req exchange.CancelOrderRequest) (exchange.PlacedOrder, error) {
	return f.orders[req.OrderID], nil
}

// fill виконує ордер, що стоїть на ціні price.
func (f *gridFake) fill(t *testing.T, side string, price, avg float64) {
	t.Helper()
	for id, o := range f.orders {
		if string(o.Side) == side && o.Price == price && o.Status == exchange.OrderStatusNew {
			o.Status, o.FilledQty, o.AvgPrice = exchange.OrderStatusFilled, o.Quantity, avg
			f.orders[id] = o
			return
		}
	}
	t.Fatalf("no open %s order at %v", side, price)
}

func TestBotService_GridLifecycle(t *testing.T) {
	db, up := migrateTestDB(t, 23)
	up()

	enc, err := NewEncryptionService("0123456789abcdef0123456789abcdef")
	if err != nil {
		t.Fatal(err)
	}
	key, _ := enc.Encrypt("k")
	secret, _ := enc.Encrypt("s")
	user := mustExec(t, db, `INSERT INTO users (username, email, password) VALUES ('g','g@t','x')`)
	cred := mustExec(t, db, `INSERT INTO api_credentials (user_id, exchange, label, api_key_hint, api_key_encrypted, api_secret_encrypted) VALUES (?, 'binance', '', '', ?, ?)`, user, key, secret)

	bots := models.NewBotRepository(db)
	bot := &models.Bot{CredentialID: &cred, Exchange: "binance", Symbol: "BTC", Category: "spot",
		PriceLow: 100, PriceHigh: 140, Grids: 4, QtyPerGrid: 0.5}
	if err := bots.Create(bot); err != nil {
		t.Fatal(err)
	}

	fake := &gridFake{orders: map[string]exchange.PlacedOrder{}}
	s := NewBotService(bots, models.NewOrderRepository(db), models.NewPortfolioRepository(db), enc,
		slog.New(slog.NewTextHandler(io.Discard, nil)))
	s.exchanges = map[string]exchange.Exchange{"binance": fake}

	check := func() {
		t.Helper()
		b, err := bots.GetByID(bot.ID, user)
		if err != nil {
			t.Fatal(err)
		}
		s.checkBot(context.Background(), *b)
	}
	profit := func() float64 {
		b, _ := bots.GetByID(bot.ID, user)
		return b.TotalProfit
	}
	activeAt := func(level int) (side string, entry *float64) {
		var row struct {
			Side  string   `db:"side"`
			Entry *float64 `db:"entry_price"`
		}
		if err := db.Get(&row, `SELECT side, entry_price FROM bot_grids WHERE bot_id = ? AND level = ? AND status IN ('pending','open')`, bot.ID, level); err != nil {
			return "", nil
		}
		return row.Side, row.Entry
	}

	// Старт при ціні 123: buy 100/110, sell 130/140, рівень 120 порожній
	if err := s.Start(context.Background(), bot.ID, user, 123); err != nil {
		t.Fatal(err)
	}
	if len(fake.orders) != 4 {
		t.Fatalf("placed %d orders, want 4", len(fake.orders))
	}
	if side, _ := activeAt(2); side != "" {
		t.Errorf("level 2 must be empty, has %s", side)
	}

	// buy 110 виконано → sell на 120 з entry 110; прибутку ще немає
	fake.fill(t, "buy", 110, 110)
	check()
	if side, entry := activeAt(2); side != "sell" || entry == nil || *entry != 110 {
		t.Fatalf("level 2: %s %v", side, entry)
	}
	if p := profit(); p != 0 {
		t.Errorf("profit after buy = %v, want 0", p)
	}

	// sell 120 виконано → прибуток (120-110)*0.5 = 5 (раніше рахувалося 10), buy знову на 110
	fake.fill(t, "sell", 120, 120)
	check()
	if p := profit(); p != 5 {
		t.Errorf("profit after round trip = %v, want 5", p)
	}
	if side, _ := activeAt(1); side != "buy" {
		t.Errorf("level 1: %q, want buy", side)
	}

	// Стартовий sell 130 (монета не куплена ботом) — прибутку не додає; buy на 120
	fake.fill(t, "sell", 130, 130)
	check()
	if p := profit(); p != 5 {
		t.Errorf("profit after initial sell = %v, want 5", p)
	}

	// Біржа відмовила в зустрічному ордері → рівень pending, повтор після паузи
	fake.failNext = errors.New("insufficient balance")
	fake.fill(t, "buy", 120, 120) // → sell на 130 не виставлено
	check()
	var attempts int
	var lastErr string
	_ = db.QueryRow(`SELECT attempts, last_error FROM bot_grids WHERE bot_id = ? AND level = 3 AND status = 'pending'`, bot.ID).Scan(&attempts, &lastErr)
	if attempts != 1 || lastErr != "insufficient balance" {
		t.Fatalf("pending level 3: attempts=%d err=%q", attempts, lastErr)
	}
	check() // пауза ще не минула — без нової спроби
	mustExec(t, db, `UPDATE bot_grids SET updated_at = NOW() - INTERVAL 2 MINUTE WHERE bot_id = ? AND status = 'pending'`, bot.ID)
	check()
	if side, entry := activeAt(3); side != "sell" || entry == nil || *entry != 120 {
		t.Fatalf("level 3 after retry: %s %v", side, entry)
	}
	var status string
	_ = db.QueryRow(`SELECT status FROM bot_grids WHERE bot_id = ? AND level = 3 AND status IN ('pending','open')`, bot.ID).Scan(&status)
	if status != "open" {
		t.Errorf("level 3 status %q, want open", status)
	}

	// Ліміт спроб → рівень скасовано, попередження в error_message, бот працює далі
	fake.failNext = errors.New("insufficient balance")
	fake.fill(t, "sell", 130, 130) // → buy на 120 не виставлено
	check()
	mustExec(t, db, `UPDATE bot_grids SET attempts = ?, updated_at = NOW() - INTERVAL 2 MINUTE WHERE bot_id = ? AND status = 'pending'`, gridMaxAttempts, bot.ID)
	check()
	b, _ := bots.GetByID(bot.ID, user)
	if b.Status != "running" || b.ErrorMessage == nil {
		t.Errorf("after give-up: status=%s msg=%v", b.Status, b.ErrorMessage)
	}
	if side, _ := activeAt(2); side != "" {
		t.Errorf("given-up level 2 still active: %s", side)
	}

	// Біржа без торгівлі → бот у статусі error; Stop усе одно зупиняє
	s.exchanges = map[string]exchange.Exchange{}
	check()
	if b, _ := bots.GetByID(bot.ID, user); b.Status != "error" || b.ErrorMessage == nil {
		t.Errorf("setup error: status=%s msg=%v", b.Status, b.ErrorMessage)
	}
	s.exchanges = map[string]exchange.Exchange{"binance": fake}
	if _, err := s.Stop(context.Background(), bot.ID, user); err != nil {
		t.Fatal(err)
	}
	if b, _ := bots.GetByID(bot.ID, user); b.Status != "stopped" {
		t.Errorf("after stop: %s", b.Status)
	}
	if len(fake.cancelled) == 0 {
		t.Error("stop must cancel open orders on the exchange")
	}
}

func TestCalcLevels_Exact(t *testing.T) {
	got := calcLevels(0.1, 0.4, 3)
	want := []float64{0.1, 0.2, 0.3, 0.4} // float: 0.1+0.1 = 0.2, 0.1+0.2 = 0.30000000000000004
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("calcLevels = %v, want %v", got, want)
		}
	}
}

func TestGridProfit_Exact(t *testing.T) {
	entry := 0.1
	g := models.BotGrid{Side: "sell", EntryPrice: &entry}
	if got := gridProfit(g, 0.3, 3); got != 0.6 { // float: (0.3-0.1)*3 = 0.6000000000000001
		t.Errorf("gridProfit = %v, want 0.6", got)
	}
}
