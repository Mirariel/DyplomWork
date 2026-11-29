package handlers

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/jmoiron/sqlx"
	"github.com/okochadmytro/tradetracker/internal/middleware"
)

// aiModel — модель AI-порадника. Мислення в неї завжди увімкнене, тому глибину
// задає лише output_config.effort (див. callClaude).
const aiModel = "claude-opus-5-5"

type AIHandler struct {
	db           *sqlx.DB
	anthropicKey string
}

func NewAIHandler(db *sqlx.DB, anthropicKey string) *AIHandler {
	return &AIHandler{db: db, anthropicKey: anthropicKey}
}

type aiMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

// POST /api/ai/ask
func (h *AIHandler) Ask(c *fiber.Ctx) error {
	if h.anthropicKey == "" {
		return c.Status(fiber.StatusServiceUnavailable).JSON(fiber.Map{
			"error": "AI advisor not configured (ANTHROPIC_API_KEY missing)",
		})
	}

	userID := middleware.GetUserID(c)

	var body struct {
		Message string      `json:"message"`
		History []aiMessage `json:"history"`
	}
	if err := c.BodyParser(&body); err != nil || body.Message == "" {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "message required"})
	}

	// Без статистики порадник давав би поради з нулів, тож помилку БД не ковтаємо.
	ctx, err := h.buildContext(userID)
	if err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": err.Error()})
	}
	systemPrompt := h.buildSystemPrompt(ctx)

	// Додаємо нове повідомлення до history
	messages := append(body.History, aiMessage{Role: "user", Content: body.Message})

	// Обрізаємо history до останніх 10 повідомлень (економія токенів)
	if len(messages) > 10 {
		messages = messages[len(messages)-10:]
	}

	resp, err := h.callClaude(systemPrompt, messages)
	if err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": err.Error()})
	}

	return c.JSON(fiber.Map{"reply": resp})
}

type tradeContext struct {
	TotalTrades   int
	WinningTrades int
	WinRate       float64
	TotalPnL      float64
	BestTrade     float64
	WorstTrade    float64
	TopSymbols    []string
	RecentTrades  []string
}

