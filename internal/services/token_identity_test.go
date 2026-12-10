package services

import (
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/okochadmytro/tradetracker/internal/models"
)

// Фейкові CoinGecko, Gate і KuCoin: ELON на KuCoin — Dogelon (за тікером CoinGecko),
// на Gate — Echelon (тікера в CoinGecko немає, зіставлено за контрактом).
func fakeIdentitySources(t *testing.T) (cg, gate, kucoin *httptest.Server, calls *int) {
	t.Helper()
	n := 0
	cg = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n++
		if n == 1 { // перший запит — 429 — сервіс має почекати й повторити
			w.Header().Set("Retry-After", "0")
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		switch {
		case strings.HasPrefix(r.URL.Path, "/coins/list"):
			_, _ = w.Write([]byte(`[
				{"id":"dogelon-mars","symbol":"elon","name":"Dogelon Mars","platforms":{"ethereum":"0x761D38e5ddf6ccf6Cf7c55759d5210750B5D60F3"}},
				{"id":"echelon-token","symbol":"elon","name":"Echelon","platforms":{"aptos":"0xfc08"}}]`))
		case r.URL.Path == "/exchanges/kucoin/tickers":
			_, _ = w.Write([]byte(`{"tickers":[{"base":"ELON","target":"USDT","coin_id":"dogelon-mars"},{"base":"ELON","target":"BTC","coin_id":"dogelon-mars"}]}`))
		case r.URL.Path == "/exchanges/gate/tickers":
			_, _ = w.Write([]byte(`{"tickers":[]}`))
		default:
			http.NotFound(w, r)
		}
	}))
	gate = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`[{"currency":"ELON","name":"Echelon","delisted":false,"chains":[{"name":"APT","addr":"0xFC08"}]},
			{"currency":"USDT_ETH","name":"Tether","chains":[{"name":"ETH","addr":"0xdac1"}]},
			{"currency":"OLD","name":"Old","delisted":true,"chains":[{"name":"ETH","addr":"0x01"}]}]`))
	}))
	kucoin = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"data":[{"currency":"ELON","fullName":"Dogelon","chains":[{"chainName":"ERC20","contractAddress":"0x761d38e5ddf6ccf6cf7c55759d5210750b5d60f3"}]}]}`))
	}))
	t.Cleanup(func() { cg.Close(); gate.Close(); kucoin.Close() })
	return cg, gate, kucoin, &n
}

func TestTokenIdentityService_ResolveExchange(t *testing.T) {
	cg, gate, kucoin, calls := fakeIdentitySources(t)
	s := NewTokenIdentityService(nil, "", slog.Default())
	s.base, s.gateURL, s.kucoinURL, s.gap = cg.URL, gate.URL+"/", kucoin.URL+"/", 0

	coins, err := s.coinList(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if *calls != 2 {
		t.Fatalf("coin list must retry after 429: calls=%d", *calls)
	}

	ku, err := s.resolveExchange(context.Background(), "kucoin", coins)
	if err != nil || len(ku) != 1 || *ku[0].CoinID != "dogelon-mars" || ku[0].Source != "coingecko" ||
		ku[0].CoinName != "Dogelon Mars" || *ku[0].Chain != "ERC20" {
		t.Fatalf("kucoin = %+v err=%v", ku, err)
	}

	ga, err := s.resolveExchange(context.Background(), "gate", coins)
	if err != nil || len(ga) != 1 {
		t.Fatalf("gate = %+v err=%v (network variants and delisted must be skipped)", ga, err)
	}
	if *ga[0].CoinID != "echelon-token" || ga[0].Source != "contract" || ga[0].CoinName != "Echelon" {
		t.Errorf("gate ELON = %+v", ga[0])
	}
}

func TestTokenIdentityRepository(t *testing.T) {
	db, up := migrateTestDB(t, 26)
	up()
	repo := models.NewTokenIdentityRepository(db)

	id := "dogelon-mars"
	if err := repo.ReplaceExchange("kucoin", []models.TokenIdentity{{Symbol: "ELON", CoinID: &id, CoinName: "Dogelon Mars", Source: "coingecko"}}); err != nil {
		t.Fatal(err)
	}
	// порожній набір не стирає довідник
	if err := repo.ReplaceExchange("kucoin", nil); err != nil {
		t.Fatal(err)
	}
	all, err := repo.All()
	if err != nil || *all["kucoin"]["ELON"].CoinID != "dogelon-mars" {
		t.Fatalf("all = %+v err=%v", all, err)
	}
	if ts, err := repo.LastUpdated("kucoin"); err != nil || ts.IsZero() {
		t.Fatalf("last updated = %v err=%v", ts, err)
	}
	if ts, _ := repo.LastUpdated("gate"); !ts.IsZero() {
		t.Fatalf("gate must be empty, got %v", ts)
	}
}
