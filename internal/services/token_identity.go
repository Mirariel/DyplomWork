package services

// TokenIdentityService визначає, який токен стоїть за тікером на кожній біржі (P-066).
//
// Джерела (усі публічні, без ключів бірж):
//   - CoinGecko /exchanges/{id}/tickers — для кожної пари біржі дає coin_id
//     (ELON/USDT на KuCoin → dogelon-mars, на Gate → echelon-token);
//   - CoinGecko /coins/list?include_platform=true — назви монет і адреси
//     контрактів у мережах;
//   - довідники валют Gate і KuCoin — повна назва, мережа і адреса контракту;
//     адреса зіставляється з CoinGecko, якщо тікера немає в його списку пар.
//
// Безкоштовний CoinGecko дозволяє кілька запитів на хвилину, тому запити йдуть
// з паузою, на 429 сервіс чекає Retry-After. Повне оновлення — кілька хвилин,
// раз на добу (задача token-identities в analytics).

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/okochadmytro/tradetracker/internal/models"
)

const (
	coingeckoBase       = "https://api.coingecko.com/api/v3"
	coingeckoGap        = 7 * time.Second // ~8 запитів/хв — у межах безкоштовного ліміту
	coingeckoKeyGap     = 2 * time.Second // з demo-ключем ліміт вищий
	coingeckoMaxPages   = 80
	coingeckoMaxRetries = 4
	// TokenIdentityMaxAge — як часто оновлювати довідник біржі.
	TokenIdentityMaxAge = 24 * time.Hour
)

// coingeckoExchangeIDs — id бірж у CoinGecko.
var coingeckoExchangeIDs = map[string]string{
	"binance": "binance",
	"okx":     "okex",
	"bybit":   "bybit_spot",
	"gate":    "gate",
	"kucoin":  "kucoin",
}

type TokenIdentityService struct {
	repo   *models.TokenIdentityRepository
	http   *http.Client
	logger *slog.Logger
	apiKey string // COINGECKO_API_KEY (demo), необов'язковий
	base   string
	gap    time.Duration
	last   time.Time // час останнього запиту до CoinGecko

	// для тестів
	gateURL, kucoinURL string
}

func NewTokenIdentityService(repo *models.TokenIdentityRepository, apiKey string, logger *slog.Logger) *TokenIdentityService {
	s := &TokenIdentityService{
		repo:      repo,
		http:      &http.Client{Timeout: 60 * time.Second},
		logger:    logger,
		apiKey:    apiKey,
		base:      coingeckoBase,
		gap:       coingeckoGap,
		gateURL:   "https://api.gateio.ws/api/v4/spot/currencies",
		kucoinURL: "https://api.kucoin.com/api/v3/currencies",
	}
	if apiKey != "" {
		s.gap = coingeckoKeyGap
	}
	return s
}

type cgCoin struct {
	ID        string            `json:"id"`
	Symbol    string            `json:"symbol"`
	Name      string            `json:"name"`
	Platforms map[string]string `json:"platforms"`
}

// exchangeCurrency — запис довідника валют біржі.
type exchangeCurrency struct {
	Name     string
	Chain    string
	Contract string
}

// RefreshStale оновлює біржі, довідник яких старший за TokenIdentityMaxAge.
func (s *TokenIdentityService) RefreshStale(ctx context.Context) {
	var stale []string
	for ex := range coingeckoExchangeIDs {
		t, err := s.repo.LastUpdated(ex)
		if err != nil {
			s.logger.Warn("token ids: last updated failed", "exchange", ex, "error", err)
			continue
		}
		if time.Since(t) >= TokenIdentityMaxAge {
			stale = append(stale, ex)
		}
	}
	if len(stale) == 0 {
		return
	}
	s.logger.Info("token ids: refresh started", "exchanges", stale)
	coins, err := s.coinList(ctx)
	if err != nil {
		s.logger.Warn("token ids: coin list failed", "error", err)
		return
	}
	for _, ex := range stale {
		if ctx.Err() != nil {
			return
		}
		items, err := s.resolveExchange(ctx, ex, coins)
		if err != nil {
			s.logger.Warn("token ids: exchange failed", "exchange", ex, "error", err)
		}
		if err := s.repo.ReplaceExchange(ex, items); err != nil {
			s.logger.Error("token ids: save failed", "exchange", ex, "error", err)
			continue
		}
		s.logger.Info("token ids: exchange updated", "exchange", ex, "symbols", len(items))
	}
}

