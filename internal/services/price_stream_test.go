package services

import (
	"log/slog"
	"testing"

	"github.com/okochadmytro/tradetracker/internal/cache"
)

func TestPriceStreamer_ApplyFlush(t *testing.T) {
	store := cache.NewMemoryPriceStore()
	flushed := 0
	s := NewPriceStreamer(&PriceService{cache: store}, slog.Default(), func() { flushed++ })
	s.snapshot["okx"] = map[string]float64{"BTC": 60000, "BTCUSDT": 60000, "ETH": 3000, "ETHUSDT": 3000}
	s.snapshot["binance"] = map[string]float64{"BTC": 60010}

	s.apply("okx", map[string]float64{"BTC": 61000})
	s.apply("binance", map[string]float64{"SOL": 150})
	s.flush()

	okx, ok := store.Get("okx")
	if !ok || okx["BTC"] != 61000 || okx["BTCUSDT"] != 61000 || okx["ETH"] != 3000 {
		t.Fatalf("okx cache = %v", okx)
	}
	bin, _ := store.Get("binance")
	if bin["SOL"] != 150 || bin["BTC"] != 60010 || bin["SOLUSDT"] != 150 {
		t.Fatalf("binance cache = %v (both BTC and BTCUSDT keys, like REST)", bin)
	}
	if flushed != 1 {
		t.Fatalf("onFlush calls = %d", flushed)
	}

	// нічого не змінилось — ні запису, ні події
	s.flush()
	if flushed != 1 {
		t.Fatalf("flush without changes called onFlush")
	}

	// кеш — копія: подальші зміни потоку не протікають у вже записане
	s.apply("okx", map[string]float64{"ETH": 1})
	if okx["ETH"] != 3000 {
		t.Fatalf("cached map mutated by stream: %v", okx)
	}
}
