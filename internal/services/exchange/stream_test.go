package exchange

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/fasthttp/websocket"
)

func TestParseTickers(t *testing.T) {
	b := parseBinanceMiniTickers([]byte(`[{"e":"24hrMiniTicker","s":"BTCUSDT","c":"65000.10"},{"s":"ETHBTC","c":"0.05"},{"s":"ETHUSDT","c":"3000"}]`))
	if b["BTC"] != 65000.10 || b["ETH"] != 3000 || len(b) != 2 {
		t.Errorf("binance: %v", b)
	}
	o := parseOKXTickers([]byte(`{"arg":{"channel":"tickers","instId":"BTC-USDT"},"data":[{"instId":"BTC-USDT","last":"64999.9"}]}`))
	if o["BTC"] != 64999.9 || len(o) != 1 {
		t.Errorf("okx: %v", o)
	}
	if p := parseOKXTickers([]byte("pong")); p != nil {
		t.Errorf("okx pong: %v", p)
	}
	y := parseBybitTicker([]byte(`{"topic":"tickers.SOLUSDT","type":"snapshot","data":{"symbol":"SOLUSDT","lastPrice":"150.25"}}`))
	if y["SOL"] != 150.25 || len(y) != 1 {
		t.Errorf("bybit: %v", y)
	}
	if p := parseBybitTicker([]byte(`{"success":true,"op":"subscribe"}`)); p != nil {
		t.Errorf("bybit ack: %v", p)
	}
}

// Фейкова біржа: приймає підписку, відповідає тикером, рахує пінги.
func fakeStreamServer(t *testing.T, reply func(sub []byte) []byte) (url string, subs chan []byte) {
	t.Helper()
	subs = make(chan []byte, 10)
	up := websocket.Upgrader{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := up.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer c.Close()
		for {
			_, msg, err := c.ReadMessage()
			if err != nil {
				return
			}
			subs <- msg
			if out := reply(msg); out != nil {
				_ = c.WriteMessage(websocket.TextMessage, out)
			}
		}
	}))
	t.Cleanup(srv.Close)
	return "ws" + strings.TrimPrefix(srv.URL, "http"), subs
}

func runUntilPrice(t *testing.T, st TickerStream, symbols []string) map[string]float64 {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var (
		mu  sync.Mutex
		got map[string]float64
	)
	err := st.Run(ctx, symbols, func(p map[string]float64) {
		mu.Lock()
		got = p
		mu.Unlock()
		cancel()
	})
	if err != context.Canceled {
		t.Fatalf("Run returned %v, want context.Canceled", err)
	}
	mu.Lock()
	defer mu.Unlock()
	return got
}

func TestOKXStream_SubscribesAndParses(t *testing.T) {
	url, subs := fakeStreamServer(t, func(sub []byte) []byte {
		return []byte(`{"arg":{"channel":"tickers","instId":"ETH-USDT"},"data":[{"instId":"ETH-USDT","last":"3001.5"}]}`)
	})
	got := runUntilPrice(t, okxStream{url: url}, []string{"BTC", "ETH"})
	if got["ETH"] != 3001.5 {
		t.Fatalf("prices = %v", got)
	}
	var sub struct {
		Op   string `json:"op"`
		Args []struct {
			Channel, InstID string
		} `json:"args"`
	}
	if err := json.Unmarshal(<-subs, &sub); err != nil {
		t.Fatal(err)
	}
	if sub.Op != "subscribe" || len(sub.Args) != 2 || sub.Args[1].InstID != "ETH-USDT" || sub.Args[0].Channel != "tickers" {
		t.Errorf("subscribe = %+v", sub)
	}
}

// Кожен топік — окремим запитом: Bybit відхиляє весь запит через один
// невідомий символ, решта підписок мусить працювати.
func TestBybitStream_OneTopicPerSubscribe(t *testing.T) {
	var n int
	url, subs := fakeStreamServer(t, func([]byte) []byte {
		n++
		switch n {
		case 2:
			return []byte(`{"success":false,"ret_msg":"Invalid symbol :[tickers.NOSUCHUSDT]","op":"subscribe"}`)
		case 3:
			return []byte(`{"topic":"tickers.SOLUSDT","data":{"symbol":"SOLUSDT","lastPrice":"1.5"}}`)
		}
		return nil
	})
	got := runUntilPrice(t, bybitStream{url: url}, []string{"BTC", "NOSUCH", "SOL"})
	if got["SOL"] != 1.5 {
		t.Fatalf("prices = %v", got)
	}
	for _, want := range []string{"tickers.BTCUSDT", "tickers.NOSUCHUSDT", "tickers.SOLUSDT"} {
		var sub struct{ Args []string }
		_ = json.Unmarshal(<-subs, &sub)
		if len(sub.Args) != 1 || sub.Args[0] != want {
			t.Errorf("subscribe args = %v, want [%s]", sub.Args, want)
		}
	}
}

func TestStream_ServerCloseReturnsError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		up := websocket.Upgrader{}
		if c, err := up.Upgrade(w, r, nil); err == nil {
			_ = c.Close() // біржа розірвала з'єднання
		}
	}))
	defer srv.Close()
	err := binanceStream{url: "ws" + strings.TrimPrefix(srv.URL, "http")}.Run(context.Background(), nil, func(map[string]float64) {})
	if err == nil || err == context.Canceled {
		t.Fatalf("want read error, got %v", err)
	}
}
