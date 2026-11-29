package services

import "testing"

func TestMarketPrice_PerExchange(t *testing.T) {
	all := map[string]map[string]float64{
		"binance": {"BTCUSDT": 100, "ETHUSDT": 10},
		"okx":     {"BTC": 101},
		"bybit":   {"BTCUSDT": 102, "SOLUSDT": 5},
	}
	tests := []struct {
		exchange, symbol string
		want             float64
	}{
		{"binance", "BTC", 100},
		{"okx", "BTC", 101},   // своя ціна OKX, не Binance
		{"bybit", "BTC", 102}, // своя ціна Bybit
		{"okx", "ETH", 10},    // OKX не котирує — fallback Binance
		{"kraken", "SOL", 5},  // невідома біржа — fallback за пріоритетом
		{"okx", "USDT", 1},
		{"binance", "NOPE", 0},
	}
	for _, tt := range tests {
		if got := marketPrice(tt.exchange, tt.symbol, all); got != tt.want {
			t.Errorf("marketPrice(%s, %s) = %v, want %v", tt.exchange, tt.symbol, got, tt.want)
		}
	}
}
