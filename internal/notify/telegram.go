// Package notify надсилає push-сповіщення через Telegram Bot API.
//
// Якщо TELEGRAM_BOT_TOKEN або TELEGRAM_CHAT_ID не задані — всі виклики є no-op.
// Це дозволяє запускати сервер без Telegram і увімкнути сповіщення пізніше
// без зміни коду — лише додати змінні в .env.
package notify

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"log/slog"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"time"
)

const telegramAPI = "https://api.telegram.org/bot%s/sendMessage"

// Notifier надсилає повідомлення через Telegram.
type Notifier struct {
	api    string
	token  string
	chatID string
	client *http.Client
	logger *slog.Logger
}

// New створює Notifier. Якщо token або chatID порожні — всі Send є no-op.
func New(token, chatID string, logger *slog.Logger) *Notifier {
	return &Notifier{
		api:    telegramAPI,
		token:  token,
		chatID: chatID,
		client: &http.Client{Timeout: 5 * time.Second},
		logger: logger,
	}
}

// Enabled повертає true якщо Telegram сповіщення налаштовані.
func (n *Notifier) Enabled() bool {
	return n != nil && n.token != "" && n.chatID != ""
}

// Send надсилає текстове повідомлення (HTML; текст ззовні — через esc).
// Не блокує — виконується в окремій goroutine.
func (n *Notifier) Send(text string) {
	if !n.Enabled() {
		return
	}
	go n.send(text)
}

func (n *Notifier) send(text string) {
	body, _ := json.Marshal(map[string]string{
		"chat_id":    n.chatID,
		"text":       text,
		"parse_mode": "HTML",
	})

	resp, err := n.client.Post(fmt.Sprintf(n.api, n.token), "application/json", bytes.NewReader(body))
	if err != nil {
		// *url.Error містить адресу запиту, а в ній — токен бота
		var ue *url.Error
		if errors.As(err, &ue) {
			err = ue.Err
		}
		n.logger.Warn("telegram: send failed", "error", err)
		return
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		n.logger.Warn("telegram: unexpected status", "status", resp.StatusCode)
	}
}

// ─── Typed notification helpers ──────────────────────────────────────────────

// esc — текст ззовні (помилка біржі, символ) у HTML-повідомленні: без екранування
// Telegram відхиляє повідомлення з "<" або "&".
func esc(s string) string { return html.EscapeString(s) }

// fmtPrice — ціна без втрати значущих цифр: 65000.00, але 0.00000002051.
func fmtPrice(p float64) string {
	decimals := 2
	if p > 0 && p < 100 {
		decimals = min(18, max(4, int(math.Ceil(-math.Log10(p)))+3))
	}
	return "$" + strconv.FormatFloat(p, 'f', decimals, 64)
}

// SmartOrderTriggered — сповіщення коли smart order спрацював.
func (n *Notifier) SmartOrderTriggered(orderType, symbol, exchange string, price float64) {
	emoji := map[string]string{
		"stop_loss":     "🛑",
		"take_profit":   "✅",
		"trailing_stop": "📉",
	}
	e := emoji[orderType]
	if e == "" {
		e = "🔔"
	}
	n.Send(fmt.Sprintf(
		"%s <b>Smart Order Triggered</b>\n"+
			"Type: <code>%s</code>\n"+
			"Symbol: <b>%s</b> on %s\n"+
			"Trigger price: <b>%s</b>",
		e, esc(orderType), esc(symbol), esc(exchange), fmtPrice(price),
	))
}

// SmartOrderFailed — сповіщення коли smart order не вдалось виконати.
func (n *Notifier) SmartOrderFailed(orderID int64, symbol, exchange, errMsg string) {
	n.Send(fmt.Sprintf(
		"❌ <b>Smart Order Failed</b>\n"+
			"Order ID: <code>%d</code>\n"+
			"Symbol: <b>%s</b> on %s\n"+
			"It will not be retried, check the position.\n"+
			"Error: <code>%s</code>",
		orderID, esc(symbol), esc(exchange), esc(errMsg),
	))
}

// SmartOrderDelayed — ціна спрацювала, але ордер поки не надіслано (біржа або БД
// недоступна). Спроби тривають.
func (n *Notifier) SmartOrderDelayed(orderID int64, symbol, exchange, errMsg string) {
	n.Send(fmt.Sprintf(
		"⏳ <b>Smart Order Delayed</b>\n"+
			"Order ID: <code>%d</code>\n"+
			"Symbol: <b>%s</b> on %s\n"+
			"The trigger price was reached, but the order could not be sent yet. Retrying.\n"+
			"Error: <code>%s</code>",
		orderID, esc(symbol), esc(exchange), esc(errMsg),
	))
}

// OrderUnknown — біржа не відповіла, чи прийняла ордер.
func (n *Notifier) OrderUnknown(what, symbol, exchange string) {
	n.Send(fmt.Sprintf(
		"❓ <b>Order Status Unknown</b>\n"+
			"%s: <b>%s</b> on %s\n"+
			"The exchange did not confirm the order. It may be live; the status is being checked.",
		esc(what), esc(symbol), esc(exchange),
	))
}

// DCABought — сповіщення після успішної DCA покупки.
func (n *Notifier) DCABought(symbol, exchange string, qty, amountUSD, price float64) {
	n.Send(fmt.Sprintf(
		"🤖 <b>DCA Buy Executed</b>\n"+
			"Symbol: <b>%s</b> on %s\n"+
			"Bought: <b>%s</b> for <b>$%.2f</b>\n"+
			"Price: <b>%s</b>",
		esc(symbol), esc(exchange), strconv.FormatFloat(qty, 'f', -1, 64), amountUSD, fmtPrice(price),
	))
}

// DCABotError — DCA-бот зупинився через помилку.
func (n *Notifier) DCABotError(botID int64, symbol, exchange, errMsg string) {
	n.botStopped("DCA Bot Stopped", botID, symbol, exchange, errMsg)
}

// GridBotError — сповіщення коли grid bot зупинився через помилку.
func (n *Notifier) GridBotError(botID int64, symbol, exchange, errMsg string) {
	n.botStopped("Grid Bot Stopped", botID, symbol, exchange, errMsg)
}

// GridLevelGivenUp — біржа відхилила ордер рівня кілька разів; бот працює без нього.
func (n *Notifier) GridLevelGivenUp(botID int64, symbol, exchange, errMsg string) {
	n.botStopped("Grid Level Skipped", botID, symbol, exchange, errMsg)
}

func (n *Notifier) botStopped(title string, botID int64, symbol, exchange, errMsg string) {
	n.Send(fmt.Sprintf(
		"⚠️ <b>%s</b>\n"+
			"Bot ID: <code>%d</code>\n"+
			"Symbol: <b>%s</b> on %s\n"+
			"Error: <code>%s</code>",
		title, botID, esc(symbol), esc(exchange), esc(errMsg),
	))
}
