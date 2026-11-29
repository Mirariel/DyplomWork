package services

import (
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/jmoiron/sqlx"
	"github.com/okochadmytro/tradetracker/internal/metrics"
	"github.com/okochadmytro/tradetracker/internal/models"
	"github.com/okochadmytro/tradetracker/internal/services/exchange"
)

// SyncService — паралельна синхронізація портфелю з кількома біржами.
// Кожна біржа синкується у своїй goroutine.
type SyncService struct {
	db         *sqlx.DB
	encryption *EncryptionService
	exchanges  map[string]exchange.Exchange
	repo       *syncRepository
	tradeRepo  *models.TradeRepository
	logger     *slog.Logger

	// 429 cooldown: exchange → time when cooldown expires
	cooldownMu sync.RWMutex
	cooldownAt map[string]time.Time

	// Імпорт старої історії з ордерів (ClosedOrdersImporter) — раз на запуск
	// сервісу для кожного ключа (credential_id), а не на кожен синк.
	orderImportMu   sync.Mutex
	orderImportDone map[int64]bool
}

// cooldownDuration — скільки чекати після 429 перед наступною спробою
const cooldownDuration = 5 * time.Minute

func NewSyncService(db *sqlx.DB, enc *EncryptionService, logger *slog.Logger) *SyncService {
	return &SyncService{
		db:         db,
		encryption: enc,
		exchanges:  exchange.Registry(),
		repo:       newSyncRepository(db),
		tradeRepo:  models.NewTradeRepository(db),
		logger:     logger,
		cooldownAt: make(map[string]time.Time),

		orderImportDone: make(map[int64]bool),
	}
}

// claimOrderImport — true, якщо імпорт з ордерів для ключа ще не запускався.
func (s *SyncService) claimOrderImport(credID int64) bool {
	s.orderImportMu.Lock()
	defer s.orderImportMu.Unlock()
	if s.orderImportDone[credID] {
		return false
	}
	s.orderImportDone[credID] = true
	return true
}

// releaseOrderImport — дозволити повторну спробу на наступному синку.
func (s *SyncService) releaseOrderImport(credID int64) {
	s.orderImportMu.Lock()
	defer s.orderImportMu.Unlock()
	delete(s.orderImportDone, credID)
}

// importHistoryFromOrders дотягує закриті угоди, старші за найстарішу, що вже
// є в БД, з історії ордерів біржі (OKX: orders-history-archive ~1 рік проти
// ~7 місяців positions-history). Межа — найстаріша збережена угода, тож
// період, покритий GetClosedTrades, не дублюється. Повторні запуски
// ідемпотентні (unique key історії).
func (s *SyncService) importHistoryFromOrders(userID int64, c credWithKeys, ex exchange.Exchange, startMs int64) {
	imp, ok := ex.(exchange.ClosedOrdersImporter)
	if !ok || !s.claimOrderImport(c.cred.ID) {
		return
	}
	cutoffMs, err := s.repo.oldestClosedMs(c.cred.ID)
	if err != nil || cutoffMs == 0 {
		// ще немає жодної закритої угоди — нема від чого відштовхуватись, спробуємо пізніше
		s.releaseOrderImport(c.cred.ID)
		return
	}
	trades, err := imp.GetClosedTradesFromOrders(c.creds, startMs, cutoffMs-1)
	if err != nil {
		s.releaseOrderImport(c.cred.ID)
		s.logSyncError(err, c.cred.Exchange, "orders_history_import", userID)
		return
	}
	s.processHistory(c, trades)
	s.logger.Info("sync: history imported from orders",
		"user_id", userID, "credential_id", c.cred.ID, "exchange", c.cred.Exchange, "count", len(trades),
		"before", time.UnixMilli(cutoffMs).UTC().Format(time.RFC3339))
}

// isOnCooldown повертає true якщо біржа в стані cooldown після 429.
func (s *SyncService) isOnCooldown(exchangeName string) bool {
	s.cooldownMu.RLock()
	defer s.cooldownMu.RUnlock()
	until, ok := s.cooldownAt[strings.ToLower(exchangeName)]
	return ok && time.Now().Before(until)
}

// setCooldown встановлює cooldown для біржі.
func (s *SyncService) setCooldown(exchangeName string) {
	s.cooldownMu.Lock()
	defer s.cooldownMu.Unlock()
	s.cooldownAt[strings.ToLower(exchangeName)] = time.Now().Add(cooldownDuration)
}

