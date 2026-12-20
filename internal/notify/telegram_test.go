package notify

import (
	"bytes"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestMessageIsEscaped(t *testing.T) {
	got := make(chan string, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Text string `json:"text"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		got <- body.Text
	}))
	defer srv.Close()

	n := New("token", "1", slog.New(slog.NewTextHandler(io.Discard, nil)))
	n.api = srv.URL + "/%s"
	n.SmartOrderFailed(7, "BTC", "okx", `<html>502 & more`)
	select {
	case text := <-got:
		if !strings.Contains(text, "&lt;html&gt;502 &amp; more") {
			t.Errorf("not escaped: %s", text)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no message")
	}
}

// Адреса запиту містить токен бота — у логах його бути не може.
func TestFailedSendDoesNotLogToken(t *testing.T) {
	var buf bytes.Buffer
	srv := httptest.NewServer(nil)
	srv.Close()
	n := New("SECRET-TOKEN", "1", slog.New(slog.NewTextHandler(&buf, nil)))
	n.api = srv.URL + "/%s"
	n.send("x")
	if buf.Len() == 0 || strings.Contains(buf.String(), "SECRET-TOKEN") {
		t.Errorf("log: %q", buf.String())
	}
}

func TestNilNotifier(t *testing.T) {
	var n *Notifier
	n.GridBotError(1, "BTC", "okx", "x") // не панікує
}

func TestFmtPrice(t *testing.T) {
	for p, want := range map[float64]string{65000: "$65000.00", 0.00000002051: "$0.00000002051", 1.5: "$1.5000"} {
		if got := fmtPrice(p); got != want {
			t.Errorf("fmtPrice(%v) = %s, want %s", p, got, want)
		}
	}
}
