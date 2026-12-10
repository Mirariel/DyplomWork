package exchange

// Публічні WebSocket-потоки цін (tickers) Binance, OKX і Bybit.
//
// REST-опитування давало ціну раз на 30 с; потік приносить її, щойно біржа
// її оновила (Binance — раз на секунду для всіх пар, OKX/Bybit — на кожну зміну).
// Потоки лише читають публічні дані — ключі API не потрібні.

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/fasthttp/websocket"
)

// PriceHandler отримує пачку оновлених цін: базовий символ (BTC) → ціна в USDT.
type PriceHandler func(prices map[string]float64)

// TickerStream — потік цін однієї біржі.
type TickerStream interface {
	// Run підключається, підписується на symbols (базові символи, напр. BTC)
	// і викликає onPrices на кожне повідомлення. Повертається, коли з'єднання
	// розірвано (помилка) або скасовано ctx (ctx.Err()).
	Run(ctx context.Context, symbols []string, onPrices PriceHandler) error
}

// TickerStreams — потоки всіх бірж, що їх підтримують.
func TickerStreams() map[string]TickerStream {
	return map[string]TickerStream{
		"binance": binanceStream{url: "wss://stream.binance.com:9443/ws/!miniTicker@arr"},
		"okx":     okxStream{url: "wss://ws.okx.com:8443/ws/v5/public"},
		"bybit":   bybitStream{url: "wss://stream.bybit.com/v5/public/spot"},
	}
}

const (
	streamPingEvery = 20 * time.Second // OKX рве з'єднання після 30 с тиші, Bybit радить 20 с
	streamReadLimit = 90 * time.Second // немає жодного повідомлення — з'єднання вважаємо мертвим
)

// wsConn — підключення з таймаутом, закриттям по ctx і keep-alive пінгом.
type wsConn struct {
	*websocket.Conn
}

func dialStream(ctx context.Context, url string) (*wsConn, context.Context, func(), error) {
	dctx, cancelDial := context.WithTimeout(ctx, 15*time.Second)
	defer cancelDial()
	c, _, err := websocket.DefaultDialer.DialContext(dctx, url, nil)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("dial %s: %w", url, err)
	}
	// connCtx живе, доки живе з'єднання: його скасування закриває сокет
	// (розблоковує ReadMessage) і зупиняє keepAlive.
	connCtx, cancel := context.WithCancel(ctx)
	stop := context.AfterFunc(connCtx, func() { _ = c.Close() })
	return &wsConn{c}, connCtx, func() { cancel(); stop(); _ = c.Close() }, nil
}

// keepAlive шле ping кожні streamPingEvery, доки не скасовано ctx.
// Пише лише ця горутина; Run пише тільки до її запуску (підписка).
func (c *wsConn) keepAlive(ctx context.Context, ping func() error) {
	t := time.NewTicker(streamPingEvery)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			if err := ping(); err != nil {
				_ = c.Close()
				return
			}
		}
	}
}

// readLoop читає повідомлення і віддає їх handle. Повертає помилку читання,
// або ctx.Err(), якщо з'єднання закрили через скасування.
func (c *wsConn) readLoop(ctx context.Context, handle func([]byte)) error {
	for {
		_ = c.SetReadDeadline(time.Now().Add(streamReadLimit))
		_, msg, err := c.ReadMessage()
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return err
		}
		handle(msg)
	}
}

// ---- Binance: !miniTicker@arr — усі пари раз на секунду, підписка не потрібна ----

type binanceStream struct{ url string }

func (s binanceStream) Run(ctx context.Context, _ []string, onPrices PriceHandler) error {
	c, ctx, closeFn, err := dialStream(ctx, s.url)
	if err != nil {
		return err
	}
	defer closeFn()
	// Binance сам шле ping-фрейми; бібліотека відповідає pong автоматично.
	return c.readLoop(ctx, func(msg []byte) {
		if p := parseBinanceMiniTickers(msg); len(p) > 0 {
			onPrices(p)
		}
	})
}