// httpStatus витягує HTTP статус з помилки (або "unknown").
func httpStatus(err error) string {
	var apiErr *exchange.APIError
	if errors.As(err, &apiErr) {
		return strconv.Itoa(apiErr.StatusCode)
	}
	return "unknown"
}

// logSyncError логує помилку синхронізації зі структурованим HTTP-статусом
// і встановлює cooldown при 429.
func (s *SyncService) logSyncError(err error, exchangeName, operation string, userID int64) {
	status := httpStatus(err)
	s.logger.Error("sync: API error",
		"user_id", userID,
		"exchange", exchangeName,
		"operation", operation,
		"http_status", status,
		"error", err,
	)
	metrics.SyncExchangeErrors.WithLabelValues(exchangeName, operation, status).Inc()

	var apiErr *exchange.APIError
	if errors.As(err, &apiErr) && apiErr.StatusCode == 429 {
		s.setCooldown(exchangeName)
		s.logger.Warn("sync: 429 rate limit, exchange on cooldown",
			"exchange", exchangeName, "cooldown", cooldownDuration)
	}
}

// credWithKeys — розшифровані облікові дані одного біржового акаунту (credential_id)
type credWithKeys struct {
	cred  models.ApiCredential
	creds exchange.Credentials
}

// SyncUser — повний синк: баланси + позиції + закриті угоди + спот-трейди.
// Всі біржі синкуються паралельно, після чого перераховуємо avg_buy_price та чистимо застарілі записи.
func (s *SyncService) SyncUser(userID int64) error {
	creds, err := s.getCredentials(userID)
	if err != nil || len(creds) == 0 {
		return err
	}

	syncStart := time.Now()

	// Паралельний синк усіх бірж
	var wg sync.WaitGroup
	for _, c := range creds {
		wg.Add(1)
		go func(c credWithKeys) {
			defer wg.Done()
			start := time.Now()
			s.logger.Info("sync: starting full sync", "user_id", userID, "exchange", c.cred.Exchange)

			if err := s.syncExchangeFull(userID, c, syncStart); err != nil {
				s.logger.Error("sync: exchange error", "user_id", userID, "exchange", c.cred.Exchange, "error", err)
				errMsg := err.Error()
				s.repo.updateSyncStatus(c.cred.ID, &errMsg)
				return
			}

			s.logger.Info("sync: exchange done", "user_id", userID, "exchange", c.cred.Exchange, "duration_s", time.Since(start).Seconds())
			s.repo.updateSyncStatus(c.cred.ID, nil)
		}(c)
	}
	wg.Wait()

	s.repo.updateAverageBuyPrices(userID)

	return nil
}

// SyncAllUsers — повний синк для всіх користувачів з активними credentials.
// Використовується фоновим scheduler'ом.
func (s *SyncService) SyncAllUsers() {
	var userIDs []int64
	if err := s.db.Select(&userIDs,
		"SELECT DISTINCT user_id FROM api_credentials WHERE is_active = 1",
	); err != nil {
		s.logger.Error("sync: get users for background sync", "error", err)
		return
	}
	s.logger.Info("sync: background sync started", "users", len(userIDs))
	for _, id := range userIDs {
		if err := s.SyncUser(id); err != nil {
			s.logger.Error("sync: background user sync failed", "user_id", id, "error", err)
		}
	}
	s.logger.Info("sync: background sync finished", "users", len(userIDs))
}

// SyncPositions — лише відкриті позиції (+ 3 дні history для переносу коментарів).
func (s *SyncService) SyncPositions(userID int64) error {
	creds, err := s.getCredentials(userID)
	if err != nil || len(creds) == 0 {
		return err
	}

	syncStart := time.Now()
	now := time.Now()
	start3d := now.Add(-3 * 24 * time.Hour)

	var wg sync.WaitGroup
	for _, c := range creds {
		wg.Add(1)
		go func(c credWithKeys) {
			defer wg.Done()
			if s.isOnCooldown(c.cred.Exchange) {
				s.logger.Debug("sync: skipping (429 cooldown)", "exchange", c.cred.Exchange)
				return
			}
			ex := s.getExchange(c.cred.Exchange)
			if ex == nil {
				return
			}

			// Спочатку history щоб коментар мав куди перейти
			if trades, err := ex.GetClosedTrades(c.creds, start3d.UnixMilli(), now.UnixMilli()); err == nil {
				s.processHistory(c, trades)
			} else {
				s.logSyncError(err, c.cred.Exchange, "closed_trades", userID)
			}

			if positions, err := ex.GetOpenPositions(c.creds); err == nil {
				s.processPositions(c, positions)
				// Stale cleanup тільки після успішного отримання позицій цієї біржі
				s.repo.transferCommentsToHistory(c.cred.ID, syncStart)
				s.repo.transferMarginToHistory(c.cred.ID, syncStart)
				s.repo.deleteStalePositions(c.cred.ID, syncStart)
			} else {
				s.logSyncError(err, c.cred.Exchange, "positions", userID)
			}
		}(c)
	}
	wg.Wait()
	return nil
}

