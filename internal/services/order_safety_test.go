package services

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"strconv"
	"testing"
	"time"

	"github.com/jmoiron/sqlx"
	"github.com/okochadmytro/tradetracker/internal/cache"
	"github.com/okochadmytro/tradetracker/internal/models"
	"github.com/okochadmytro/tradetracker/internal/notify"
	"github.com/okochadmytro/tradetracker/internal/services/exchange"
)

// safetyFake — біржа в пам'яті, що вміє «губити» відповіді.
type safetyFake struct {
	exchange.Exchange
	seq       int
	orders    map[string]*exchange.PlacedOrder
	byClient  map[string]string
	placed    []exchange.PlaceOrderRequest
	placeErr  error // наступний PlaceOrder поверне цю помилку
	accept    bool  // …але ордер біржа все ж прийняла
	fillNow   bool  // market виконується одразу
	statusErr error
	cancelErr error
	balances  []exchange.Balance
}

func newSafetyFake() *safetyFake {
	return &safetyFake{orders: map[string]*exchange.PlacedOrder{}, byClient: map[string]string{}}
}

func (f *safetyFake) PlaceOrder(_ context.Context, _ exchange.Credentials, req exchange.PlaceOrderRequest) (exchange.PlacedOrder, error) {
	f.placed = append(f.placed, req)
	err := f.placeErr
	f.placeErr = nil
	if err != nil && !f.accept {
		return exchange.PlacedOrder{}, err
	}
	f.seq++
	o := &exchange.PlacedOrder{OrderID: "s" + strconv.Itoa(f.seq), Side: req.Side, Price: req.Price, Quantity: req.Quantity, Status: exchange.OrderStatusNew}
	if f.fillNow && req.Type == exchange.OrderTypeMarket {
		o.Status, o.FilledQty, o.AvgPrice = exchange.OrderStatusFilled, req.Quantity, 100
	}
	f.orders[o.OrderID] = o
	f.byClient[req.ClientOrderID] = o.OrderID
	if err != nil {
		return exchange.PlacedOrder{}, err
	}
	return *o, nil
}

func (f *safetyFake) CancelOrder(_ context.Context, _ exchange.Credentials, req exchange.CancelOrderRequest) error {
	if f.cancelErr != nil {
		return f.cancelErr
	}
	o := f.orders[req.OrderID]
	if o == nil || IsFinalOrderStatus(o.Status) {
		return errors.New("order is not open")
	}
	o.Status = exchange.OrderStatusCancelled
	return nil
}

func (f *safetyFake) GetOrderStatus(_ context.Context, _ exchange.Credentials, req exchange.CancelOrderRequest) (exchange.PlacedOrder, error) {
	if f.statusErr != nil {
		return exchange.PlacedOrder{}, f.statusErr
	}
	id := req.OrderID
	if id == "" {
		id = f.byClient[req.ClientOrderID]
	}
	if o := f.orders[id]; o != nil {
		return *o, nil
	}
	return exchange.PlacedOrder{}, exchange.ErrOrderNotFound
}

func (f *safetyFake) GetBalances(context.Context, exchange.Credentials) ([]exchange.Balance, error) {
	return f.balances, nil
}

func (f *safetyFake) fill(t *testing.T, side string, price, qty float64) {
	t.Helper()
	for _, o := range f.orders {
		if string(o.Side) == side && o.Price == price && o.Status == exchange.OrderStatusNew {
			o.FilledQty, o.AvgPrice = qty, price
			if qty >= o.Quantity {
				o.Status = exchange.OrderStatusFilled
			} else {
				o.Status = exchange.OrderStatusPartial
			}
			return
		}
	}
	t.Fatalf("no open %s order at %v", side, price)
}

type safetyEnv struct {
	db        *sqlx.DB
	enc       *EncryptionService
	user      int64
	cred      int64
	fake      *safetyFake
	exchanges map[string]exchange.Exchange
	log       *slog.Logger
	orders    *models.OrderRepository
	smart     *models.SmartOrderRepository
	portfolio *models.PortfolioRepository
	price     *PriceService
}

