package handlers

import (
	"errors"
	"log/slog"
	"strconv"
	"strings"

	"github.com/gofiber/fiber/v2"
	"github.com/okochadmytro/tradetracker/internal/middleware"
	"github.com/okochadmytro/tradetracker/internal/models"
	"github.com/okochadmytro/tradetracker/internal/services"
	"github.com/okochadmytro/tradetracker/internal/services/exchange"
	"github.com/okochadmytro/tradetracker/internal/validator"
)

// OrderHandler — HTTP handlers для торгових ордерів.
type OrderHandler struct {
	orders    *models.OrderRepository
	service   *services.OrderService
	portfolio *models.PortfolioRepository
	enc       *services.EncryptionService
	exchanges map[string]exchange.Exchange
	logger    *slog.Logger
}

func NewOrderHandler(
	orders *models.OrderRepository,
	service *services.OrderService,
	portfolio *models.PortfolioRepository,
	enc *services.EncryptionService,
	logger *slog.Logger,
) *OrderHandler {
	return &OrderHandler{
		orders:    orders,
		service:   service,
		portfolio: portfolio,
		enc:       enc,
		exchanges: exchange.Registry(),
		logger:    logger,
	}
}

// placeOrderRequest — тіло запиту POST /api/orders
type placeOrderRequest struct {
	CredentialID int64   `json:"credential_id" validate:"required,gt=0"`
	Symbol       string  `json:"symbol"        validate:"required,min=2"`
	Side         string  `json:"side"          validate:"required,oneof=buy sell"`
	Type         string  `json:"type"          validate:"required,oneof=market limit"`
	Category     string  `json:"category"      validate:"required,oneof=spot futures"`
	Leverage     string  `json:"leverage"`
	MarginMode   string  `json:"margin_mode"   validate:"omitempty,oneof=cross isolated"`
	ReduceOnly   bool    `json:"reduce_only"`
	Quantity     float64 `json:"quantity"      validate:"gte=0"` // у монетах
	AmountPct    float64 `json:"amount_pct"    validate:"gte=0,lte=100"`
	Price        float64 `json:"price"         validate:"gte=0"`
	TakeProfit   float64 `json:"take_profit"   validate:"gte=0"` // прикріплені TP/SL: вмикаються після виконання ордера
	StopLoss     float64 `json:"stop_loss"     validate:"gte=0"`
}

// POST /api/orders — розмістити ордер на біржі.
// 201 — біржа прийняла; 202 — біржа не відповіла, ордер може бути живим
// (status "unknown"), надсилати ще раз не можна.
func (h *OrderHandler) PlaceOrder(c *fiber.Ctx) error {
	userID := middleware.GetUserID(c)

	var req placeOrderRequest
	if err := c.BodyParser(&req); err != nil {
		return fail(c, fiber.StatusBadRequest, "invalid body")
	}
	if err := validator.Validate(&req); err != nil {
		return fail(c, fiber.StatusUnprocessableEntity, err.Error())
	}
	if req.Type == "limit" && req.Price <= 0 {
		return fail(c, fiber.StatusUnprocessableEntity, "price is required for limit orders")
	}
	if req.Quantity <= 0 && req.AmountPct <= 0 {
		return fail(c, fiber.StatusUnprocessableEntity, "quantity or amount_pct is required")
	}

	order, err := h.service.Place(c.UserContext(), userID, services.OrderInput{
		CredentialID: req.CredentialID,
		Symbol:       req.Symbol,
		Side:         req.Side,
		Type:         req.Type,
		Category:     req.Category,
		Leverage:     req.Leverage,
		MarginMode:   req.MarginMode,
		ReduceOnly:   req.ReduceOnly,
		Quantity:     req.Quantity,
		AmountPct:    req.AmountPct,
		Price:        req.Price,
		TakeProfit:   req.TakeProfit,
		StopLoss:     req.StopLoss,
	})
	if errors.Is(err, exchange.ErrOutcomeUnknown) && order != nil {
		h.logger.Warn("order: outcome unknown",
			"user_id", userID, "exchange", order.Exchange, "symbol", order.Symbol, "order_id", order.ID, "error", err)
		return c.Status(fiber.StatusAccepted).JSON(order)
	}
	if err != nil {
		return h.placeError(c, err)
	}
	h.logger.Info("order: placed",
		"user_id", userID, "exchange", order.Exchange, "symbol", order.Symbol, "order_id", order.ExchangeOrderID)
	return c.Status(fiber.StatusCreated).JSON(order)
}

// placeError — відповідь на помилку OrderService.
func (h *OrderHandler) placeError(c *fiber.Ctx, err error) error {
	var input *services.InputError
	switch {
	case errors.As(err, &input):
		return fail(c, fiber.StatusUnprocessableEntity, input.Msg)
	case services.IsAccountError(err):
		return h.accountError(c, err)
	}
	h.logger.Error("order: failed", "user_id", middleware.GetUserID(c), "error", err)
	if services.IsDatabaseError(err) {
		return fail(c, fiber.StatusInternalServerError, "db error, the order was not sent")
	}
	return fail(c, fiber.StatusBadGateway, err.Error())
}

