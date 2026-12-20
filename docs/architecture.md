# TradeTracker Go — Архітектура системи

## Загальний огляд

TradeTracker Go — мультибіржовий портфельний трекер з торговими ботами, smart orders та аналітикою.
Архітектура: **4 сервіси зі спільною базою даних** на Go + Fiber v2, з'єднані через HTTP reverse-proxy (api-gateway)
і NATS message bus для асинхронних подій. Frontend: React 18 + Vite + TypeScript + Tailwind.

---

> Це не мікросервіси в строгому сенсі: процеси розгортаються окремо, але ділять одну БД і пакети
> `internal/`.

## Топологія сервісів

```
┌──────────────────────────────────────────────────────────────────────────────┐
│                            Клієнт / Браузер                                  │
│                    React SPA (nginx :3000)  /  curl / Postman                │
└────────────────────────────────────┬─────────────────────────────────────────┘
                                     │ HTTP :3000
                                     ▼
                          ┌────────────────────┐
                          │   nginx (frontend) │  статичні файли + proxy
                          │   /api → :8080     │
                          │   /ws  → :8080 WS  │
                          └─────────┬──────────┘
                                    │
                                    ▼
            ┌───────────────────────────────────────────────┐
            │              api-gateway  :8080               │
            │                                               │
            │  • JWT validation + rate limiting             │
            │  • Auth handlers (register/login/me/profile)  │
            │  • WebSocket hub (broadcast loop 2 s)         │
            │  • HTTP reverse-proxy → downstream services   │
            │  • Prometheus /metrics                        │
            └────────┬──────────────┬───────────────┬───────┘
                     │              │               │
           /api/sync/*    /api/portfolio|orders    /api/analytics/*
           /api/*sync     |bots|dca|smart-orders/*
                     │              │               │
                     ▼              ▼               ▼
          ┌─────────────┐  ┌──────────────┐  ┌─────────────────┐
          │ market-data │  │   trading    │  │   analytics     │
          │   :8081     │  │    :8082     │  │     :8083       │
          │             │  │              │  │                 │
          │ • Sync APIs │  │ • Portfolio  │  │ • Summary       │
          │ • Price sched│  │ • Orders     │  │ • Coins perf.  │
          │   (30 s)    │  │ • Smart Ord. │  │ • Snapshots     │
          │ • Redis write│  │ • Grid Bots  │  │ • Arbitrage     │
          └──────┬──────┘  │ • DCA Bots   │  └─────────────────┘
                 │          │ • Schedulers │
                 │ NATS     └──────────────┘
                 │ market.prices.updated
                 └──────────────────────────────► trading (smart-order trigger)

┌──────────────┐  ┌──────────────┐  ┌─────────────────────────────────────────┐
│  MySQL :3306 │  │  Redis :6379 │  │  NATS :4222                             │
│  (shared DB) │  │ (price cache)│  │  subject: market.prices.updated         │
└──────────────┘  └──────────────┘  └─────────────────────────────────────────┘

┌──────────────────────────────────────────────────────────────────────────────┐
│  Monitoring                                                                  │
│  Prometheus :9090  (4 scrape targets)  →  Grafana :3001  (TradeTracker dash) │
└──────────────────────────────────────────────────────────────────────────────┘
```

---

## Сервіси

### api-gateway (:8080)

Єдина точка входу ззовні. Нічого не знає про бізнес-логіку — лише маршрутизує.

| Відповідальність | Деталі |
|---|---|
| JWT validation | httpOnly cookie `token` (браузер, також WS upgrade) або Bearer (скрипти); після валідації інжектить `X-Internal-User-ID` |
| Rate limiting | 10 req/min per IP для /auth/register та /auth/login |
| Auth handlers | `POST /api/auth/{register,login,logout}`, `GET /api/auth/me` |
| Profile handlers | `PATCH /api/user/profile`, `PATCH /api/user/password` |
| WebSocket | Hub + Server broadcast loop 2 s; читає ціни з Redis (записані market-data) |
| HTTP proxy | Reverse-proxy до market-data / trading / analytics з форвардингом user ID |
| Prometheus | `/metrics` endpoint |

**Proxy mapping:**

