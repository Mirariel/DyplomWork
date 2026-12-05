package exchange

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"math"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

const okxBaseURL = "https://www.okx.com"

type OKX struct {
	ctValMu    sync.RWMutex
	ctValCache map[string]ctValEntry // instId → { value, fetchedAt }
}

type ctValEntry struct {
	value     float64
	fetchedAt time.Time
}

const ctValTTL = 24 * time.Hour

func NewOKX() *OKX { return &OKX{ctValCache: make(map[string]ctValEntry)} }

// ctValFor batch-fetches contract sizes (ctVal) for the given instrument IDs.
// Results are cached in memory with a 24-hour TTL — contract sizes rarely change.
func (o *OKX) ctValFor(ctx context.Context, instIds []string) map[string]float64 {
	result := make(map[string]float64, len(instIds))
	var toFetch []string

	o.ctValMu.RLock()
	for _, id := range instIds {
		if e, ok := o.ctValCache[id]; ok && time.Since(e.fetchedAt) < ctValTTL {
			result[id] = e.value
		} else {
			toFetch = append(toFetch, id)
		}
	}
	o.ctValMu.RUnlock()

	for _, instId := range toFetch {
		var instrResp struct {
			Code string `json:"code"`
			Data []struct {
				CtVal string `json:"ctVal"`
			} `json:"data"`
		}
		reqURL := okxBaseURL + "/api/v5/public/instruments?instType=SWAP&instId=" + instId
		if err := getPublic(ctx, reqURL, &instrResp); err == nil && instrResp.Code == "0" && len(instrResp.Data) > 0 {
			if cv := parseFloat(instrResp.Data[0].CtVal); cv > 0 {
				result[instId] = cv
				o.ctValMu.Lock()
				o.ctValCache[instId] = ctValEntry{value: cv, fetchedAt: time.Now()}
				o.ctValMu.Unlock()
			}
		}
	}
	return result
}

func (o *OKX) Name() string { return "okx" }

// --- Auth ---

// okxSign генерує підпис і повертає заголовки для авторизованого запиту OKX V5.
func okxSign(method, path, queryString, apiSecret string) (string, string) {
	// OKX timestamp: "2024-01-15T10:30:00.123Z"
	now := time.Now().UTC()
	ms := fmt.Sprintf("%03d", now.UnixMilli()%1000)
	timestamp := now.Format("2006-01-02T15:04:05") + "." + ms + "Z"

	prehash := timestamp + strings.ToUpper(method) + path + queryString
	mac := hmac.New(sha256.New, []byte(apiSecret))
	mac.Write([]byte(prehash))
	sign := base64.StdEncoding.EncodeToString(mac.Sum(nil))

	return timestamp, sign
}

func (o *OKX) authHeaders(method, path, query string, creds Credentials) map[string]string {
	ts, sign := okxSign(method, path, query, creds.APISecret)
	return okxDemo(creds, map[string]string{
		"Content-Type":         "application/json",
		"OK-ACCESS-KEY":        creds.APIKey,
		"OK-ACCESS-SIGN":       sign,
		"OK-ACCESS-TIMESTAMP":  ts,
		"OK-ACCESS-PASSPHRASE": creds.Passphrase,
	})
}

func (o *OKX) get(ctx context.Context, path string, params map[string]string, creds Credentials, dest interface{}) error {
	query := ""
	if len(params) > 0 {
		vals := url.Values{}
		for k, v := range params {
			vals.Set(k, v)
		}
		query = "?" + vals.Encode()
	}
	fullURL := okxBaseURL + path + query
	headers := o.authHeaders("GET", path, query, creds)
	return getJSON(ctx, fullURL, headers, dest)
}

// --- Balances ---

