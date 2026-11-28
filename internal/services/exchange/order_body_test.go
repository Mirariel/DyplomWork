package exchange

import "testing"

func dcaReq(cat OrderCategory) PlaceOrderRequest {
	return PlaceOrderRequest{Symbol: "BTCUSDT", Side: OrderSideBuy, Type: OrderTypeMarket,
		Category: cat, Quantity: 0.000769231, QuoteAmount: 50}
}

func TestBaseSymbol(t *testing.T) {
	for in, want := range map[string]string{"BTCUSDT": "BTC", "btc": "BTC", "ETH-USDT": "ETH", "USDC": "USDC", " sol ": "SOL"} {
		if got := BaseSymbol(in); got != want {
			t.Errorf("BaseSymbol(%q) = %q, want %q", in, got, want)
		}
	}
}

// Символ з суфіксом USDT не подвоюється (раніше "BTCUSDTUSDT").
func TestOrderSymbols_NoDoubleQuote(t *testing.T) {
	if s := binanceSymbol("BTCUSDT", OrderCategorySpot); s != "BTCUSDT" {
		t.Errorf("binance: %s", s)
	}
	if s := bybitSymbol("BTCUSDT"); s != "BTCUSDT" {
		t.Errorf("bybit: %s", s)
	}
	if s := okxSymbol("BTCUSDT", OrderCategorySpot); s != "BTC-USDT" {
		t.Errorf("okx spot: %s", s)
	}
	if s := okxSymbol("ETH", OrderCategoryFutures); s != "ETH-USDT-SWAP" {
		t.Errorf("okx swap: %s", s)
	}
}

// DCA (spot market buy з QuoteAmount) — купівля на суму в USDT.
func TestOrderBody_QuoteBuy(t *testing.T) {
	r := dcaReq(OrderCategorySpot)

	bp := binanceOrderParams(r)
	if bp.Get("quoteOrderQty") != "50.00" || bp.Has("quantity") || bp.Get("symbol") != "BTCUSDT" {
		t.Errorf("binance: %v", bp)
	}
	ob := okxOrderBody(r)
	if ob["sz"] != "50.00" || ob["tgtCcy"] != "quote_ccy" || ob["instId"] != "BTC-USDT" {
		t.Errorf("okx: %v", ob)
	}
	bb := bybitOrderBody(r)
	if bb["qty"] != "50.00" || bb["marketUnit"] != "quoteCoin" || bb["symbol"] != "BTCUSDT" {
		t.Errorf("bybit: %v", bb)
	}
}

// Spot market buy за кількістю (ручні / смарт-ордери): OKX і Bybit мають
// явно отримати базову валюту, інакше читають кількість як суму в USDT.
func TestOrderBody_BaseQtyMarketBuy(t *testing.T) {
	r := dcaReq(OrderCategorySpot)
	r.QuoteAmount = 0

	if bp := binanceOrderParams(r); bp.Get("quantity") != "0.00076923" || bp.Has("quoteOrderQty") {
		t.Errorf("binance: %v", bp)
	}
	if ob := okxOrderBody(r); ob["tgtCcy"] != "base_ccy" || ob["sz"] != "0.00076923" {
		t.Errorf("okx: %v", ob)
	}
	if bb := bybitOrderBody(r); bb["marketUnit"] != "baseCoin" {
		t.Errorf("bybit: %v", bb)
	}
}

// Futures, limit і sell не змінюються: QuoteAmount ігнорується, одиниць не додаємо.
func TestOrderBody_QuoteAmountIgnored(t *testing.T) {
	cases := []PlaceOrderRequest{
		dcaReq(OrderCategoryFutures),
		{Symbol: "BTC", Side: OrderSideSell, Type: OrderTypeMarket, Category: OrderCategorySpot, Quantity: 1, QuoteAmount: 50},
		{Symbol: "BTC", Side: OrderSideBuy, Type: OrderTypeLimit, Category: OrderCategorySpot, Quantity: 1, Price: 100, QuoteAmount: 50},
	}
	for i, r := range cases {
		if bp := binanceOrderParams(r); bp.Has("quoteOrderQty") || !bp.Has("quantity") {
			t.Errorf("case %d binance: %v", i, bp)
		}
		if ob := okxOrderBody(r); ob["tgtCcy"] != "" {
			t.Errorf("case %d okx: %v", i, ob)
		}
		if bb := bybitOrderBody(r); bb["marketUnit"] != nil {
			t.Errorf("case %d bybit: %v", i, bb)
		}
	}
}
