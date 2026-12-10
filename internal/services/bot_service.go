package services

import (
	"context"
	"fmt"
	"log/slog"
	"math"
	"sync"
	"time"

	"github.com/okochadmytro/tradetracker/internal/models"
	"github.com/okochadmytro/tradetracker/internal/services/exchange"
	"github.com/shopspring/decimal"
)

// BotService керує grid-ботами.
//
// Сітка: grids+1 рівнів між price_low і price_high. При старті рівні нижче
// поточної ціни отримують buy, вище — sell, а найближчий до ціни рівень
// лишається порожнім. Виконався buy на рівні L → sell на L+1; виконався sell
// на L → buy на L-1. Зустрічний ордер завжди потрапляє на порожній рівень, тож
// на одному рівні ніколи не буває двох ордерів.
//
// Прибуток рахується лише при виконанні sell, виставленого після купівлі
// ботом: (ціна продажу − entry_price) × кількість. Комісії біржі не враховано.
//
// Ордер рівня не вдалося виставити (мережа, баланс) → рівень лишається
// pending, CheckBots повторює спробу; після gridMaxAttempts рівень скасовується,
// а бот отримує попередження в error_message.
type BotService struct {
	bots      *models.BotRepository
	orders    *models.OrderRepository // ордери сітки — рядки orders з bot_id
	portfolio *models.PortfolioRepository
	enc       *EncryptionService
	exchanges map[string]exchange.Exchange
	logger    *slog.Logger

	// Розклад перевірок: бот іде на біржу раз на botCheckEvery або одразу,
	// коли потік ордерів його акаунту повідомив про зміну (Wake).
	wakeMu    sync.Mutex
	lastCheck map[int64]time.Time // bot_id → остання перевірка
	wokenAt   map[int64]time.Time // credential_id → остання подія ордера
}

const (
	gridMaxAttempts   = 5  // спроб виставити ордер рівня
	gridRetryAfterSec = 60 // пауза між спробами

	// botCheckEvery — опитування біржі без подій потоку (як і раніше, 10 с).
	// Сама задача grid-bots іде частіше (BotTickInterval), щоб підхоплювати Wake.
	botCheckEvery = 10 * time.Second
	// BotTickInterval — період задачі grid-bots у trading.
	BotTickInterval = 2 * time.Second
)

func NewBotService(
	bots *models.BotRepository,
	orders *models.OrderRepository,
	portfolio *models.PortfolioRepository,
	enc *EncryptionService,
	logger *slog.Logger,
) *BotService {
	return &BotService{
		bots:      bots,
		orders:    orders,
		portfolio: portfolio,
		enc:       enc,
		exchanges: exchange.Registry(),
		logger:    logger,
		lastCheck: map[int64]time.Time{},
		wokenAt:   map[int64]time.Time{},
	}
}

// Wake — подія ордера на акаунті: боти цього ключа перевіряться на
// найближчому такті grid-bots, не чекаючи botCheckEvery.
func (s *BotService) Wake(credentialID int64) {
	s.wakeMu.Lock()
	s.wokenAt[credentialID] = time.Now()
	s.wakeMu.Unlock()
}

// due — чи час перевіряти бота. Позначає перевірку, якщо так.
func (s *BotService) due(bot models.Bot, now time.Time) bool {
	s.wakeMu.Lock()
	defer s.wakeMu.Unlock()
	last := s.lastCheck[bot.ID]
	woken := bot.CredentialID != nil && s.wokenAt[*bot.CredentialID].After(last)
	if !woken && now.Sub(last) < botCheckEvery {
		return false
	}
	s.lastCheck[bot.ID] = now
	return true
}

// botTrader — розшифровані ключі акаунту бота і торговий адаптер його біржі.
func (s *BotService) botTrader(bot *models.Bot) (exchange.Credentials, exchange.Trader, error) {
	at, err := ResolveTrader(s.portfolio, s.enc, s.exchanges, bot.UserID, bot.CredentialID)
	return at.Creds, at.Trader, err
}

