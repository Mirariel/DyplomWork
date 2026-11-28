package exchange

import (
	"math"
	"strconv"
	"testing"
)

func approx(a, b float64) bool { return math.Abs(a-b) < 1e-9 }

func TestOKXOrderClosesPosition(t *testing.T) {
	cases := []struct {
		o    okxArchiveOrder
		want bool
	}{
		{okxArchiveOrder{PosSide: "long", Side: "sell", AccFillSz: "1"}, true},
		{okxArchiveOrder{PosSide: "long", Side: "buy", AccFillSz: "1"}, false}, // відкриття long
		{okxArchiveOrder{PosSide: "short", Side: "buy", AccFillSz: "2"}, true},
		{okxArchiveOrder{PosSide: "net", Side: "sell", AccFillSz: "1", Pnl: "3.5"}, true},
		{okxArchiveOrder{PosSide: "net", Side: "buy", AccFillSz: "1", Pnl: "0"}, false}, // відкриття в net mode
		{okxArchiveOrder{PosSide: "net", Side: "buy", AccFillSz: "1", ReduceOnly: "true"}, true},
		{okxArchiveOrder{PosSide: "long", Side: "sell", AccFillSz: "0"}, false}, // не виконаний
	}
	for i, c := range cases {
		if got := okxOrderClosesPosition(c.o); got != c.want {
			t.Errorf("case %d %+v: got %v, want %v", i, c.o, got, c.want)
		}
	}
}

func TestOKXOrderToClosedTrade(t *testing.T) {
	// LONG: 10 контрактів × ctVal 0.01 BTC, вихід 60000, PnL +50 → вхід 59500
	tr := okxOrderToClosedTrade(okxArchiveOrder{
		InstId: "BTC-USDT-SWAP", Side: "sell", PosSide: "long", TdMode: "isolated",
		AvgPx: "60000", AccFillSz: "10", Pnl: "50", Fee: "-0.3", Lever: "20", UTime: "1767225600000",
	}, 0.01)
	if tr.Symbol != "BTC" || tr.Side != "LONG" || tr.Quantity != 10 || tr.MarginMode != "isolated" || tr.Leverage != 20 {
		t.Errorf("long trade = %+v", tr)
	}
	if !approx(tr.EntryPrice, 59500) || !approx(tr.Fee, 0.3) || !approx(tr.NotionalEntryUsd, 5950) || tr.ClosedAt != 1767225600000 || tr.OpenedAt != 0 {
		t.Errorf("long derived fields = %+v", tr)
	}

	// net mode, buy закриває SHORT: вихід 2.29, PnL +29.4668 на 242 × ctVal 1 → вхід 2.411763…
	tr = okxOrderToClosedTrade(okxArchiveOrder{
		InstId: "GRAM-USDT-SWAP", Side: "buy", PosSide: "net", TdMode: "cross",
		AvgPx: "2.29", AccFillSz: "242", Pnl: "29.4668", Lever: "30",
	}, 1)
	if tr.Side != "SHORT" || !approx(tr.EntryPrice, 2.29+29.4668/242) {
		t.Errorf("short (net) trade = %+v", tr)
	}
	// збиткова SHORT: вхід нижче виходу
	tr = okxOrderToClosedTrade(okxArchiveOrder{Side: "buy", PosSide: "short", AvgPx: "100", AccFillSz: "1", Pnl: "-5"}, 1)
	if !approx(tr.EntryPrice, 95) || tr.MarginMode != "cross" {
		t.Errorf("losing short = %+v", tr)
	}
}

// fakeOKXOrders: по instType — ордери від найновіших; after = ordId-курсор.
type fakeOKXOrders struct {
	byType map[string][]okxArchiveOrder
	calls  int
}

func (f *fakeOKXOrders) fetch(instType, after string) (string, []okxArchiveOrder, error) {
	f.calls++
	all := f.byType[instType]
	start := 0
	if after != "" {
		for i, o := range all {
			if o.OrdId == after {
				start = i + 1
				break
			}
		}
	}
	end := start + okxHistoryPageLimit
	if end > len(all) {
		end = len(all)
	}
	return "0", all[start:end], nil
}

func genOrders(n int, newestMs, stepMs int64) []okxArchiveOrder {
	out := make([]okxArchiveOrder, n)
	for i := range out {
		ts := strconv.FormatInt(newestMs-int64(i)*stepMs, 10)
		side, pnl := "sell", "1"
		if i%2 == 1 { // кожен другий — відкриття
			side, pnl = "buy", "0"
		}
		out[i] = okxArchiveOrder{InstId: "BTC-USDT-SWAP", OrdId: "o" + strconv.Itoa(i), Side: side,
			PosSide: "net", AccFillSz: "1", AvgPx: "100", Pnl: pnl, CTime: ts, UTime: ts}
	}
	return out
}

func TestCollectClosingOrders(t *testing.T) {
	newest := int64(1_800_000_000_000)
	f := &fakeOKXOrders{byType: map[string][]okxArchiveOrder{
		"SWAP":    genOrders(250, newest, 60_000),
		"FUTURES": genOrders(3, newest, 60_000),
	}}
	// усе: 250 SWAP (125 закривальних) + 3 FUTURES (2 закривальні; ordId перетинаються з SWAP →
	// у реальному OKX ordId унікальні; тут дублікати свідомо відкидаються)
	got, err := collectClosingOrders(f.fetch, 0, newest, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 125 {
		t.Errorf("closing orders = %d, want 125", len(got))
	}

	// вікно [start, end]: лише ордери між 10-ю і 59-ю хвилиною → закривальні з парними індексами 10..58
	f = &fakeOKXOrders{byType: map[string][]okxArchiveOrder{"SWAP": genOrders(250, newest, 60_000)}}
	got, err = collectClosingOrders(f.fetch, newest-58*60_000, newest-10*60_000, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 25 {
		t.Errorf("closing orders in window = %d, want 25", len(got))
	}
	if f.calls != 1+1+1 { // SWAP: 1 сторінка (старші за start) + FUTURES + MARGIN порожні
		t.Errorf("requests = %d, want 3 (stop paging once older than window)", f.calls)
	}
}
