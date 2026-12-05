package exchange

import "testing"

func TestDemoRouting(t *testing.T) {
	real, demo := Credentials{}, Credentials{Demo: true}

	cases := []struct{ name, got, want string }{
		{"binance spot", binanceOrderURL(real, OrderCategorySpot), "https://api.binance.com/api/v3/order"},
		{"binance spot demo", binanceOrderURL(demo, OrderCategorySpot), "https://demo-api.binance.com/api/v3/order"},
		{"binance futures demo", binanceStatusURL(demo, OrderCategoryFutures), "https://demo-fapi.binance.com/fapi/v1/order"},
		{"bybit", bybitBase(real), "https://api.bybit.com"},
		{"bybit demo", bybitBase(demo), "https://api-demo.bybit.com"},
	}
	for _, c := range cases {
		if c.got != c.want {
			t.Errorf("%s: %s, want %s", c.name, c.got, c.want)
		}
	}

	o := &OKX{}
	if h := o.authHeaders("GET", "/api/v5/account/balance", "", demo); h[okxDemoHeader] != "1" {
		t.Errorf("okx demo: header %q missing", okxDemoHeader)
	}
	if h := o.authHeaders("GET", "/api/v5/account/balance", "", real); h[okxDemoHeader] != "" {
		t.Errorf("okx real: unexpected %q header", okxDemoHeader)
	}

	for ex, want := range map[string]bool{"binance": true, "okx": true, "bybit": true, "gate": false, "kraken": false} {
		if SupportsDemo(ex) != want {
			t.Errorf("SupportsDemo(%s) = %v", ex, !want)
		}
	}
}
