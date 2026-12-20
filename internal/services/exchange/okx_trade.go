package exchange

// OKX trading implementation — реалізує інтерфейс Trader.
//
// Ордери: POST /api/v5/trade/order
// Скасування: POST /api/v5/trade/cancel-order
// Статус: GET /api/v5/trade/order
//
// Auth: той самий HMAC-SHA256 base64, але для POST запитів
// JSON body включається в рядок підпису замість query string:
//   prehash = timestamp + "POST" + path + json_body

import (
	"context"
	"encoding/json"
	"fmt"
)

// Compile-time перевірка що OKX реалізує Trader
var _ Trader = (*OKX)(nil)

func (o *OKX) PlaceOrder(ctx context.Context, creds Credentials, req PlaceOrderRequest) (PlacedOrder, error) {
	req, err := prepareOrder(ctx, req, okxRules, req.Category == OrderCategoryFutures)
	if err != nil {
		return PlacedOrder{}, err
	}
	if err := o.setupMargin(ctx, creds, req); err != nil {
		return PlacedOrder{}, err
	}
	path := "/api/v5/trade/order"

	body := okxOrderBody(req)

	bodyBytes, _ := json.Marshal(body)
	bodyStr := string(bodyBytes)

	ts, sign := okxSign("POST", path, bodyStr, creds.APISecret)
	headers := map[string]string{
		"OK-ACCESS-KEY":        creds.APIKey,
		"OK-ACCESS-SIGN":       sign,
		"OK-ACCESS-TIMESTAMP":  ts,
		"OK-ACCESS-PASSPHRASE": creds.Passphrase,
	}
	okxDemo(creds, headers)

	var resp struct {
		Code string `json:"code"`
		Msg  string `json:"msg"`
		Data []struct {
			OrdId   string `json:"ordId"`
			ClOrdId string `json:"clOrdId"`
			SCode   string `json:"sCode"`
			SMsg    string `json:"sMsg"`
		} `json:"data"`
	}
	if err := postOrderJSON(ctx, okxBaseURL+path, bodyStr, headers, &resp); err != nil {
		return PlacedOrder{}, fmt.Errorf("okx place order: %w", err)
	}
	if resp.Code == "50004" { // «endpoint request timeout»: не означає ні успіху, ні відмови
		return PlacedOrder{}, fmt.Errorf("okx place order: %w: %s", ErrOutcomeUnknown, resp.Msg)
	}
	if resp.Code != "0" && len(resp.Data) > 0 && resp.Data[0].SMsg != "" {
		// причина відмови — в sMsg; msg каже лише «All operations failed»
		return PlacedOrder{}, fmt.Errorf("okx order error %s: %s", resp.Data[0].SCode, resp.Data[0].SMsg)
	}
	if resp.Code != "0" {
		return PlacedOrder{}, fmt.Errorf("okx order API code=%s: %s", resp.Code, resp.Msg)
	}
	if len(resp.Data) == 0 {
		return PlacedOrder{}, fmt.Errorf("okx place order: %w: empty response", ErrOutcomeUnknown)
	}
	if resp.Data[0].SCode != "0" {
		return PlacedOrder{}, fmt.Errorf("okx order error: %s", resp.Data[0].SMsg)
	}

	return PlacedOrder{
		OrderID:  resp.Data[0].OrdId,
		Symbol:   req.Symbol,
		Side:     req.Side,
		Type:     req.Type,
		Category: req.Category,
		Quantity: req.Quantity,
		Price:    req.Price,
		Status:   OrderStatusNew,
	}, nil
}

func (o *OKX) CancelOrder(ctx context.Context, creds Credentials, req CancelOrderRequest) error {
	path := "/api/v5/trade/cancel-order"

	body := map[string]string{
		"instId": okxSymbol(req.Symbol, req.Category),
		"ordId":  req.OrderID,
	}
	bodyBytes, _ := json.Marshal(body)
	bodyStr := string(bodyBytes)

	ts, sign := okxSign("POST", path, bodyStr, creds.APISecret)
	headers := map[string]string{
		"OK-ACCESS-KEY":        creds.APIKey,
		"OK-ACCESS-SIGN":       sign,
		"OK-ACCESS-TIMESTAMP":  ts,
		"OK-ACCESS-PASSPHRASE": creds.Passphrase,
	}
	okxDemo(creds, headers)

	var resp struct {
		Code string `json:"code"`
		Msg  string `json:"msg"`
	}
	if err := postJSON(ctx, okxBaseURL+path, bodyStr, headers, &resp); err != nil {
		return fmt.Errorf("okx cancel order: %w", err)
	}
	if resp.Code != "0" {
		return fmt.Errorf("okx cancel API code=%s: %s", resp.Code, resp.Msg)
	}
	return nil
}