// Start запускає бота: розраховує сітку, виставляє ордери, ставить статус running.
func (s *BotService) Start(ctx context.Context, botID, userID int64, currentPrice float64) error {
	bot, err := s.bots.GetByID(botID, userID)
	if err != nil {
		return fmt.Errorf("bot not found: %w", err)
	}
	if bot.Status == "running" {
		return fmt.Errorf("bot is already running")
	}
	if bot.PriceLow >= bot.PriceHigh {
		return fmt.Errorf("price_low must be less than price_high")
	}
	if bot.Grids < 2 {
		return fmt.Errorf("grids must be at least 2")
	}

	creds, trader, err := s.botTrader(bot)
	if err != nil {
		return err
	}

	// Перезапуск після помилки: ордери попередньої сітки ще можуть висіти на біржі
	if bot.Status == "error" {
		s.cancelOpenOrders(ctx, bot, creds, trader)
	}
	if err := s.bots.CancelAllGrids(botID); err != nil {
		return fmt.Errorf("reset grid: %w", err)
	}

	levels := calcLevels(bot.PriceLow, bot.PriceHigh, bot.Grids)
	grids := initialGrids(botID, levels, currentPrice)
	if err := s.bots.CreateGrids(grids); err != nil {
		return fmt.Errorf("create grids: %w", err)
	}

	placed := 0
	for i := range grids {
		if s.placeGrid(ctx, bot, &grids[i], creds, trader) {
			placed++
		}
	}

	s.logger.Info("bot: started", "bot_id", botID, "levels", len(levels), "placed", placed)
	return s.bots.SetStatus(botID, "running", nil) // заодно очищає error_message
}

// Stop скасовує всі відкриті ордери і зупиняє бота (також бота в статусі error).
func (s *BotService) Stop(ctx context.Context, botID, userID int64) error {
	bot, err := s.bots.GetByID(botID, userID)
	if err != nil {
		return fmt.Errorf("bot not found: %w", err)
	}
	if bot.Status == "stopped" {
		return fmt.Errorf("bot is not running")
	}

	if creds, trader, err := s.botTrader(bot); err != nil {
		// Навіть без ключів — зупиняємо бота в БД
		s.logger.Warn("bot: stop without cancelling orders", "bot_id", botID, "error", err)
	} else {
		s.cancelOpenOrders(ctx, bot, creds, trader)
	}

	if err := s.bots.CancelAllGrids(botID); err != nil {
		s.logger.Error("bot: cancel grids in db failed", "bot_id", botID, "error", err)
	}
	s.logger.Info("bot: stopped", "bot_id", botID)
	return s.bots.SetStatus(botID, "stopped", nil)
}

// cancelOpenOrders скасовує на біржі ордери open-рівнів бота.
func (s *BotService) cancelOpenOrders(ctx context.Context, bot *models.Bot, creds exchange.Credentials, trader exchange.Trader) {
	openGrids, err := s.bots.ListOpenGrids(bot.ID)
	if err != nil {
		s.logger.Error("bot: list open grids failed", "bot_id", bot.ID, "error", err)
		return
	}
	for _, g := range openGrids {
		if g.ExchangeOrderID == nil {
			continue
		}
		err := trader.CancelOrder(ctx, creds, exchange.CancelOrderRequest{
			OrderID:  *g.ExchangeOrderID,
			Symbol:   bot.Symbol,
			Category: exchange.OrderCategory(bot.Category),
		})
		if err != nil {
			s.logger.Warn("bot: cancel order failed",
				"bot_id", bot.ID, "order_id", *g.ExchangeOrderID, "error", err)
			continue
		}
		syncTrackedOrder(s.orders, bot.CredentialID, *g.ExchangeOrderID, "cancelled", 0, 0)
	}
}

// CheckBots перевіряє всі запущені боти і оновлює сітку при виконанні ордерів.
// Викликати кожні 10с через scheduler.
func (s *BotService) CheckBots(ctx context.Context) {
	running, err := s.bots.ListRunning()
	if err != nil {
		s.logger.Error("bot: list running failed", "error", err)
		return
	}

	for _, bot := range running {
		select {
		case <-ctx.Done():
			return
		default:
		}
		if !s.due(bot, time.Now()) {
			continue
		}
		s.checkBot(ctx, bot)
	}
}