func parseBinanceMiniTickers(msg []byte) map[string]float64 {
	var arr []struct {
		Symbol string `json:"s"`
		Close  string `json:"c"`
	}
	if json.Unmarshal(msg, &arr) != nil {
		return nil
	}
	out := make(map[string]float64, len(arr))
	for _, t := range arr {
		if base, ok := strings.CutSuffix(t.Symbol, "USDT"); ok && base != "" {
			if p := parseFloat(t.Close); p > 0 {
				out[base] = p
			}
		}
	}
	return out
}

// ---- OKX: канал tickers, підписка на кожну пару BASE-USDT ----

type okxStream struct{ url string }

func (s okxStream) Run(ctx context.Context, symbols []string, onPrices PriceHandler) error {
	if len(symbols) == 0 {
		return fmt.Errorf("okx stream: no symbols")
	}
	c, ctx, closeFn, err := dialStream(ctx, s.url)
	if err != nil {
		return err
	}
	defer closeFn()

	type arg struct {
		Channel string `json:"channel"`
		InstID  string `json:"instId"`
	}
	args := make([]arg, 0, len(symbols))
	for _, sym := range symbols {
		args = append(args, arg{Channel: "tickers", InstID: sym + "-USDT"})
	}
	if err := c.WriteJSON(map[string]any{"op": "subscribe", "args": args}); err != nil {
		return fmt.Errorf("okx subscribe: %w", err)
	}
	go c.keepAlive(ctx, func() error { return c.WriteMessage(websocket.TextMessage, []byte("ping")) })

	return c.readLoop(ctx, func(msg []byte) {
		if p := parseOKXTickers(msg); len(p) > 0 {
			onPrices(p)
		}
	})
}

func parseOKXTickers(msg []byte) map[string]float64 {
	var m struct {
		Data []struct {
			InstID string `json:"instId"`
			Last   string `json:"last"`
		} `json:"data"`
	}
	if json.Unmarshal(msg, &m) != nil { // "pong" і події підписки — без data
		return nil
	}
	out := make(map[string]float64, len(m.Data))
	for _, d := range m.Data {
		if base, ok := strings.CutSuffix(d.InstID, "-USDT"); ok && base != "" {
			if p := parseFloat(d.Last); p > 0 {
				out[base] = p
			}
		}
	}
	return out
}

// ---- Bybit: tickers.BASEUSDT, по одному топіку в запиті ----
//
// Bybit відхиляє ВЕСЬ запит підписки, якщо хоч один символ невідомий
// ("Invalid symbol"), а список символів береться з REST-знімка, де є й
// linear-пари, яких немає на споті. Тому кожен топік — окремим запитом:
// невідомий відпадає сам, решта працює.

type bybitStream struct{ url string }

func (s bybitStream) Run(ctx context.Context, symbols []string, onPrices PriceHandler) error {
	if len(symbols) == 0 {
		return fmt.Errorf("bybit stream: no symbols")
	}
	c, ctx, closeFn, err := dialStream(ctx, s.url)
	if err != nil {
		return err
	}
	defer closeFn()

	for _, sym := range symbols {
		if err := c.WriteJSON(map[string]any{"op": "subscribe", "args": []string{"tickers." + sym + "USDT"}}); err != nil {
			return fmt.Errorf("bybit subscribe: %w", err)
		}
	}
	go c.keepAlive(ctx, func() error { return c.WriteJSON(map[string]string{"op": "ping"}) })

	return c.readLoop(ctx, func(msg []byte) {
		if p := parseBybitTicker(msg); len(p) > 0 {
			onPrices(p)
		}
	})
}

func parseBybitTicker(msg []byte) map[string]float64 {
	var m struct {
		Topic string `json:"topic"`
		Data  struct {
			Symbol    string `json:"symbol"`
			LastPrice string `json:"lastPrice"`
		} `json:"data"`
	}
	if json.Unmarshal(msg, &m) != nil || !strings.HasPrefix(m.Topic, "tickers.") {
		return nil
	}
	base, ok := strings.CutSuffix(m.Data.Symbol, "USDT")
	if !ok || base == "" {
		return nil
	}
	if p := parseFloat(m.Data.LastPrice); p > 0 {
		return map[string]float64{base: p}
	}
	return nil
}
