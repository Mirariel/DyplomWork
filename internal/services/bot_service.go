package services

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"sort"
	"sync"
	"time"

	"github.com/okochadmytro/tradetracker/internal/models"
	"github.com/okochadmytro/tradetracker/internal/notify"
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
// Біржа відхилила ордер рівня (баланс, мінімум) → рівень лишається pending,
// CheckBots повторює спробу; після gridMaxAttempts рівень скасовується, а бот
// отримує попередження в error_message. Біржа недоступна — спроби не рахуються.
// Немає відповіді на розміщення — бот спершу шукає ордер за client_order_id рівня.
//
// Stop позначає рівень скасованим лише після підтвердження біржі. Решту ордерів
// зупиненого бота CheckBots скасовує у фоні.
type BotService struct {
	bots      *models.BotRepository
	orders    *models.OrderRepository // ордери сітки — рядки orders з bot_id
	portfolio *models.PortfolioRepository
	enc       *EncryptionService
	exchanges map[string]exchange.Exchange
	notifier  *notify.Notifier // nil — без сповіщень
	logger    *slog.Logger

	// opMu — Start, Stop і перевірка не працюють одночасно: інакше перевірка
	// виставила б зустрічний ордер уже після того, як Stop скасував сітку.
	opMu sync.Mutex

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

// WithNotifier вмикає сповіщення про зупинку бота через помилку.
func (s *BotService) WithNotifier(n *notify.Notifier) *BotService {
	s.notifier = n
	return s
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
	s.opMu.Lock()
	defer s.opMu.Unlock()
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

	// Ордери попередньої сітки ще можуть висіти на біржі (бот був у error або
	// Stop не зміг їх скасувати) — нова сітка лише після них
	left, err := s.cancelLiveOrders(ctx, bot, creds, trader)
	if err != nil {
		return err
	}
	if left > 0 {
		return fmt.Errorf("%d order(s) of the previous grid are still open on %s, try again in a minute", left, bot.Exchange)
	}
	if err := s.bots.CancelUnplacedGrids(botID); err != nil {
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
// left — скільки ордерів біржа ще не скасувала: їх повторює CheckBots.
func (s *BotService) Stop(ctx context.Context, botID, userID int64) (left int, err error) {
	s.opMu.Lock()
	defer s.opMu.Unlock()
	bot, err := s.bots.GetByID(botID, userID)
	if err != nil {
		return 0, fmt.Errorf("bot not found: %w", err)
	}
	if bot.Status == "stopped" {
		return 0, fmt.Errorf("bot is not running")
	}

	var msg *string
	left, msg = s.clearGrid(ctx, bot)
	if err := s.bots.CancelUnplacedGrids(botID); err != nil {
		s.logger.Error("bot: cancel grids in db failed", "bot_id", botID, "error", err)
	}
	s.logger.Info("bot: stopped", "bot_id", botID, "orders_left", left)
	return left, s.bots.SetStatus(botID, "stopped", msg)
}

// clearGrid скасовує ордери бота на біржі. Повертає, скільки лишилось, і
// пояснення для користувача (nil — усе скасовано).
func (s *BotService) clearGrid(ctx context.Context, bot *models.Bot) (int, *string) {
	live, err := s.bots.ListLiveGrids(bot.ID)
	if err != nil {
		s.logger.Error("bot: list live grids failed", "bot_id", bot.ID, "error", err)
		return 0, strRef("could not check the bot's orders, check them on the exchange")
	}
	if len(live) == 0 {
		return 0, nil
	}

	creds, trader, err := s.botTrader(bot)
	if IsAccountSetupError(err) {
		// Ключа більше немає — біржу не спитати. Ордери могли лишитися живими.
		s.logger.Warn("bot: cannot cancel orders", "bot_id", bot.ID, "error", err)
		if err := s.bots.CancelAllGrids(bot.ID); err != nil {
			s.logger.Error("bot: cancel grids in db failed", "bot_id", bot.ID, "error", err)
		}
		return 0, strRef(fmt.Sprintf("%v: up to %d order(s) may still be open, cancel them on %s", err, len(live), bot.Exchange))
	}
	left := len(live)
	if err == nil {
		left, err = s.cancelLiveOrders(ctx, bot, creds, trader)
	}
	if err != nil {
		s.logger.Error("bot: cancel orders failed", "bot_id", bot.ID, "error", err)
	}
	if left == 0 && err == nil {
		return 0, nil
	}
	return left, strRef(fmt.Sprintf("%d order(s) are not cancelled on %s yet, retrying", left, bot.Exchange))
}

// cancelLiveOrders скасовує на біржі ордери рівнів бота. Рівень стає cancelled
// (або filled, якщо ордер устиг виконатися) лише тоді, коли це підтвердила біржа.
// Повертає кількість непідтверджених.
func (s *BotService) cancelLiveOrders(ctx context.Context, bot *models.Bot, creds exchange.Credentials, trader exchange.Trader) (int, error) {
	live, err := s.bots.ListLiveGrids(bot.ID)
	if err != nil {
		return 0, fmt.Errorf("list live grids: %w", err)
	}
	left := 0
	for _, g := range live {
		if g.ExchangeOrderID == nil && !s.adoptUnanswered(ctx, bot, &g, creds, trader) {
			left++
			continue
		}
		if g.ExchangeOrderID == nil {
			continue // ордер до біржі не дійшов
		}
		if !s.cancelGridOrder(ctx, bot, g, creds, trader) {
			left++
		}
	}
	return left, nil
}

// adoptUnanswered з'ясовує долю спроби без відповіді біржі. true — ясно: або
// ордер знайдено (g.ExchangeOrderID заповнено), або його точно немає.
func (s *BotService) adoptUnanswered(ctx context.Context, bot *models.Bot, g *models.BotGrid, creds exchange.Credentials, trader exchange.Trader) bool {
	o, err := trader.GetOrderStatus(ctx, creds, exchange.CancelOrderRequest{
		Symbol: bot.Symbol, Category: exchange.OrderCategory(bot.Category), ClientOrderID: *g.ClientOrderID,
	})
	if err == nil && o.OrderID != "" {
		if err := s.bots.UpdateGrid(g.ID, o.OrderID, "open"); err != nil {
			s.logger.Error("bot: mark grid open failed", "grid_id", g.ID, "error", err)
			return false
		}
		if s.orders != nil && bot.CredentialID != nil {
			if err := s.orders.ResolveByClientID(*bot.CredentialID, *g.ClientOrderID, o.OrderID, string(o.Status), o.FilledQty, o.AvgPrice); err != nil {
				s.logger.Warn("bot: resolve order failed", "bot_id", bot.ID, "order_id", o.OrderID, "error", err)
			}
		}
		g.ExchangeOrderID, g.Status = &o.OrderID, "open"
		s.logger.Info("bot: unanswered order found", "bot_id", bot.ID, "level", g.Level, "order_id", o.OrderID)
		return true
	}
	if !errors.Is(err, exchange.ErrOrderNotFound) {
		s.logger.Warn("bot: unanswered order lookup failed", "bot_id", bot.ID, "level", g.Level, "error", err)
		return false
	}
	// Біржа такого не знає. Віримо, лише коли запит уже точно не в дорозі
	cleared, err := s.bots.ClearLostAttempt(g.ID, unresolvedGraceSec)
	if err != nil {
		s.logger.Error("bot: clear lost attempt failed", "grid_id", g.ID, "error", err)
	}
	if cleared {
		g.ClientOrderID = nil
	}
	return cleared
}

// cancelGridOrder скасовує ордер рівня й записує, що з ним сталося насправді.
func (s *BotService) cancelGridOrder(ctx context.Context, bot *models.Bot, g models.BotGrid, creds exchange.Credentials, trader exchange.Trader) bool {
	req := exchange.CancelOrderRequest{
		OrderID:  *g.ExchangeOrderID,
		Symbol:   bot.Symbol,
		Category: exchange.OrderCategory(bot.Category),
	}
	cancelErr := trader.CancelOrder(ctx, creds, req)
	if cancelErr == nil && (g.Side != "sell" || g.EntryPrice == nil) {
		// Скасовано, прибутку такий рівень не дає — зайвий запит не потрібен
		return s.closeGrid(bot, g, exchange.PlacedOrder{Status: exchange.OrderStatusCancelled})
	}

	// Не скасувалося — ордер міг виконатися після останньої перевірки
	live, err := trader.GetOrderStatus(ctx, creds, req)
	switch {
	case err == nil && IsFinalOrderStatus(live.Status):
		return s.closeGrid(bot, g, live)
	case cancelErr == nil || errors.Is(err, exchange.ErrOrderNotFound):
		live.Status = exchange.OrderStatusCancelled
		return s.closeGrid(bot, g, live)
	}
	s.logger.Warn("bot: cancel order failed",
		"bot_id", bot.ID, "order_id", *g.ExchangeOrderID, "error", cancelErr)
	return false
}

// closeGrid закриває рівень без зустрічного ордера: filled або cancelled, з
// прибутком від (частково) виконаного продажу.
func (s *BotService) closeGrid(bot *models.Bot, g models.BotGrid, live exchange.PlacedOrder) bool {
	price, qty := fillOf(bot, g, live)
	var err error
	if live.Status == exchange.OrderStatusFilled {
		err = s.bots.FillGrid(g, gridProfit(g, price, qty), nil)
	} else {
		err = s.bots.UpdateGrid(g.ID, *g.ExchangeOrderID, "cancelled")
		if profit := gridProfit(g, price, live.FilledQty); err == nil && profit != 0 {
			err = s.bots.AddProfit(bot.ID, profit)
		}
	}
	if err != nil {
		s.logger.Error("bot: close grid failed", "grid_id", g.ID, "error", err)
		return false
	}
	syncTrackedOrder(s.orders, bot.CredentialID, *g.ExchangeOrderID, string(live.Status), live.FilledQty, live.AvgPrice)
	return true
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
		s.locked(bot, "running", func(b models.Bot) { s.checkBot(ctx, b) })
	}

	// Ордери зупинених ботів, які біржа ще не скасувала
	stopped, err := s.bots.ListStoppedWithOrders()
	if err != nil {
		s.logger.Error("bot: list stopped failed", "error", err)
		return
	}
	for _, bot := range stopped {
		if ctx.Err() != nil {
			return
		}
		if !s.due(bot, time.Now()) {
			continue
		}
		s.locked(bot, "stopped", func(b models.Bot) {
			_, msg := s.clearGrid(ctx, &b)
			if err := s.bots.CancelUnplacedGrids(b.ID); err != nil {
				s.logger.Error("bot: cancel grids in db failed", "bot_id", b.ID, "error", err)
			}
			if err := s.bots.SetErrorMessage(b.ID, msg); err != nil {
				s.logger.Error("bot: set error message failed", "bot_id", b.ID, "error", err)
			}
		})
	}
}

// locked виконує fn під opMu, якщо бот досі в статусі status: список ботів
// прочитано раніше, і користувач міг устигнути його зупинити чи запустити.
func (s *BotService) locked(bot models.Bot, status string, fn func(models.Bot)) {
	s.opMu.Lock()
	defer s.opMu.Unlock()
	cur, err := s.bots.GetByID(bot.ID, bot.UserID)
	if err != nil || cur.Status != status {
		return
	}
	fn(*cur)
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
			s.notifier.GridBotError(bot.ID, bot.Symbol, bot.Exchange, msg)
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
	var fills []gridFill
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
			fills = append(fills, gridFill{grid: g, live: live})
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

	sortFills(fills)
	for _, f := range fills {
		s.handleFill(ctx, &bot, f.grid, f.live, levels, creds, trader)
	}
	s.retryPending(ctx, &bot, creds, trader)
}

// gridFill — рівень, ордер якого виконано.
type gridFill struct {
	grid models.BotGrid
	live exchange.PlacedOrder
}

// sortFills — порядок обробки, за якого зустрічний рівень уже вільний: купівлі від
// верхньої до нижньої (sell іде на рівень вище), продажі від нижнього до верхнього.
func sortFills(fills []gridFill) {
	sort.SliceStable(fills, func(i, j int) bool {
		a, b := fills[i].grid, fills[j].grid
		if a.Side != b.Side {
			return a.Side == "buy"
		}
		if a.Side == "buy" {
			return a.Price > b.Price
		}
		return a.Price < b.Price
	})
}

// handleFill: рівень виконано → облік прибутку і зустрічний ордер.
func (s *BotService) handleFill(ctx context.Context,
	bot *models.Bot, g models.BotGrid, live exchange.PlacedOrder,
	levels []float64, creds exchange.Credentials, trader exchange.Trader,
) {
	fillPrice, qty := fillOf(bot, g, live)

	var next *models.BotGrid
	if counter, ok := counterGrid(bot, g, fillPrice, levels); ok { // false — край сітки
		busy, err := s.bots.HasActiveGrid(bot.ID, counter.Level, g.ID)
		if err != nil {
			s.logger.Error("bot: check level failed", "bot_id", bot.ID, "level", counter.Level, "error", err)
			return
		}
		if busy {
			// Ціна пройшла в обидва боки між перевірками. Рівень лишається open:
			// наступні перевірки обробять виконання, щойно сусідній звільниться.
			s.logger.Debug("bot: counter level is busy, fill postponed",
				"bot_id", bot.ID, "level", g.Level, "counter_level", counter.Level)
			return
		}
		next = &counter
	}

	profit := gridProfit(g, fillPrice, qty)
	if err := s.bots.FillGrid(g, profit, next); err != nil {
		// Нічого не записано — наступна перевірка побачить той самий fill ще раз
		s.logger.Error("bot: save fill failed", "grid_id", g.ID, "error", err)
		return
	}
	syncTrackedOrder(s.orders, bot.CredentialID, *g.ExchangeOrderID, string(live.Status), live.FilledQty, live.AvgPrice)
	s.logger.Info("bot: grid filled",
		"bot_id", bot.ID, "level", g.Level, "side", g.Side, "price", fillPrice, "profit", profit)

	if next != nil {
		s.placeGrid(ctx, bot, next, creds, trader) // не вдалося — retryPending повторить
	}
}

// fillOf — ціна й кількість виконання; якщо біржа їх не віддала — з рівня.
func fillOf(bot *models.Bot, g models.BotGrid, live exchange.PlacedOrder) (price, qty float64) {
	price, qty = live.AvgPrice, live.FilledQty
	if price <= 0 {
		price = g.Price
	}
	if qty <= 0 {
		qty = bot.QtyPerGrid
	}
	return price, qty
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
			s.notifier.GridLevelGivenUp(bot.ID, bot.Symbol, bot.Exchange, msg)
			continue
		}
		if g.ClientOrderID != nil {
			if !s.adoptUnanswered(ctx, bot, g, creds, trader) {
				if err := s.bots.DelayGrid(g.ID, deref(g.LastError), true); err != nil {
					s.logger.Error("bot: delay grid failed", "grid_id", g.ID, "error", err)
				}
				continue
			}
			if g.ExchangeOrderID != nil {
				continue // попередня спроба таки дійшла до біржі
			}
		}
		s.placeGrid(ctx, bot, g, creds, trader)
	}
}