| Prefix | Upstream |
|---|---|
| `/api/sync/*` | `market-data:8081` |
| `/api/market/*` | `market-data:8081` |
| `/api/portfolio*`, `/api/positions/*`, `/api/history/*` | `trading:8082` |
| `/api/orders*`, `/api/smart-orders*`, `/api/bots*`, `/api/dca*` | `trading:8082` |
| `/api/futures*`, `/api/spot-trades*` | `trading:8082` |
| `/api/credential-groups*` | `trading:8082` |
| `/api/analytics*` | `analytics:8083` |
| `/api/ai/*` | `analytics:8083` |

---

### market-data (:8081)

Власник всього, що стосується ринкових даних і синхронізації з біржами.

| Відповідальність | Деталі |
|---|---|
| Sync endpoints | `POST /api/sync/{full,positions,history}`, `GET /api/sync/prices` |
| Price streams | `PriceStreamer`: WebSocket-тикери Binance (`!miniTicker@arr`), OKX і Bybit (підписка на символи з `markets`). REST-знімок при (пере)підключенні, оновлення щосекунди → Redis (TTL 30 с) → NATS `market.prices.updated` (не частіше 2 с). Вимикається `PRICE_STREAMS=false` |
| Price scheduler | Кожні 30 с: `UpdateAllAssets()` → `markets.current_price`; якщо потоки впали, кеш протермінується і ціни знову йдуть з REST |
| sync-live scheduler | Кожні 20 с (`SYNC_LIVE_INTERVAL`, configurable): `SyncPositions` + `SyncBalances` лише для юзерів з активним WS → publish `portfolio.synced`. 20 с = 3 виклики/хв на ключ (менше за 3.3/хв до уніфікації). |
| sync-deep scheduler | Кожні 15 хв (configurable): `SyncAllUsers()` — повний синк усіх зареєстрованих юзерів → publish `portfolio.synced` |
| NATS subscribe | `gateway.active-users` → оновлює локальний список активних user_id |
| Auth | `InternalAuth` middleware — читає `X-Internal-User-ID` (не валідує JWT) |

---

### trading (:8082)

Власник всієї торгової логіки та автоматизації.

| Відповідальність | Деталі |
|---|---|
| Portfolio | `GET /api/portfolio/{/,history,credentials}`, `POST/DELETE credentials`, коментарі, ціна активу |
| Orders | `POST/GET/DELETE /api/orders` (`client_order_id` генерується до звернення до біржі) |
| Smart Orders | `POST/GET/DELETE /api/smart-orders` |
| Credential groups | `/api/credential-groups` |
| Grid Bots | `POST/GET/Start/Stop/Delete /api/bots` |
| DCA Bots | `POST/GET/Start/Stop/Delete /api/dca` |
| Futures / spot trades | `GET /api/futures/positions`, `GET /api/spot-trades` (читання з БД) |
| Smart-order scheduler | Кожні 30 с (fallback); миттєво при NATS `market.prices.updated` |
| Grid-bot scheduler | Такт 2 с (Exclusive). Бот іде на біржу раз на 10 с або одразу після події з потоку ордерів (`BotService.Wake`). Один запит відкритих ордерів на бота (`OpenOrdersLister`), `GetOrderStatus` — лише для ордерів, що зникли з книги |
| Order streams | Кожні 30 с `OrderStreamManager.Sync`: приватний WS-потік ордерів (OKX, канал `orders`) на кожен ключ із запущеними ботами. Потік лише будить ботів; виконання обробляє тільки задача grid-bots |
| Order-status scheduler | Кожні 20 с (`order-status`): доля ордерів `unknown` за `client_order_id`, статус відкритих ручних ордерів, активація прикріплених TP/SL |
| DCA scheduler | Кожні 5 хв |
| Metrics scheduler | Кожні 30 с: кількість активних ботів і смарт-ордерів |
| NATS subscribe | `market.prices.updated` → `smartOrderService.CheckAndTrigger()` |

---

### analytics (:8083)

Аналітика по торговій історії. Пише лише знімки портфеля.

| Відповідальність | Деталі |
|---|---|
| Trade summary | `GET /api/analytics/summary?from=&to=` — winrate, profit_factor, avg_pnl, total_fees |
| Coin performance | `GET /api/analytics/coins` |
| Snapshots / chart | `GET /api/analytics/snapshots`, `POST /api/analytics/snapshot`, `GET /api/analytics/chart` (15-хв бакети) |
| Arbitrage | `GET /api/analytics/arbitrage?min_spread=0.5` |
| AI-порадник | `POST /api/ai/ask` → Claude API (`claude-opus-5-5`, effort `low`, `ANTHROPIC_API_KEY`), контекст — статистика угод користувача |
| Snapshot scheduler | Кожну хвилину + одразу при старті (`snapshots`). Єдиний планувальник знімків: trading їх не пише |

