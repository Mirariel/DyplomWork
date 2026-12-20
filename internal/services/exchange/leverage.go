package exchange

// Плече й режим маржі. Біржі зберігають їх на рівні символу (або акаунту), а не
// ордера, тож перед futures-ордером адаптер виставляє те, що вибрав користувач.
// Ордер, який лише закриває позицію (ReduceOnly), налаштувань не чіпає.
//
// Помилка тут — до відправлення ордера: ордер з іншим плечем, ніж показано в
// TradeTracker, не розміщується.

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"strconv"
	"strings"
)

const (
	MarginCross    = "cross"
	MarginIsolated = "isolated"
)

func (r PlaceOrderRequest) needsMarginSetup() bool {
	return r.Category == OrderCategoryFutures && !r.ReduceOnly && (r.Leverage > 0 || r.MarginMode != "")
}

// --- Binance ---

func (b *Binance) setupMargin(ctx context.Context, creds Credentials, req PlaceOrderRequest) error {
	if !req.needsMarginSetup() {
		return nil
	}
	symbol := binanceSymbol(req.Symbol, req.Category)
	if req.MarginMode != "" {
		mode := "CROSSED"
		if req.MarginMode == MarginIsolated {
			mode = "ISOLATED"
		}
		err := b.futuresPost(ctx, creds, "/fapi/v1/marginType", url.Values{"symbol": {symbol}, "marginType": {mode}})
		// -4046 «No need to change margin type» — режим уже такий
		if err != nil && !strings.Contains(err.Error(), "-4046") {
			return fmt.Errorf("binance set margin mode: %w", err)
		}
	}
	if req.Leverage > 0 {
		err := b.futuresPost(ctx, creds, "/fapi/v1/leverage", url.Values{"symbol": {symbol}, "leverage": {strconv.Itoa(req.Leverage)}})
		if err != nil {
			return fmt.Errorf("binance set leverage: %w", err)
		}
	}
	return nil
}

func (b *Binance) futuresPost(ctx context.Context, creds Credentials, path string, params url.Values) error {
	params.Set("timestamp", strconv.FormatInt(nowMs(), 10))
	params.Set("signature", hmacSHA256(creds.APISecret, params.Encode()))
	var resp json.RawMessage
	return postForm(ctx, binanceFuturesBase(creds)+path, params, map[string]string{"X-MBX-APIKEY": creds.APIKey}, &resp)
}

// --- OKX ---

func (o *OKX) setupMargin(ctx context.Context, creds Credentials, req PlaceOrderRequest) error {
	// Режим маржі OKX бере з самого ордера (tdMode), окремо ставиться лише плече
	if !req.needsMarginSetup() || req.Leverage <= 0 {
		return nil
	}
	path := "/api/v5/account/set-leverage"
	body, _ := json.Marshal(map[string]string{
		"instId":  okxSymbol(req.Symbol, req.Category),
		"lever":   strconv.Itoa(req.Leverage),
		"mgnMode": okxTradeMode(req.Category, req.MarginMode),
	})
	ts, sign := okxSign("POST", path, string(body), creds.APISecret)
	headers := okxDemo(creds, map[string]string{
		"OK-ACCESS-KEY":        creds.APIKey,
		"OK-ACCESS-SIGN":       sign,
		"OK-ACCESS-TIMESTAMP":  ts,
		"OK-ACCESS-PASSPHRASE": creds.Passphrase,
	})
	var resp struct {
		Code string `json:"code"`
		Msg  string `json:"msg"`
	}
	if err := postJSON(ctx, okxBaseURL+path, string(body), headers, &resp); err != nil {
		return fmt.Errorf("okx set leverage: %w", err)
	}
	if resp.Code != "0" {
		return fmt.Errorf("okx set leverage code=%s: %s", resp.Code, resp.Msg)
	}
	return nil
}

// --- Bybit ---

func (by *Bybit) setupMargin(ctx context.Context, creds Credentials, req PlaceOrderRequest) error {
	if !req.needsMarginSetup() {
		return nil
	}
	if req.MarginMode != "" {
		if err := by.checkMarginMode(ctx, creds, req.MarginMode); err != nil {
			return err
		}
	}
	if req.Leverage <= 0 {
		return nil
	}
	lever := strconv.Itoa(req.Leverage)
	body, _ := json.Marshal(map[string]string{
		"category": "linear", "symbol": bybitSymbol(req.Symbol), "buyLeverage": lever, "sellLeverage": lever,
	})
	headers := by.authHeaders(strconv.FormatInt(nowMs(), 10), creds.APIKey, creds.APISecret, string(body))
	var resp struct {
		RetCode int    `json:"retCode"`
		RetMsg  string `json:"retMsg"`
	}
	if err := postJSON(ctx, bybitBase(creds)+"/v5/position/set-leverage", string(body), headers, &resp); err != nil {
		return fmt.Errorf("bybit set leverage: %w", err)
	}
	if resp.RetCode != 0 && resp.RetCode != 110043 { // 110043 — плече вже таке
		return fmt.Errorf("bybit set leverage: %s", resp.RetMsg)
	}
	return nil
}

// checkMarginMode: у Bybit режим маржі один на весь акаунт. Міняти його заради
// одного ордера не можна — це зачепило б усі відкриті позиції, тому при
// розбіжності ордер не розміщується.
func (by *Bybit) checkMarginMode(ctx context.Context, creds Credentials, want string) error {
	var resp struct {
		RetCode int    `json:"retCode"`
		RetMsg  string `json:"retMsg"`
		Result  struct {
			MarginMode string `json:"marginMode"`
		} `json:"result"`
	}
	if err := by.signedGet(ctx, "/v5/account/info", nil, creds, &resp); err != nil {
		return fmt.Errorf("bybit margin mode: %w", err)
	}
	if resp.RetCode != 0 {
		return fmt.Errorf("bybit margin mode: %s", resp.RetMsg)
	}
	have := MarginCross // REGULAR_MARGIN, PORTFOLIO_MARGIN
	if resp.Result.MarginMode == "ISOLATED_MARGIN" {
		have = MarginIsolated
	}
	if have != want {
		return fmt.Errorf("bybit: the account uses %s margin for all positions; choose %s or change the mode on Bybit", have, have)
	}
	return nil
}
