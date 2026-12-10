package exchange

// Відкриті ордери одним запитом на символ.
//
// Grid-бот раніше питав статус кожного рівня окремо: 10 рівнів — 10 підписаних
// запитів кожні 10 секунд. Тепер один запит відкритих ордерів, і окремий
// GetOrderStatus — лише для ордерів, яких у списку вже немає (виконані або
// скасовані), щоб дізнатися ціну й кількість виконання.

import (
	"context"
	"errors"
	"fmt"
	"strconv"
)

// OpenOrdersLister — Trader, що вміє віддати всі відкриті ордери символу.
type OpenOrdersLister interface {
	// OpenOrderIDs — ID усіх відкритих (і частково виконаних) ордерів символу.
	OpenOrderIDs(ctx context.Context, creds Credentials, symbol string, cat OrderCategory) (map[string]bool, error)
}

// ErrOpenOrdersTruncated — відповідь біржі обрізана лімітом сторінки; повний
// список невідомий, тож викликач має перевіряти ордери по одному.
var ErrOpenOrdersTruncated = errors.New("open orders list truncated")

// okxPendingLimit / bybitOpenLimit — максимальний розмір сторінки біржі.
const (
	okxPendingLimit = 100
	bybitOpenLimit  = 50
)

func (b *Binance) OpenOrderIDs(ctx context.Context, creds Credentials, symbol string, cat OrderCategory) (map[string]bool, error) {
	base := binanceSpotBase(creds) + "/api/v3/openOrders"
	if cat == OrderCategoryFutures {
		base = binanceFuturesBase(creds) + "/fapi/v1/openOrders"
	}
	query := fmt.Sprintf("symbol=%s&timestamp=%d", binanceSymbol(symbol, cat), nowMs())
	endpoint := base + "?" + query + "&signature=" + hmacSHA256(creds.APISecret, query)

	// Binance віддає масив без пагінації (усі відкриті ордери символу).
	var resp []struct {
		OrderId int64 `json:"orderId"`
	}
	if err := getJSON(ctx, endpoint, map[string]string{"X-MBX-APIKEY": creds.APIKey}, &resp); err != nil {
		return nil, fmt.Errorf("binance open orders: %w", err)
	}
	ids := make(map[string]bool, len(resp))
	for _, o := range resp {
		ids[strconv.FormatInt(o.OrderId, 10)] = true
	}
	return ids, nil
}

func (o *OKX) OpenOrderIDs(ctx context.Context, creds Credentials, symbol string, cat OrderCategory) (map[string]bool, error) {
	path := "/api/v5/trade/orders-pending"
	query := fmt.Sprintf("?instId=%s&limit=%d", okxSymbol(symbol, cat), okxPendingLimit)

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
			OrdId string `json:"ordId"`
		} `json:"data"`
	}
	if err := getJSON(ctx, okxBaseURL+path+query, headers, &resp); err != nil {
		return nil, fmt.Errorf("okx open orders: %w", err)
	}
	if resp.Code != "0" {
		return nil, fmt.Errorf("okx open orders API code=%s: %s", resp.Code, resp.Msg)
	}
	if len(resp.Data) >= okxPendingLimit {
		return nil, ErrOpenOrdersTruncated
	}
	ids := make(map[string]bool, len(resp.Data))
	for _, d := range resp.Data {
		ids[d.OrdId] = true
	}
	return ids, nil
}

func (by *Bybit) OpenOrderIDs(ctx context.Context, creds Credentials, symbol string, cat OrderCategory) (map[string]bool, error) {
	params := map[string]string{
		"category": bybitCategory(cat),
		"symbol":   bybitSymbol(symbol),
		"openOnly": "0",
		"limit":    strconv.Itoa(bybitOpenLimit),
	}
	var resp struct {
		RetCode int    `json:"retCode"`
		RetMsg  string `json:"retMsg"`
		Result  struct {
			List []struct {
				OrderId string `json:"orderId"`
			} `json:"list"`
			NextPageCursor string `json:"nextPageCursor"`
		} `json:"result"`
	}
	if err := by.signedGet(ctx, "/v5/order/realtime", params, creds, &resp); err != nil {
		return nil, fmt.Errorf("bybit open orders: %w", err)
	}
	if resp.RetCode != 0 {
		return nil, fmt.Errorf("bybit open orders API: %s", resp.RetMsg)
	}
	if len(resp.Result.List) >= bybitOpenLimit {
		return nil, ErrOpenOrdersTruncated
	}
	ids := make(map[string]bool, len(resp.Result.List))
	for _, o := range resp.Result.List {
		ids[o.OrderId] = true
	}
	return ids, nil
}

var (
	_ OpenOrdersLister = (*Binance)(nil)
	_ OpenOrdersLister = (*OKX)(nil)
	_ OpenOrdersLister = (*Bybit)(nil)
)