---

## NATS Message Bus

**Брокер:** NATS 2 (`:4222`). Lightweight pub/sub без персистентності.

### Топік `market.prices.updated`

```go
type PricesMsg struct {
    Prices map[string]float64 `json:"prices"`
    At     time.Time          `json:"at"`
}
```

| Роль | Дія |
|---|---|
| **Publisher** | `market-data` — після запису свіжих цін потоками (не частіше 2 с) і кожні 30 с з REST-задачі |
| **Subscriber** | `trading` — викликає `CheckAndTrigger()` для smart orders |

### Топік `gateway.active-users`

```go
type ActiveUsersMsg struct {
    UserIDs []int64   `json:"user_ids"`
    At      time.Time `json:"at"`
}
```

| Роль | Дія |
|---|---|
| **Publisher** | `api-gateway` — кожні 10 с, список user_id з активним WS |
| **Subscriber** | `market-data` — оновлює локальний реєстр для sync-live |

### Топік `portfolio.synced`

```go
type PortfolioSyncedMsg struct {
    UserID int64  `json:"user_id"`
    Kind   string `json:"kind"` // "live" or "deep"
}
```

| Роль | Дія |
|---|---|
| **Publisher** | `market-data` — після успішного sync-live або sync-deep |
| **Subscriber** | `api-gateway` — пушить `{type:"synced"}` у WS клієнта → фронтенд invalidates кеш |

**Моніторинг:** `http://localhost:8222` — NATS HTTP monitoring UI.

---

## Auth між сервісами

```
Клієнт → api-gateway:  Cookie: token=<JWT> (httpOnly)
                              ↓ validate
api-gateway → trading:  X-Internal-User-ID: 42
trading:  middleware.InternalAuth() → c.Locals("user_id", 42)
```

Downstream сервіси (market-data, trading, analytics) не мають JWT secret.
Вони довіряють хедеру `X-Internal-User-ID`, який виставляє gateway.
Це безпечно, бо downstream сервіси не доступні ззовні.

---

## Структура директорій