func (o *OKX) GetBalances(ctx context.Context, creds Credentials) ([]Balance, error) {
	totals := make(map[string]float64)

	// 1. Trading account
	var tradingResp struct {
		Code string `json:"code"`
		Data []struct {
			Details []struct {
				Ccy string `json:"ccy"`
				Eq  string `json:"eq"`
				Bal string `json:"bal"`
			} `json:"details"`
		} `json:"data"`
	}
	if err := o.get(ctx, "/api/v5/account/balance", nil, creds, &tradingResp); err != nil {
		return nil, fmt.Errorf("okx: %w", err)
	}
	if tradingResp.Code != "0" {
		return nil, fmt.Errorf("okx: account/balance code %s", tradingResp.Code)
	}
	for _, d := range tradingResp.Data {
		for _, a := range d.Details {
			v := parseFloat(a.Eq)
			if v == 0 {
				v = parseFloat(a.Bal)
			}
			if v > 0 {
				totals[a.Ccy] += v
			}
		}
	}

	// 2. Funding account
	var fundingResp struct {
		Code string `json:"code"`
		Data []struct {
			Ccy string `json:"ccy"`
			Bal string `json:"bal"`
		} `json:"data"`
	}
	if err := o.get(ctx, "/api/v5/asset/balances", nil, creds, &fundingResp); err == nil && fundingResp.Code == "0" {
		for _, a := range fundingResp.Data {
			if v := parseFloat(a.Bal); v > 0 {
				totals[a.Ccy] += v
			}
		}
	}

	// 3. Earn (savings, staking, ETH2)
	earnPaths := []string{
		"/api/v5/finance/savings/balance",
		"/api/v5/finance/fixed-income/staking-data",
		"/api/v5/finance/ethstaking/balance",
	}
	for _, path := range earnPaths {
		var earnResp struct {
			Code string `json:"code"`
			Data []struct {
				Ccy      string `json:"ccy"`
				CcyId    string `json:"ccyId"`
				Amt      string `json:"amt"`
				Bal      string `json:"bal"`
				TotalAmt string `json:"totalAmt"`
			} `json:"data"`
		}
		if err := o.get(ctx, path, nil, creds, &earnResp); err == nil && earnResp.Code == "0" {
			for _, a := range earnResp.Data {
				ccy := a.Ccy
				if ccy == "" {
					ccy = a.CcyId
				}
				if ccy == "" {
					ccy = "ETH"
				}
				v := parseFloat(a.Amt)
				if v == 0 {
					v = parseFloat(a.Bal)
				}
				if v == 0 {
					v = parseFloat(a.TotalAmt)
				}
				if ccy != "" && v > 0 {
					totals[ccy] += v
				}
			}
		}
	}

	var result []Balance
	for ccy, amt := range totals {
		if amt > 1e-8 {
			result = append(result, Balance{Symbol: ccy, Quantity: amt})
		}
	}
	return result, nil
}

// --- Open Positions ---

func (o *OKX) GetOpenPositions(ctx context.Context, creds Credentials) ([]Position, error) {
	var resp struct {
		Code string `json:"code"`
		Data []struct {
			InstId      string `json:"instId"`
			PosSide     string `json:"posSide"`
			Pos         string `json:"pos"`
			AvgPx       string `json:"avgPx"`
			MarkPx      string `json:"markPx"`
			Upl         string `json:"upl"`
			Lever       string `json:"lever"`
			MgnMode     string `json:"mgnMode"`
			LiqPx       string `json:"liqPx"`
			Margin      string `json:"margin"`
			Imr         string `json:"imr"`
			NotionalUsd string `json:"notionalUsd"`
		} `json:"data"`
	}

	if err := o.get(ctx, "/api/v5/account/positions", nil, creds, &resp); err != nil {
		return nil, fmt.Errorf("okx positions: %w", err)
	}
	if resp.Code != "0" {
		return nil, fmt.Errorf("okx positions API code %s", resp.Code)
	}

	// Collect instIds for ctVal batch fetch
	var instIds []string
	for _, p := range resp.Data {
		if parseFloat(p.Pos) != 0 {
			instIds = append(instIds, p.InstId)
		}
	}
	ctVals := o.ctValFor(ctx, instIds)

	var result []Position
	for _, p := range resp.Data {
		qty := parseFloat(p.Pos)
		if qty == 0 {
			continue
		}
		side := strings.ToUpper(p.PosSide)
		if side == "NET" {
			if qty > 0 {
				side = "LONG"
			} else {
				side = "SHORT"
			}
		}
		marginType := strings.ToLower(p.MgnMode)
		if marginType == "" {
			marginType = "cross"
		}
		entryPrice := parseFloat(p.AvgPx)

		// NotionalEntryUsd = |qty_contracts| × ctVal × entry_price
		ctVal := ctVals[p.InstId]
		if ctVal == 0 {
			ctVal = 1 // fallback: qty already in base units
		}
		notionalEntry := math.Abs(qty) * ctVal * entryPrice

		result = append(result, Position{
			Symbol:           normalizeSymbol(p.InstId),
			Side:             side,
			Quantity:         math.Abs(qty),
			EntryPrice:       entryPrice,
			MarkPrice:        parseFloat(p.MarkPx),
			Leverage:         int(parseFloat(p.Lever)),
			PnL:              parseFloat(p.Upl),
			MarginType:       marginType,
			Margin:           parseFloat(p.Margin),
			InitialMargin:    parseFloat(p.Imr),
			NotionalEntryUsd: notionalEntry,
		})
	}
	return result, nil
}

