package exchange

// Binance trading implementation — реалізує інтерфейс Trader.
//
// Spot:    POST https://api.binance.com/api/v3/order
// Futures: POST https://fapi.binance.com/fapi/v1/order
//
// Auth: ті ж самі HMAC-SHA256 заголовки що і для читання,
// але параметри (включно з підписом) передаються у form-body POST-запиту.

import (
	"context"
	"fmt"
	"net/url"
	"strconv"
	"strings"
)

// Compile-time перевірка що Binance реалізує Trader
var _ Trader = (*Binance)(nil)

func (b *Binance) PlaceOrder(ctx context.Context, creds Credentials, req PlaceOrderRequest) (PlacedOrder, error) {
	req, err := prepareOrder(ctx, req, binanceRules, false)
	if err != nil {
		return PlacedOrder{}, err
	}
	if err := b.setupMargin(ctx, creds, req); err != nil {
		return PlacedOrder{}, err
	}
	params := binanceOrderParams(req)
	params.Set("timestamp", strconv.FormatInt(nowMs(), 10))

	// Підписуємо закодований рядок параметрів (без signature)
	signed := params.Encode()
	params.Set("signature", hmacSHA256(creds.APISecret, signed))

	var resp struct {
		OrderId     int64  `json:"orderId"`
		Symbol      string `json:"symbol"`
		Side        string `json:"side"`
		Type        string `json:"type"`
		Status      string `json:"status"`
		OrigQty     string `json:"origQty"`
		Price       string `json:"price"`
		ExecutedQty string `json:"executedQty"`
		Code        int    `json:"code"`
		Msg         string `json:"msg"`
	}

	endpoint := binanceOrderURL(creds, req.Category)
	headers := map[string]string{"X-MBX-APIKEY": creds.APIKey}

	if err := postOrderForm(ctx, endpoint, params, headers, &resp); err != nil {
		return PlacedOrder{}, fmt.Errorf("binance place order: %w", err)
	}
	if resp.Code != 0 && resp.Msg != "" {
		return PlacedOrder{}, fmt.Errorf("binance order API: %s", resp.Msg)
	}

	return PlacedOrder{
		OrderID:   strconv.FormatInt(resp.OrderId, 10),
		Symbol:    req.Symbol,
		Side:      req.Side,
		Type:      req.Type,
		Category:  req.Category,
		Quantity:  req.Quantity,
		Price:     req.Price,
		FilledQty: parseFloat(resp.ExecutedQty),
		Status:    binanceNormalizeStatus(resp.Status),
	}, nil
}

func (b *Binance) CancelOrder(ctx context.Context, creds Credentials, req CancelOrderRequest) error {
	ts := strconv.FormatInt(nowMs(), 10)

	params := url.Values{}
	params.Set("symbol", binanceSymbol(req.Symbol, req.Category))
	params.Set("orderId", req.OrderID)
	params.Set("timestamp", ts)

	signed := params.Encode()
	params.Set("signature", hmacSHA256(creds.APISecret, signed))

	endpoint := binanceCancelURL(creds, req.Category) + "?" + params.Encode()
	headers := map[string]string{"X-MBX-APIKEY": creds.APIKey}

	var resp struct {
		Code int    `json:"code"`
		Msg  string `json:"msg"`
	}
	if err := deleteJSON(ctx, endpoint, headers, &resp); err != nil {
		return fmt.Errorf("binance cancel order: %w", err)
	}
	if resp.Code != 0 && resp.Msg != "" {
		return fmt.Errorf("binance cancel API: %s", resp.Msg)
	}
	return nil
}