```
DyplomWork/
│
├── cmd/
│   ├── api-gateway/main.go     — шлюз: JWT, WS, proxy, auth handlers, NATS active-users
│   ├── market-data/main.go     — ціни, синк, планувальники prices / sync-live / sync-deep / top-symbols
│   ├── trading/main.go         — портфель, ордери, боти, NATS subscribe, планувальники ботів
│   ├── analytics/main.go       — аналітика, знімки портфеля, AI-порадник
│   ├── migrate/main.go         — CLI міграцій (up / down / version / force); up = 000001–000028 + backfill v4
│   └── migrate-data/           — backfill credential_id v4, звіт і застосування ручного розбору
│       └── testdata/legacy_seed.sql — синтетичні дані v3 для репетиції міграції
│
├── internal/                   — пакети, спільні для всіх сервісів
│   ├── config/config.go        — .env → Config (БД, JWT, NATS, URL сервісів, інтервали синку)
│   ├── database/db.go          — sqlx connect, pool max 25
│   ├── datamigrate/            — Go-backfill v3 → v4 і `_migration_manual_review`
│   ├── middleware/
│   │   ├── auth.go             — JWTAuth(), ParseToken(): cookie або Bearer; GetUserID()
│   │   └── internal.go         — InternalAuth(): X-Internal-User-ID → Locals
│   ├── nats/bus.go             — Bus (Connect / Publish / Subscribe), теми і типи повідомлень
│   │
│   ├── models/                 — структури + репозиторії
│   │   ├── types.go            — Leverage / NullLeverage ("10x" у JSON, DECIMAL у БД), MarginMode, PositionStatus, PosSide
│   │   ├── user.go             — User + UserRepository
│   │   ├── portfolio.go        — ApiCredential, BalanceView, OpenPositionView, ClosedPositionView + PortfolioRepository
│   │   ├── market.go           — Asset, Market + GetOrCreateAsset / GetOrCreateMarket
│   │   ├── trade.go            — Trade, SpotTradeView + TradeRepository
│   │   ├── order.go            — Order + OrderRepository (credential_id, client_order_id, bot_id)
│   │   ├── smart_order.go      — SmartOrder + SmartOrderRepository
│   │   ├── credential_group.go — групи ключів + учасники
│   │   ├── bot.go / dca_bot.go — grid- і DCA-боти (таблиця bots + конфіги)
│   │   ├── snapshot.go         — PortfolioSnapshot, ChartPoint + SnapshotRepository
│   │   └── *_test.go           — інтеграційні тести (потрібна MySQL)
│   │
│   ├── app/                    — спільний запуск сервісів: конфіг, логер, БД, Redis, Fiber, shutdown
│   │
│   ├── handlers/               — HTTP handlers
│   │   ├── respond.go          — fail(c, status, msg): відповідь {"error": msg}
│   │   ├── auth.go             — Register / Login / Logout / Me / UpdateProfile / ChangePassword
│   │   ├── portfolio.go        — портфель, історія, ключі, коментарі, ціна активу
│   │   ├── sync.go             — full / positions / history / prices
│   │   ├── order.go, smart_order.go, credential_group.go
│   │   ├── bot.go, dca.go      — боти (credential_id; 422, якщо ключів біржі кілька і його не передано)
│   │   ├── analytics.go        — Summary / Coins / Snapshots / Chart / Arbitrage
│   │   ├── futures.go, spot_trades.go — читання з БД
│   │   └── ai.go               — POST /api/ai/ask → Claude API
│   │
│   ├── services/
│   │   ├── creds.go            — ключі акаунта + торговий адаптер біржі (ResolveTrader, DecryptCredentials)
│   │   ├── encryption.go       — AES-256-GCM
│   │   ├── client_order_id.go  — NewClientOrderID() до звернення до біржі
│   │   ├── order_placement.go  — placeOrder: єдиний шлях ордера на біржу, пошук за client_order_id
│   │   ├── order_service.go    — ручні ордери: кількість з %, перевірка TP/SL, розміщення, скасування
│   │   ├── tracked_order.go    — ордери ботів: рядок orders → placeOrder → статус
│   │   ├── order_status_service.go — задача order-status: unknown, відкриті ордери, прикріплені TP/SL
│   │   ├── order_stream.go     — приватний потік ордерів OKX, будить grid-ботів
│   │   ├── price_stream.go     — WebSocket-потоки цін бірж
│   │   ├── token_identity.go, arbitrage.go — довідник токенів (P-066) і пошук арбітражу
│   │   ├── sync_service.go     — синк per credential_id (goroutine на ключ), імпорт архіву OKX
│   │   ├── sync_repository.go  — SQL синку: upsert, очищення лише після успішного fetch
│   │   ├── price_service.go    — ціни бірж → Redis і markets.current_price
│   │   ├── smart_order_service.go — CheckAndTrigger: SL / TP / trailing, OCO-пари, повтор після збою
│   │   ├── bot_service.go, dca_service.go — grid- і DCA-боти
│   │   ├── analytics_service.go — знімки, статистика угод, монети
│   │   ├── top_symbols_service.go — топ-20 символів за обсягом (Binance 24h, Redis 1 год)
│   │   └── exchange/           — адаптери 6 бірж (див. docs/exchange-adapters.md)
│   │       ├── interface.go    — Exchange, SpotTrader, HistoryLookback; Balance / Position / ClosedTrade / SpotTrade
│   │       ├── trader.go       — Trader: PlaceOrder / Cancel / Status; PlaceOrderRequest (ClientOrderID, QuoteAmount, ReduceOnly, MarginMode)
│   │       ├── errors.go       — ErrNetwork / ErrOutcomeUnknown / ErrOrderNotFound (P-068)
│   │       ├── leverage.go     — плече й режим маржі на біржі перед ордером
│   │       ├── margin.go       — InitialMargin(notional, leverage)
│   │       ├── helpers.go      — підписи HMAC, normalizeSymbol (зокрема суфікс -OFF OKX)
│   │       ├── registry.go, client.go, parse.go
│   │       ├── binance*.go, okx*.go, bybit*.go — читання + торгівля
│   │       ├── okx_orders_history.go — ClosedOrdersImporter (orders-history-archive)
│   │       └── gate.go / kraken.go / kucoin.go — лише читання
│   │
│   ├── cache/                  — PriceStorer: memory (TTL 30 с) або Redis
│   ├── scheduler/scheduler.go  — фонові задачі з context і метриками; Exclusive — під lock
│   ├── lock/lock.go            — lock фонових задач: Redis (SET NX + оренда) або в пам'яті (P-057)
│   ├── metrics/metrics.go      — HTTP, WS, боти, смарт-ордери, sync_exchange_errors_total
│   ├── notify/telegram.go      — Telegram Bot API (no-op без токена)
│   ├── validator/validator.go
│   └── ws/                     — hub, client (Read/WritePump), server (broadcast 2 с), handler
│
├── migrations/                 — 000001–000017 (v3), 000018–000022 (v4), 000023–000028
│   └── manual/                 — 001–003, лише вручну (див. README.md там)
│
├── frontend/
│   ├── Dockerfile              — node:20-alpine → nginx:1.27-alpine
│   ├── nginx.conf              — SPA, проксі /api /ws /health → api-gateway:8080, no-store для index.html
│   └── src/
│       ├── App.tsx             — React.lazy (10 сторінок) + route guards
│       ├── api/                — типізований API-клієнт: client (axios + JWT), auth, portfolio, sync,
│       │                         orders, bots, analytics; index.ts реекспортує все (`from '../api'`)
│       ├── ws.ts               — useWebSocket (auto-reconnect 3 с, подія synced → invalidate)
│       ├── context/AuthContext.tsx
│       ├── lib/                — format.ts (fmt$, fmtPct, fmtPrice, fmtDateTime, calcRoi, calcRR), side.ts, useAppliedFilter.ts, pagination.ts
│       ├── components/         — Layout, PositionsTable, StatsPanel, SymbolPanel, PriceChart, CoinModal,
│       │                         AccountSelect (вибір акаунта), ExchangeSelector, AiAdvisor, Pagination
│       ├── orders/             — єдина форма ордерів: types, zod-схеми, buildRequest (тіло запиту), компоненти, тести
│       └── pages/              — Login, Register, Dashboard, Portfolio, FuturesPositions, Orders,
│                                 GridBots, DCABots, Analytics, Settings
│                                 (portfolio/ — вкладки сторінки Portfolio і спільні дрібні компоненти)
│
├── monitoring/                 — prometheus.yml (4 цілі), Grafana provisioning + дашборд
├── Dockerfile                  — golang:1.26-alpine → alpine:3.20, усі бінарники в одному образі
└── docker-compose.yml          — 11 сервісів: db, redis, nats, migrate, 4 × Go, frontend, prometheus, grafana
```

