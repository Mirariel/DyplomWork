package exchange

import (
	"context"
	"errors"
	"net"
	"net/http"
)

// Помилки, за якими викликач вирішує, чи був ордер прийнятий і чи варто повторити.
var (
	// ErrNetwork — до біржі не достукались (обрив, тайм-аут, DNS).
	ErrNetwork = errors.New("exchange unreachable")

	// ErrOutcomeUnknown — запит на розміщення міг дійти до біржі, але відповіді
	// немає. Ордер може бути живим: не позначати rejected і не надсилати новий,
	// поки біржа не відповість за client_order_id (P-068).
	ErrOutcomeUnknown = errors.New("order outcome unknown")

	// ErrOrderNotFound — біржа відповіла, що ордера з таким id немає.
	ErrOrderNotFound = errors.New("order not found on the exchange")
)

// IsUnavailable — біржа недоступна або перевантажена, ордер вона не відхиляла:
// спробу варто повторити пізніше, а не рахувати як відмову.
func IsUnavailable(err error) bool {
	if errors.Is(err, ErrNetwork) || errors.Is(err, ErrOutcomeUnknown) ||
		errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return true
	}
	var api *APIError
	return errors.As(err, &api) && (api.StatusCode >= 500 || api.StatusCode == http.StatusTooManyRequests ||
		api.StatusCode == http.StatusTeapot || api.StatusCode == http.StatusRequestTimeout)
}

// notSent — з'єднання навіть не встановлено: запит точно не дійшов.
func notSent(err error) bool {
	var op *net.OpError
	if errors.As(err, &op) && op.Op == "dial" {
		return true
	}
	var dns *net.DNSError
	return errors.As(err, &dns)
}

// outcomeUnknownStatus — HTTP-статуси, за яких біржа не каже, чи виконала запит
// (Binance: 5xx і 408 — "execution status unknown").
func outcomeUnknownStatus(code int) bool {
	return code >= 500 || code == http.StatusRequestTimeout
}
