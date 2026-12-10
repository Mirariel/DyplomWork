package services

import "testing"

func byKey(opps []ArbitrageOpportunity) map[string]ArbitrageOpportunity {
	m := make(map[string]ArbitrageOpportunity, len(opps))
	for _, o := range opps {
		m[o.Symbol] = o
	}
	return m
}

func TestFindArbitrage(t *testing.T) {
	prices := map[string]map[string]float64{
		"binance": {"BTCUSDT": 60000, "BTC": 60000, "ELONUSDT": 0.0000002, "SOLUSDT": 150, "USDCUSDT": 1},
		"okx":     {"BTCUSDT": 60300, "ELONUSDT": 0.00000021, "SOLUSDT": 151},
		"gate":    {"BTCUSDT": 60100, "ELONUSDT": 0.02, "SOLUSDT": 150.5, "USDCUSDT": 1.001},
		"bybit":   {"MAUSDT": 668.64, "PEPEUSDT": 0.000009},
		"kucoin":  {"MAUSDT": 0.0000313, "PEPEUSDT": 0.0000092},
	}
	got := byKey(findArbitrage(prices, 0.1))

	// той самий токен — звичайний спред
	btc := got["BTC"]
	if btc.BuyExchange != "binance" || btc.SellExchange != "okx" || btc.Mismatch || len(btc.Excluded) != 0 {
		t.Errorf("BTC = %+v", btc)
	}
	// ELON: дві біржі з дрібною ціною, gate — інший токен (×100000)
	elon := got["ELON"]
	if elon.Mismatch || elon.BuyExchange != "binance" || elon.SellExchange != "okx" ||
		len(elon.Excluded) != 1 || elon.Excluded[0].Exchange != "gate" {
		t.Errorf("ELON = %+v", elon)
	}
	if elon.SpreadPct > 6 {
		t.Errorf("ELON spread %.1f%% must be within the cluster", elon.SpreadPct)
	}
	// MA: одна біржа проти однієї, ціни в 20 млн разів різні — невідомо, хто правий
	if ma := got["MA"]; !ma.Mismatch {
		t.Errorf("MA = %+v, want Mismatch", ma)
	}
	// дрібна ціна не губиться: PEPE 0.000009 vs 0.0000092 — 2.2%
	if pepe := got["PEPE"]; pepe.Mismatch || pepe.SpreadPct < 2 || pepe.SpreadPct > 2.3 {
		t.Errorf("PEPE = %+v", pepe)
	}
	// стейблкоїни не порівнюються
	if _, ok := got["USDC"]; ok {
		t.Error("USDC must be skipped")
	}
	// достовірні — першими
	all := findArbitrage(prices, 0.1)
	if all[len(all)-1].Symbol != "MA" {
		t.Errorf("mismatch rows must go last: %v", all)
	}
}

func TestClusterPrices_ThreeWay(t *testing.T) {
	// 2 біржі з одним токеном, 1 — з іншим: більшість перемагає
	main, ex, mm := clusterPrices([]ExchangePrice{{"a", 10}, {"b", 10.5}, {"c", 0.01}})
	if mm || len(main) != 2 || len(ex) != 1 || ex[0].Exchange != "c" {
		t.Errorf("main=%v ex=%v mismatch=%v", main, ex, mm)
	}
	// три різні ціни — нічия
	if _, _, mm := clusterPrices([]ExchangePrice{{"a", 1}, {"b", 100}, {"c", 10000}}); !mm {
		t.Error("three different tokens must be a mismatch")
	}
}
