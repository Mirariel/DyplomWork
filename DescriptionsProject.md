# TradeTracker — стан проєкту

Жива документація проєкту: що зроблено, як влаштовано, що далі.
Оновлювати після кожної значимої зміни архітектури або завершення етапу.

| Документ | Зміст |
|---|---|
| [docs/getting-started.md](docs/getting-started.md) | Запуск (Docker / локально), тести, міграції |
| [docs/architecture.md](docs/architecture.md) | Сервіси, NATS, структура коду, база даних |
| [docs/api-reference.md](docs/api-reference.md) | HTTP- і WebSocket-ендпоінти |
| [docs/trading-guide.md](docs/trading-guide.md) | Ключі бірж, ордери, smart orders, боти |
| [docs/exchange-adapters.md](docs/exchange-adapters.md) | Інтеграція кожної біржі |
| [docs/schema-v4-migration.md](docs/schema-v4-migration.md) | Перехід на схему БД v4 |
| [PROBLEMS.md](PROBLEMS.md) | Проблеми, з якими стикались, і уроки |

---

## Контекст і ціль

**Що це:** мультибіржовий криптовалютний портфельний трекер з торговими ботами, smart orders та
аналітикою (рівня Bitsgap). Переписування PHP-прототипу курсової роботи на Go.

**Чому Go:** багато паралельних запитів до бірж і сотні WebSocket-з'єднань. Goroutines, канали й
перевірки компілятора без накладних витрат JVM/Node.

**PHP-прототип** (`kursova/`) живе окремо й слугує лише референсом логіки. Дані з нього не
переносяться.

---

## Поточний стан

Етапи 0–24 завершено. Проєкт повністю працює в Docker Compose.

| Етап | Зміст |
|---|---|
| 0–2 | Основа: Go-модуль, конфіг, sqlx, міграції, JWT, rate limiting, кеш цін, планувальник, 6 бірж (читання) |
| 3–4 | Торгівля (Binance, OKX, Bybit), smart orders (SL / TP / trailing), grid-бот |
| 5–6 | Аналітика (знімки портфеля, winrate, profit factor, монети), DCA-бот, арбітражний сканер, unit-тести |
| 7–10 | Frontend (React + Vite), Prometheus, Telegram-сповіщення, рефакторинг і code splitting |
| 11–14 | Інтеграційні тести репозиторіїв, Docker Compose, Grafana, сторінка налаштувань профілю |
| 15 | Мікросервіси: api-gateway / market-data / trading / analytics + NATS |
| 16 | Ф'ючерсні позиції, спот-угоди, AI-порадник, оновлені Portfolio і Dashboard, якість історії (плече, маржа, ctVal) |
| 17 | Єдина сторінка ордерів (8 типів, групи ключів), автосинк (live + deep), маржа в історії |
| 18 | Спільні компоненти (`PositionsTable`, `StatsPanel`), формула ROI, UX |
| 19 | **Схема БД v4**: дані прив'язані до біржового акаунта (`credential_id`), таблиці `markets` / `balances` / `positions` / `trades`, Go-backfill з ручним розбором, `client_order_id` (міграції 000018–000020) |
| 20 | Виправлення багів v3 (P-048), ціни по біржах, fills ↔ orders, ордери ботів в `orders`, `orders.status` ENUM, делістинговані символи OKX (000021–000022), DCA на суму в USDT |
| 21 | Повна історія OKX (пагінація + архів ордерів), перехід на сторінку історії за номером, виправлення форми ордера і смарт-ордерів |
| 22 | Знахідки аудиту: один планувальник знімків (analytics), AI-порадник на `claude-opus-5-5`, помилки БД більше не ігноруються (AI-контекст, метрики trading), видалено моноліт `cmd/server`, `gofmt` |
| 23 | Відкриті ордери лише ті, що живі на біржі (планувальник `order-status`), догрузка історії свічок на графіку, округлення ордерів до кроку лоту і тіку + розмір OKX SWAP у контрактах (P-053), виправлений grid-бот (P-054, міграція 000023), `ResolveTrader` / `DecryptCredentials` (P-055), перевірка `JWT_SECRET` (P-056), рефакторинг: `fail()`, `internal/app`, `frontend/src/api/`, `pages/portfolio/` |
| 24 | Видалення ботів (`deleted_at`, P-058, міграція 000024), lock фонових задач у Redis (P-057), `context` у викликах бірж (P-060), JWT лише в httpOnly cookie (P-059), ключі Demo Trading для Binance / OKX / Bybit (міграція 000025) |
| 25 | Продуктивність і точність: індекси під графік портфеля й історію (P-063, міграція 000026), точна десяткова арифметика ордерів і сітки (`shopspring/decimal`, P-061), один запит відкритих ордерів на grid-бота замість запиту на кожен рівень, WebSocket-потоки цін Binance / OKX / Bybit (P-062), приватний потік ордерів OKX, що будить grid-ботів |
| 26 | Ціни дешевих монет без округлення до $0.00 (`fmtUsdPrice` / `priceInput` / `fmtQty`, точність шкали свічок, ціни в тілі TWAP-ордера OKX і в межах сітки, P-064); арбітраж відсіює різні токени з однаковим тікером (групування цін, `excluded` / `mismatch`), спот Bybit має пріоритет над linear, analytics читає ціни з Redis (P-065) |
| 27 | Арбітраж за ідентичністю токена: довідник `token_identities` (міграція 000027) з CoinGecko і довідників валют Gate / KuCoin, щодобова задача `token-identities` в analytics; однакові тікери різних токенів порівнюються окремо (`coin_id`, `coin_name`, `verified`, `other_tokens`), спільний контракт об'єднує групи (P-066) |
| 28 | Безпека ордерів (міграція 000028): внутрішні порти закрито, групи перевіряють власника (P-067); статус `unknown` і пошук за `client_order_id` (P-068); TP/SL з OCO, Attach TP/SL, Reduce Only, плече й режим маржі на біржі, форма без неробочих типів (P-069); grid-бот не губить рівнів і ордерів (P-070); захисні ордери й боти сповіщають про помилки (P-071) |