func (s *BotService) checkBot(ctx context.Context, bot models.Bot) {
	creds, trader, err := s.botTrader(&bot)
	if err != nil {
		if IsAccountSetupError(err) {
			// Повтор не допоможе — зупиняємо бота з поясненням
			msg := err.Error()
			s.logger.Warn("bot: disabled", "bot_id", bot.ID, "error", msg)
			if err := s.bots.SetStatus(bot.ID, "error", &msg); err != nil {
				s.logger.Error("bot: set error status failed", "bot_id", bot.ID, "error", err)
			}
			return
		}
		s.logger.Error("bot: check skipped", "bot_id", bot.ID, "error", err)
		return
	}

	levels := calcLevels(bot.PriceLow, bot.PriceHigh, bot.Grids)

	openGrids, err := s.bots.ListOpenGrids(bot.ID)
	if err != nil {
		s.logger.Error("bot: list open grids failed", "bot_id", bot.ID, "error", err)
		return
	}
	stillOpen := s.openOrderIDs(ctx, &bot, creds, trader, openGrids)
	for _, g := range openGrids {
		if g.ExchangeOrderID == nil {
			continue
		}
		if stillOpen != nil && stillOpen[*g.ExchangeOrderID] {
			continue // ордер досі в книзі — перевіряти нічого
		}
		live, err := trader.GetOrderStatus(ctx, creds, exchange.CancelOrderRequest{
			OrderID:  *g.ExchangeOrderID,
			Symbol:   bot.Symbol,
			Category: exchange.OrderCategory(bot.Category),
		})
		if err != nil {
			s.logger.Debug("bot: get order status failed",
				"bot_id", bot.ID, "order_id", *g.ExchangeOrderID, "error", err)
			continue
		}

		switch live.Status {
		case exchange.OrderStatusFilled:
			s.handleFill(ctx, &bot, g, live, levels, creds, trader)
		case exchange.OrderStatusCancelled, exchange.OrderStatusRejected:
			// Ордер скасовано поза ботом (вручну на біржі) — рівень звільняється
			s.logger.Warn("bot: grid order cancelled on exchange",
				"bot_id", bot.ID, "level", g.Level, "order_id", *g.ExchangeOrderID)
			if err := s.bots.UpdateGrid(g.ID, *g.ExchangeOrderID, "cancelled"); err != nil {
				s.logger.Error("bot: update grid failed", "grid_id", g.ID, "error", err)
			}
			syncTrackedOrder(s.orders, bot.CredentialID, *g.ExchangeOrderID, string(live.Status), live.FilledQty, live.AvgPrice)
		}
	}

	s.retryPending(ctx, &bot, creds, trader)
}

// handleFill: рівень виконано → облік прибутку і зустрічний ордер.
func (s *BotService) handleFill(ctx context.Context,
	bot *models.Bot, g models.BotGrid, live exchange.PlacedOrder,
	levels []float64, creds exchange.Credentials, trader exchange.Trader,
) {
	if err := s.bots.UpdateGrid(g.ID, *g.ExchangeOrderID, "filled"); err != nil {
		// Не оновили БД — наступна перевірка побачить той самий fill ще раз;
		// зустрічний ордер не ставимо, щоб не задвоїти його.
		s.logger.Error("bot: mark grid filled failed", "grid_id", g.ID, "error", err)
		return
	}
	syncTrackedOrder(s.orders, bot.CredentialID, *g.ExchangeOrderID, string(live.Status), live.FilledQty, live.AvgPrice)

	fillPrice, qty := live.AvgPrice, live.FilledQty
	if fillPrice <= 0 {
		fillPrice = g.Price
	}
	if qty <= 0 {
		qty = bot.QtyPerGrid
	}

	profit := gridProfit(g, fillPrice, qty)
	if profit != 0 {
		if err := s.bots.AddProfit(bot.ID, profit); err != nil {
			s.logger.Error("bot: add profit failed", "bot_id", bot.ID, "profit", profit, "error", err)
		}
	}
	s.logger.Info("bot: grid filled",
		"bot_id", bot.ID, "level", g.Level, "side", g.Side, "price", fillPrice, "profit", profit)

	counter, ok := counterGrid(bot, g, fillPrice, levels)
	if !ok {
		return // край сітки
	}
	busy, err := s.bots.HasActiveGrid(bot.ID, counter.Level)
	if err != nil {
		s.logger.Error("bot: check level failed", "bot_id", bot.ID, "level", counter.Level, "error", err)
		return
	}
	if busy {
		s.logger.Warn("bot: counter level already has an order",
			"bot_id", bot.ID, "level", counter.Level, "side", counter.Side)
		return
	}
	// Спершу рядок pending — якщо біржа відмовить, retryPending повторить спробу
	grids := []models.BotGrid{counter}
	if err := s.bots.CreateGrids(grids); err != nil {
		s.logger.Error("bot: create counter grid failed", "bot_id", bot.ID, "error", err)
		return
	}
	s.placeGrid(ctx, bot, &grids[0], creds, trader)
}