func (h *AIHandler) buildContext(userID int64) (tradeContext, error) {
	var ctx tradeContext

	err := h.db.QueryRow(`
		SELECT COUNT(*),
		       COALESCE(SUM(CASE WHEN realized_pnl > 0 THEN 1 ELSE 0 END), 0),
		       COALESCE(SUM(realized_pnl), 0),
		       COALESCE(MAX(realized_pnl), 0),
		       COALESCE(MIN(realized_pnl), 0)
		FROM positions p
		JOIN api_credentials c ON c.id = p.credential_id
		WHERE c.user_id = ? AND p.status = 'closed'`, userID).
		Scan(&ctx.TotalTrades, &ctx.WinningTrades, &ctx.TotalPnL, &ctx.BestTrade, &ctx.WorstTrade)
	if err != nil {
		return ctx, fmt.Errorf("ai context: stats: %w", err)
	}

	if ctx.TotalTrades > 0 {
		ctx.WinRate = float64(ctx.WinningTrades) / float64(ctx.TotalTrades) * 100
	}

	rows, err := h.db.Query(`
		SELECT m.symbol, COALESCE(SUM(p.realized_pnl), 0) AS pnl
		FROM positions p
		JOIN api_credentials c ON c.id = p.credential_id
		JOIN markets m         ON m.id = p.market_id
		WHERE c.user_id = ? AND p.status = 'closed'
		GROUP BY m.symbol ORDER BY pnl DESC LIMIT 5`, userID)
	if err != nil {
		return ctx, fmt.Errorf("ai context: top symbols: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var sym string
		var pnl float64
		if err := rows.Scan(&sym, &pnl); err != nil {
			return ctx, fmt.Errorf("ai context: top symbols: %w", err)
		}
		ctx.TopSymbols = append(ctx.TopSymbols, fmt.Sprintf("%s ($%.2f)", sym, pnl))
	}
	if err := rows.Err(); err != nil {
		return ctx, fmt.Errorf("ai context: top symbols: %w", err)
	}

	recent, err := h.db.Query(`
		SELECT m.symbol, p.side, p.realized_pnl
		FROM positions p
		JOIN api_credentials c ON c.id = p.credential_id
		JOIN markets m         ON m.id = p.market_id
		WHERE c.user_id = ? AND p.status = 'closed'
		ORDER BY p.closed_at DESC LIMIT 5`, userID)
	if err != nil {
		return ctx, fmt.Errorf("ai context: recent trades: %w", err)
	}
	defer recent.Close()
	for recent.Next() {
		var sym, side string
		var pnl float64
		if err := recent.Scan(&sym, &side, &pnl); err != nil {
			return ctx, fmt.Errorf("ai context: recent trades: %w", err)
		}
		ctx.RecentTrades = append(ctx.RecentTrades, fmt.Sprintf("%s %s $%.2f", sym, side, pnl))
	}
	if err := recent.Err(); err != nil {
		return ctx, fmt.Errorf("ai context: recent trades: %w", err)
	}

	return ctx, nil
}

func (h *AIHandler) buildSystemPrompt(ctx tradeContext) string {
	return fmt.Sprintf(`You are an expert crypto trading advisor for TradeTracker platform.
Analyze the user's trading statistics and provide concise, actionable advice in English or Ukrainian (match the user's language).

User Trading Statistics:
- Total trades: %d
- Win rate: %.1f%% (%d winning trades)
- Total realized PnL: $%.2f
- Best trade: $%.2f | Worst trade: $%.2f
- Top symbols by PnL: %v
- Recent trades: %v

Be direct and practical. Keep responses under 200 words. Focus on what the data tells you.`,
		ctx.TotalTrades, ctx.WinRate, ctx.WinningTrades,
		ctx.TotalPnL, ctx.BestTrade, ctx.WorstTrade,
		ctx.TopSymbols, ctx.RecentTrades)
}

// aiResponse — потрібні нам поля відповіді Messages API.
type aiResponse struct {
	Content []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	} `json:"content"`
	StopReason string `json:"stop_reason"`
	Error      struct {
		Message string `json:"message"`
	} `json:"error"`
}

// replyText збирає текст відповіді. Перед текстом ідуть блоки thinking
// (у них немає поля text), тож береться лише type == "text".
func (r aiResponse) replyText() (string, error) {
	if r.Error.Message != "" {
		return "", fmt.Errorf("claude API: %s", r.Error.Message)
	}
	if r.StopReason == "refusal" {
		return "", fmt.Errorf("claude declined to answer this request")
	}
	var parts []string
	for _, b := range r.Content {
		if b.Type == "text" && b.Text != "" {
			parts = append(parts, b.Text)
		}
	}
	if len(parts) == 0 {
		return "", fmt.Errorf("empty response from claude (stop_reason %q)", r.StopReason)
	}
	return strings.Join(parts, "\n\n"), nil
}

func (h *AIHandler) callClaude(system string, messages []aiMessage) (string, error) {
	reqBody, err := json.Marshal(map[string]interface{}{
		"model": aiModel,
		// Запас під мислення; сама відповідь обмежена промптом (до 200 слів).
		"max_tokens": 4096,
		// Коротким порадам у чаті вистачає low; за замовчуванням у моделі medium.
		"output_config": map[string]string{"effort": "low"},
		// Якщо модель відмовить через класифікатор безпеки, сервер сам передасть
		// запит резервній моделі в межах цього ж виклику.
		"fallbacks": "default",
		"system":    system,
		"messages":  messages,
	})
	if err != nil {
		return "", err
	}

	req, err := http.NewRequest("POST", "https://api.anthropic.com/v1/messages", bytes.NewReader(reqBody))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("x-api-key", h.anthropicKey)
	req.Header.Set("anthropic-version", "2023-06-01")
	req.Header.Set("anthropic-beta", "server-side-fallback-2026-07-01")

	client := &http.Client{Timeout: 60 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return "", err
	}

	var result aiResponse
	if err := json.Unmarshal(body, &result); err != nil {
		return "", fmt.Errorf("claude API: HTTP %d: %w", resp.StatusCode, err)
	}
	return result.replyText()
}