// resolveExchange збирає ідентичності тікерів однієї біржі. Помилка одного
// джерела не скасовує інше: тоді повертається те, що вдалось, і помилка.
func (s *TokenIdentityService) resolveExchange(ctx context.Context, ex string, coins map[string]cgCoin) ([]models.TokenIdentity, error) {
	byContract := contractIndex(coins)

	tickers, tickErr := s.exchangeTickers(ctx, coingeckoExchangeIDs[ex])
	var currencies map[string]exchangeCurrency
	var curErr error
	switch ex {
	case "gate":
		currencies, curErr = s.gateCurrencies(ctx)
	case "kucoin":
		currencies, curErr = s.kucoinCurrencies(ctx)
	}

	symbols := make(map[string]bool, len(tickers)+len(currencies))
	for sym := range tickers {
		symbols[sym] = true
	}
	for sym := range currencies {
		symbols[sym] = true
	}

	items := make([]models.TokenIdentity, 0, len(symbols))
	for sym := range symbols {
		it := models.TokenIdentity{Exchange: ex, Symbol: sym}
		cur, hasCur := currencies[sym]
		if hasCur {
			it.CoinName = cur.Name
			if cur.Contract != "" {
				it.Chain, it.Contract = strPtr(cur.Chain), strPtr(cur.Contract)
			}
		}
		switch id, ok := tickers[sym]; {
		case ok && id != "":
			it.CoinID, it.Source = strPtr(id), "coingecko"
		case hasCur && cur.Contract != "" && byContract[strings.ToLower(cur.Contract)] != "":
			it.CoinID, it.Source = strPtr(byContract[strings.ToLower(cur.Contract)]), "contract"
		default:
			it.Source = "exchange"
		}
		if it.CoinID != nil {
			if c, ok := coins[*it.CoinID]; ok {
				it.CoinName = c.Name
			}
		}
		if it.CoinID == nil && it.Contract == nil {
			continue // нічого, що допомогло б відрізнити токен
		}
		items = append(items, it)
	}
	return items, errors.Join(tickErr, curErr)
}

// contractIndex — адреса контракту (у нижньому регістрі) → coin_id.
func contractIndex(coins map[string]cgCoin) map[string]string {
	idx := make(map[string]string)
	for id, c := range coins {
		for _, addr := range c.Platforms {
			if addr = strings.ToLower(strings.TrimSpace(addr)); addr != "" {
				idx[addr] = id
			}
		}
	}
	return idx
}

func (s *TokenIdentityService) coinList(ctx context.Context) (map[string]cgCoin, error) {
	var list []cgCoin
	if err := s.coingecko(ctx, "/coins/list?include_platform=true", &list); err != nil {
		return nil, err
	}
	out := make(map[string]cgCoin, len(list))
	for _, c := range list {
		out[c.ID] = c
	}
	return out, nil
}

// exchangeTickers — тікер бази пари до USDT → coin_id (усі сторінки).
func (s *TokenIdentityService) exchangeTickers(ctx context.Context, cgID string) (map[string]string, error) {
	out := make(map[string]string)
	for page := 1; page <= coingeckoMaxPages; page++ {
		var resp struct {
			Tickers []struct {
				Base   string `json:"base"`
				Target string `json:"target"`
				CoinID string `json:"coin_id"`
			} `json:"tickers"`
		}
		if err := s.coingecko(ctx, fmt.Sprintf("/exchanges/%s/tickers?page=%d", cgID, page), &resp); err != nil {
			if len(out) > 0 {
				return out, fmt.Errorf("page %d: %w", page, err)
			}
			return nil, err
		}
		for _, t := range resp.Tickers {
			if t.Target != "USDT" || t.CoinID == "" {
				continue
			}
			base := strings.ToUpper(t.Base)
			if _, seen := out[base]; !seen {
				out[base] = t.CoinID
			}
		}
		if len(resp.Tickers) < 100 {
			break
		}
	}
	return out, nil
}