// --- Closed Trades ---

// okxPosHistItem — один запис /api/v5/account/positions-history.
type okxPosHistItem struct {
	PosId         string `json:"posId"`
	InstId        string `json:"instId"`
	PosSide       string `json:"posSide"`
	MgnMode       string `json:"mgnMode"`
	CloseTotalPos string `json:"closeTotalPos"`
	OpenAvgPx     string `json:"openAvgPx"`
	CloseAvgPx    string `json:"closeAvgPx"`
	RealizedPnl   string `json:"realizedPnl"`
	Fee           string `json:"fee"`
	CTime         string `json:"cTime"`
	UTime         string `json:"uTime"`
	Lever         string `json:"lever"`
	NotionalUsd   string `json:"notionalUsd"`
}

const (
	// okxHistoryPageLimit — максимум записів на сторінку positions-history (ліміт OKX).
	okxHistoryPageLimit = 100
	// okxHistoryMaxPages — запобіжник від нескінченного циклу (5000 позицій).
	okxHistoryMaxPages = 50
	// okxHistoryPagePause — пауза між сторінками (ліміт OKX: 10 запитів / 2 с).
	okxHistoryPagePause = 250 * time.Millisecond
)

// okxHistoryPageFetcher повертає одну сторінку positions-history:
// after = "" — найновіші записи; інакше записи з uTime < after (мс).
type okxHistoryPageFetcher func(after string) (code string, items []okxPosHistItem, err error)

// paginatePositionsHistory збирає positions-history посторінково (від
// найновіших до старіших), доки сторінка не неповна або доки не вийшли за
// startMs. OKX повертає максимум 100 записів за запит — раніше брався лише
// перший запит, і все, що старше сотої закритої позиції, губилось.
//
// Курсор: after = (найменший uTime сторінки) + 1, щоб не загубити записи з
// однаковим uTime на межі сторінок; повтори відкидаються за posId+uTime.
// Помилка першої сторінки повертається; помилка наступних — збір зупиняється
// і повертається вже отримане (синк ідемпотентний, наступний прогін дотягне решту).
func paginatePositionsHistory(fetch okxHistoryPageFetcher, startMs int64, pause time.Duration) ([]okxPosHistItem, error) {
	var all []okxPosHistItem
	seen := make(map[string]bool)
	after := ""

	for page := 0; page < okxHistoryMaxPages; page++ {
		if page > 0 && pause > 0 {
			time.Sleep(pause)
		}
		code, items, err := fetch(after)
		if err != nil {
			if page == 0 {
				return nil, err
			}
			return all, nil
		}
		if code != "0" {
			break
		}

		added := 0
		oldest := int64(math.MaxInt64)
		for _, it := range items {
			if ut := parseInt64(it.UTime); ut > 0 && ut < oldest {
				oldest = ut
			}
			key := it.PosId + "|" + it.UTime
			if seen[key] {
				continue
			}
			seen[key] = true
			all = append(all, it)
			added++
		}

		// Кінець історії, вийшли за вікно синку, або сторінка без нових записів
		// (захист від зациклення, якщо >100 записів мають однаковий uTime).
		if len(items) < okxHistoryPageLimit || added == 0 || oldest == math.MaxInt64 || oldest < startMs {
			break
		}
		after = strconv.FormatInt(oldest+1, 10)
	}
	return all, nil
}

