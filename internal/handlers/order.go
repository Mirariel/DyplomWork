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
	portfolio *models.PortfolioRepository
	enc       *services.EncryptionService
	exchanges map[string]exchange.Exchange
	logger    *slog.Logger
}

func NewOrderHandler(
	orders *models.OrderRepository,
	portfolio *models.PortfolioRepository,
	enc *services.EncryptionService,
	logger *slog.Logger,
) *OrderHandler {
	return &OrderHandler{
		orders:    orders,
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
	Quantity     float64 `json:"quantity"`
	AmountPct    float64 `json:"amount_pct"`
	Price        float64 `json:"price"`
}

// POST /api/orders — розмістити ордер на біржі
func (h *OrderHandler) PlaceOrder(c *fiber.Ctx) error {
	ctx := c.UserContext()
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

	// Знаходимо credentials за ID
	at, err := services.ResolveTrader(h.portfolio, h.enc, h.exchanges, userID, &req.CredentialID)
	if err != nil {
		return h.accountError(c, err)
	}
	creds, trader, ex, exchangeName := at.Creds, at.Trader, at.Ex, at.Exchange

	// Визначаємо кількість
	quantity := req.Quantity
	if req.AmountPct > 0 {
		balances, err := ex.GetBalances(ctx, creds)
		if err != nil {
			return fail(c, fiber.StatusBadGateway, "failed to fetch balance: "+err.Error())
		}
		// Вирахувати загальний баланс у USD через ціни
		symbols := make([]string, 0, len(balances))
		for _, b := range balances {
			symbols = append(symbols, b.Symbol)
		}
		prices, _ := ex.GetPrices(ctx, symbols)
		totalUSD := 0.0
		for _, b := range balances {
			if p, ok := prices[b.Symbol]; ok {
				totalUSD += b.Quantity * p
			}
		}
		if totalUSD <= 0 {
			return fail(c, fiber.StatusBadRequest, "balance is zero")
		}
		amountUSD := totalUSD * req.AmountPct / 100
		// Визначаємо ціну для конвертації USD → quantity
		targetPrice := req.Price
		if targetPrice <= 0 {
			if p, ok := prices[req.Symbol]; ok && p > 0 {
				targetPrice = p
			} else {
				symPrices, _ := ex.GetPrices(ctx, []string{req.Symbol})
				if p, ok := symPrices[req.Symbol]; ok && p > 0 {
					targetPrice = p
				}
			}
		}
		if targetPrice <= 0 {
			return fail(c, fiber.StatusBadRequest, "cannot determine current price for % calculation")
		}
		quantity = amountUSD / targetPrice
	}

	leverage := req.Leverage
	if req.Category == "spot" {
		leverage = ""
	}

	// client_order_id генерується ДО запису в БД і ДО виклику біржі: при ретраї
	// після мережевого таймауту біржа отримає той самий ID і не створить дубль.
	clientOrderID := services.NewClientOrderID()

	credID := req.CredentialID
	dbOrder := &models.Order{
		ClientOrderID: &clientOrderID,
		UserID:        userID,
		CredentialID:  &credID,
		Exchange:      exchangeName,
		Symbol:        req.Symbol,
		Side:          req.Side,
		Type:          req.Type,
		Category:      req.Category,
		Leverage:      models.NewNullLeverage(leverage),
		Quantity:      quantity,
		Price:         req.Price,
		Status:        "new",
	}
	if err := h.orders.Create(dbOrder); err != nil {
		return fail(c, fiber.StatusInternalServerError, "db error")
	}

	placed, err := trader.PlaceOrder(ctx, creds, exchange.PlaceOrderRequest{
		Symbol:        req.Symbol,
		Side:          exchange.OrderSide(req.Side),
		Type:          exchange.OrderType(req.Type),
		Category:      exchange.OrderCategory(req.Category),
		Quantity:      quantity,
		Price:         req.Price,
		ClientOrderID: clientOrderID,
	})
	if err != nil {
		h.logger.Error("order: place failed",
			"user_id", userID, "exchange", exchangeName, "symbol", req.Symbol, "error", err)
		_ = h.orders.MarkFailed(dbOrder.ID, err.Error())
		return fail(c, fiber.StatusBadGateway, err.Error())
	}

	_ = h.orders.UpdateStatus(dbOrder.ID, placed.OrderID, string(placed.Status), placed.FilledQty, placed.AvgPrice)
	_ = h.orders.SetPlacedQtyPrice(dbOrder.ID, placed.Quantity, placed.Price)

	h.logger.Info("order: placed",
		"user_id", userID, "exchange", exchangeName,
		"symbol", req.Symbol, "order_id", placed.OrderID)

	dbOrder.ExchangeOrderID = placed.OrderID
	dbOrder.Status = string(placed.Status)
	dbOrder.FilledQty = placed.FilledQty
	dbOrder.AvgPrice = placed.AvgPrice
	if placed.Quantity > 0 {
		dbOrder.Quantity = placed.Quantity
	}
	if placed.Price > 0 {
		dbOrder.Price = placed.Price
	}
	return c.Status(fiber.StatusCreated).JSON(dbOrder)
}

// DELETE /api/orders/:id — скасувати ордер
func (h *OrderHandler) CancelOrder(c *fiber.Ctx) error {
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
	if dbOrder.Status == "filled" || dbOrder.Status == "cancelled" || dbOrder.Status == "rejected" {
		return fail(c, fiber.StatusConflict, "order is already "+dbOrder.Status)
	}
	if dbOrder.ExchangeOrderID == "" {
		return fail(c, fiber.StatusConflict, "order has no exchange order ID (may still be pending)")
	}

	// Схема v4: ордер завжди належить конкретному акаунту (credential_id)
	at, err := services.ResolveTrader(h.portfolio, h.enc, h.exchanges, userID, dbOrder.CredentialID)
	if err != nil {
		return h.accountError(c, err)
	}
	creds, trader := at.Creds, at.Trader

	if err := trader.CancelOrder(ctx, creds, exchange.CancelOrderRequest{
		OrderID:  dbOrder.ExchangeOrderID,
		Symbol:   dbOrder.Symbol,
		Category: exchange.OrderCategory(dbOrder.Category),
	}); err != nil {
		// Біржа не скасувала — можливо, ордер уже виконаний чи скасований там.
		// Тоді оновлюємо статус і кажемо про це, а не віддаємо сиру помилку.
		live, lerr := trader.GetOrderStatus(ctx, creds, exchange.CancelOrderRequest{
			OrderID:  dbOrder.ExchangeOrderID,
			Symbol:   dbOrder.Symbol,
			Category: exchange.OrderCategory(dbOrder.Category),
		})
		if lerr == nil && services.IsFinalOrderStatus(live.Status) {
			if uerr := h.orders.UpdateStatusByExchangeID(*dbOrder.CredentialID, dbOrder.ExchangeOrderID,
				string(live.Status), live.FilledQty, live.AvgPrice); uerr != nil {
				h.logger.Error("order: status update failed", "order_id", dbOrder.ID, "error", uerr)
			}
			return c.Status(fiber.StatusConflict).JSON(fiber.Map{
				"error":  "order is already " + string(live.Status) + " on the exchange",
				"status": live.Status,
			})
		}
		return fail(c, fiber.StatusBadGateway, err.Error())
	}

	if err := h.orders.UpdateStatus(dbOrder.ID, dbOrder.ExchangeOrderID, "cancelled", dbOrder.FilledQty, dbOrder.AvgPrice); err != nil {
		h.logger.Error("order: cancelled on exchange but DB update failed", "order_id", dbOrder.ID, "error", err)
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