// SyncBalances — лише спот-баланси.
func (s *SyncService) SyncBalances(userID int64) error {
	creds, err := s.getCredentials(userID)
	if err != nil || len(creds) == 0 {
		return err
	}

	syncStart := time.Now()

	var wg sync.WaitGroup
	for _, c := range creds {
		wg.Add(1)
		go func(c credWithKeys) {
			defer wg.Done()
			if s.isOnCooldown(c.cred.Exchange) {
				s.logger.Debug("sync: skipping balances (429 cooldown)", "exchange", c.cred.Exchange)
				return
			}
			ex := s.getExchange(c.cred.Exchange)
			if ex == nil {
				return
			}
			if balances, err := ex.GetBalances(c.creds); err == nil {
				s.processBalances(c, balances)
				s.repo.deleteStaleBalances(c.cred.ID, syncStart)
			} else {
				s.logSyncError(err, c.cred.Exchange, "balances", userID)
			}
		}(c)
	}
	wg.Wait()
	return nil
}

// SyncRecentHistory — легкий синк закритих угод за останні N днів.
func (s *SyncService) SyncRecentHistory(userID int64, days int) error {
	creds, err := s.getCredentials(userID)
	if err != nil || len(creds) == 0 {
		return err
	}

	now := time.Now()
	startMs := now.Add(-time.Duration(days) * 24 * time.Hour).UnixMilli()
	endMs := now.UnixMilli()

	var wg sync.WaitGroup
	for _, c := range creds {
		wg.Add(1)
		go func(c credWithKeys) {
			defer wg.Done()
			ex := s.getExchange(c.cred.Exchange)
			if ex == nil {
				return
			}
			trades, err := ex.GetClosedTrades(c.creds, startMs, endMs)
			if err != nil {
				s.logSyncError(err, c.cred.Exchange, "closed_trades", userID)
				return
			}
			s.processHistory(c, trades)
		}(c)
	}
	wg.Wait()
	return nil
}

// --- internal ---
//
// Схема v4: усі process*-функції працюють з ОДНИМ акаунтом (credential_id),
// а не з парою (userID, exchange string). Біржа акаунту — c.cred.Exchange.

func (s *SyncService) syncExchangeFull(userID int64, c credWithKeys, syncStart time.Time) error {
	ex := s.getExchange(c.cred.Exchange)
	if ex == nil {
		return fmt.Errorf("unknown exchange: %s", c.cred.Exchange)
	}

	now := time.Now()
	startMs := now.Add(-90 * 24 * time.Hour).UnixMilli()
	// Закриті угоди: глибина залежить від біржі (OKX пагінує всю доступну
	// історію; решта бірж — 90 днів, як і раніше).
	historyStartMs := exchange.HistoryStartMs(ex, now)

	// Всі 4 операції послідовно в межах одного акаунту (API rate limits)
	balancesOk := false
	if balances, err := ex.GetBalances(c.creds); err == nil {
		s.processBalances(c, balances)
		s.logger.Info("sync: balances ok", "user_id", userID, "credential_id", c.cred.ID, "exchange", c.cred.Exchange, "count", len(balances))
		balancesOk = true
	} else {
		s.logSyncError(err, c.cred.Exchange, "balances", userID)
	}

	positionsOk := false
	if positions, err := ex.GetOpenPositions(c.creds); err == nil {
		s.processPositions(c, positions)
		s.logger.Info("sync: positions ok", "user_id", userID, "credential_id", c.cred.ID, "exchange", c.cred.Exchange, "count", len(positions))
		positionsOk = true
	} else {
		s.logSyncError(err, c.cred.Exchange, "positions", userID)
	}

	if trades, err := ex.GetClosedTrades(c.creds, historyStartMs, now.UnixMilli()); err == nil {
		s.processHistory(c, trades)
		s.logger.Info("sync: history ok", "user_id", userID, "credential_id", c.cred.ID, "exchange", c.cred.Exchange, "count", len(trades))
		// Старіша історія — з архіву ордерів (лише після успішного GetClosedTrades)
		s.importHistoryFromOrders(userID, c, ex, historyStartMs)
	} else {
		s.logSyncError(err, c.cred.Exchange, "closed_trades", userID)
	}

	// Spot trades (optional — only if exchange implements SpotTrader) → trades
	if st, ok := ex.(exchange.SpotTrader); ok {
		if spotTrades, err := st.GetRecentTrades(c.creds, startMs, now.UnixMilli()); err == nil {
			s.processSpotTrades(c, spotTrades)
		} else {
			s.logSyncError(err, c.cred.Exchange, "spot_trades", userID)
		}
	}

	// Stale cleanup per-акаунт: тільки для успішно отриманих даних
	if positionsOk {
		s.repo.transferCommentsToHistory(c.cred.ID, syncStart)
		s.repo.transferMarginToHistory(c.cred.ID, syncStart)
		s.repo.deleteStalePositions(c.cred.ID, syncStart)
	}
	if balancesOk {
		s.repo.deleteStaleBalances(c.cred.ID, syncStart)
	}

	return nil
}

