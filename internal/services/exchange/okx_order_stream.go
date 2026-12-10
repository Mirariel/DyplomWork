package exchange

// Приватний WebSocket-потік ордерів акаунту OKX (канал orders).
//
// Біржа сама повідомляє про кожну зміну ордера (виставлено, частково виконано,
// виконано, скасовано), тож grid-бот дізнається про виконання за частки
// секунди, а не на наступному опитуванні.

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/fasthttp/websocket"
)

// OrderEvent — зміна ордера, яку прислала біржа.
type OrderEvent struct {
	OrderID string
	Status  OrderStatus
}

// OrderEventStreamer — адаптер, що вміє слухати події ордерів акаунту.
type OrderEventStreamer interface {
	// StreamOrderEvents підключається з ключами creds і викликає onEvent на
	// кожну зміну ордера. Повертається при розриві або скасуванні ctx.
	StreamOrderEvents(ctx context.Context, creds Credentials, onEvent func(OrderEvent)) error
}

// ErrStreamAuth — біржа відхилила логін (невірний / відкликаний ключ).
// Повтор з тими самими ключами не допоможе.
var ErrStreamAuth = errors.New("stream login rejected")

var _ OrderEventStreamer = (*OKX)(nil)

// okxPrivateWSURL — бойовий або demo-сервер (Demo Trading має окремий хост).
var okxPrivateWSURL = func(c Credentials) string {
	if c.Demo {
		return "wss://wspap.okx.com:8443/ws/v5/private"
	}
	return "wss://ws.okx.com:8443/ws/v5/private"
}

func (o *OKX) StreamOrderEvents(ctx context.Context, creds Credentials, onEvent func(OrderEvent)) error {
	c, ctx, closeFn, err := dialStream(ctx, okxPrivateWSURL(creds))
	if err != nil {
		return err
	}
	defer closeFn()

	if err := c.WriteJSON(okxWSLogin(creds, time.Now())); err != nil {
		return fmt.Errorf("okx ws login: %w", err)
	}
	if err := okxAwaitLogin(c); err != nil {
		return err
	}
	sub := map[string]any{"op": "subscribe", "args": []map[string]string{{"channel": "orders", "instType": "ANY"}}}
	if err := c.WriteJSON(sub); err != nil {
		return fmt.Errorf("okx ws subscribe: %w", err)
	}
	go c.keepAlive(ctx, func() error { return c.WriteMessage(websocket.TextMessage, []byte("ping")) })

	return c.readLoop(ctx, func(msg []byte) {
		for _, ev := range parseOKXOrderEvents(msg) {
			onEvent(ev)
		}
	})
}

// okxWSLogin — повідомлення логіну: підпис HMAC-SHA256(ts + "GET" + "/users/self/verify"),
// ts — Unix-секунди (на відміну від REST, де ISO-час).
func okxWSLogin(creds Credentials, now time.Time) map[string]any {
	ts := strconv.FormatInt(now.Unix(), 10)
	mac := hmac.New(sha256.New, []byte(creds.APISecret))
	mac.Write([]byte(ts + "GET/users/self/verify"))
	return map[string]any{"op": "login", "args": []map[string]string{{
		"apiKey":     creds.APIKey,
		"passphrase": creds.Passphrase,
		"timestamp":  ts,
		"sign":       base64.StdEncoding.EncodeToString(mac.Sum(nil)),
	}}}
}

// okxAwaitLogin чекає відповіді на логін (до 10 с).
func okxAwaitLogin(c *wsConn) error {
	_ = c.SetReadDeadline(time.Now().Add(10 * time.Second))
	for {
		_, msg, err := c.ReadMessage()
		if err != nil {
			return fmt.Errorf("okx ws login: %w", err)
		}
		var ev struct {
			Event string `json:"event"`
			Code  string `json:"code"`
			Msg   string `json:"msg"`
		}
		if json.Unmarshal(msg, &ev) != nil {
			continue
		}
		switch ev.Event {
		case "login":
			if ev.Code == "0" || ev.Code == "" {
				return nil
			}
			return fmt.Errorf("%w: okx code=%s %s", ErrStreamAuth, ev.Code, ev.Msg)
		case "error":
			return fmt.Errorf("%w: okx code=%s %s", ErrStreamAuth, ev.Code, ev.Msg)
		}
	}
}

func parseOKXOrderEvents(msg []byte) []OrderEvent {
	var m struct {
		Arg struct {
			Channel string `json:"channel"`
		} `json:"arg"`
		Data []struct {
			OrdID string `json:"ordId"`
			State string `json:"state"`
		} `json:"data"`
	}
	if json.Unmarshal(msg, &m) != nil || m.Arg.Channel != "orders" {
		return nil
	}
	out := make([]OrderEvent, 0, len(m.Data))
	for _, d := range m.Data {
		if d.OrdID != "" {
			out = append(out, OrderEvent{OrderID: d.OrdID, Status: okxNormalizeStatus(d.State)})
		}
	}
	return out
}