func (o *OKX) GetOrderStatus(ctx context.Context, creds Credentials, req CancelOrderRequest) (PlacedOrder, error) {
	path := "/api/v5/trade/order"
	idParam := "ordId=" + req.OrderID
	if req.OrderID == "" {
		idParam = "clOrdId=" + req.ClientOrderID
	}
	query := fmt.Sprintf("?instId=%s&%s", okxSymbol(req.Symbol, req.Category), idParam)

	ts, sign := okxSign("GET", path, query, creds.APISecret)
	headers := map[string]string{
		"OK-ACCESS-KEY":        creds.APIKey,
		"OK-ACCESS-SIGN":       sign,
		"OK-ACCESS-TIMESTAMP":  ts,
		"OK-ACCESS-PASSPHRASE": creds.Passphrase,
	}
	okxDemo(creds, headers)

	var resp struct {
		Code string `json:"code"`
		Msg  string `json:"msg"`
		Data []struct {
			OrdId     string `json:"ordId"`
			InstId    string `json:"instId"`
			Side      string `json:"side"`
			OrdType   string `json:"ordType"`
			Sz        string `json:"sz"`
			Px        string `json:"px"`
			AccFillSz string `json:"accFillSz"`
			AvgPx     string `json:"avgPx"`
			State     string `json:"state"`
		} `json:"data"`
	}
	if err := getJSON(ctx, okxBaseURL+path+query, headers, &resp); err != nil {
		return PlacedOrder{}, fmt.Errorf("okx order status: %w", err)
	}
	if resp.Code == "51603" { // Order does not exist
		return PlacedOrder{}, fmt.Errorf("okx order status: %w", ErrOrderNotFound)
	}
	if resp.Code != "0" || len(resp.Data) == 0 {
		return PlacedOrder{}, fmt.Errorf("okx status API code=%s: %s", resp.Code, resp.Msg)
	}

	d := resp.Data[0]
	// swap: sz / accFillSz — у контрактах; назовні віддаємо монети
	mult := 1.0
	if req.Category == OrderCategoryFutures {
		r, err := okxRules(ctx, req.Symbol, req.Category)
		if err != nil {
			return PlacedOrder{}, fmt.Errorf("okx order status: %w", err)
		}
		mult = r.ContractValue
	}
	return PlacedOrder{
		OrderID:   d.OrdId,
		Symbol:    req.Symbol,
		Side:      OrderSide(d.Side),
		Type:      OrderType(d.OrdType),
		Category:  req.Category,
		Quantity:  parseFloat(d.Sz) * mult,
		Price:     parseFloat(d.Px),
		FilledQty: parseFloat(d.AccFillSz) * mult,
		AvgPrice:  parseFloat(d.AvgPx),
		Status:    okxNormalizeStatus(d.State),
	}, nil
}

// --- helpers ---

// okxSymbol конвертує базовий тікер у формат OKX.
// spot: "BTC" → "BTC-USDT"
// futures (perpetual swap): "BTC" → "BTC-USDT-SWAP"
func okxSymbol(base string, cat OrderCategory) string {
	b := BaseSymbol(base)
	if cat == OrderCategoryFutures {
		return b + "-USDT-SWAP"
	}
	return b + "-USDT"
}

// okxTradeMode визначає режим торгівлі.
// cash — спот без маржі; futures — вибраний режим маржі, за замовчуванням cross.
func okxTradeMode(cat OrderCategory, marginMode string) string {
	if cat == OrderCategoryFutures {
		if marginMode == MarginIsolated {
			return MarginIsolated
		}
		return MarginCross
	}
	return "cash"
}

// okxOrderType конвертує OrderType у формат OKX.
func okxOrderType(t OrderType) string {
	if t == OrderTypeLimit {
		return "limit"
	}
	return "market"
}

// okxNormalizeStatus конвертує OKX статус у внутрішній.
func okxNormalizeStatus(s string) OrderStatus {
	switch s {
	case "live":
		return OrderStatusNew
	case "partially_filled":
		return OrderStatusPartial
	case "filled":
		return OrderStatusFilled
	case "canceled", "mmp_canceled":
		return OrderStatusCancelled
	}
	return OrderStatusNew
}

// okxOrderBody — тіло POST order (без підпису).
func okxOrderBody(req PlaceOrderRequest) map[string]string {
	body := map[string]string{
		"instId":  okxSymbol(req.Symbol, req.Category),
		"tdMode":  okxTradeMode(req.Category, req.MarginMode),
		"side":    string(req.Side),
		"ordType": okxOrderType(req.Type),
		"sz":      req.qtyString(),
	}
	if req.IsQuoteBuy() {
		body["sz"] = fmt.Sprintf("%.2f", req.QuoteAmount)
		body["tgtCcy"] = "quote_ccy"
	} else if req.Type == OrderTypeMarket && req.Side == OrderSideBuy && req.Category != OrderCategoryFutures {
		// OKX за замовчуванням читає sz spot market buy як суму в quote
		body["tgtCcy"] = "base_ccy"
	}
	if req.ClientOrderID != "" {
		body["clOrdId"] = req.ClientOrderID
	}
	if req.ReduceOnly && req.Category == OrderCategoryFutures {
		body["reduceOnly"] = "true"
	}
	if req.Type == OrderTypeLimit {
		body["px"] = req.priceString()
	}
	return body
}
