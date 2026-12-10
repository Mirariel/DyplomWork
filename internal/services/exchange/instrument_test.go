package exchange

import (
	"context"
	"errors"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestRoundToStep(t *testing.T) {
	cases := []struct {
		v, step float64
		mode    string
		want    float64
	}{
		{0.000769231, 0.00001, "floor", 0.00076},
		{0.3, 0.1, "floor", 0.3}, // 0.3/0.1 = 2.9999999999999996
		{65432.17, 0.1, "round", 65432.2},
		{65432.14, 0.1, "round", 65432.1},
		{1.23456789, 0.01, "floor", 1.23},
		{7, 1, "floor", 7},
		{0.00001234567, 0.00000001, "round", 0.00001235},
		{0.7, 0.1, "floor", 0.7},       // 0.7/0.1 = 6.999999999999999
		{1.1, 0.1, "round", 1.1},       // 11.000000000000002
		{2.675, 0.01, "round", 2.68},   // float: 2.67499999…
		{0.1 + 0.2, 0.1, "floor", 0.3}, // 0.30000000000000004
	}
	for _, c := range cases {
		mode := math.Floor
		if c.mode == "round" {
			mode = math.Round
		}
		if got := roundToStep(c.v, c.step, mode); got != c.want {
			t.Errorf("roundToStep(%v, %v, %s) = %v, want %v", c.v, c.step, c.mode, got, c.want)
		}
	}
}

func TestStepDecimals(t *testing.T) {
	for step, want := range map[float64]int{1: 0, 0.1: 1, 0.01: 2, 0.00001: 5, 1e-8: 8, 10: 0} {
		if got := stepDecimals(step); got != want {
			t.Errorf("stepDecimals(%v) = %d, want %d", step, got, want)
		}
	}
}

// Grid limit buy на Binance spot: кількість вниз до stepSize, ціна до tickSize,
// рядки — з точністю кроку (без "0.00076000" з хвостом float).
func TestApplyRules_SpotLimit(t *testing.T) {
	req := PlaceOrderRequest{Symbol: "BTC", Side: OrderSideBuy, Type: OrderTypeLimit,
		Category: OrderCategorySpot, Quantity: 0.000769231, Price: 65432.1789}
	r := InstrumentRules{TickSize: 0.01, QtyStep: 0.00001, MinQty: 0.00001}

	got, err := applyRules(req, r)
	if err != nil {
		t.Fatal(err)
	}
	if got.Quantity != 0.00076 || got.Price != 65432.18 {
		t.Errorf("qty=%v price=%v", got.Quantity, got.Price)
	}
	p := binanceOrderParams(got)
	if p.Get("quantity") != "0.00076" || p.Get("price") != "65432.18" {
		t.Errorf("binance params: %v", p)
	}
	b := bybitOrderBody(got)
	if b["qty"] != "0.00076" || b["price"] != "65432.18" {
		t.Errorf("bybit body: %v", b)
	}
}

// OKX swap: кількість у монетах → контракти (ctVal 0.01 BTC, lotSz 0.01).
func TestApplyRules_OKXSwapContracts(t *testing.T) {
	req := PlaceOrderRequest{Symbol: "BTC", Side: OrderSideBuy, Type: OrderTypeMarket,
		Category: OrderCategoryFutures, Quantity: 0.0537}
	r := InstrumentRules{TickSize: 0.1, QtyStep: 0.01, MinQty: 0.01, ContractValue: 0.01}

	got, err := applyRules(req, r)
	if err != nil {
		t.Fatal(err)
	}
	body := okxOrderBody(got)
	if body["sz"] != "5.37" || body["instId"] != "BTC-USDT-SWAP" || body["tdMode"] != "cross" {
		t.Errorf("okx body: %v", body)
	}
	// назовні — монети, кратні ctVal*lotSz
	if got.Quantity != 0.0537 {
		t.Errorf("base qty = %v", got.Quantity)
	}

	// ETH-USDT-SWAP: ctVal 0.1, lotSz 1 (цілі контракти) → 0.25 ETH = 2 контракти
	eth := PlaceOrderRequest{Symbol: "ETH", Side: OrderSideSell, Type: OrderTypeLimit,
		Category: OrderCategoryFutures, Quantity: 0.25, Price: 3012.345}
	got, err = applyRules(eth, InstrumentRules{TickSize: 0.01, QtyStep: 1, MinQty: 1, ContractValue: 0.1})
	if err != nil {
		t.Fatal(err)
	}
	body = okxOrderBody(got)
	if body["sz"] != "2" || body["px"] != "3012.35" || got.Quantity != 0.2 {
		t.Errorf("okx eth body=%v qty=%v", body, got.Quantity)
	}
}

func TestApplyRules_BelowMinimum(t *testing.T) {
	req := PlaceOrderRequest{Symbol: "BTC", Side: OrderSideBuy, Type: OrderTypeMarket,
		Category: OrderCategoryFutures, Quantity: 0.00005}
	_, err := applyRules(req, InstrumentRules{QtyStep: 0.01, MinQty: 0.01, ContractValue: 0.01})
	if err == nil || !strings.Contains(err.Error(), "below the exchange minimum") {
		t.Fatalf("want min error, got %v", err)
	}
	// рівно мінімум — проходить
	req.Quantity = 0.0001
	if _, err := applyRules(req, InstrumentRules{QtyStep: 0.01, MinQty: 0.01, ContractValue: 0.01}); err != nil {
		t.Errorf("exact minimum rejected: %v", err)
	}
}

// DCA на суму в USDT: кількість не чіпаємо, лише формат суми.
func TestApplyRules_QuoteBuyUntouched(t *testing.T) {
	r := dcaReq(OrderCategorySpot)
	got, err := applyRules(r, InstrumentRules{TickSize: 0.01, QtyStep: 0.001, MinQty: 0.001})
	if err != nil {
		t.Fatal(err)
	}
	if p := binanceOrderParams(got); p.Get("quoteOrderQty") != "50.00" || p.Has("quantity") {
		t.Errorf("binance: %v", p)
	}
}

func TestPrepareOrder_RulesUnavailable(t *testing.T) {
	failing := func(context.Context, string, OrderCategory) (InstrumentRules, error) {
		return InstrumentRules{}, errors.New("timeout")
	}
	req := PlaceOrderRequest{Symbol: "BTC", Side: OrderSideBuy, Type: OrderTypeMarket,
		Category: OrderCategoryFutures, Quantity: 0.05}

	// Binance / Bybit: ордер іде як є
	got, err := prepareOrder(context.Background(), req, failing, false)
	if err != nil || got.rules != nil {
		t.Errorf("soft: err=%v rules=%v", err, got.rules)
	}
	// OKX swap: без ctVal не відправляємо
	if _, err := prepareOrder(context.Background(), req, failing, true); err == nil {
		t.Error("okx swap without rules must fail")
	}
}

func TestFetchBinanceRules(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"symbols":[{"symbol":"BTCUSDT","filters":[
			{"filterType":"PRICE_FILTER","minPrice":"0.01","maxPrice":"1000000.00","tickSize":"0.01000000"},
			{"filterType":"LOT_SIZE","minQty":"0.00001000","maxQty":"9000.00000000","stepSize":"0.00001000"},
			{"filterType":"NOTIONAL","minNotional":"5.00000000"}]}]}`))
	}))
	defer srv.Close()

	all, err := fetchBinanceRules(context.Background(), srv.URL, "binance|spot|")
	if err != nil {
		t.Fatal(err)
	}
	r := all["binance|spot|BTCUSDT"]
	if r.TickSize != 0.01 || r.QtyStep != 0.00001 || r.MinQty != 0.00001 || r.ContractValue != 0 {
		t.Errorf("rules: %+v", r)
	}
}

func TestCachedRules(t *testing.T) {
	calls := 0
	fetch := func() (map[string]InstrumentRules, error) {
		calls++
		return map[string]InstrumentRules{"t|a": {TickSize: 1}, "t|b": {TickSize: 2}}, nil
	}
	if r, _ := cachedRules("t|a", fetch); r.TickSize != 1 {
		t.Errorf("a: %+v", r)
	}
	if r, _ := cachedRules("t|b", fetch); r.TickSize != 2 { // з того самого запиту
		t.Errorf("b: %+v", r)
	}
	if calls != 1 {
		t.Errorf("fetch calls = %d, want 1", calls)
	}
	if _, err := cachedRules("t|missing", fetch); err == nil {
		t.Error("missing instrument must fail")
	}
}