// retryPending повторює виставлення рівнів, яким не вдалося виставити ордер.
func (s *BotService) retryPending(ctx context.Context, bot *models.Bot, creds exchange.Credentials, trader exchange.Trader) {
	pending, err := s.bots.ListRetryGrids(bot.ID, gridRetryAfterSec)
	if err != nil {
		s.logger.Error("bot: list pending grids failed", "bot_id", bot.ID, "error", err)
		return
	}
	for i := range pending {
		g := &pending[i]
		if g.Attempts >= gridMaxAttempts {
			msg := fmt.Sprintf("level %d (%s @ %s) not placed after %d attempts: %s",
				g.Level, g.Side, trimPrice(g.Price), g.Attempts, deref(g.LastError))
			s.logger.Warn("bot: grid level given up", "bot_id", bot.ID, "level", g.Level, "error", msg)
			if err := s.bots.SetGridStatus(g.ID, "cancelled"); err != nil {
				s.logger.Error("bot: cancel grid failed", "grid_id", g.ID, "error", err)
			}
			if err := s.bots.SetErrorMessage(bot.ID, &msg); err != nil {
				s.logger.Error("bot: set error message failed", "bot_id", bot.ID, "error", err)
			}
			continue
		}
		s.placeGrid(ctx, bot, g, creds, trader)
	}
}

// placeGrid виставляє лімітний ордер рівня. Успіх → open; помилка → рівень
// лишається pending з лічильником спроб.
func (s *BotService) placeGrid(ctx context.Context, bot *models.Bot, g *models.BotGrid, creds exchange.Credentials, trader exchange.Trader) bool {
	result, err := placeTrackedOrder(ctx, s.orders, trader, creds, botOrderOf(bot), exchange.PlaceOrderRequest{
		Symbol:   bot.Symbol,
		Side:     exchange.OrderSide(g.Side),
		Type:     exchange.OrderTypeLimit,
		Category: exchange.OrderCategory(bot.Category),
		Quantity: bot.QtyPerGrid,
		Price:    g.Price,
	})
	if err != nil {
		s.logger.Error("bot: place grid order failed",
			"bot_id", bot.ID, "level", g.Level, "side", g.Side, "price", g.Price, "error", err)
		if err := s.bots.MarkGridAttemptFailed(g.ID, err.Error()); err != nil {
			s.logger.Error("bot: mark grid attempt failed", "grid_id", g.ID, "error", err)
		}
		return false
	}
	if err := s.bots.UpdateGrid(g.ID, result.OrderID, "open"); err != nil {
		s.logger.Error("bot: mark grid open failed",
			"grid_id", g.ID, "order_id", result.OrderID, "error", err)
	}
	g.ExchangeOrderID = &result.OrderID
	g.Status = "open"
	s.logger.Info("bot: grid order placed",
		"bot_id", bot.ID, "level", g.Level, "side", g.Side, "price", g.Price, "order_id", result.OrderID)
	return true
}