func (o *OKX) GetClosedTrades(ctx context.Context, creds Credentials, startMs, endMs int64) ([]ClosedTrade, error) {
	items, err := paginatePositionsHistory(func(after string) (string, []okxPosHistItem, error) {
		var resp struct {
			Code string           `json:"code"`
			Data []okxPosHistItem `json:"data"`
		}
		params := map[string]string{"limit": strconv.Itoa(okxHistoryPageLimit)}
		if after != "" {
			params["after"] = after
		}
		if err := o.get(ctx, "/api/v5/account/positions-history", params, creds, &resp); err != nil {
			return "", nil, err
		}
		return resp.Code, resp.Data, nil
	}, startMs, okxHistoryPagePause)
	if err != nil {
		return nil, fmt.Errorf("okx history: %w", err)
	}

	// For items where OKX returned lever="0" (common for cross-margin history),
	// fall back to fetching the current leverage setting per instrument.
	type instMgn struct{ instId, mgnMode string }
	needsLever := map[instMgn]bool{}
	for _, item := range items {
		if parseFloat(item.Lever) == 0 && item.InstId != "" {
			mgnMode := item.MgnMode
			if mgnMode == "" {
				mgnMode = "cross"
			}
			needsLever[instMgn{item.InstId, mgnMode}] = true
		}
	}
	// Batch fetch leverage-info for each unique instId/mgnMode pair
	leverageByInst := make(map[instMgn]int, len(needsLever))
	for k := range needsLever {
		var levResp struct {
			Code string `json:"code"`
			Data []struct {
				Lever string `json:"lever"`
			} `json:"data"`
		}
		if err := o.get(ctx, "/api/v5/account/leverage-info", map[string]string{
			"instId":  k.instId,
			"mgnMode": k.mgnMode,
		}, creds, &levResp); err == nil && levResp.Code == "0" && len(levResp.Data) > 0 {
			if lev := int(parseFloat(levResp.Data[0].Lever)); lev > 0 {
				leverageByInst[k] = lev
			}
		}
	}

	// Batch fetch ctVal (contract size) — uses in-memory cache (24h TTL).
	// OKX qty in positions-history is in contracts, not in the underlying asset.
	var allInstIds []string
	for _, item := range items {
		if item.InstId != "" {
			allInstIds = append(allInstIds, item.InstId)
		}
	}
	ctValByInst := o.ctValFor(ctx, allInstIds)

	var result []ClosedTrade
	for _, item := range items {
		side := strings.ToUpper(item.PosSide)
		qty := parseFloat(item.CloseTotalPos)
		if side == "NET" {
			if qty > 0 {
				side = "LONG"
			} else {
				side = "SHORT"
			}
		}
		closedMs := parseInt64(item.UTime)
		if closedMs < startMs || closedMs > endMs {
			continue
		}
		fee := parseFloat(item.Fee)
		if fee < 0 {
			fee = -fee // OKX returns fees as negative values
		}

		lever := int(parseFloat(item.Lever))
		if lever == 0 {
			mgnMode := item.MgnMode
			if mgnMode == "" {
				mgnMode = "cross"
			}
			if lev, ok := leverageByInst[instMgn{item.InstId, mgnMode}]; ok {
				lever = lev
			}
		}

		entryPrice := parseFloat(item.OpenAvgPx)

		// ctVal for contract-based qty conversion
		ctVal := ctValByInst[item.InstId]
		if ctVal == 0 {
			ctVal = 1
		}

		// NotionalEntryUsd: ALWAYS computed from qty × ctVal × entry_price
		notionalEntryUsd := math.Abs(qty) * ctVal * entryPrice

		// NotionalUsd: from API (at close price) or fallback to entry-based
		notionalUsd := parseFloat(item.NotionalUsd)
		if notionalUsd == 0 {
			notionalUsd = notionalEntryUsd
		}

		mgnModeVal := strings.ToLower(item.MgnMode)
		if mgnModeVal == "" {
			mgnModeVal = "cross"
		}

		result = append(result, ClosedTrade{
			Symbol:           normalizeSymbol(item.InstId),
			Side:             side,
			Quantity:         math.Abs(qty),
			EntryPrice:       entryPrice,
			ClosePrice:       parseFloat(item.CloseAvgPx),
			PnL:              parseFloat(item.RealizedPnl),
			Leverage:         lever,
			Fee:              fee,
			NotionalUsd:      notionalUsd,
			NotionalEntryUsd: notionalEntryUsd,
			MarginMode:       mgnModeVal,
			OpenedAt:         parseInt64(item.CTime),
			ClosedAt:         closedMs,
		})
	}
	return result, nil
}