Етапи 19–21 злито в `master` 28.11.2026 (merge-коміти, по одному на гілку). Етапи 23–24 злито в
`master` 05–06.12.2026, етапи 25–27 — 10.12.2026, етап 28 — 20.12.2026; `master` і локальна гілка `local/v4-with-okx-fix` зараз однакові.

**Сервіси (Docker Compose):**

| Сервіс | URL | Призначення |
|---|---|---|
| frontend (React / nginx) | http://localhost:3000 | SPA |
| api-gateway | http://localhost:8080 | JWT, WebSocket, reverse-proxy |
| market-data | лише в мережі Docker (:8081) | ціни, синк з біржами |
| trading | лише в мережі Docker (:8082) | портфель, ордери, боти |
| analytics | лише в мережі Docker (:8083) | статистика, AI-порадник |
| NATS | localhost:4222, http://localhost:8222 | шина подій, моніторинг |
| Prometheus | http://localhost:9090 | метрики |
| Grafana | http://localhost:3001 | дашборд (admin / admin) |
| MySQL 8 | localhost:3306 | основне сховище |
| Redis | localhost:6379 | кеш цін, lock фонових задач |

**БД:** MySQL у Docker. Основна база з даними — `tradetracker_v4_demo` (стек запускається з
`DB_NAME=tradetracker_v4_demo`), `tradetracker_go` (значення за замовчуванням) порожня.
`tradetracker_v4_demo` на міграції **26** (бекапи перед 24–25 і перед 26 — `DyplomWork-backup-2026-12-06/`),
`tradetracker_go` — на **22** (підтягнеться до 26 при першому запуску стека з цією БД). Ручні кроки `migrations/manual/001–003` застосовано 28.11.2026
(бекапи — `DyplomWork-backup-2026-11-28/`).
**Запуск:** `docker compose up --build -d` (11 контейнерів, міграції застосовуються автоматично).

---

## Модель даних (коротко)

```
users ─┬─ api_credentials ─┬─ balances      (спот-баланси акаунта)
       │  (ключ біржі,     ├─ positions     (відкриті і закриті ф'ючерсні позиції)
       │   зашифрований)   ├─ orders        (ручні, від смарт-ордерів, від ботів)
       │                   ├─ trades        (фактичні виконання, fills)
       │                   ├─ smart_orders  (SL / TP / trailing stop)
       │                   └─ bots          (+ grid_bot_configs / dca_bot_configs / bot_grids)
       ├─ credential_groups (групи акаунтів для масових ордерів)
       └─ portfolio_snapshots
markets (біржа + символ + spot/futures, current_price) ← positions, orders, trades
assets (довідник монет)                                ← markets, balances
```

Видалення ключа з історією лише деактивує його (`is_active = 0`), історія лишається.
Повний опис таблиць і обмежень — `docs/architecture.md`, розділ «База даних».

---

## Stack

### Backend