---

## Шари архітектури

### 1. Transport Layer (handlers/)

Shared між усіма сервісами. Валідує вхід, витягує `userID`, викликає сервіс/репозиторій.

```go
func (h *OrderHandler) PlaceOrder(c *fiber.Ctx) error {
    userID := middleware.GetUserID(c)  // читає c.Locals("user_id") — встановлено
                                        // JWTAuth (gateway) або InternalAuth (trading)
    // ...
}
```

### 2. Service Layer (services/)

Бізнес-логіка. Незалежна від HTTP.

- **SyncService** — паралельний синк: goroutine на кожен ключ (`credential_id`) + WaitGroup
- **PriceService** — ціни через `PriceStorer` (memory або Redis)
- **SmartOrderService** — CheckAndTrigger: SL/TP/TrailingStop
- **BotService** — Grid bot: Start/Stop/CheckBots
- **DCAService** — CheckAndBuy: qty = amount_usd / live_price
- **AnalyticsService** — snapshots, winrate, profit_factor, arbitrage scanner (`arbitrage.go`: ціни з кешу, групування цін за `coin_id` / контрактом з довідника `token_identities`, P-065, P-066); **TokenIdentityService** — щодобове оновлення довідника з CoinGecko і довідників валют Gate / KuCoin (задача `token-identities`)

### 3. Exchange Adapters (services/exchange/)

Базовий інтерфейс і опціональні (перевіряються type assertion):
- **Exchange** — читання: `GetBalances`, `GetOpenPositions`, `GetClosedTrades`, `GetPrices`
- **SpotTrader** — `GetRecentTrades(startMs, endMs)` — спот-угоди; Binance, OKX, Bybit
- **Trader** — `PlaceOrder`, `CancelOrder`, `GetOrderStatus`; Binance, OKX, Bybit
- **HistoryLookback** — глибина історії при повному синку (OKX — 2 роки, решта — 90 днів)
- **ClosedOrdersImporter** — старіші закриті угоди з архіву ордерів (OKX)

