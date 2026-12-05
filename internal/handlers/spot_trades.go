package handlers

import (
	"github.com/gofiber/fiber/v2"
	"github.com/okochadmytro/tradetracker/internal/middleware"
	"github.com/okochadmytro/tradetracker/internal/models"
)

type SpotTradesHandler struct {
	repo *models.TradeRepository
}

func NewSpotTradesHandler(repo *models.TradeRepository) *SpotTradesHandler {
	return &SpotTradesHandler{repo: repo}
}

// GET /api/spot-trades?exchange=
func (h *SpotTradesHandler) GetTrades(c *fiber.Ctx) error {
	userID := middleware.GetUserID(c)
	if userID == 0 {
		return fail(c, fiber.StatusUnauthorized, "unauthorized")
	}
	exFilter := c.Query("exchange", "")

	trades, err := h.repo.GetSpotByUser(userID, exFilter)
	if err != nil {
		return fail(c, fiber.StatusInternalServerError, err.Error())
	}
	if trades == nil {
		trades = []models.SpotTradeView{}
	}
	return c.JSON(fiber.Map{"trades": trades})
}
