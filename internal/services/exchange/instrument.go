package exchange

// Правила інструмента (крок ціни, крок і мінімум кількості, розмір контракту)
// і підгонка ордера під них перед відправкою на біржу.
//
// Біржі відхиляють ордер, якщо ціна не кратна кроку ціни (Binance: PRICE_FILTER,
// OKX: tickSz, Bybit: priceFilter.tickSize) або кількість не кратна кроку лоту
// (LOT_SIZE / lotSz / qtyStep). OKX swap до того ж приймає кількість у контрактах
// (BTC-USDT-SWAP: 1 контракт = 0.01 BTC), а не в монетах.
//
// Правила беруться з публічних ендпоінтів і кешуються в пам'яті.

import (
	"context"
	"fmt"
	"math"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/shopspring/decimal"
)

// InstrumentRules — обмеження біржі на ордер. Нуль у полі — обмеження немає.
type InstrumentRules struct {
	TickSize float64 // крок ціни
	QtyStep  float64 // крок кількості (в одиницях ордера: монети або контракти)
	MinQty   float64 // мінімальна кількість (в одиницях ордера)
	// ContractValue — скільки базової монети в одному контракті. 0 — ордер у монетах.
	ContractValue float64
}

const instrumentTTL = 6 * time.Hour

type instrumentEntry struct {
	rules     InstrumentRules
	fetchedAt time.Time
}

var (
	instrumentMu    sync.Mutex
	instrumentCache = map[string]instrumentEntry{}
)

// cachedRules повертає правила з кешу або викликає fetch.
// fetch може повернути правила й для інших інструментів (Binance futures
// віддає весь список одним запитом) — їх теж кладемо в кеш.
func cachedRules(key string, fetch func() (map[string]InstrumentRules, error)) (InstrumentRules, error) {
	instrumentMu.Lock()
	e, ok := instrumentCache[key]
	instrumentMu.Unlock()
	if ok && time.Since(e.fetchedAt) < instrumentTTL {
		return e.rules, nil
	}

	all, err := fetch()
	if err != nil {
		return InstrumentRules{}, err
	}
	now := time.Now()
	instrumentMu.Lock()
	for k, r := range all {
		instrumentCache[k] = instrumentEntry{rules: r, fetchedAt: now}
	}
	instrumentMu.Unlock()

	r, ok := all[key]
	if !ok {
		return InstrumentRules{}, fmt.Errorf("instrument %s not found", key)
	}
	return r, nil
}

// applyRules підганяє ордер під правила інструмента:
//   - кількість (монети) → контракти, якщо ContractValue > 0;
//   - кількість округлюється вниз до кроку (не купити/продати більше, ніж просили);
//   - ціна limit-ордера — до найближчого кроку ціни.
//
// Spot market buy на суму в USDT (IsQuoteBuy) не чіпаємо — кількість рахує біржа.
// Помилка — якщо після округлення кількість нульова або менша за мінімальну.
func applyRules(req PlaceOrderRequest, r InstrumentRules) (PlaceOrderRequest, error) {
	req.rules = &r
	if req.Type == OrderTypeLimit && r.TickSize > 0 && req.Price > 0 {
		req.Price = roundToStep(req.Price, r.TickSize, math.Round)
	}
	if req.IsQuoteBuy() {
		return req, nil
	}

	qty := req.Quantity
	unit := "coins"
	if r.ContractValue > 0 {
		// у decimal: float 0.0537/0.01 = 5.3699999…, і floor з'їв би контракт
		qty = decimal.NewFromFloat(qty).Div(decimal.NewFromFloat(r.ContractValue)).InexactFloat64()
		unit = "contracts"
	}
	if r.QtyStep > 0 {
		qty = roundToStep(qty, r.QtyStep, math.Floor)
	}
	if qty <= 0 || (r.MinQty > 0 && qty < r.MinQty-r.MinQty*1e-9) {
		minBase := r.MinQty
		if r.ContractValue > 0 {
			minBase *= r.ContractValue
		}
		return req, fmt.Errorf("order quantity %s %s is below the exchange minimum (%s %s ≈ %s %s)",
			trimFloat(req.Quantity), BaseSymbol(req.Symbol), trimFloat(r.MinQty), unit,
			trimFloat(minBase), BaseSymbol(req.Symbol))
	}
	req.orderQty = qty
	if r.ContractValue > 0 {
		req.Quantity = decimal.NewFromFloat(qty).Mul(decimal.NewFromFloat(r.ContractValue)).InexactFloat64()
	} else {
		req.Quantity = qty
	}
	return req, nil
}