| Компонент | Бібліотека | Версія |
|---|---|---|
| Мова | Go | 1.26 (Docker: `golang:1.26-alpine`) |
| HTTP | `gofiber/fiber/v2` | v2.52.12 |
| БД | `jmoiron/sqlx` + `go-sql-driver/mysql` | v1.4.0 / v1.9.3 |
| Міграції | `golang-migrate/migrate/v4` | v4.19.1 |
| Auth | `golang-jwt/jwt/v5` | v5.3.1 |
| WebSocket | `gofiber/websocket/v2` | v2.2.1 |
| WS-клієнт до бірж | `fasthttp/websocket` | v1.5.3 |
| Гроші | `shopspring/decimal` | v1.6.0 |
| Шифрування ключів | stdlib `crypto/aes` (AES-256-GCM) | — |
| Валідація | `go-playground/validator/v10` | v10.30.3 |
| Redis | `redis/go-redis/v9` | v9.20.0 |
| NATS | `nats-io/nats.go` | v1.52.0 |
| Метрики | `prometheus/client_golang` | v1.23.2 |
| Логи | stdlib `log/slog` | — |
| Конфіг | `joho/godotenv` | v1.5.1 |

### Frontend

| Компонент | Бібліотека | Версія |
|---|---|---|
| Збірка | `vite` + `@vitejs/plugin-react` | v6.3 |
| UI | `react` + `react-dom` | v18.3 |
| Маршрутизація | `react-router-dom` | v6.30 |
| Дані | `@tanstack/react-query` + `axios` | v5.80 / v1.9 |
| Форми | `react-hook-form` + `zod` + `@hookform/resolvers` | v7.54 / v3.23 / v3.9 |
| Графіки | `recharts`, `lightweight-charts` (свічки) | v2.15 / v4.2 |
| Стилі | `tailwindcss` + `@tailwindcss/vite` | v4.1 |
| Іконки | `lucide-react` | v0.511 |
| Тести | `vitest` | v2.1 |
| Мова | TypeScript (strict) | v5.8 |

---

## Технічний борг і обмеження

| Що | Стан |
|---|---|
| Ручні міграції `migrations/manual/001–003` | `migrate up` їх не застосовує. На локальних базах застосовано вручну 28.11.2026; на будь-якій новій базі зі старими даними — лише після бекапу і `go run ./cmd/migrate-data -report` |
| Спільна БД для всіх сервісів | Прагматичне рішення для диплома; окрема схема на сервіс — наступний крок |
| Історія OKX старша ~1 року | Недоступна через API; імпорт CSV-виписки не реалізовано |
| Gate.io, Kraken, KuCoin | Лише синк портфеля, без торгівлі |
| Тести HTTP-handlers / E2E | Немає. Є unit-тести адаптерів, інтеграційні тести репозиторіїв, синку й міграції, vitest для фронтенду |
| Типи ордерів Chase, Advanced Limit, Scaled | Не реалізовані на сервері, з форми прибрані (P-069) |
| Умовні ордери (TP/SL, trailing, trigger) | Виконує TradeTracker, а не біржа: поки сервіс зупинено, вони не спрацьовують |
| Перевірка торгівлі на справжній біржі | Плече, режим маржі, Reduce Only і пошук за `client_order_id` перевірені лише на підставних серверах у тестах |
| Публічне розгортання | Потрібні HTTPS і спільний секрет між gateway і сервісами (P-067) |
| Відновлення пароля | Немає (лише вручну через БД) |
| `total_profit` grid-ботів, створених до 000023 | Завищений (стара формула, P-054); перераховується лише для нових угод |
| Grid-бот | Зустрічний sell не враховує комісію в базовій монеті. Приватний потік ордерів є лише для OKX; Binance і Bybit опитуються раз на 10 с (один запит відкритих ордерів на бота) |
| Потоки в кількох копіях сервісу | Потоки цін і ордерів живуть у процесі: кожна копія market-data / trading відкриває свої з'єднання, а `Wake` бачить лише копія з потоком. Для диплома запускається одна копія |

---

## Можливі наступні кроки

- Відновлення пароля (`POST /api/auth/forgot-password`)
- E2E-тести handlers (`httptest` / testcontainers)
- Приватні потоки ордерів Binance (listenKey) і Bybit; комісія в зустрічному sell
- Фабрика ключів react-query (зараз ключі кешу — рядки в кожному компоненті)
- Імпорт CSV-виписок бірж для історії, яку не віддає API
- Окрема БД на сервіс, gRPC замість HTTP-проксі

---

## Архітектурні принципи (не порушувати)

1. **Адаптери бірж — лише HTTP і парсинг.** Підписати запит, розібрати відповідь, повернути
   нормалізований тип. Жодної бізнес-логіки.