```go
trader, ok := ex.(exchange.Trader)  // type assertion
if !ok {
    return c.Status(400).JSON(fiber.Map{"error": "trading not supported"})
}
```

`ClosedTrade` містить поля `NotionalUsd` (розмір позиції в USD), `Fee`, `OpenedAt`.
Для OKX SWAP: `closeTotalPos` — кількість контрактів, множиться на `ctVal` (розмір контракту) і ціну.

### 4. Repository Layer (models/)

Прямий SQL через `sqlx`. Без ORM. `INSERT IGNORE` / `ON DUPLICATE KEY UPDATE` для idempotency.

### 5. Cache Layer (cache/)

`PriceStorer` interface → swap memory↔Redis без змін у `PriceService`.

- **market-data** пише до Redis (потоки цін щосекунди, `priceService.UpdateAllAssets()` раз на 30 с)
- **api-gateway WS** читає з Redis (через `priceService.GetLivePrices()`)
- Shared Redis = ціни доступні обом без NATS для WS

---

## База даних

**Engine:** MySQL 8.0 | **БД:** `tradetracker_go` | **Pool:** max 25 з'єднань на сервіс

### Схема v4 (міграції 000018–000022)

Усі торгові дані прив'язані до **біржового акаунту** (`api_credentials.id`), а не до пари
(користувач, біржа): у користувача може бути кілька ключів однієї біржі. Інструмент — рядок
`markets` (біржа + символ + spot/futures). Звіт про міграцію — `docs/schema-v4-migration.md`.

| Таблиця | Що зберігає | Ключові обмеження |
|---|---|---|
| `users` | користувачі | `uq_users_email`, `uq_users_username` |
| `api_credentials` | зашифровані ключі одного акаунту біржі | FK `users` CASCADE; `is_active = 0` — деактивований ключ з історією |
| `credential_groups` + `credential_group_members` | групи акаунтів для масових ордерів | FK CASCADE |
| `assets` | довідник монет | `uq_assets_symbol` |
| `markets` | інструмент біржі, `current_price` — ціна **цієї біржі** | `uq_market_exchange_symbol (exchange, symbol, market_type)` |
| `balances` | спот-баланс акаунту (`free`, `locked`, `avg_buy_price`) | `uq_balance (credential_id, asset_id)`, CASCADE від ключа |
| `positions` | відкриті (`status='open'`) і закриті (`'closed'`) ф'ючерсні позиції | `uq_positions_open_side` (generated `open_dedup_key`), `uq_positions_closed (credential_id, market_id, closed_at, realized_pnl)` |
| `orders` | наміри: ручні, смарт-ордерів і ботів (`bot_id`); `client_order_id` йде на біржу | `uq_orders_client_id`, `status` ENUM `new/partial/filled/cancelled/rejected/unknown` |
| `trades` | фактичні виконання (fills); `order_id` — якщо ордер створено через застосунок | `uq_trades_import (credential_id, market_id, side, executed_at, executed_qty)` |
| `smart_orders` | SL / TP / trailing stop; `order_id` — прикріплений до ордера, `oco_group` — пара TP і SL | FK на `orders`, `positions` |
| `bots` + `grid_bot_configs` / `dca_bot_configs` + `bot_grids` | grid- і DCA-боти | FK `api_credentials` RESTRICT |
| `portfolio_snapshots` | історія вартості портфеля | — |

Історія (`orders`, `trades`, `positions`, `bots`, `smart_orders`) посилається на ключ з
`ON DELETE RESTRICT`: видалення ключа з історією деактивує його, а не стирає дані.

Пізніші міграції:

| Міграція | Що робить |
|---|---|
| 000021 | Зливає ринки делістингованих інструментів OKX (`…-OFFyyyymmdd-n`) з базовим ринком |
| 000022 | `orders.status` → ENUM (старі значення нормалізуються) |
| 000023 | `bot_grids`: `entry_price` (ціна купівлі для прибутку), `attempts` і `last_error` (повтори невдалих рівнів) |
| 000024 | `bots.deleted_at`: видалений бот зникає зі списків, ордери лишаються (P-058) |
| 000025 | `api_credentials.is_demo`: ключі Demo Trading |
| 000026 | Індекси для графіка портфеля й історії (P-063) |
| 000027 | `token_identities`: який токен стоїть за тікером біржі (P-066) |
| 000028 | `orders.status` + `unknown`; `smart_orders`: `waiting`, `oco_group`, `reduce_only`, `margin_mode`; `bot_grids.client_order_id`; ціни ордерів DECIMAL(30,14) (P-067–P-071) |