// roundToStep округлює v до кратного step (mode: math.Floor / math.Round / math.Ceil).
// Рахується в точній десятковій арифметиці (shopspring/decimal): v і step
// беруться в найкоротшому десятковому записі float (0.3 → "0.3"), тож
// 0.3/0.1 рівно 3, а не 2.9999999, і в результаті немає шуму float.
func roundToStep(v, step float64, mode func(float64) float64) float64 {
	if step <= 0 {
		return v
	}
	s := decimal.NewFromFloat(step)
	n := decimal.NewFromFloat(v).Div(s)
	whole := n.Floor()
	if frac := n.Sub(whole); !frac.IsZero() {
		// mode вирішує лише, куди йде дробова частина: 0 (вниз) чи 1 (вгору).
		whole = whole.Add(decimal.NewFromFloat(mode(frac.InexactFloat64())))
	}
	return whole.Mul(s).InexactFloat64()
}

// stepDecimals — кількість знаків після коми в кроці (0.001 → 3, 1 → 0).
func stepDecimals(step float64) int {
	s := strconv.FormatFloat(step, 'f', -1, 64)
	if i := strings.IndexByte(s, '.'); i >= 0 {
		return len(s) - i - 1
	}
	return 0
}

func formatStep(v, step float64) string {
	return decimal.NewFromFloat(v).StringFixed(int32(stepDecimals(step)))
}

func trimFloat(v float64) string { return strconv.FormatFloat(v, 'f', -1, 64) }

// qtyString — кількість для тіла ордера: у кроці біржі, якщо правила відомі,
// інакше 8 знаків (як раніше).
func (r PlaceOrderRequest) qtyString() string {
	if r.rules != nil && r.rules.QtyStep > 0 {
		return formatStep(r.orderQty, r.rules.QtyStep)
	}
	if r.rules != nil {
		return trimFloat(r.orderQty)
	}
	return strconv.FormatFloat(r.Quantity, 'f', 8, 64)
}

// priceString — ціна limit-ордера: у кроці ціни, якщо правила відомі.
func (r PlaceOrderRequest) priceString() string {
	if r.rules != nil && r.rules.TickSize > 0 {
		return formatStep(r.Price, r.rules.TickSize)
	}
	return strconv.FormatFloat(r.Price, 'f', 8, 64)
}

// ---- завантаження правил з бірж ----

func binanceRules(ctx context.Context, symbol string, cat OrderCategory) (InstrumentRules, error) {
	sym := binanceSymbol(symbol, cat)
	if cat == OrderCategoryFutures {
		// fapi не фільтрує за символом — беремо весь список одним запитом
		return cachedRules("binance|futures|"+sym, func() (map[string]InstrumentRules, error) {
			return fetchBinanceRules(ctx, binanceFuturesURL+"/fapi/v1/exchangeInfo", "binance|futures|")
		})
	}
	return cachedRules("binance|spot|"+sym, func() (map[string]InstrumentRules, error) {
		return fetchBinanceRules(ctx, binanceSpotURL+"/api/v3/exchangeInfo?symbol="+sym, "binance|spot|")
	})
}

type binanceFilter struct {
	FilterType string `json:"filterType"`
	TickSize   string `json:"tickSize"`
	StepSize   string `json:"stepSize"`
	MinQty     string `json:"minQty"`
}

func fetchBinanceRules(ctx context.Context, url, prefix string) (map[string]InstrumentRules, error) {
	var resp struct {
		Symbols []struct {
			Symbol  string          `json:"symbol"`
			Filters []binanceFilter `json:"filters"`
		} `json:"symbols"`
	}
	if err := getPublic(ctx, url, &resp); err != nil {
		return nil, fmt.Errorf("binance exchangeInfo: %w", err)
	}
	out := make(map[string]InstrumentRules, len(resp.Symbols))
	for _, s := range resp.Symbols {
		out[prefix+s.Symbol] = binanceRulesFromFilters(s.Filters)
	}
	return out, nil
}

