package services

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/okochadmytro/tradetracker/internal/models"
	"github.com/okochadmytro/tradetracker/internal/notify"
	"github.com/okochadmytro/tradetracker/internal/services/exchange"
)

// DCAService виконує Dollar Cost Averaging стратегію.
// CheckAndBuy — викликати кожні 5 хвилин через scheduler.
// При кожному спрацюванні: купує на amount_usd USD по ринковій ціні,
// потім планує наступну покупку через interval_hours годин.
type DCAService struct {
	dcaBots   *models.DCABotRepository
	orders    *models.OrderRepository // покупки — рядки orders з bot_id
	portfolio *models.PortfolioRepository
	price     *PriceService
	enc       *EncryptionService
	exchanges map[string]exchange.Exchange
	notifier  *notify.Notifier
	logger    *slog.Logger
}

func NewDCAService(
	dcaBots *models.DCABotRepository,
	orders *models.OrderRepository,
	portfolio *models.PortfolioRepository,
	price *PriceService,
	enc *EncryptionService,
	notifier *notify.Notifier,
	logger *slog.Logger,
) *DCAService {
	return &DCAService{
		dcaBots:   dcaBots,
		orders:    orders,
		portfolio: portfolio,
		price:     price,
		enc:       enc,
		exchanges: exchange.Registry(),
		notifier:  notifier,
		logger:    logger,
	}
}

// Start активує DCA бота і планує першу покупку — негайно або через interval.
// buyNow=true → перша покупка відразу при старті.
func (s *DCAService) Start(botID, userID int64, buyNow bool) error {
	bot, err := s.dcaBots.GetByID(botID, userID)
	if err != nil {
		return fmt.Errorf("bot not found: %w", err)
	}
	if bot.Status == "running" {
		return fmt.Errorf("bot is already running")
	}

	var nextBuyAt time.Time
	if buyNow {
		nextBuyAt = time.Now()
	} else {
		nextBuyAt = time.Now().Add(time.Duration(bot.IntervalHours) * time.Hour)
	}

	if err := s.dcaBots.ScheduleNext(botID, nextBuyAt, nil); err != nil {
		return err
	}
	return s.dcaBots.SetStatus(botID, "running", nil)
}

// Stop зупиняє DCA бота.
func (s *DCAService) Stop(botID, userID int64) error {
	bot, err := s.dcaBots.GetByID(botID, userID)
	if err != nil {
		return fmt.Errorf("bot not found: %w", err)
	}
	if bot.Status != "running" {
		return fmt.Errorf("bot is not running")
	}
	return s.dcaBots.SetStatus(botID, "stopped", nil)
}

// CheckAndBuy перевіряє всі DCA боти і виконує покупки для тих що настали.
// Викликається scheduler'ом кожні 5 хвилин.
func (s *DCAService) CheckAndBuy(ctx context.Context) {
	due, err := s.dcaBots.ListDue()
	if err != nil || len(due) == 0 {
		return
	}

	for _, bot := range due {
		select {
		case <-ctx.Done():
			return
		default:
		}
		s.executeBuy(ctx, bot)
	}
}

func (s *DCAService) executeBuy(ctx context.Context, bot models.DCABot) {
	// Отримуємо поточну ціну для розрахунку кількості
	currentPrice := s.price.LivePriceFor(bot.Exchange, bot.Symbol)
	if currentPrice <= 0 {
		s.postpone(bot, "cannot get current price for "+bot.Symbol)
		return
	}

	// Кількість = сума USD / ціна
	qty := bot.AmountUSD / currentPrice

	at, err := ResolveTrader(s.portfolio, s.enc, s.exchanges, bot.UserID, bot.CredentialID)
	if err != nil {
		if IsAccountSetupError(err) {
			s.stopWithError(bot, err.Error()) // повтор не допоможе
		} else {
			s.postpone(bot, err.Error())
		}
		return
	}

	placed, err := placeTrackedOrder(ctx, s.orders, at.Trader, at.Creds,
		botOrder{BotID: bot.ID, CredentialID: bot.CredentialID, MarketID: bot.MarketID},
		exchange.PlaceOrderRequest{
			Symbol:   bot.Symbol,
			Side:     exchange.OrderSideBuy,
			Type:     exchange.OrderTypeMarket,
			Category: exchange.OrderCategory(bot.Category),
			Quantity: qty,
			// spot: біржа купує рівно на amount_usd і сама округлює кількість
			// до кроку лоту; qty — оцінка для orders і для futures
			QuoteAmount: bot.AmountUSD,
		})
	nextBuyAt := time.Now().Add(time.Duration(bot.IntervalHours) * time.Hour)
	switch {
	case err == nil:
	case errors.Is(err, exchange.ErrOutcomeUnknown):
		// Ордер міг виконатися: повторна покупка зараз могла б стати подвійною.
		// Підтверджену пізніше покупку дорахує OrderStatusService (ConfirmBuy)
		msg := "the exchange did not confirm the last purchase, check it in Orders"
		s.logger.Warn("dca: outcome unknown", "bot_id", bot.ID, "error", err)
		if err := s.dcaBots.ScheduleNext(bot.ID, nextBuyAt, &msg); err != nil {
			s.logger.Error("dca: schedule next failed", "bot_id", bot.ID, "error", err)
		}
		s.notifier.OrderUnknown("DCA purchase", bot.Symbol, bot.Exchange)
		return
	case isTemporary(err):
		s.postpone(bot, err.Error())
		return
	default:
		s.stopWithError(bot, err.Error())
		return
	}

	actualQty := placed.FilledQty
	if actualQty == 0 {
		actualQty = qty
	}

	if err := s.dcaBots.RecordBuy(bot.ID, actualQty, bot.AmountUSD, nextBuyAt); err != nil {
		s.logger.Error("dca: record buy failed", "bot_id", bot.ID, "error", err)
	}

	s.logger.Info("dca: buy executed",
		"bot_id", bot.ID, "symbol", bot.Symbol,
		"qty", actualQty, "price", currentPrice,
		"amount_usd", bot.AmountUSD,
		"next_buy_at", nextBuyAt.Format(time.RFC3339))

	s.notifier.DCABought(bot.Symbol, bot.Exchange, actualQty, bot.AmountUSD, currentPrice)
}

// postpone — тимчасова проблема: бот працює далі, наступна спроба — у черговій
// перевірці (5 хв). Попередження видно на картці бота.
func (s *DCAService) postpone(bot models.DCABot, msg string) {
	s.logger.Warn("dca: purchase postponed", "bot_id", bot.ID, "symbol", bot.Symbol, "error", msg)
	msg = "purchase postponed, retrying: " + msg
	if err := s.dcaBots.SetErrorMessage(bot.ID, &msg); err != nil {
		s.logger.Error("dca: set error message failed", "bot_id", bot.ID, "error", err)
	}
}

// stopWithError зупиняє бота: повтор не допоможе.
func (s *DCAService) stopWithError(bot models.DCABot, msg string) {
	s.logger.Error("dca: stopped", "bot_id", bot.ID, "symbol", bot.Symbol, "error", msg)
	if err := s.dcaBots.SetStatus(bot.ID, "stopped", &msg); err != nil {
		s.logger.Error("dca: set status failed", "bot_id", bot.ID, "error", err)
	}
	s.notifier.DCABotError(bot.ID, bot.Symbol, bot.Exchange, msg)
}
