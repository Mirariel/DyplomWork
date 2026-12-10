package services

import (
	"testing"

	"github.com/okochadmytro/tradetracker/internal/models"
)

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
	got := byKey(findArbitrage(prices, nil, 0.1))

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
	all := findArbitrage(prices, nil, 0.1)
	if all[len(all)-1].Symbol != "MA" {
		t.Errorf("mismatch rows must go last: %v", all)
	}
}

func TestClusterPrices_ThreeWay(t *testing.T) {
	// 2 біржі з одним токеном, 1 — з іншим: більшість перемагає
	main, ex, mm := clusterPrices([]ExchangePrice{{Exchange: "a", Price: 10}, {Exchange: "b", Price: 10.5}, {Exchange: "c", Price: 0.01}})
	if mm || len(main) != 2 || len(ex) != 1 || ex[0].Exchange != "c" {
		t.Errorf("main=%v ex=%v mismatch=%v", main, ex, mm)
	}
	// три різні ціни — нічия
	if _, _, mm := clusterPrices([]ExchangePrice{{Exchange: "a", Price: 1}, {Exchange: "b", Price: 100}, {Exchange: "c", Price: 10000}}); !mm {
		t.Error("three different tokens must be a mismatch")
	}
}

func ident(coinID, name string) models.TokenIdentity {
	return models.TokenIdentity{CoinID: &coinID, CoinName: name, Source: "coingecko"}
}

// ELON: Dogelon Mars на binance / kucoin / okx, Echelon на gate і bybit.
// Порівнюються лише однакові токени, обидва — окремими рядками.
func TestFindArbitrage_ByIdentity(t *testing.T) {
	prices := map[string]map[string]float64{
		"binance": {"ELONUSDT": 0.00000020},
		"kucoin":  {"ELONUSDT": 0.00000021},
		"okx":     {"ELONUSDT": 0.000000205}, // без ідентичності — приєднається за ціною
		"gate":    {"ELONUSDT": 0.0200},
		"bybit":   {"ELONUSDT": 0.0206},
	}
	ids := map[string]map[string]models.TokenIdentity{
		"binance": {"ELON": ident("dogelon-mars", "Dogelon Mars")},
		"kucoin":  {"ELON": ident("dogelon-mars", "Dogelon Mars")},
		"gate":    {"ELON": ident("echelon-token", "Echelon")},
		"bybit":   {"ELON": ident("echelon-token", "Echelon")},
	}
	got := findArbitrage(prices, ids, 0.1)
	if len(got) != 2 {
		t.Fatalf("want 2 rows (one per token), got %+v", got)
	}
	by := map[string]ArbitrageOpportunity{}
	for _, o := range got {
		by[o.CoinID] = o
	}
	dog, ech := by["dogelon-mars"], by["echelon-token"]
	if dog.BuyExchange != "binance" || dog.SellExchange != "kucoin" || dog.Mismatch || dog.CoinName != "Dogelon Mars" {
		t.Errorf("dogelon = %+v", dog)
	}
	if dog.Verified {
		t.Error("dogelon group includes okx matched by price only — must not be Verified")
	}
	if ech.BuyExchange != "gate" || ech.SellExchange != "bybit" || !ech.Verified || ech.SpreadPct < 2.9 || ech.SpreadPct > 3.1 {
		t.Errorf("echelon = %+v", ech)
	}
	if len(dog.OtherTokens) != 1 || dog.OtherTokens[0].CoinName != "Echelon" ||
		len(dog.OtherTokens[0].Exchanges) != 2 {
		t.Errorf("dogelon other tokens = %+v", dog.OtherTokens)
	}
}