func binanceRulesFromFilters(filters []binanceFilter) InstrumentRules {
	var r InstrumentRules
	for _, f := range filters {
		switch f.FilterType {
		case "PRICE_FILTER":
			r.TickSize = parseFloat(f.TickSize)
		case "LOT_SIZE":
			r.QtyStep = parseFloat(f.StepSize)
			r.MinQty = parseFloat(f.MinQty)
		}
	}
	return r
}

func okxRules(ctx context.Context, symbol string, cat OrderCategory) (InstrumentRules, error) {
	instID := okxSymbol(symbol, cat)
	instType := "SPOT"
	if cat == OrderCategoryFutures {
		instType = "SWAP"
	}
	key := "okx|" + instID
	return cachedRules(key, func() (map[string]InstrumentRules, error) {
		var resp struct {
			Code string `json:"code"`
			Msg  string `json:"msg"`
			Data []struct {
				TickSz string `json:"tickSz"`
				LotSz  string `json:"lotSz"`
				MinSz  string `json:"minSz"`
				CtVal  string `json:"ctVal"`
			} `json:"data"`
		}
		url := okxBaseURL + "/api/v5/public/instruments?instType=" + instType + "&instId=" + instID
		if err := getPublic(ctx, url, &resp); err != nil {
			return nil, fmt.Errorf("okx instruments: %w", err)
		}
		if resp.Code != "0" || len(resp.Data) == 0 {
			return nil, fmt.Errorf("okx instruments %s: code=%s %s", instID, resp.Code, resp.Msg)
		}
		d := resp.Data[0]
		r := InstrumentRules{TickSize: parseFloat(d.TickSz), QtyStep: parseFloat(d.LotSz), MinQty: parseFloat(d.MinSz)}
		if instType == "SWAP" {
			r.ContractValue = parseFloat(d.CtVal)
			if r.ContractValue <= 0 {
				return nil, fmt.Errorf("okx instruments %s: no ctVal", instID)
			}
		}
		return map[string]InstrumentRules{key: r}, nil
	})
}

func bybitRules(ctx context.Context, symbol string, cat OrderCategory) (InstrumentRules, error) {
	sym := bybitSymbol(symbol)
	category := bybitCategory(cat)
	key := "bybit|" + category + "|" + sym
	return cachedRules(key, func() (map[string]InstrumentRules, error) {
		var resp struct {
			RetCode int    `json:"retCode"`
			RetMsg  string `json:"retMsg"`
			Result  struct {
				List []struct {
					PriceFilter struct {
						TickSize string `json:"tickSize"`
					} `json:"priceFilter"`
					LotSizeFilter struct {
						BasePrecision string `json:"basePrecision"` // spot
						QtyStep       string `json:"qtyStep"`       // linear
						MinOrderQty   string `json:"minOrderQty"`
					} `json:"lotSizeFilter"`
				} `json:"list"`
			} `json:"result"`
		}
		url := bybitBaseURL + "/v5/market/instruments-info?category=" + category + "&symbol=" + sym
		if err := getPublic(ctx, url, &resp); err != nil {
			return nil, fmt.Errorf("bybit instruments-info: %w", err)
		}
		if resp.RetCode != 0 || len(resp.Result.List) == 0 {
			return nil, fmt.Errorf("bybit instruments-info %s: %s", sym, resp.RetMsg)
		}
		d := resp.Result.List[0]
		step := parseFloat(d.LotSizeFilter.QtyStep)
		if step == 0 {
			step = parseFloat(d.LotSizeFilter.BasePrecision)
		}
		return map[string]InstrumentRules{key: {
			TickSize: parseFloat(d.PriceFilter.TickSize),
			QtyStep:  step,
			MinQty:   parseFloat(d.LotSizeFilter.MinOrderQty),
		}}, nil
	})
}

// prepareOrder підтягує правила й підганяє ордер. Правила недоступні (мережа) —
// ордер іде як є (біржа сама відповість помилкою), крім OKX swap: там без
// розміру контракту кількість була б у неправильних одиницях.
func prepareOrder(ctx context.Context, req PlaceOrderRequest, rules func(context.Context, string, OrderCategory) (InstrumentRules, error), needRules bool) (PlaceOrderRequest, error) {
	r, err := rules(ctx, req.Symbol, req.Category)
	if err != nil {
		if needRules {
			return req, fmt.Errorf("instrument rules: %w", err)
		}
		return req, nil
	}
	return applyRules(req, r)
}