func (s *SyncService) processBalances(c credWithKeys, balances []exchange.Balance) {
	for _, b := range balances {
		assetID, err := s.repo.getOrCreateAsset(b.Symbol)
		if err != nil {
			s.logger.Error("sync: getOrCreateAsset", "credential_id", c.cred.ID, "exchange", c.cred.Exchange, "symbol", b.Symbol, "error", err)
			continue
		}
		// spot-ринок активу на біржі акаунту — з нього береться ціна для оцінки балансу
		if _, err := s.repo.getOrCreateMarket(c.cred.Exchange, b.Symbol, "spot"); err != nil {
			s.logger.Error("sync: getOrCreateMarket", "credential_id", c.cred.ID, "exchange", c.cred.Exchange, "symbol", b.Symbol, "error", err)
		}
		if err := s.repo.upsertBalance(c.cred.ID, assetID, b.Quantity); err != nil {
			s.logger.Error("sync: upsertBalance", "credential_id", c.cred.ID, "exchange", c.cred.Exchange, "symbol", b.Symbol, "error", err)
		}
	}
}

func (s *SyncService) processPositions(c credWithKeys, positions []exchange.Position) {
	s.logger.Info("sync: processing positions", "count", len(positions), "credential_id", c.cred.ID, "exchange", c.cred.Exchange)
	for _, p := range positions {
		// Нормалізуємо side до допустимих значень ENUM
		side := strings.ToUpper(p.Side)
		if side != "LONG" && side != "SHORT" {
			side = "LONG"
		}

		marketID, err := s.repo.getOrCreateMarket(c.cred.Exchange, p.Symbol, "futures")
		if err != nil {
			s.logger.Error("sync: getOrCreateMarket", "credential_id", c.cred.ID, "exchange", c.cred.Exchange, "symbol", p.Symbol, "error", err)
			continue
		}

		margin := exchange.InitialMargin(p.NotionalEntryUsd, p.Leverage)

		row := positionRow{
			CredentialID:  c.cred.ID,
			MarketID:      marketID,
			Side:          side,
			MarginMode:    models.NormalizeMarginMode(p.MarginType),
			EntryPrice:    p.EntryPrice,
			MarkPrice:     p.MarkPrice,
			Quantity:      p.Quantity,
			UnrealizedPnl: p.PnL,
			Leverage:      models.Leverage(p.Leverage),
			Margin:        margin,
			NotionalUsd:   p.NotionalEntryUsd,
		}
		if err := s.repo.upsertPosition(row); err != nil {
			s.logger.Error("sync: upsertPosition", "credential_id", c.cred.ID, "exchange", c.cred.Exchange, "symbol", p.Symbol, "error", err)
		}
	}
}