// Той самий токен, але одна біржа з ціною в рази вищою (замерзлий ринок) —
// вона виключається, а не дає спред у сотні відсотків.
func TestFindArbitrage_SameTokenFrozenMarket(t *testing.T) {
	prices := map[string]map[string]float64{
		"binance": {"DENTUSDT": 0.000038},
		"gate":    {"DENTUSDT": 0.0000204},
		"kucoin":  {"DENTUSDT": 0.0000209},
	}
	ids := map[string]map[string]models.TokenIdentity{
		"binance": {"DENT": ident("dent", "Dent")},
		"gate":    {"DENT": ident("dent", "Dent")},
		"kucoin":  {"DENT": ident("dent", "Dent")},
	}
	got := findArbitrage(prices, ids, 0.1)
	if len(got) != 1 || !got[0].Verified || len(got[0].Excluded) != 1 || got[0].Excluded[0].Exchange != "binance" {
		t.Fatalf("got %+v", got)
	}
}

// Різні токени з однаковим тікером, по одній біржі кожен — порівнювати нічого.
func TestFindArbitrage_DifferentTokensNoPair(t *testing.T) {
	prices := map[string]map[string]float64{
		"gate":  {"MAUSDT": 0.0000313},
		"bybit": {"MAUSDT": 668.64},
	}
	ids := map[string]map[string]models.TokenIdentity{
		"gate":  {"MA": ident("mind-ai", "Mind AI")},
		"bybit": {"MA": ident("mastercard-tokenized", "Mastercard")},
	}
	if got := findArbitrage(prices, ids, 0.1); len(got) != 0 {
		t.Fatalf("different tokens must not be compared: %+v", got)
	}
}

// NOM: CoinGecko дав KuCoin застарілий coin_id (onomy-protocol), але контракт
// той самий, що в Gate (nomina) — це один токен, рядок один.
func TestFindArbitrage_SameContractDifferentCoinID(t *testing.T) {
	addr := "0x6E6F6d696E61"
	addrLower := "0x6e6f6d696e61"
	gate := ident("nomina", "Nomina")
	gate.Contract = &addr
	ku := ident("onomy-protocol", "Nomina")
	ku.Contract = &addrLower
	prices := map[string]map[string]float64{
		"binance": {"NOMUSDT": 0.000970},
		"gate":    {"NOMUSDT": 0.000976},
		"kucoin":  {"NOMUSDT": 0.000990},
	}
	ids := map[string]map[string]models.TokenIdentity{
		"binance": {"NOM": ident("nomina", "Nomina")},
		"gate":    {"NOM": gate},
		"kucoin":  {"NOM": ku},
	}
	got := findArbitrage(prices, ids, 0.1)
	if len(got) != 1 || got[0].CoinID != "nomina" || got[0].BuyExchange != "binance" ||
		got[0].SellExchange != "kucoin" || !got[0].Verified || len(got[0].OtherTokens) != 0 {
		t.Fatalf("got %+v", got)
	}
}

// ACE: у Gate лише контракт, якого немає в CoinGecko, — приєднується до
// групи endurance за ціною; замерзлий ринок KuCoin виключається.
func TestFindArbitrage_WeakContractJoinsByPrice(t *testing.T) {
	gateAddr, kuAddr := "0xaa14", "0xc27a"
	ku := ident("endurance", "Fusionist")
	ku.Contract = &kuAddr
	prices := map[string]map[string]float64{
		"binance": {"ACEUSDT": 0.0759},
		"kucoin":  {"ACEUSDT": 0.04087},
		"gate":    {"ACEUSDT": 0.07553},
		"bybit":   {"ACEUSDT": 0.0757},
	}
	ids := map[string]map[string]models.TokenIdentity{
		"binance": {"ACE": ident("endurance", "Fusionist")},
		"kucoin":  {"ACE": ku},
		"gate":    {"ACE": {CoinName: "Fusionist", Contract: &gateAddr, Source: "exchange"}},
	}
	got := findArbitrage(prices, ids, 0.1)
	if len(got) != 1 {
		t.Fatalf("want one ACE row, got %+v", got)
	}
	o := got[0]
	if o.CoinID != "endurance" || o.Mismatch || o.Verified || o.BuyExchange != "gate" || o.SellExchange != "binance" ||
		len(o.Excluded) != 1 || o.Excluded[0].Exchange != "kucoin" || len(o.OtherTokens) != 0 {
		t.Fatalf("got %+v", o)
	}
}