// placeGrid виставляє лімітний ордер рівня. Успіх → open; відмова біржі → рівень
// лишається pending з лічильником спроб; біржа недоступна → pending без спроби.
func (s *BotService) placeGrid(ctx context.Context, bot *models.Bot, g *models.BotGrid, creds exchange.Credentials, trader exchange.Trader) bool {
	// id спроби — у рівні ДО запиту: після обриву чи перезапуску бот знайде ордер
	clientOrderID := NewClientOrderID()
	if err := s.bots.SetGridClientID(g.ID, clientOrderID); err != nil {
		s.logger.Error("bot: save client order id failed", "grid_id", g.ID, "error", err)
		return false
	}
	result, err := placeTrackedOrder(ctx, s.orders, trader, creds, botOrderOf(bot), exchange.PlaceOrderRequest{
		Symbol:   bot.Symbol,
		Side:     exchange.OrderSide(g.Side),
		Type:     exchange.OrderTypeLimit,
		Category: exchange.OrderCategory(bot.Category),
		Quantity: bot.QtyPerGrid,
		Price:    g.Price,

		ClientOrderID: clientOrderID,
	})
	if err != nil {
		s.logger.Error("bot: place grid order failed",
			"bot_id", bot.ID, "level", g.Level, "side", g.Side, "price", g.Price, "error", err)
		var mark error
		if isTemporary(err) {
			mark = s.bots.DelayGrid(g.ID, err.Error(), errors.Is(err, exchange.ErrOutcomeUnknown))
		} else {
			mark = s.bots.MarkGridAttemptFailed(g.ID, err.Error())
		}
		if err := mark; err != nil {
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

func strRef(s string) *string { return &s }

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}