// DELETE /api/orders/:id — скасувати ордер
func (h *OrderHandler) CancelOrder(c *fiber.Ctx) error {
	userID := middleware.GetUserID(c)
	id, err := c.ParamsInt("id")
	if err != nil {
		return fail(c, fiber.StatusBadRequest, "invalid id")
	}

	dbOrder, err := h.orders.GetByID(int64(id), userID)
	if err != nil {
		return fail(c, fiber.StatusNotFound, "order not found")
	}
	if dbOrder.Status == "filled" || dbOrder.Status == "cancelled" || dbOrder.Status == "rejected" {
		return fail(c, fiber.StatusConflict, "order is already "+dbOrder.Status)
	}
	if dbOrder.ExchangeOrderID == "" {
		return fail(c, fiber.StatusConflict, "the exchange has not confirmed this order yet, its status is being checked")
	}

	status, err := h.service.Cancel(c.UserContext(), dbOrder)
	if err != nil {
		return h.placeError(c, err)
	}
	if status != "cancelled" {
		// Ордер виконався або був закритий на біржі раніше за скасування
		return c.Status(fiber.StatusConflict).JSON(fiber.Map{
			"error":  "order is already " + status + " on the exchange",
			"status": status,
		})
	}
	return c.JSON(fiber.Map{"status": "cancelled", "id": dbOrder.ID})
}

// GET /api/orders/:id — статус конкретного ордеру
func (h *OrderHandler) GetOrder(c *fiber.Ctx) error {
	ctx := c.UserContext()
	userID := middleware.GetUserID(c)
	id, err := c.ParamsInt("id")
	if err != nil {
		return fail(c, fiber.StatusBadRequest, "invalid id")
	}

	dbOrder, err := h.orders.GetByID(int64(id), userID)
	if err != nil {
		return fail(c, fiber.StatusNotFound, "order not found")
	}
	if dbOrder.ExchangeOrderID == "" {
		return c.JSON(dbOrder)
	}

	// Ключ недоступний — віддаємо збережений стан без живого статусу
	at, err := services.ResolveTrader(h.portfolio, h.enc, h.exchanges, userID, dbOrder.CredentialID)
	if err != nil {
		return c.JSON(dbOrder)
	}

	live, err := at.Trader.GetOrderStatus(ctx, at.Creds, exchange.CancelOrderRequest{
		OrderID:  dbOrder.ExchangeOrderID,
		Symbol:   dbOrder.Symbol,
		Category: exchange.OrderCategory(dbOrder.Category),
	})
	if err != nil {
		return c.JSON(dbOrder)
	}

	_ = h.orders.UpdateStatus(dbOrder.ID, dbOrder.ExchangeOrderID, string(live.Status), live.FilledQty, live.AvgPrice)
	dbOrder.Status = string(live.Status)
	dbOrder.FilledQty = live.FilledQty
	dbOrder.AvgPrice = live.AvgPrice
	return c.JSON(dbOrder)
}

// GET /api/orders?status=open&credential_ids=5,7 — список ордерів користувача.
// status=open — лише ордери, що висять на біржі (прийняті, не виконані, не скасовані);
// інший status — точний збіг; без status — усі (включно з відхиленими біржею).
func (h *OrderHandler) ListOrders(c *fiber.Ctx) error {
	userID := middleware.GetUserID(c)
	status := c.Query("status", "")

	// Фільтрація по credential_id (одному або кільком через кому)
	var credIDs []int64
	credFilter := c.Query("credential_ids", "")
	if credFilter != "" {
		parts := strings.Split(credFilter, ",")
		credIDs = make([]int64, 0, len(parts))
		for _, p := range parts {
			if id, err := strconv.ParseInt(strings.TrimSpace(p), 10, 64); err == nil {
				credIDs = append(credIDs, id)
			}
		}
	}

	if status == "open" {
		orders, err := h.orders.ListOpenByUser(userID, credIDs)
		if err != nil {
			return fail(c, fiber.StatusInternalServerError, err.Error())
		}
		return c.JSON(orders)
	}

	if credFilter != "" {
		if len(credIDs) > 0 {
			orders, err := h.orders.ListByCredentialIDs(userID, credIDs)
			if err != nil {
				return fail(c, fiber.StatusInternalServerError, err.Error())
			}
			return c.JSON(orders)
		}
	}

	orders, err := h.orders.ListByUser(userID, status)
	if err != nil {
		return fail(c, fiber.StatusInternalServerError, err.Error())
	}
	return c.JSON(orders)
}

// accountError — відповідь на помилку services.ResolveTrader.
func (h *OrderHandler) accountError(c *fiber.Ctx, err error) error {
	switch {
	case errors.Is(err, exchange.ErrNoCredentials):
		return fail(c, fiber.StatusBadRequest, "credentials not found or inactive")
	case errors.Is(err, services.ErrUnknownExchange), errors.Is(err, services.ErrTradingNotSupported):
		return fail(c, fiber.StatusBadRequest, err.Error())
	}
	h.logger.Error("order: account unavailable", "user_id", middleware.GetUserID(c), "error", err)
	return fail(c, fiber.StatusInternalServerError, "credentials unavailable")
}