func (s *SyncService) processHistory(c credWithKeys, trades []exchange.ClosedTrade) {
	inserted := 0
	for _, t := range trades {
		closedAt := time.UnixMilli(t.ClosedAt).UTC().Format("2006-01-02 15:04:05")

		var openedAt *string
		if t.OpenedAt > 0 {
			s := time.UnixMilli(t.OpenedAt).UTC().Format("2006-01-02 15:04:05")
			openedAt = &s
		}

		marketID, err := s.repo.getOrCreateMarket(c.cred.Exchange, t.Symbol, "futures")
		if err != nil {
			s.logger.Error("sync: getOrCreateMarket", "credential_id", c.cred.ID, "exchange", c.cred.Exchange, "symbol", t.Symbol, "error", err)
			continue
		}

		// lev=0 — OKX повернув порожньо/0: зберігаємо 0, UI покаже "—"
		// (у JSON це "0x", як і раніше)
		maxSize := t.NotionalUsd
		if maxSize == 0 {
			maxSize = t.Quantity * t.EntryPrice
		}

		notionalEntry := t.NotionalEntryUsd
		if notionalEntry == 0 {
			notionalEntry = t.Quantity * t.EntryPrice // fallback for non-OKX
		}
		margin := exchange.InitialMargin(notionalEntry, t.Leverage)

		row := historyRow{
			CredentialID: c.cred.ID,
			MarketID:     marketID,
			Symbol:       t.Symbol,
			Side:         t.Side,
			Leverage:     models.Leverage(t.Leverage),
			MarginMode:   models.NormalizeMarginMode(t.MarginMode),
			EntryPrice:   t.EntryPrice,
			ExitPrice:    t.ClosePrice,
			Quantity:     t.Quantity,
			RealizedPnl:  t.PnL,
			Fee:          t.Fee,
			MaxSize:      maxSize,
			Margin:       margin,
			OpenedAt:     openedAt,
			ClosedAt:     closedAt,
		}
		if err := s.repo.insertHistory(row); err == nil {
			inserted++
		}
	}
	s.logger.Info("sync: history inserted", "credential_id", c.cred.ID, "exchange", c.cred.Exchange, "inserted", inserted, "total", len(trades))
}

// processSpotTrades — імпорт спот-угод біржі в єдину таблицю trades
// (order_id = NULL). Окремої таблиці/шляху spot_trades більше немає.
func (s *SyncService) processSpotTrades(c credWithKeys, trades []exchange.SpotTrade) {
	inserted := 0
	for _, t := range trades {
		marketID, err := s.repo.getOrCreateMarket(c.cred.Exchange, t.Symbol, "spot")
		if err != nil {
			s.logger.Error("sync: getOrCreateMarket", "credential_id", c.cred.ID, "symbol", t.Symbol, "error", err)
			continue
		}
		ok, err := s.tradeRepo.InsertImported(&models.Trade{
			CredentialID:    c.cred.ID,
			MarketID:        marketID,
			Side:            t.Side,
			ExecutionPrice:  t.Price,
			ExecutedQty:     t.Quantity,
			Fee:             t.Fee,
			FeeAsset:        t.FeeAsset,
			ExecutedAt:      time.UnixMilli(t.TradedAt).UTC(),
			ExchangeTradeID: nonEmpty(t.ExchangeTradeID),
		}, t.ExchangeOrderID)
		if err == nil && ok {
			inserted++
		}
	}
	s.logger.Info("sync: spot trades upserted", "credential_id", c.cred.ID, "exchange", c.cred.Exchange, "inserted", inserted, "total", len(trades))
}

func (s *SyncService) getCredentials(userID int64) ([]credWithKeys, error) {
	var raw []models.ApiCredential
	err := s.db.Select(&raw,
		"SELECT "+models.CredentialColumns+" FROM api_credentials WHERE user_id = ? AND is_active = 1",
		userID)
	if err != nil {
		return nil, err
	}

	result := make([]credWithKeys, 0, len(raw))
	for _, c := range raw {
		apiKey, err := s.encryption.Decrypt(c.ApiKeyEncrypted)
		if err != nil {
			s.logger.Error("sync: decrypt apiKey", "credential_id", c.ID, "exchange", c.Exchange, "error", err)
			continue
		}
		apiSecret, err := s.encryption.Decrypt(c.ApiSecretEncrypted)
		if err != nil {
			s.logger.Error("sync: decrypt apiSecret", "credential_id", c.ID, "exchange", c.Exchange, "error", err)
			continue
		}
		passphrase := ""
		if c.PassphraseEncrypted != nil {
			passphrase, _ = s.encryption.Decrypt(*c.PassphraseEncrypted)
		}

		result = append(result, credWithKeys{
			cred: c,
			creds: exchange.Credentials{
				APIKey:     apiKey,
				APISecret:  apiSecret,
				Passphrase: passphrase,
			},
		})
	}
	return result, nil
}

func (s *SyncService) getExchange(name string) exchange.Exchange {
	ex, ok := s.exchanges[strings.ToLower(name)]
	if !ok {
		s.logger.Warn("sync: unknown exchange", "exchange", name)
		return nil
	}
	return ex
}

// nonEmpty — nil для порожнього (або нульового) id біржі.
func nonEmpty(s string) *string {
	if s == "" || s == "0" {
		return nil
	}
	return &s
}
