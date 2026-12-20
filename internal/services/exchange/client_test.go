package exchange

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// Скасований ctx перериває запит, що висить, — не чекаючи тайм-ауту клієнта (15 с).
func TestDoRequest_ContextCancelsHangingRequest(t *testing.T) {
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-release:
		case <-r.Context().Done():
		}
	}))
	defer srv.Close()
	defer close(release)

	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	start := time.Now()
	var dest map[string]any
	err := getPublic(ctx, srv.URL, &dest)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("err = %v, want context.DeadlineExceeded", err)
	}
	if d := time.Since(start); d > 2*time.Second {
		t.Fatalf("returned after %v, want right after the deadline", d)
	}
}

// Пауза між повторами після 429 теж переривається ctx.
func TestDoRequest_ContextCancelsRetryWait(t *testing.T) {
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		w.WriteHeader(http.StatusTooManyRequests)
	}))
	defer srv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	start := time.Now()
	var dest map[string]any
	err := getPublic(ctx, srv.URL, &dest)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("err = %v, want context.DeadlineExceeded", err)
	}
	if d := time.Since(start); d > time.Second || calls != 1 {
		t.Fatalf("returned after %v with %d calls, want one call and no full 1s backoff", d, calls)
	}
}

// Розміщення ордера: запит, що міг дійти до біржі, не повторюється — результат невідомий.
func TestOrderRequest_NotRepeatedWhenOutcomeUnknown(t *testing.T) {
	calls := 0
	handlers := map[string]http.HandlerFunc{
		"connection dropped": func(w http.ResponseWriter, r *http.Request) { panic(http.ErrAbortHandler) },
		"http 503":           func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusServiceUnavailable) },
		"broken body":        func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte("<html>")) },
	}
	for name, h := range handlers {
		calls = 0
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { calls++; h(w, r) }))
		var dest map[string]any
		err := postOrderJSON(context.Background(), srv.URL, "{}", nil, &dest)
		srv.Close()
		if !errors.Is(err, ErrOutcomeUnknown) || !IsUnavailable(err) || calls != 1 {
			t.Errorf("%s: err = %v after %d calls, want one call and ErrOutcomeUnknown", name, err, calls)
		}
	}
}

func TestOrderRequest_DefiniteAnswers(t *testing.T) {
	// 400 — біржа відмовила: результат відомий
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusBadRequest) }))
	defer srv.Close()
	var dest map[string]any
	err := postOrderJSON(context.Background(), srv.URL, "{}", nil, &dest)
	if err == nil || errors.Is(err, ErrOutcomeUnknown) || IsUnavailable(err) {
		t.Errorf("rejected: %v", err)
	}

	// З'єднання не встановлено — ордер точно не дійшов, повтор безпечний
	old := retryDelays
	retryDelays = []time.Duration{time.Millisecond}
	defer func() { retryDelays = old }()
	closed := httptest.NewServer(nil)
	closed.Close()
	err = postOrderJSON(context.Background(), closed.URL, "{}", nil, &dest)
	if errors.Is(err, ErrOutcomeUnknown) || !errors.Is(err, ErrNetwork) {
		t.Errorf("not connected: %v", err)
	}
}