func newSafetyEnv(t *testing.T) *safetyEnv {
	t.Helper()
	old := resolveDelays
	resolveDelays = []time.Duration{0}
	t.Cleanup(func() { resolveDelays = old })

	db, up := migrateTestDB(t, 27)
	up()
	enc, err := NewEncryptionService("0123456789abcdef0123456789abcdef")
	if err != nil {
		t.Fatal(err)
	}
	key, _ := enc.Encrypt("k")
	secret, _ := enc.Encrypt("s")
	e := &safetyEnv{db: db, enc: enc, fake: newSafetyFake(), log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	e.user = mustExec(t, db, `INSERT INTO users (username, email, password) VALUES ('s','s@t','x')`)
	e.cred = mustExec(t, db, `INSERT INTO api_credentials (user_id, exchange, label, api_key_hint, api_key_encrypted, api_secret_encrypted) VALUES (?, 'binance', '', '', ?, ?)`, e.user, key, secret)
	e.exchanges = map[string]exchange.Exchange{"binance": e.fake}
	e.orders = models.NewOrderRepository(db)
	e.smart = models.NewSmartOrderRepository(db)
	e.portfolio = models.NewPortfolioRepository(db)
	return e
}

func (e *safetyEnv) orderService() *OrderService {
	return &OrderService{orders: e.orders, smart: e.smart, portfolio: e.portfolio, price: e.price, enc: e.enc, exchanges: e.exchanges, logger: e.log}
}

func (e *safetyEnv) smartService() *SmartOrderService {
	return &SmartOrderService{smartOrders: e.smart, orders: e.orders, portfolio: e.portfolio, enc: e.enc,
		exchanges: e.exchanges, notifier: notify.New("", "", e.log), logger: e.log, delayed: map[int64]time.Time{}}
}

func (e *safetyEnv) statusService() *OrderStatusService {
	return &OrderStatusService{orders: e.orders, smart: e.smart, dca: models.NewDCABotRepository(e.db),
		portfolio: e.portfolio, enc: e.enc, exchanges: e.exchanges, logger: e.log}
}

func (e *safetyEnv) str(t *testing.T, query string, args ...interface{}) string {
	t.Helper()
	var s string
	if err := e.db.Get(&s, query, args...); err != nil {
		t.Fatalf("%s: %v", query, err)
	}
	return s
}

var errLost = fmt.Errorf("%w: timeout", exchange.ErrOutcomeUnknown)

// ---- ордер без відповіді біржі ----

func TestOrder_TimeoutButAccepted(t *testing.T) {
	e := newSafetyEnv(t)
	e.fake.placeErr, e.fake.accept = errLost, true
	o, err := e.orderService().Place(context.Background(), e.user, OrderInput{
		CredentialID: e.cred, Symbol: "BTC-USDT-SWAP", Side: "buy", Type: "limit", Category: "spot", Quantity: 1, Price: 90})
	if err != nil {
		t.Fatalf("the order is live, got error %v", err)
	}
	if o.Status != "new" || o.ExchangeOrderID != "s1" || o.Symbol != "BTC" {
		t.Errorf("order %+v", o)
	}
}

func TestOrder_UnknownThenResolved(t *testing.T) {
	e := newSafetyEnv(t)
	ctx := context.Background()
	place := func() *models.Order {
		t.Helper()
		e.fake.placeErr, e.fake.statusErr = errLost, errors.New("down")
		o, err := e.orderService().Place(ctx, e.user, OrderInput{
			CredentialID: e.cred, Symbol: "BTC", Side: "buy", Type: "limit", Category: "spot", Quantity: 1, Price: 90})
		if !errors.Is(err, exchange.ErrOutcomeUnknown) || o == nil || o.Status != "unknown" {
			t.Fatalf("want unknown order, got %+v, %v", o, err)
		}
		return o
	}
	status := func(id int64) string { return e.str(t, `SELECT status FROM orders WHERE id = ?`, id) }

	e.fake.accept = true
	live := place()
	if shown, _ := e.orders.ListOpenByUser(e.user, nil); len(shown) != 1 {
		t.Errorf("an unknown order must be shown among open ones, got %d", len(shown))
	}
	e.fake.accept = false
	lost := place()

	svc := e.statusService()
	svc.ResolveUnknown(ctx) // біржа ще лежить
	if status(live.ID) != "unknown" || status(lost.ID) != "unknown" {
		t.Error("orders must stay unknown while the exchange is down")
	}
	e.fake.statusErr = nil
	svc.ResolveUnknown(ctx)
	if status(live.ID) != "new" {
		t.Errorf("live order: %s", status(live.ID))
	}
	if status(lost.ID) != "unknown" {
		t.Errorf("too early to reject: %s", status(lost.ID))
	}
	mustExec(t, e.db, `UPDATE orders SET created_at = NOW() - INTERVAL 2 MINUTE WHERE id = ?`, lost.ID)
	svc.ResolveUnknown(ctx)
	if status(lost.ID) != "rejected" {
		t.Errorf("lost order: %s", status(lost.ID))
	}
}

// ---- TP/SL ----

func (e *safetyEnv) smartByType(t *testing.T, kind string) models.SmartOrder {
	t.Helper()
	list, err := e.smart.ListByUser(e.user)
	if err != nil {
		t.Fatal(err)
	}
	for _, o := range list {
		if o.Type == kind {
			return o
		}
	}
	t.Fatalf("no %s order", kind)
	return models.SmartOrder{}
}

func (e *safetyEnv) placeProtected(t *testing.T) *models.Order {
	t.Helper()
	o, err := e.orderService().Place(context.Background(), e.user, OrderInput{
		CredentialID: e.cred, Symbol: "BTC", Side: "buy", Type: "limit", Category: "futures", Leverage: "5", MarginMode: "isolated",
		Quantity: 2, Price: 100, TakeProfit: 120, StopLoss: 90})
	if err != nil {
		t.Fatal(err)
	}
	return o
}

func TestAttachedTPSL(t *testing.T) {
	e := newSafetyEnv(t)
	ctx := context.Background()
	e.placeProtected(t)
	if r := e.fake.placed[0]; r.Leverage != 5 || r.MarginMode != "isolated" || r.ReduceOnly {
		t.Errorf("entry request %+v", r)
	}
	sl := e.smartByType(t, "stop_loss")
	if sl.Status != "waiting" || sl.Side != "sell" || !sl.ReduceOnly || sl.TriggerPrice != 90 {
		t.Fatalf("stop loss %+v", sl)
	}
	if active, _ := e.smart.ListActive(); len(active) != 0 {
		t.Fatal("tp/sl must not trigger before the order is filled")
	}

	// Частково виконано: захист рівно на виконане
	e.fake.fill(t, "buy", 100, 0.5)
	e.statusService().Run(ctx)
	if sl = e.smartByType(t, "stop_loss"); sl.Status != "active" || sl.Quantity != 0.5 {
		t.Fatalf("after partial fill: %s %v", sl.Status, sl.Quantity)
	}

	// Спрацював SL: залишок входу скасовано, TP знято, закриття reduce-only
	e.smartService().executeOrder(ctx, sl)
	if st := e.fake.orders["s1"].Status; st != exchange.OrderStatusCancelled {
		t.Errorf("the rest of the entry order: %s", st)
	}
	if r := e.fake.placed[1]; !r.ReduceOnly || r.Side != "sell" || r.Quantity != 0.5 || r.MarginMode != "isolated" {
		t.Errorf("closing request %+v", r)
	}
	if st := e.smartByType(t, "take_profit").Status; st != "cancelled" {
		t.Errorf("take profit: %s", st)
	}
}

func TestAttachedTPSL_CancelledWithEntry(t *testing.T) {
	e := newSafetyEnv(t)
	o := e.placeProtected(t)
	if st, err := e.orderService().Cancel(context.Background(), o); err != nil || st != "cancelled" {
		t.Fatalf("cancel: %s %v", st, err)
	}
	for _, kind := range []string{"take_profit", "stop_loss"} {
		if st := e.smartByType(t, kind).Status; st != "cancelled" {
			t.Errorf("%s: %s", kind, st)
		}
	}
}

// Скасування частково виконаного ордера зберігає виконану кількість і захист.
func TestCancel_KeepsFilledQty(t *testing.T) {
	e := newSafetyEnv(t)
	o := e.placeProtected(t)
	e.fake.fill(t, "buy", 100, 0.5)
	if _, err := e.orderService().Cancel(context.Background(), o); err != nil {
		t.Fatal(err)
	}
	var filled float64
	_ = e.db.Get(&filled, `SELECT filled_qty FROM orders WHERE id = ?`, o.ID)
	if sl := e.smartByType(t, "stop_loss"); filled != 0.5 || sl.Status != "active" || sl.Quantity != 0.5 {
		t.Errorf("filled %v, stop loss %s %v", filled, sl.Status, sl.Quantity)
	}
}

func TestSmartOrder_Errors(t *testing.T) {
	e := newSafetyEnv(t)
	ctx := context.Background()
	create := func() models.SmartOrder {
		t.Helper()
		pair, err := NewSmartOrders(models.SmartOrder{UserID: e.user, CredentialID: &e.cred, Exchange: "binance", Symbol: "BTC",
			Side: "sell", Category: "spot", Quantity: 1, Type: "tp_sl"}, 120, 90, 100)
		if err != nil {
			t.Fatal(err)
		}
		if err := e.smart.CreateGroup(pair); err != nil {
			t.Fatal(err)
		}
		for _, o := range pair {
			if o.Type == "stop_loss" {
				return *o
			}
		}
		t.Fatal("no stop loss")
		return models.SmartOrder{}
	}
	status := func(o models.SmartOrder) string {
		return e.str(t, `SELECT status FROM smart_orders WHERE id = ?`, o.ID)
	}
	peer := func(o models.SmartOrder) string {
		return e.str(t, `SELECT status FROM smart_orders WHERE oco_group = ? AND id <> ?`, *o.OCOGroup, o.ID)
	}

	// Біржа недоступна → лишається активним, повтор не раніше паузи
	s := e.smartService()
	sl := create()
	e.fake.placeErr = exchange.ErrNetwork
	s.executeOrder(ctx, sl)
	if status(sl) != "active" {
		t.Fatalf("network error: %s", status(sl))
	}
	n := len(e.fake.placed)
	s.executeOrder(ctx, sl)
	if len(e.fake.placed) != n {
		t.Error("must wait before the next attempt")
	}
	s.delayed = map[int64]time.Time{}
	e.fake.balances = []exchange.Balance{{Symbol: "BTC", Quantity: 0.999}} // комісію взято монетою
	s.executeOrder(ctx, sl)
	if status(sl) != "triggered" || peer(sl) != "cancelled" {
		t.Errorf("after recovery: %s, peer %s", status(sl), peer(sl))
	}
	if q := e.fake.placed[len(e.fake.placed)-1].Quantity; q != 0.999 {
		t.Errorf("spot sell must not exceed the balance: %v", q)
	}

	// Відмова біржі → failed, пара працює далі
	rejected := create()
	e.fake.placeErr = errors.New("insufficient balance")
	s.executeOrder(ctx, rejected)
	if status(rejected) != "failed" || peer(rejected) != "active" {
		t.Errorf("rejected: %s, peer %s", status(rejected), peer(rejected))
	}

	// Немає відповіді, а потім з'ясувалося, що ордер не дійшов → знову активний
	lost := create()
	e.fake.placeErr = errLost
	s.executeOrder(ctx, lost)
	if status(lost) != "triggered" || peer(lost) != "cancelled" {
		t.Errorf("unknown: %s, peer %s", status(lost), peer(lost))
	}
	mustExec(t, e.db, `UPDATE orders SET created_at = NOW() - INTERVAL 2 MINUTE WHERE status = 'unknown'`)
	e.statusService().ResolveUnknown(ctx)
	if status(lost) != "active" || peer(lost) != "active" {
		t.Errorf("lost order must be reactivated: %s, peer %s", status(lost), peer(lost))
	}
}

func TestCheckProtection(t *testing.T) {
	cases := []struct {
		side          string
		tp, sl, price float64
		ok            bool
	}{
		{"sell", 120, 90, 100, true},
		{"sell", 90, 120, 100, false}, // переплутані
		{"sell", 120, 0, 100, true},
		{"sell", 99, 0, 100, false},
		{"sell", 0, 101, 100, false},
		{"buy", 90, 120, 100, true}, // закриття шорту
		{"buy", 120, 90, 100, false},
		{"sell", 120, 90, 0, true}, // ціна невідома
		{"sell", 90, 120, 0, false},
		{"sell", -1, 0, 100, false},
	}
	for _, c := range cases {
		if err := checkProtection(c.side, c.tp, c.sl, c.price); (err == nil) != c.ok {
			t.Errorf("%+v: %v", c, err)
		}
	}
}

// ---- grid-бот ----

func (e *safetyEnv) startGrid(t *testing.T) (*BotService, func(), func() *models.Bot) {
	t.Helper()
	bots := models.NewBotRepository(e.db)
	bot := &models.Bot{CredentialID: &e.cred, Exchange: "binance", Symbol: "BTC", Category: "spot",
		PriceLow: 100, PriceHigh: 150, Grids: 5, QtyPerGrid: 1}
	if err := bots.Create(bot); err != nil {
		t.Fatal(err)
	}
	s := NewBotService(bots, e.orders, e.portfolio, e.enc, e.log)
	s.exchanges = e.exchanges
	// Ціна 131: buy 100/110/120, sell 140/150, рівень 130 порожній
	if err := s.Start(context.Background(), bot.ID, e.user, 131); err != nil {
		t.Fatal(err)
	}
	get := func() *models.Bot {
		b, err := bots.GetByID(bot.ID, e.user)
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	return s, func() { s.checkBot(context.Background(), *get()) }, get
}

func (e *safetyEnv) grid(t *testing.T) string {
	t.Helper()
	var rows []struct {
		Level int    `db:"level"`
		Side  string `db:"side"`
	}
	if err := e.db.Select(&rows, `SELECT level, side FROM bot_grids WHERE status IN ('pending','open') ORDER BY level`); err != nil {
		t.Fatal(err)
	}
	out := ""
	for _, r := range rows {
		out += fmt.Sprintf("%d%c ", r.Level, r.Side[0])
	}
	return out
}

// Різкий рух між перевірками: виконались одразу три купівлі / три продажі. Кожен
// рівень має лишитися з ордером (P-070).
func TestGrid_SeveralFillsPerCheck(t *testing.T) {
	e := newSafetyEnv(t)
	_, check, get := e.startGrid(t)
	if g := e.grid(t); g != "0b 1b 2b 4s 5s " {
		t.Fatalf("start: %s", g)
	}
	for _, p := range []float64{100, 110, 120} {
		e.fake.fill(t, "buy", p, 1)
	}
	check()
	if g := e.grid(t); g != "1s 2s 3s 4s 5s " {
		t.Fatalf("after three buys: %s", g)
	}
	for _, p := range []float64{110, 120, 130} {
		e.fake.fill(t, "sell", p, 1)
	}
	check()
	if g := e.grid(t); g != "0b 1b 2b 4s 5s " {
		t.Errorf("after three sells: %s", g)
	}
	if p := get().TotalProfit; p != 30 {
		t.Errorf("profit %v, want 30", p)
	}
}

// Біржа лежить — спроби не витрачаються, рівень не зникає.
func TestGrid_OutageDoesNotBurnAttempts(t *testing.T) {
	e := newSafetyEnv(t)
	_, check, _ := e.startGrid(t)
	e.fake.placeErr = exchange.ErrNetwork
	e.fake.fill(t, "buy", 120, 1)
	check()
	for i := 0; i < gridMaxAttempts+2; i++ {
		mustExec(t, e.db, `UPDATE bot_grids SET updated_at = NOW() - INTERVAL 2 MINUTE WHERE status = 'pending'`)
		e.fake.placeErr = exchange.ErrNetwork
		check()
	}
	e.fake.placeErr = nil
	mustExec(t, e.db, `UPDATE bot_grids SET updated_at = NOW() - INTERVAL 2 MINUTE WHERE status = 'pending'`)
	check()
	if st := e.str(t, `SELECT status FROM bot_grids WHERE level = 3 AND side = 'sell'`); st != "open" {
		t.Errorf("level 3: %s", st)
	}
}

// Відповідь загубилась, ордер живий — бот знаходить його, а не ставить другий.
func TestGrid_AdoptsUnansweredOrder(t *testing.T) {
	e := newSafetyEnv(t)
	_, check, _ := e.startGrid(t)
	e.fake.fill(t, "buy", 120, 1)
	e.fake.placeErr, e.fake.accept = errLost, true
	// findPlaced теж не встигає: статус недоступний лише для пошуку за client id
	blocked := &lookupBlocked{safetyFake: e.fake, blocked: true}
	e.exchanges["binance"] = blocked
	check()
	n := len(e.fake.placed)
	if st := e.str(t, `SELECT status FROM bot_grids WHERE level = 3`); st != "pending" {
		t.Fatalf("level 3: %s", st)
	}
	blocked.blocked = false
	mustExec(t, e.db, `UPDATE bot_grids SET updated_at = NOW() - INTERVAL 2 MINUTE WHERE status = 'pending'`)
	check()
	if len(e.fake.placed) != n {
		t.Error("a duplicate order was sent")
	}
	if st := e.str(t, `SELECT status FROM bot_grids WHERE level = 3`); st != "open" {
		t.Errorf("level 3: %s", st)
	}
	if c := e.str(t, `SELECT COUNT(*) FROM orders WHERE status = 'unknown'`); c != "0" {
		t.Errorf("%s orders left unknown", c)
	}
}

type lookupBlocked struct {
	*safetyFake
	blocked bool
}

func (f *lookupBlocked) GetOrderStatus(ctx context.Context, c exchange.Credentials, req exchange.CancelOrderRequest) (exchange.PlacedOrder, error) {
	if f.blocked && req.OrderID == "" {
		return exchange.PlacedOrder{}, exchange.ErrNetwork
	}
	return f.safetyFake.GetOrderStatus(ctx, c, req)
}

// Stop: нескасовані ордери лишаються під наглядом, виконаний продаж дає прибуток.
func TestGrid_StopWithExchangeDown(t *testing.T) {
	e := newSafetyEnv(t)
	s, check, get := e.startGrid(t)
	ctx := context.Background()
	e.fake.fill(t, "buy", 120, 1)
	check() // sell 130 з entry 120
	e.fake.fill(t, "sell", 130, 1)

	e.fake.cancelErr, e.fake.statusErr = exchange.ErrNetwork, exchange.ErrNetwork
	left, err := s.Stop(ctx, get().ID, e.user)
	if err != nil || left != 5 {
		t.Fatalf("stop: left %d, %v", left, err)
	}
	if b := get(); b.Status != "stopped" || b.ErrorMessage == nil {
		t.Errorf("bot %s %v", b.Status, b.ErrorMessage)
	}
	if err := s.Start(ctx, get().ID, e.user, 131); err == nil {
		t.Error("start must wait until old orders are gone")
	}
	if err := s.bots.Delete(get().ID); !errors.Is(err, models.ErrBotHasOrders) {
		t.Errorf("delete: %v", err)
	}

	e.fake.cancelErr, e.fake.statusErr = nil, nil
	s.CheckBots(ctx)
	for id, o := range e.fake.orders {
		if !IsFinalOrderStatus(o.Status) {
			t.Errorf("order %s is still %s", id, o.Status)
		}
	}
	if b := get(); b.TotalProfit != 10 || b.ErrorMessage != nil {
		t.Errorf("after cleanup: profit %v, message %v", b.TotalProfit, b.ErrorMessage)
	}
	if err := s.bots.Delete(get().ID); err != nil {
		t.Errorf("delete: %v", err)
	}
}

// fixedPrice — PriceService з однією ціною BTC у кеші, без запитів до бірж.
func fixedPrice(p float64) *PriceService {
	store := cache.NewMemoryPriceStore()
	store.Set("binance", map[string]float64{"BTC": p}, time.Hour)
	return &PriceService{exchanges: map[string]exchange.Exchange{"binance": nil}, cache: store}
}

// «%» рахує й USDT на балансі: біржі не котирують USDT до USDT.
func TestPctQuantity_CountsStablecoins(t *testing.T) {
	f := &pctFake{newSafetyFake()}
	f.balances = []exchange.Balance{{Symbol: "USDT", Quantity: 900}, {Symbol: "BTC", Quantity: 1}}
	q, err := pctQuantity(context.Background(), AccountTrader{Ex: f, Trader: f}, OrderInput{Symbol: "BTC", AmountPct: 10})
	if err != nil || q != 1 { // 10% від 1000 USD за ціною 100
		t.Errorf("quantity %v, %v, want 1", q, err)
	}
}

type pctFake struct{ *safetyFake }

func (*pctFake) GetPrices(context.Context, []string) (map[string]float64, error) {
	return map[string]float64{"BTC": 100, "BTCUSDT": 100}, nil
}

// ---- DCA ----

func TestDCA_Errors(t *testing.T) {
	e := newSafetyEnv(t)
	repo := models.NewDCABotRepository(e.db)
	bot := &models.DCABot{CredentialID: &e.cred, Exchange: "binance", Symbol: "BTC", Category: "spot",
		AmountUSD: 10, IntervalHours: 24, NextBuyAt: time.Now().Add(-time.Minute)}
	if err := repo.Create(bot); err != nil {
		t.Fatal(err)
	}
	_ = repo.SetStatus(bot.ID, "running", nil)
	get := func() models.DCABot { b, _ := repo.GetByID(bot.ID, e.user); return *b }
	s := &DCAService{dcaBots: repo, orders: e.orders, portfolio: e.portfolio, price: fixedPrice(100), enc: e.enc,
		exchanges: e.exchanges, notifier: notify.New("", "", e.log), logger: e.log}

	e.fake.placeErr = exchange.ErrNetwork
	s.executeBuy(context.Background(), get())
	if b := get(); b.Status != "running" || b.ErrorMessage == nil || b.NextBuyAt.After(time.Now()) {
		t.Errorf("outage: %+v", b)
	}

	// Без відповіді: другої покупки не робимо, підтверджену потім дорахуємо
	e.fake.placeErr, e.fake.accept, e.fake.fillNow = errLost, true, true
	e.fake.statusErr = exchange.ErrNetwork
	s.executeBuy(context.Background(), get())
	if due, _ := repo.ListDue(); len(due) != 0 || get().Status != "running" {
		t.Error("an unconfirmed purchase must not be repeated")
	}
	e.fake.statusErr = nil
	e.statusService().ResolveUnknown(context.Background())
	if b := get(); b.TotalQuantity != 0.1 || b.TotalInvested != 10 || b.OrdersPlaced != 1 {
		t.Errorf("confirmed later: %+v", b)
	}

	e.fake.placeErr, e.fake.accept = errors.New("insufficient balance"), false
	s.executeBuy(context.Background(), get())
	if b := get(); b.Status != "stopped" {
		t.Errorf("rejected: %s", b.Status)
	}
}

// ---- групи акаунтів ----

// Чужу групу не змінити, чужий ключ до своєї групи не додати (P-067).
func TestCredentialGroup_Ownership(t *testing.T) {
	e := newSafetyEnv(t)
	repo := models.NewCredentialGroupRepository(e.db)
	other := mustExec(t, e.db, `INSERT INTO users (username, email, password) VALUES ('o','o@t','x')`)
	otherCred := mustExec(t, e.db, `INSERT INTO api_credentials (user_id, exchange, label, api_key_hint, api_key_encrypted, api_secret_encrypted) VALUES (?, 'okx', '', '', 'e', 'e')`, other)
	members := func(id int64) string {
		return e.str(t, `SELECT COALESCE(GROUP_CONCAT(credential_id), '') FROM credential_group_members WHERE group_id = ?`, id)
	}

	g := &models.CredentialGroup{UserID: e.user, Name: "mine"}
	if err := repo.Create(g, []int64{e.cred}); err != nil {
		t.Fatal(err)
	}
	if err := repo.SetMembers(g.ID, other, []int64{otherCred}); !errors.Is(err, models.ErrGroupNotFound) {
		t.Errorf("foreign group: %v", err)
	}
	if err := repo.SetMembers(g.ID, e.user, []int64{e.cred, otherCred}); !errors.Is(err, models.ErrGroupMemberNotFound) {
		t.Errorf("foreign credential: %v", err)
	}
	if err := repo.Create(&models.CredentialGroup{UserID: e.user, Name: "x"}, []int64{otherCred}); !errors.Is(err, models.ErrGroupMemberNotFound) {
		t.Errorf("create with foreign credential: %v", err)
	}
	if m := members(g.ID); m != strconv.FormatInt(e.cred, 10) {
		t.Errorf("members changed: %q", m)
	}
	if n := e.str(t, `SELECT COUNT(*) FROM credential_groups`); n != "1" {
		t.Errorf("%s groups, want 1", n)
	}
	if err := repo.SetMembers(g.ID, e.user, nil); err != nil || members(g.ID) != "" {
		t.Errorf("clear own group: %v %q", err, members(g.ID))
	}
}
