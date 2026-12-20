package handlers

import (
	"github.com/gofiber/fiber/v2"
	"github.com/okochadmytro/tradetracker/internal/middleware"
	"github.com/okochadmytro/tradetracker/internal/models"
	"github.com/okochadmytro/tradetracker/internal/services"
	"github.com/okochadmytro/tradetracker/internal/services/exchange"
	"github.com/okochadmytro/tradetracker/internal/validator"
)

// SmartOrderHandler — HTTP handlers для умовних ордерів (SL/TP/Trailing).
type SmartOrderHandler struct {
	smartOrders *models.SmartOrderRepository
	portfolio   *models.PortfolioRepository
	price       *services.PriceService
}

func NewSmartOrderHandler(
	smartOrders *models.SmartOrderRepository,
	portfolio *models.PortfolioRepository,
	price *services.PriceService,
) *SmartOrderHandler {
	return &SmartOrderHandler{
		smartOrders: smartOrders,
		portfolio:   portfolio,
		price:       price,
	}
}

// createSmartOrderRequest — тіло POST /api/smart-orders
type createSmartOrderRequest struct {
	CredentialID int64   `json:"credential_id" validate:"required,gt=0"`
	Symbol       string  `json:"symbol"        validate:"required,min=2"`
	Side         string  `json:"side"          validate:"required,oneof=buy sell"`
	Category     string  `json:"category"      validate:"required,oneof=spot futures"`
	Leverage     string  `json:"leverage"`
	Quantity     float64 `json:"quantity"      validate:"required,gt=0"`
	Type         string  `json:"type"          validate:"required,oneof=stop_loss take_profit trailing_stop tp_sl"`
	TriggerPrice float64 `json:"trigger_price"`
	CallbackRate float64 `json:"callback_rate"`
	TakeProfit   float64 `json:"take_profit"` // лише tp_sl: одна з цін або обидві
	StopLoss     float64 `json:"stop_loss"`
	ReduceOnly   bool    `json:"reduce_only"` // futures; для tp_sl завжди true
	MarginMode   string  `json:"margin_mode"   validate:"omitempty,oneof=cross isolated"`
}

// POST /api/smart-orders — створити умовний ордер
func (h *SmartOrderHandler) Create(c *fiber.Ctx) error {
	userID := middleware.GetUserID(c)

	var req createSmartOrderRequest
	if err := c.BodyParser(&req); err != nil {
		return fail(c, fiber.StatusBadRequest, "invalid body")
	}
	if err := validator.Validate(&req); err != nil {
		return fail(c, fiber.StatusUnprocessableEntity, err.Error())
	}

	// Знаходимо credentials за ID щоб визначити біржу
	cred, err := h.portfolio.GetCredentialByID(req.CredentialID, userID)
	if err != nil {
		return fail(c, fiber.StatusBadRequest, "credentials not found or inactive")
	}
	if !services.SupportsTrading(cred.Exchange) {
		// Інакше ордер висів би активним і впав аж у момент спрацювання
		return fail(c, fiber.StatusBadRequest, services.ErrTradingNotSupported.Error()+": "+cred.Exchange)
	}

	symbol := exchange.BaseSymbol(req.Symbol)
	orders, err := services.NewSmartOrders(models.SmartOrder{
		UserID:       userID,
		CredentialID: &req.CredentialID,
		Exchange:     cred.Exchange,
		Symbol:       symbol,
		Side:         req.Side,
		Category:     req.Category,
		Leverage:     models.NewNullLeverage(req.Leverage),
		ReduceOnly:   req.ReduceOnly,
		MarginMode:   &req.MarginMode,
		Quantity:     req.Quantity,
		Type:         req.Type,
		TriggerPrice: req.TriggerPrice,
		CallbackRate: req.CallbackRate,
	}, req.TakeProfit, req.StopLoss, h.price.LivePriceFor(cred.Exchange, symbol))
	if err != nil {
		return fail(c, fiber.StatusUnprocessableEntity, err.Error())
	}
	if err := h.smartOrders.CreateGroup(orders); err != nil {
		return fail(c, fiber.StatusInternalServerError, "db error")
	}
	if req.Type == "tp_sl" {
		return c.Status(fiber.StatusCreated).JSON(fiber.Map{"orders": orders})
	}
	return c.Status(fiber.StatusCreated).JSON(orders[0])
}

// GET /api/smart-orders — список умовних ордерів
func (h *SmartOrderHandler) List(c *fiber.Ctx) error {
	userID := middleware.GetUserID(c)
	orders, err := h.smartOrders.ListByUser(userID)
	if err != nil {
		return fail(c, fiber.StatusInternalServerError, err.Error())
	}
	return c.JSON(orders)
}

// GET /api/smart-orders/:id — один умовний ордер
func (h *SmartOrderHandler) Get(c *fiber.Ctx) error {
	userID := middleware.GetUserID(c)
	id, err := c.ParamsInt("id")
	if err != nil {
		return fail(c, fiber.StatusBadRequest, "invalid id")
	}
	o, err := h.smartOrders.GetByID(int64(id), userID)
	if err != nil {
		return fail(c, fiber.StatusNotFound, "not found")
	}
	return c.JSON(o)
}

// DELETE /api/smart-orders/:id — скасувати умовний ордер
func (h *SmartOrderHandler) Cancel(c *fiber.Ctx) error {
	userID := middleware.GetUserID(c)
	id, err := c.ParamsInt("id")
	if err != nil {
		return fail(c, fiber.StatusBadRequest, "invalid id")
	}
	if err := h.smartOrders.Cancel(int64(id), userID); err != nil {
		return fail(c, fiber.StatusInternalServerError, err.Error())
	}
	return c.JSON(fiber.Map{"status": "cancelled", "id": id})
}