// openOrderIDs — відкриті ордери символу одним запитом (якщо біржа вміє).
// nil — список невідомий: тоді checkBot перевіряє кожен рівень окремо, як раніше.
// Запит не робимо, якщо рівнів з ордерами менше двох — економії немає.
func (s *BotService) openOrderIDs(ctx context.Context, bot *models.Bot, creds exchange.Credentials,
	trader exchange.Trader, grids []models.BotGrid) map[string]bool {
	lister, ok := trader.(exchange.OpenOrdersLister)
	if !ok {
		return nil
	}
	withOrder := 0
	for _, g := range grids {
		if g.ExchangeOrderID != nil {
			withOrder++
		}
	}
	if withOrder < 2 {
		return nil
	}
	ids, err := lister.OpenOrderIDs(ctx, creds, bot.Symbol, exchange.OrderCategory(bot.Category))
	if err != nil {
		s.logger.Debug("bot: open orders list unavailable, checking one by one",
			"bot_id", bot.ID, "error", err)
		return nil
	}
	return ids
}

// ---- чисті функції сітки ----

// calcLevels рівномірно розподіляє grids+1 цінових рівнів між low і high.
func calcLevels(low, high float64, grids int) []float64 {
	levels := make([]float64, grids+1)
	lo := decimal.NewFromFloat(low)
	step := decimal.NewFromFloat(high).Sub(lo).Div(decimal.NewFromInt(int64(grids)))
	for i := range levels {
		levels[i] = lo.Add(step.Mul(decimal.NewFromInt(int64(i)))).Round(8).InexactFloat64()
	}
	return levels
}

// initialGrids — стартова сітка: buy нижче ціни, sell вище, найближчий до
// ціни рівень порожній (туди піде перший зустрічний ордер).
func initialGrids(botID int64, levels []float64, currentPrice float64) []models.BotGrid {
	skip := nearestLevel(levels, currentPrice)
	grids := make([]models.BotGrid, 0, len(levels)-1)
	for i, price := range levels {
		if i == skip {
			continue
		}
		side := "buy"
		if price > currentPrice {
			side = "sell"
		}
		grids = append(grids, models.BotGrid{BotID: botID, Level: i, Price: price, Side: side, Status: "pending"})
	}
	return grids
}

func nearestLevel(levels []float64, price float64) int {
	best := 0
	for i, l := range levels {
		if math.Abs(l-price) < math.Abs(levels[best]-price) {
			best = i
		}
	}
	return best
}

// counterGrid — зустрічний рівень після виконання g: buy на L → sell на L+1
// (з entry_price = ціна купівлі), sell на L → buy на L-1. Рівень визначається
// за ціною, а не за збереженим level (рядки старої версії мали level
// виконаного рівня). false — край сітки.
func counterGrid(bot *models.Bot, g models.BotGrid, fillPrice float64, levels []float64) (models.BotGrid, bool) {
	level := nearestLevel(levels, g.Price)
	c := models.BotGrid{BotID: bot.ID, Status: "pending"}
	if g.Side == "buy" {
		c.Level, c.Side = level+1, "sell"
		entry := fillPrice
		c.EntryPrice = &entry
	} else {
		c.Level, c.Side = level-1, "buy"
	}
	if c.Level < 0 || c.Level >= len(levels) {
		return models.BotGrid{}, false
	}
	c.Price = levels[c.Level]
	return c, true
}

// gridProfit — реалізований прибуток виконаного рівня: лише sell, виставлений
// після купівлі ботом. buy і стартові sell (без entry_price) прибутку не дають.
func gridProfit(g models.BotGrid, fillPrice, qty float64) float64 {
	if g.Side != "sell" || g.EntryPrice == nil {
		return 0
	}
	return decimal.NewFromFloat(fillPrice).Sub(decimal.NewFromFloat(*g.EntryPrice)).
		Mul(decimal.NewFromFloat(qty)).Round(8).InexactFloat64()
}

// botOrderOf — прив'язка ордерів grid-бота в orders.
func botOrderOf(bot *models.Bot) botOrder {
	return botOrder{BotID: bot.ID, CredentialID: bot.CredentialID, MarketID: bot.MarketID}
}

func trimPrice(v float64) string { return fmt.Sprintf("%g", v) }

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}