func (b *Binance) GetOrderStatus(ctx context.Context, creds Credentials, req CancelOrderRequest) (PlacedOrder, error) {
	ts := strconv.FormatInt(nowMs(), 10)

	idParam := "orderId=" + req.OrderID
	if req.OrderID == "" {
		idParam = "origClientOrderId=" + req.ClientOrderID
	}
	query := fmt.Sprintf("symbol=%s&%s&timestamp=%s",
		binanceSymbol(req.Symbol, req.Category), idParam, ts)
	sig := hmacSHA256(creds.APISecret, query)

	endpoint := binanceStatusURL(creds, req.Category) + "?" + query + "&signature=" + sig
	headers := map[string]string{"X-MBX-APIKEY": creds.APIKey}

	var resp struct {
		OrderId     int64  `json:"orderId"`
		Symbol      string `json:"symbol"`
		Side        string `json:"side"`
		Type        string `json:"type"`
		Status      string `json:"status"`
		OrigQty     string `json:"origQty"`
		Price       string `json:"price"`
		ExecutedQty string `json:"executedQty"`
		Code        int    `json:"code"`
		Msg         string `json:"msg"`
	}
	if err := getJSON(ctx, endpoint, headers, &resp); err != nil {
		if strings.Contains(err.Error(), "-2013") { // Order does not exist
			return PlacedOrder{}, fmt.Errorf("binance order status: %w", ErrOrderNotFound)
		}
		return PlacedOrder{}, fmt.Errorf("binance order status: %w", err)
	}
	if resp.Code != 0 && resp.Msg != "" {
		return PlacedOrder{}, fmt.Errorf("binance status API: %s", resp.Msg)
	}

	return PlacedOrder{
		OrderID:   strconv.FormatInt(resp.OrderId, 10),
		Symbol:    req.Symbol,
		Side:      OrderSide(strings.ToLower(resp.Side)),
		Type:      OrderType(strings.ToLower(resp.Type)),
		Category:  req.Category,
		Quantity:  parseFloat(resp.OrigQty),
		Price:     parseFloat(resp.Price),
		FilledQty: parseFloat(resp.ExecutedQty),
		Status:    binanceNormalizeStatus(resp.Status),
	}, nil
}

// --- helpers ---

// binanceSymbol конвертує базовий тікер у формат Binance.
// "BTC" → "BTCUSDT" (для spot та futures)
func binanceSymbol(base string, _ OrderCategory) string {
	return BaseSymbol(base) + "USDT"
}

func binanceOrderURL(c Credentials, cat OrderCategory) string {
	if cat == OrderCategoryFutures {
		return binanceFuturesBase(c) + "/fapi/v1/order"
	}
	return binanceSpotBase(c) + "/api/v3/order"
}

func binanceCancelURL(c Credentials, cat OrderCategory) string {
	if cat == OrderCategoryFutures {
		return binanceFuturesBase(c) + "/fapi/v1/order"
	}
	return binanceSpotBase(c) + "/api/v3/order"
}

func binanceStatusURL(c Credentials, cat OrderCategory) string {
	if cat == OrderCategoryFutures {
		return binanceFuturesBase(c) + "/fapi/v1/order"
	}
	return binanceSpotBase(c) + "/api/v3/order"
}

// binanceNormalizeStatus конвертує Binance статус у внутрішній.
func binanceNormalizeStatus(s string) OrderStatus {
	switch strings.ToUpper(s) {
	case "NEW", "PENDING_NEW":
		return OrderStatusNew
	case "PARTIALLY_FILLED":
		return OrderStatusPartial
	case "FILLED":
		return OrderStatusFilled
	case "CANCELED", "CANCELLED", "PENDING_CANCEL", "EXPIRED", "EXPIRED_IN_MATCH":
		return OrderStatusCancelled
	case "REJECTED":
		return OrderStatusRejected
	}
	return OrderStatusNew
}

// binanceOrderParams — параметри POST order без timestamp/signature.
func binanceOrderParams(req PlaceOrderRequest) url.Values {
	params := url.Values{}
	params.Set("symbol", binanceSymbol(req.Symbol, req.Category))
	params.Set("side", strings.ToUpper(string(req.Side)))
	params.Set("type", strings.ToUpper(string(req.Type)))
	if req.IsQuoteBuy() {
		params.Set("quoteOrderQty", strconv.FormatFloat(req.QuoteAmount, 'f', 2, 64))
	} else {
		params.Set("quantity", req.qtyString())
	}
	if req.ClientOrderID != "" {
		params.Set("newClientOrderId", req.ClientOrderID)
	}
	if req.ReduceOnly && req.Category == OrderCategoryFutures {
		params.Set("reduceOnly", "true")
	}
	if req.Type == OrderTypeLimit {
		params.Set("price", req.priceString())
		params.Set("timeInForce", "GTC")
	}
	return params
}
