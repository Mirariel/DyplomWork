package services

import (
	"context"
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
type OrderStatusService struct {
	orders    *models.OrderRepository
	portfolio *models.PortfolioRepository
	enc       *EncryptionService
	exchanges map[string]exchange.Exchange
	logger    *slog.Logger
}

func NewOrderStatusService(
	orders *models.OrderRepository,
	portfolio *models.PortfolioRepository,
	enc *EncryptionService,
	logger *slog.Logger,
) *OrderStatusService {
	return &OrderStatusService{
		orders:    orders,
		portfolio: portfolio,
		enc:       enc,
		exchanges: exchange.Registry(),
		logger:    logger,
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
		trader, ok := s.exchanges[o.Exchange].(exchange.Trader)
		if !ok {
			continue
		}
		creds, err := GetAccountCreds(s.portfolio, s.enc, o.UserID, o.CredentialID)
		if err != nil {
			s.logger.Warn("order-status: credentials unavailable", "order_id", o.ID, "error", err)
			continue
		}
		live, err := trader.GetOrderStatus(creds, exchange.CancelOrderRequest{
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