2. **Конкурентність через goroutines.** Кожен акаунт у синку — goroutine; WS-клієнт —
   2 goroutines; кожна задача планувальника — goroutine. Спільний стан — `sync.RWMutex` або канали.
3. **SQL явний, без ORM.** `sqlx` + raw SQL, upsert через `ON DUPLICATE KEY UPDATE`.
   `INSERT IGNORE` — лише там, де очікується саме дублікат (P-047). Нові таблиці — лише міграцією;
   міграції 000001–000028 не змінювати, а додавати нові.
4. **Дані прив'язані до акаунта** (`credential_id`), а не до `(user_id, exchange)` (P-046).
5. **Помилки — завжди вгору.** Handler логує і повертає HTTP-код; `Exec` без перевірки помилки
   не лишати (P-048). Panic — лише при старті.
6. **Фінансова точність.** БД: `DECIMAL(20,8)`, ціни ордерів — `DECIMAL(30,14)`; Go: `float64`,
   розрахунок ордерів і сітки — `shopspring/decimal`; округлення — лише в UI і під крок біржі.
7. **Сервіси — через gateway.** Клієнт знає лише про api-gateway. Downstream-сервіси
   довіряють `X-Internal-User-ID` і спілкуються між собою лише подіями NATS.

---

## Команди

```bash
# Docker (рекомендовано)
docker compose up --build -d     # зібрати і запустити
docker compose ps                # стан
docker compose logs -f trading   # логи сервісу
make frontend-redeploy           # оновити лише frontend (P-036)
make backend-redeploy            # оновити Go-сервіси
docker compose down              # зупинити

# Локальний запуск сервісів (потрібні MySQL і NATS)
APP_PORT=8080 go run ./cmd/api-gateway
APP_PORT=8081 go run ./cmd/market-data
APP_PORT=8082 go run ./cmd/trading
APP_PORT=8083 go run ./cmd/analytics

# Міграції
go run ./cmd/migrate -cmd up          # 000001–000028 (+ backfill v4 між 000019 і 000020)
go run ./cmd/migrate -cmd version
go run ./cmd/migrate-data -report     # стан ручного розбору _migration_manual_review

# Тести
go test ./...                          # усі (інтеграційні потребують MySQL)
go test ./internal/services/exchange/  # unit-тести адаптерів, без БД
cd frontend && npm test                # vitest

# Frontend (dev)
cd frontend && npm run dev             # http://localhost:5173
```

---

## Змінні середовища

Шаблон — `.env.example` (`cp .env.example .env`). `.env` у `.gitignore`.

| Змінна | За замовчуванням | Призначення |
|---|---|---|
| `APP_PORT` | `8080` | порт сервісу |
| `APP_DEBUG` | `false` | текстові логи замість JSON |
| `JWT_SECRET` | — | підпис JWT, щонайменше 32 символи і не шаблонне значення: інакше api-gateway не стартує (з `APP_DEBUG=true` лише попереджає, P-056) |
| `APP_KEY` | — | рівно 32 символи, ключ AES-256-GCM для API-ключів бірж |
| `DB_HOST` / `DB_PORT` / `DB_USER` / `DB_PASSWORD` / `DB_NAME` | `127.0.0.1` / `3306` / `root` / — / `tradetracker` | MySQL (у Docker: `db`, `tradetracker_go`) |
| `REDIS_URL` | — | кеш цін і lock фонових задач (P-057); без нього — у пам'яті, лише одна копія кожного сервісу |
| `NATS_URL` | `nats://localhost:4222` | шина подій |
| `MARKET_DATA_URL` / `TRADING_URL` / `ANALYTICS_URL` | `http://localhost:8081` / `8082` / `8083` | адреси сервісів для api-gateway |
| `CORS_ORIGINS` | `http://localhost:3000,http://localhost:5173` | дозволені origin фронтенду (api-gateway, через кому) |
| `SYNC_LIVE_INTERVAL` | `20s` | синк позицій і балансів для користувачів з відкритим WS |
| `SYNC_DEEP_INTERVAL` | `15m` | повний синк усіх користувачів |
| `PRICE_STREAMS` | `true` | WebSocket-потоки цін бірж у market-data; `false` — лише REST раз на 30 с |
| `ANTHROPIC_API_KEY` | — | AI-порадник (без ключа ендпоінт повертає помилку) |
| `COINGECKO_API_KEY` | — | Demo-ключ CoinGecko для довідника токенів арбітражу (необов'язковий; без нього оновлення повільніше, P-066) |
| `TELEGRAM_BOT_TOKEN` / `TELEGRAM_CHAT_ID` | — | сповіщення (без них вимкнено) |