// coingecko — GET з паузою між запитами і повтором на 429.
func (s *TokenIdentityService) coingecko(ctx context.Context, path string, dest any) error {
	for attempt := 0; ; attempt++ {
		if wait := s.gap - time.Since(s.last); wait > 0 {
			if err := sleepCtx(ctx, wait); err != nil {
				return err
			}
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, s.base+path, nil)
		if err != nil {
			return err
		}
		req.Header.Set("Accept", "application/json")
		if s.apiKey != "" {
			req.Header.Set("x-cg-demo-api-key", s.apiKey)
		}
		s.last = time.Now()
		resp, err := s.http.Do(req)
		if err != nil {
			return err
		}
		body, err := io.ReadAll(resp.Body)
		resp.Body.Close()
		if err != nil {
			return err
		}
		if resp.StatusCode == http.StatusTooManyRequests && attempt < coingeckoMaxRetries {
			wait := 60 * time.Second
			if sec, err := strconv.Atoi(resp.Header.Get("Retry-After")); err == nil && sec >= 0 {
				wait = time.Duration(sec) * time.Second
			}
			s.logger.Debug("token ids: coingecko rate limited", "path", path, "wait", wait)
			if err := sleepCtx(ctx, wait); err != nil {
				return err
			}
			continue
		}
		if resp.StatusCode != http.StatusOK {
			return fmt.Errorf("coingecko %s: HTTP %d", path, resp.StatusCode)
		}
		return json.Unmarshal(body, dest)
	}
}

func (s *TokenIdentityService) getJSON(ctx context.Context, url string, dest any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	resp, err := s.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("%s: HTTP %d", url, resp.StatusCode)
	}
	return json.NewDecoder(resp.Body).Decode(dest)
}

func (s *TokenIdentityService) gateCurrencies(ctx context.Context) (map[string]exchangeCurrency, error) {
	var list []struct {
		Currency string `json:"currency"`
		Name     string `json:"name"`
		Delisted bool   `json:"delisted"`
		Chains   []struct {
			Name string `json:"name"`
			Addr string `json:"addr"`
		} `json:"chains"`
	}
	if err := s.getJSON(ctx, s.gateURL, &list); err != nil {
		return nil, fmt.Errorf("gate currencies: %w", err)
	}
	out := make(map[string]exchangeCurrency, len(list))
	for _, c := range list {
		if c.Delisted || strings.Contains(c.Currency, "_") {
			continue // "USDT_ETH" — варіант мережі, не окрема монета
		}
		cur := exchangeCurrency{Name: c.Name}
		for _, ch := range c.Chains {
			if ch.Addr != "" {
				cur.Chain, cur.Contract = ch.Name, ch.Addr
				break
			}
		}
		out[strings.ToUpper(c.Currency)] = cur
	}
	return out, nil
}

func (s *TokenIdentityService) kucoinCurrencies(ctx context.Context) (map[string]exchangeCurrency, error) {
	var resp struct {
		Data []struct {
			Currency string `json:"currency"`
			FullName string `json:"fullName"`
			Chains   []struct {
				ChainName       string  `json:"chainName"`
				ContractAddress *string `json:"contractAddress"`
			} `json:"chains"`
		} `json:"data"`
	}
	if err := s.getJSON(ctx, s.kucoinURL, &resp); err != nil {
		return nil, fmt.Errorf("kucoin currencies: %w", err)
	}
	out := make(map[string]exchangeCurrency, len(resp.Data))
	for _, c := range resp.Data {
		cur := exchangeCurrency{Name: c.FullName}
		for _, ch := range c.Chains {
			if ch.ContractAddress != nil && *ch.ContractAddress != "" {
				cur.Chain, cur.Contract = ch.ChainName, *ch.ContractAddress
				break
			}
		}
		out[strings.ToUpper(c.Currency)] = cur
	}
	return out, nil
}

func sleepCtx(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

func strPtr(s string) *string { return &s }
