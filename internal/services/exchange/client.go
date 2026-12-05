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

// retryDelays — exponential backoff при HTTP 429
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
	var lastErr error

	for attempt := 0; attempt <= len(retryDelays); attempt++ {
		req, err := buildReq()
		if err != nil {
			return fmt.Errorf("build request: %w", err)
		}

		resp, err := httpClient.Do(req.WithContext(ctx))
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err() // зупинка сервісу або клієнт пішов — без повторів
			}
			lastErr = fmt.Errorf("http: %w", err)
			continue
		}

		if resp.StatusCode == http.StatusTooManyRequests && attempt < len(retryDelays) {
			resp.Body.Close()
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(retryDelays[attempt]):
			}
			continue
		}

		body, err := io.ReadAll(resp.Body)
		resp.Body.Close()
		if err != nil {
			return fmt.Errorf("read body: %w", err)
		}

		if resp.StatusCode >= 400 {
			return &APIError{StatusCode: resp.StatusCode, Body: string(body)}
		}

		return json.Unmarshal(body, dest)
	}

	return fmt.Errorf("max retries exceeded: %w", lastErr)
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
	return doRequest(ctx, func() (*http.Request, error) {
		req, err := http.NewRequest(http.MethodPost, url, strings.NewReader(body))
		if err != nil {
			return nil, err
		}
		req.Header.Set("Content-Type", "application/json")
		for k, v := range headers {
			req.Header.Set(k, v)
		}
		return req, nil
	}, dest)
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
	encoded := params.Encode()
	return doRequest(ctx, func() (*http.Request, error) {
		req, err := http.NewRequest(http.MethodPost, endpoint, strings.NewReader(encoded))
		if err != nil {
			return nil, err
		}
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		for k, v := range headers {
			req.Header.Set(k, v)
		}
		return req, nil
	}, dest)
}
