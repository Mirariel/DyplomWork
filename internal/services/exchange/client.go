package exchange

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

var httpClient = &http.Client{Timeout: 15 * time.Second}

// retryDelays — exponential backoff при HTTP 429 і мережевих помилках
var retryDelays = []time.Duration{time.Second, 2 * time.Second, 4 * time.Second}

// APIError — структурована помилка з HTTP-статусом і тілом відповіді.
type APIError struct {
	StatusCode int
	Body       string
}

func (e *APIError) Error() string {
	return fmt.Sprintf("API error %d: %s", e.StatusCode, e.Body)
}

// doRequest виконує запит через фабрику (для коректного retry без читання body двічі).
// ctx скасовує запит і очікування між повторами (зупинка сервісу, клієнт закрив з'єднання).
// dest — вказівник на структуру для json.Unmarshal.
func doRequest(ctx context.Context, buildReq func() (*http.Request, error), dest interface{}) error {
	return send(ctx, buildReq, dest, true)
}

// doOrderRequest — розміщення ордера. На відміну від doRequest, не повторює запит,
// який міг дійти до біржі: без відповіді повертає ErrOutcomeUnknown, і викликач
// питає біржу за client_order_id. Сліпий повтор повернув би «дублікат ордера», і
// живий ордер потрапив би в rejected. Якщо з'єднання не встановлено — повторює.
func doOrderRequest(ctx context.Context, buildReq func() (*http.Request, error), dest interface{}) error {
	return send(ctx, buildReq, dest, false)
}

func send(ctx context.Context, buildReq func() (*http.Request, error), dest interface{}, repeatable bool) error {
	unknown := func(err error) error {
		if repeatable {
			return err
		}
		return fmt.Errorf("%w: %w", ErrOutcomeUnknown, err)
	}
	for attempt := 0; ; attempt++ {
		req, err := buildReq()
		if err != nil {
			return fmt.Errorf("build request: %w", err)
		}

		resp, err := httpClient.Do(req.WithContext(ctx))
		if err != nil {
			if ctx.Err() != nil { // зупинка сервісу або клієнт пішов — без повторів
				if notSent(err) {
					return ctx.Err()
				}
				return unknown(ctx.Err())
			}
			netErr := fmt.Errorf("%w: %w", ErrNetwork, err)
			if !repeatable && !notSent(err) {
				return unknown(netErr)
			}
			if attempt >= len(retryDelays) {
				return fmt.Errorf("max retries exceeded: %w", netErr)
			}
			if err := wait(ctx, retryDelays[attempt]); err != nil {
				return err
			}
			continue
		}

		if resp.StatusCode == http.StatusTooManyRequests && attempt < len(retryDelays) {
			resp.Body.Close()
			if err := wait(ctx, retryDelays[attempt]); err != nil {
				return err
			}
			continue
		}

		body, err := io.ReadAll(resp.Body)
		resp.Body.Close()
		if err != nil {
			return unknown(fmt.Errorf("%w: read body: %w", ErrNetwork, err))
		}

		if resp.StatusCode >= 400 {
			apiErr := &APIError{StatusCode: resp.StatusCode, Body: string(body)}
			if outcomeUnknownStatus(resp.StatusCode) {
				return unknown(apiErr)
			}
			return apiErr
		}

		if err := json.Unmarshal(body, dest); err != nil {
			return unknown(err)
		}
		return nil
	}
}

// wait — пауза перед повтором, яку перериває ctx.
func wait(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

// getPublic — простий GET без авторизації
func getPublic(ctx context.Context, url string, dest interface{}) error {
	return doRequest(ctx, func() (*http.Request, error) {
		return http.NewRequest(http.MethodGet, url, nil)
	}, dest)
}

// getJSON — GET з довільними заголовками
func getJSON(ctx context.Context, url string, headers map[string]string, dest interface{}) error {
	return doRequest(ctx, func() (*http.Request, error) {
		req, err := http.NewRequest(http.MethodGet, url, nil)
		if err != nil {
			return nil, err
		}
		for k, v := range headers {
			req.Header.Set(k, v)
		}
		return req, nil
	}, dest)
}

// postJSON — POST з JSON body і заголовками
func postJSON(ctx context.Context, url string, body string, headers map[string]string, dest interface{}) error {
	return doRequest(ctx, jsonRequest(url, body, headers), dest)
}

// postOrderJSON — postJSON для розміщення ордера (див. doOrderRequest).
func postOrderJSON(ctx context.Context, url string, body string, headers map[string]string, dest interface{}) error {
	return doOrderRequest(ctx, jsonRequest(url, body, headers), dest)
}

func jsonRequest(url, body string, headers map[string]string) func() (*http.Request, error) {
	return func() (*http.Request, error) {
		req, err := http.NewRequest(http.MethodPost, url, strings.NewReader(body))
		if err != nil {
			return nil, err
		}
		req.Header.Set("Content-Type", "application/json")
		for k, v := range headers {
			req.Header.Set(k, v)
		}
		return req, nil
	}
}

// deleteJSON — DELETE запит з заголовками (Binance cancel order)
func deleteJSON(ctx context.Context, endpoint string, headers map[string]string, dest interface{}) error {
	return doRequest(ctx, func() (*http.Request, error) {
		req, err := http.NewRequest(http.MethodDelete, endpoint, nil)
		if err != nil {
			return nil, err
		}
		for k, v := range headers {
			req.Header.Set(k, v)
		}
		return req, nil
	}, dest)
}

// postForm — POST з application/x-www-form-urlencoded body і заголовками (Kraken)
func postForm(ctx context.Context, endpoint string, params url.Values, headers map[string]string, dest interface{}) error {
	return doRequest(ctx, formRequest(endpoint, params, headers), dest)
}

// postOrderForm — postForm для розміщення ордера (див. doOrderRequest).
func postOrderForm(ctx context.Context, endpoint string, params url.Values, headers map[string]string, dest interface{}) error {
	return doOrderRequest(ctx, formRequest(endpoint, params, headers), dest)
}

func formRequest(endpoint string, params url.Values, headers map[string]string) func() (*http.Request, error) {
	encoded := params.Encode()
	return func() (*http.Request, error) {
		req, err := http.NewRequest(http.MethodPost, endpoint, strings.NewReader(encoded))
		if err != nil {
			return nil, err
		}
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		for k, v := range headers {
			req.Header.Set(k, v)
		}
		return req, nil
	}
}