// --- Prices ---

func (o *OKX) GetPrices(ctx context.Context, symbols []string) (map[string]float64, error) {
	url := okxBaseURL + "/api/v5/market/tickers?instType=SPOT"

	var resp struct {
		Code string `json:"code"`
		Data []struct {
			InstId string `json:"instId"`
			Last   string `json:"last"`
		} `json:"data"`
	}

	if err := getPublic(ctx, url, &resp); err != nil {
		return nil, fmt.Errorf("okx prices: %w", err)
	}

	prices := make(map[string]float64)
	for _, t := range resp.Data {
		if strings.HasSuffix(t.InstId, "-USDT") {
			base := normalizeSymbol(t.InstId)
			price := parseFloat(t.Last)
			prices[base+"USDT"] = price
			prices[base] = price
		}
	}
	return prices, nil
}

// Compile-time перевірка що OKX реалізує SpotTrader
var _ SpotTrader = (*OKX)(nil)

// GetRecentTrades повертає спот-угоди OKX (/api/v5/trade/fills).
func (o *OKX) GetRecentTrades(ctx context.Context, creds Credentials, startMs, endMs int64) ([]SpotTrade, error) {
	var resp struct {
		Code string `json:"code"`
		Data []struct {
			InstId  string `json:"instId"`
			Side    string `json:"side"`
			FillSz  string `json:"fillSz"`
			FillPx  string `json:"fillPx"`
			Fee     string `json:"fee"`
			FeeCcy  string `json:"feeCcy"`
			Ts      string `json:"ts"`
			OrdId   string `json:"ordId"`
			TradeId string `json:"tradeId"`
		} `json:"data"`
	}

	params := map[string]string{
		"instType": "SPOT",
		"begin":    fmt.Sprintf("%d", startMs),
		"end":      fmt.Sprintf("%d", endMs),
		"limit":    "100",
	}
	if err := o.get(ctx, "/api/v5/trade/fills", params, creds, &resp); err != nil {
		return nil, fmt.Errorf("okx spot trades: %w", err)
	}
	if resp.Code != "0" {
		return nil, fmt.Errorf("okx spot trades API code %s", resp.Code)
	}

	var result []SpotTrade
	for _, t := range resp.Data {
		fee := parseFloat(t.Fee)
		if fee < 0 {
			fee = -fee
		}
		result = append(result, SpotTrade{
			Symbol:   normalizeSymbol(t.InstId),
			Side:     strings.ToLower(t.Side),
			Quantity: parseFloat(t.FillSz),
			Price:    parseFloat(t.FillPx),
			Fee:      fee,
			FeeAsset: t.FeeCcy,
			TradedAt: parseInt64(t.Ts),

			ExchangeOrderID: t.OrdId,
			ExchangeTradeID: t.TradeId,
		})
	}
	return result, nil
}

// okxHistoryLookback — positions-history OKX фактично віддає більше ніж
// 3 місяці (на реальному акаунті — 7+ місяців); пагінація зупиняється, коли
// записи закінчуються, тож велика глибина не коштує зайвих запитів.
const okxHistoryLookback = 2 * 365 * 24 * time.Hour

// HistoryLookback — див. exchange.HistoryLookback.
func (o *OKX) HistoryLookback() time.Duration { return okxHistoryLookback }
