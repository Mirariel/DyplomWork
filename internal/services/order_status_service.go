package services

import (
	"context"
	"errors"
	"log/slog"

	"github.com/okochadmytro/tradetracker/internal/models"
	"github.com/okochadmytro/tradetracker/internal/services/exchange"
)

// openOrdersBatch — скільки відкритих ордерів перевіряти за один прохід.
const openOrdersBatch = 100

// OrderStatusService тримає статуси відкритих ручних ордерів актуальними:
// ордер, виконаний або скасований на біржі (не через TradeTracker), інакше
// вічно лишався б «new» у БД і на сторінці Orders.
// Ордери ботів сюди не входять — їх стан оновлює сам бот.
//
// Він же з'ясовує долю ордерів, на які біржа не відповіла (unknown, зокрема й
// ордерів ботів), і вмикає TP/SL, прикріплені до виконаних ордерів.
type OrderStatusService struct {
	orders    *models.OrderRepository
	smart     *models.SmartOrderRepository
	dca       *models.DCABotRepository
	portfolio *models.PortfolioRepository
	enc       *EncryptionService
	exchanges map[string]exchange.Exchange
	logger    *slog.Logger
}

func NewOrderStatusService(
	orders *models.OrderRepository,
	smart *models.SmartOrderRepository,
	dca *models.DCABotRepository,
	portfolio *models.PortfolioRepository,
	enc *EncryptionService,
	logger *slog.Logger,
) *OrderStatusService {
	return &OrderStatusService{
		orders:    orders,
		smart:     smart,
		dca:       dca,
		portfolio: portfolio,
		enc:       enc,
		exchanges: exchange.Registry(),
		logger:    logger,
	}
}

// Run — один прохід фонової задачі order-status.
func (s *OrderStatusService) Run(ctx context.Context) {
	s.ResolveUnknown(ctx)
	s.RefreshOpen(ctx)
	if err := s.smart.SyncAttached(); err != nil {
		s.logger.Error("order-status: sync attached tp/sl failed", "error", err)
	}
}

// ResolveUnknown шукає на біржі за client_order_id ордери без відповіді: знайдено —
// статус береться з біржі; біржа такого не знає й минула хвилина — rejected.
func (s *OrderStatusService) ResolveUnknown(ctx context.Context) {
	list, err := s.orders.ListUnresolved(openOrdersBatch)
	if err != nil {
		s.logger.Error("order-status: list unresolved failed", "error", err)
		return
	}
	for _, o := range list {
		if ctx.Err() != nil {
			return
		}
		at, err := ResolveTrader(s.portfolio, s.enc, s.exchanges, o.UserID, o.CredentialID)
		if err != nil {
			s.logger.Warn("order-status: account unavailable", "order_id", o.ID, "error", err)
			continue
		}
		live, err := at.Trader.GetOrderStatus(ctx, at.Creds, exchange.CancelOrderRequest{
			Symbol: o.Symbol, Category: exchange.OrderCategory(o.Category), ClientOrderID: *o.ClientOrderID,
		})
		switch {
		case err == nil && live.OrderID != "":
			if err := s.orders.Resolve(o.ID, live.OrderID, string(live.Status), live.FilledQty, live.AvgPrice); err != nil {
				s.logger.Error("order-status: resolve failed", "order_id", o.ID, "error", err)
				continue
			}
			s.logger.Info("order-status: unknown order found", "order_id", o.ID, "status", live.Status)
			if o.BotID != nil && live.FilledQty > 0 {
				if err := s.dca.ConfirmBuy(*o.BotID, live.FilledQty, live.FilledQty*live.AvgPrice); err != nil {
					s.logger.Error("order-status: confirm dca buy failed", "order_id", o.ID, "error", err)
				}
			}
		case errors.Is(err, exchange.ErrOrderNotFound):
			rejected, err := s.orders.RejectUnresolved(o.ID, unresolvedGraceSec, "the exchange never received this order")
			if err != nil {
				s.logger.Error("order-status: reject failed", "order_id", o.ID, "error", err)
				continue
			}
			if rejected {
				s.logger.Warn("order-status: order never reached the exchange", "order_id", o.ID)
				if err := s.smart.Reactivate(o.ID); err != nil {
					s.logger.Error("order-status: reactivate smart order failed", "order_id", o.ID, "error", err)
				}
			}
		default:
			s.logger.Warn("order-status: lookup failed", "order_id", o.ID, "exchange", o.Exchange, "error", err)
		}
	}
}

// RefreshOpen опитує біржу щодо кожного відкритого ручного ордера і записує зміни.
// Помилка одного ордера (ключ без прав, мережа) не зупиняє решту.
func (s *OrderStatusService) RefreshOpen(ctx context.Context) {
	open, err := s.orders.ListOpenManual(openOrdersBatch)
	if err != nil {
		s.logger.Error("order-status: list open orders failed", "error", err)
		return
	}
	for _, o := range open {
		if ctx.Err() != nil {
			return
		}
		if o.CredentialID == nil {
			continue
		}
		at, err := ResolveTrader(s.portfolio, s.enc, s.exchanges, o.UserID, o.CredentialID)
		if err != nil {
			if !errors.Is(err, ErrTradingNotSupported) {
				s.logger.Warn("order-status: account unavailable", "order_id", o.ID, "error", err)
			}
			continue
		}
		live, err := at.Trader.GetOrderStatus(ctx, at.Creds, exchange.CancelOrderRequest{
			OrderID:  o.ExchangeOrderID,
			Symbol:   o.Symbol,
			Category: exchange.OrderCategory(o.Category),
		})
		if err != nil {
			s.logger.Warn("order-status: exchange lookup failed", "order_id", o.ID, "exchange", o.Exchange, "error", err)
			continue
		}
		if !orderChanged(o, live) {
			continue
		}
		if err := s.orders.UpdateStatusByExchangeID(*o.CredentialID, o.ExchangeOrderID,
			string(live.Status), live.FilledQty, live.AvgPrice); err != nil {
			s.logger.Error("order-status: update failed", "order_id", o.ID, "error", err)
			continue
		}
		s.logger.Info("order-status: updated", "order_id", o.ID, "from", o.Status, "to", live.Status)
	}
}

// orderChanged — чи відрізняється стан на біржі від збереженого.
func orderChanged(o models.Order, live exchange.PlacedOrder) bool {
	if live.Status == "" {
		return false
	}
	return string(live.Status) != o.Status || (live.FilledQty > 0 && live.FilledQty != o.FilledQty)
}

// IsFinalOrderStatus — ордер більше не висить на біржі.
func IsFinalOrderStatus(s exchange.OrderStatus) bool {
	return s == exchange.OrderStatusFilled || s == exchange.OrderStatusCancelled || s == exchange.OrderStatusRejected
}
