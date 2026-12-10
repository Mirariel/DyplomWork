package exchange

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"
)

func TestOKXWSLogin_Signature(t *testing.T) {
	now := time.Unix(1700000000, 0)
	msg := okxWSLogin(Credentials{APIKey: "k", APISecret: "s", Passphrase: "p"}, now)
	args := msg["args"].([]map[string]string)[0]
	mac := hmac.New(sha256.New, []byte("s"))
	mac.Write([]byte("1700000000GET/users/self/verify"))
	if args["timestamp"] != "1700000000" || args["sign"] != base64.StdEncoding.EncodeToString(mac.Sum(nil)) ||
		args["apiKey"] != "k" || args["passphrase"] != "p" || msg["op"] != "login" {
		t.Errorf("login = %v", msg)
	}
}

func TestParseOKXOrderEvents(t *testing.T) {
	evs := parseOKXOrderEvents([]byte(`{"arg":{"channel":"orders","instType":"ANY"},"data":[{"ordId":"1","state":"filled"},{"ordId":"2","state":"canceled"},{"ordId":"3","state":"live"}]}`))
	if len(evs) != 3 || evs[0] != (OrderEvent{"1", OrderStatusFilled}) || evs[1].Status != OrderStatusCancelled || evs[2].Status != OrderStatusNew {
		t.Errorf("events = %+v", evs)
	}
	if evs := parseOKXOrderEvents([]byte(`{"arg":{"channel":"tickers"},"data":[{"ordId":"1"}]}`)); evs != nil {
		t.Errorf("non-orders channel parsed: %v", evs)
	}
}

func withOKXPrivateURL(t *testing.T, url string) {
	old := okxPrivateWSURL
	okxPrivateWSURL = func(Credentials) string { return url }
	t.Cleanup(func() { okxPrivateWSURL = old })
}

func TestOKXOrderStream_LoginSubscribeEvent(t *testing.T) {
	url, subs := fakeStreamServer(t, func(msg []byte) []byte {
		switch {
		case strings.Contains(string(msg), `"login"`):
			return []byte(`{"event":"login","code":"0","msg":""}`)
		case strings.Contains(string(msg), `"subscribe"`):
			return []byte(`{"arg":{"channel":"orders","instType":"ANY"},"data":[{"ordId":"777","state":"filled"}]}`)
		}
		return nil
	})
	withOKXPrivateURL(t, url)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var got OrderEvent
	err := (&OKX{}).StreamOrderEvents(ctx, Credentials{APIKey: "k", APISecret: "s"}, func(ev OrderEvent) {
		got = ev
		cancel()
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v", err)
	}
	if got != (OrderEvent{"777", OrderStatusFilled}) {
		t.Fatalf("event = %+v", got)
	}
	var login, sub struct {
		Op   string
		Args []map[string]string
	}
	_ = json.Unmarshal(<-subs, &login)
	_ = json.Unmarshal(<-subs, &sub)
	if login.Op != "login" || sub.Op != "subscribe" || sub.Args[0]["channel"] != "orders" {
		t.Errorf("login=%+v sub=%+v", login, sub)
	}
}

func TestOKXOrderStream_LoginRejected(t *testing.T) {
	url, _ := fakeStreamServer(t, func([]byte) []byte {
		return []byte(`{"event":"error","code":"60009","msg":"Login failed."}`)
	})
	withOKXPrivateURL(t, url)
	err := (&OKX{}).StreamOrderEvents(context.Background(), Credentials{}, func(OrderEvent) {})
	if !errors.Is(err, ErrStreamAuth) {
		t.Fatalf("err = %v, want ErrStreamAuth", err)
	}
}