Ручні кроки (`migrations/manual/`, не застосовуються автоматично): 001 `credential_id NOT NULL`,
002 видалення legacy-таблиць v3 (`user_portfolios`, `open_positions`, `position_history`,
`spot_trades`, `futures_positions`, `transactions`, `dca_bots`), 003 `users.id` / `assets.id` → BIGINT.

### Ціни

`PriceService` бере ціни всіх бірж (кеш Redis, TTL 30 с) і пише в `markets.current_price` ціну
біржі самого ринку; якщо біржа символ не котирує — ціну за пріоритетом Binance → OKX → Bybit.
Оцінка портфеля, старт grid-бота, покупки DCA і тригери смарт-ордерів беруть ціну своєї біржі.

### Ордери ботів і fills

Grid- і DCA-боти розміщують ордери так само, як ручні та смарт-ордери: спершу рядок `orders`
(`bot_id`, `client_order_id`), потім біржа, потім статус. Усі йдуть через `services.placeOrder`. Синк спот-угод отримує від біржі id
ордера й угоди і прив'язує fill до свого рядка `orders` (`trades.order_id`) того ж акаунту.

> **`positions.notional_usd`** — ноціонал позиції за ціною входу (qty × ctVal × entryPrice).
> На фронтенді ROI = `PnL / margin × 100` — збігається з формулою OKX.

> Shared database — прагматичний підхід для дипломного проєкту.
> Повна ізоляція БД (окрема схема/інстанс на сервіс) — природний наступний крок.

---

## Конкурентність

| Компонент | Паттерн |
|---|---|
| Exchange sync | goroutine на ключ біржі + `sync.WaitGroup`; очищення застарілих рядків — лише після успішного fetch (P-041) |
| WS клієнт | 2 goroutines: ReadPump + WritePump |
| Scheduler jobs | goroutine per job, зупинка через `context.Done()`; Exclusive-задачі (боти, статуси ордерів, синк, знімки) — під lock у Redis, раз на інтервал на всі копії (P-057) |
| WS Hub | `sync.RWMutex` для реєстру клієнтів |
| Memory price cache | `sync.RWMutex` |
| Redis | `200 ms` timeout |
| Smart-order trigger | NATS subscriber + fallback 30 s ticker, один спільний lock на обидва шляхи |
| Запити до бірж | `ctx` з задачі чи HTTP-запиту; ціни — власний тайм-аут 10 с (P-060) |

---

## Паттерни

### Gateway Pattern
api-gateway — єдина публічна точка. Frontend знає тільки про `:8080`.
Downstream сервіси не мають публічних портів у production (можна прибрати `ports:` з compose).

### Internal Auth (Header Propagation)
```
JWT (external) → gateway validates → X-Internal-User-ID: 42 → downstream trusts header
```

### Pub/Sub (NATS)
Event-driven trigger: market-data → `market.prices.updated` → trading виконує smart-order check
без polling і без прямого HTTP між сервісами.

### Dependency Injection
Всі залежності через конструктор. Глобальних змінних немає.

### Graceful Shutdown
```
SIGTERM → cancel(ctx) → scheduler.Stop() → WS hub → app.ShutdownWithTimeout(5s) → db.Close()
```

### Code Splitting (Frontend)
```ts
const Dashboard = lazy(() => import('./pages/Dashboard'))  // окремий chunk 3–11 kB
```

---

## Docker Compose — порти

| Сервіс | Зовнішній порт | Призначення |
|---|---|---|
| frontend | 3000 | React SPA (nginx) |
| api-gateway | 8080 | Єдина публічна точка API + WS |
| market-data | — | 8081 лише в мережі Docker (sync endpoints) |
| trading | — | 8082 лише в мережі Docker (all trading) |
| analytics | — | 8083 лише в мережі Docker (stats) |
| db (MySQL) | 127.0.0.1:3306 | |
| redis | 127.0.0.1:6379 | |
| nats | 127.0.0.1:4222, 8222 | 4222 — клієнти; 8222 — HTTP monitoring |
| prometheus | 127.0.0.1:9090 | |
| grafana | 127.0.0.1:3001 | admin/admin |
