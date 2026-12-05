package handlers

import (
	"errors"
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/okochadmytro/tradetracker/internal/middleware"
	"github.com/okochadmytro/tradetracker/internal/models"
	"github.com/okochadmytro/tradetracker/internal/services"
	"github.com/okochadmytro/tradetracker/internal/services/exchange"
	"github.com/okochadmytro/tradetracker/internal/validator"
)

// DCAHandler — HTTP handlers для DCA ботів.
type DCAHandler struct {
	dcaBots    *models.DCABotRepository
	dcaService *services.DCAService
}

func NewDCAHandler(dcaBots *models.DCABotRepository, dcaService *services.DCAService) *DCAHandler {
	return &DCAHandler{dcaBots: dcaBots, dcaService: dcaService}
}

// createDCARequest — тіло POST /api/dca
type createDCARequest struct {
	// CredentialID — опційно; обов'язкове, якщо на біржі кілька ключів.
	CredentialID  int64   `json:"credential_id"`
	Exchange      string  `json:"exchange"       validate:"required,oneof=binance okx bybit"`
	Symbol        string  `json:"symbol"         validate:"required,min=2,max=10"`
	Category      string  `json:"category"       validate:"required,oneof=spot futures"`
	AmountUSD     float64 `json:"amount_usd"     validate:"required,gt=0"`
	IntervalHours int     `json:"interval_hours" validate:"required,min=1,max=8760"` // 1h – 1 рік
}

// POST /api/dca — створити DCA бота
//
// Приклад: купувати BTC на 50 USD кожні 24 години:
//
//	{"exchange":"binance","symbol":"BTC","category":"spot","amount_usd":50,"interval_hours":24}
func (h *DCAHandler) Create(c *fiber.Ctx) error {
	userID := middleware.GetUserID(c)

	var req createDCARequest
	if err := c.BodyParser(&req); err != nil {
		return fail(c, fiber.StatusBadRequest, "invalid body")
	}
	if err := validator.Validate(&req); err != nil {
		return fail(c, fiber.StatusUnprocessableEntity, err.Error())
	}
	// markets.symbol і біржові адаптери працюють з базовим тікером: "BTCUSDT" → "BTC"
	req.Symbol = exchange.BaseSymbol(req.Symbol)

	credID, err := h.dcaBots.ResolveCredential(userID, req.Exchange, req.CredentialID)
	if err != nil {
		return credentialError(c, err)
	}

	b := &models.DCABot{
		CredentialID:  &credID,
		UserID:        userID,
		Exchange:      req.Exchange,
		Symbol:        req.Symbol,
		Category:      req.Category,
		AmountUSD:     req.AmountUSD,
		IntervalHours: req.IntervalHours,
		NextBuyAt:     time.Now().Add(time.Duration(req.IntervalHours) * time.Hour),
	}
	if err := h.dcaBots.Create(b); err != nil {
		return fail(c, fiber.StatusInternalServerError, "db error")
	}
	return c.Status(fiber.StatusCreated).JSON(b)
}

// GET /api/dca — список DCA ботів
func (h *DCAHandler) List(c *fiber.Ctx) error {
	userID := middleware.GetUserID(c)
	bots, err := h.dcaBots.ListByUser(userID)
	if err != nil {
		return fail(c, fiber.StatusInternalServerError, err.Error())
	}
	return c.JSON(bots)
}

// GET /api/dca/:id — один DCA бот
func (h *DCAHandler) Get(c *fiber.Ctx) error {
	userID := middleware.GetUserID(c)
	id, err := c.ParamsInt("id")
	if err != nil {
		return fail(c, fiber.StatusBadRequest, "invalid id")
	}
	bot, err := h.dcaBots.GetByID(int64(id), userID)
	if err != nil {
		return fail(c, fiber.StatusNotFound, "not found")
	}
	return c.JSON(bot)
}

// POST /api/dca/:id/start — запустити DCA бота
//
// Query: ?buy_now=true — виконати першу покупку негайно (default: false)
func (h *DCAHandler) Start(c *fiber.Ctx) error {
	userID := middleware.GetUserID(c)
	id, err := c.ParamsInt("id")
	if err != nil {
		return fail(c, fiber.StatusBadRequest, "invalid id")
	}
	buyNow := c.QueryBool("buy_now", false)

	if err := h.dcaService.Start(int64(id), userID, buyNow); err != nil {
		return fail(c, fiber.StatusBadRequest, err.Error())
	}
	return c.JSON(fiber.Map{"status": "running", "id": id})
}

// POST /api/dca/:id/stop — зупинити DCA бота
func (h *DCAHandler) Stop(c *fiber.Ctx) error {
	userID := middleware.GetUserID(c)
	id, err := c.ParamsInt("id")
	if err != nil {
		return fail(c, fiber.StatusBadRequest, "invalid id")
	}
	if err := h.dcaService.Stop(int64(id), userID); err != nil {
		return fail(c, fiber.StatusBadRequest, err.Error())
	}
	return c.JSON(fiber.Map{"status": "stopped", "id": id})
}

// DELETE /api/dca/:id — видалити зупиненого бота
func (h *DCAHandler) Delete(c *fiber.Ctx) error {
	userID := middleware.GetUserID(c)
	id, err := c.ParamsInt("id")
	if err != nil {
		return fail(c, fiber.StatusBadRequest, "invalid id")
	}
	if _, err := h.dcaBots.GetByID(int64(id), userID); err != nil {
		return fail(c, fiber.StatusNotFound, "not found")
	}
	if err := h.dcaBots.Delete(int64(id)); err != nil {
		if errors.Is(err, models.ErrBotRunning) {
			return fail(c, fiber.StatusConflict, err.Error())
		}
		return fail(c, fiber.StatusInternalServerError, "failed to delete bot")
	}
	return c.JSON(fiber.Map{"status": "deleted", "id": id})
}
