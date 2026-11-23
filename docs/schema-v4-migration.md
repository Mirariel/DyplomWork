# Міграція на схему БД v4 — звіт

Гілка `refactor/db-schema-v4`. Ціль — `schema_v4_recommended.sql`:
ієрархія `users → api_credentials → (balances, orders, trades, positions, bots)`.

## Як застосовується

`cmd/migrate -cmd up` (і сервіс `migrate` у docker compose) виконує кроки строго
в порядку a → b → c:

| Крок | Що | Де |
|-|-|-|
| a | нові таблиці/колонки, rename `external_api_credentials → api_credentials` | `migrations/000018_v4_create_tables` |
| b (SQL) | однозначний backfill `markets` (`INSERT IGNORE`) + ціни | `migrations/000019_v4_backfill_markets` |
| b (Go) | backfill `credential_id` + `_migration_manual_review` + статистика | `internal/datamigrate`, `cmd/migrate-data` (викликається між 000019 і 000020) |
| c | FK, UNIQUE, `open_dedup_key`, індекси | `migrations/000020_v4_constraints` |
| NOT NULL | після розбору `_migration_manual_review` | `migrations/manual/001_credential_not_null` — **вручну** |
| d | видалення старих таблиць | `migrations/manual/002_drop_legacy_tables` — **застосувати вручну після перевірки продакшн-даних** |

Кроки NOT NULL і d свідомо лежать поза `migrations/`, тож `migrate up` їх не застосує.
Кожна міграція 000018–000020 має робочу `down`. Повний цикл v3 → v4 → v3 перевіряє тест.

**Перед деплоєм на прод:**
1. Зробити `mysqldump --single-transaction tradetracker_go > backup.sql`.
2. Порахувати дублікати ключів на реальних даних:
   `SELECT user_id, exchange, COUNT(*) FROM external_api_credentials GROUP BY user_id, exchange HAVING COUNT(*) > 1;`
3. Після `migrate up` перевірити стан ручного розбору: `go run ./cmd/migrate-data -report`.

## Backfill `credential_id`

- Рівно один ключ користувача на біржі → `credential_id` проставляється автоматично.
- Нуль або кілька ключів → `credential_id = NULL` + рядок у `_migration_manual_review` з кандидатами.
  Кандидатами вважаються **усі** ключі біржі, а не лише активні: історична угода могла бути
  зроблена старим ключем.
- Розбір: людина заповнює `resolved_credential_id` і запускає `go run ./cmd/migrate-data -apply-resolved`.
  Інструмент перевіряє, що ключ належить тому ж користувачу і біржі та входить у кандидати.
- Поки рядок не розібрано, він **не видно в UI**: запити йдуть через `JOIN api_credentials`.
  Смарт-ордери й боти без ключа не виконуються. Нічого не вгадується.

**Скільки рядків потрапило в `_migration_manual_review`:**
- реальні дані: **не порахувати з цієї машини**. На ПК розробки не було бази з реальними даними
  (Docker не працював, тому `mysql_data` не існував). Запит із пункту 2 вище треба виконати на проді;
- репетиція на синтетичних даних (`cmd/migrate-data/testdata/legacy_seed.sql`): **9 рядків**.
  Це 7 рядків користувача з двома ключами Binance і 2 рядки користувача без ключа на біржі.
  Усе інше перенеслось автоматично:

| source | auto | review |
|-|-|-|
| user_portfolios → balances | 3 | 2 |
| spot_trades → trades | 3 | 1 |
| open_positions → positions(open) | 2 | 1 |
| position_history → positions(closed) | 3 | 1 |
| orders | 3 | 1 |
| smart_orders | 2 | 1 |
| bots(grid) | 1 | 1 |
| dca_bots → bots | 1 | 1 |
| futures_positions | 0 | 0 (1 skipped) |

**Завдання НЕ можна вважати завершеним, поки `_migration_manual_review` на проді містить
нерозібрані рядки.**

## Свідомі відхилення від `schema_v4_recommended.sql`

| Що | Чому |
|-|-|
| `users.id`, `assets.id` лишаються `INT` | таблиць немає в мапінгу; зміна типу PK зачепила б усі FK |
| `assets.symbol` `VARCHAR(20)` → `VARCHAR(30)` | у v3 історія тримала символ у власному `VARCHAR(30)`; у v4 кожен ринок посилається на `assets`, і довгі символи бірж (делістингований OKX `GRAM-USDT-SWAP-OFF20260616-2`) обрізались, тож backfill падав, а синк губив угоди |
| `credential_id` NULLable до ручного розбору | вимога завдання (не вгадувати) |
| `positions.notional_usd` | зберігає `trade_size` / `max_size`; без нього губляться дані, а від нього залежить формула margin (000017) |
| `trades.executed_at DATETIME(3)` | `spot_trades.traded_at` був у мс; `TIMESTAMP` не приймає 0 і втрачає мс (дедуплікація) |
| `orders.leverage`, `smart_orders.side/quantity/leverage` лишились | UI показує плече ордера; без side/quantity смарт-ордер неможливо виконати |
| немає `CHECK (order_id OR position_id)` на `smart_orders` | наявні смарт-ордери прив'язані до символу, constraint упав би на реальних даних |
| `orders.status` лишився `VARCHAR` | у старих даних може бути довільний рядок; `ALTER` у STRICT-режимі зупинив би auto-migrate |
| `markets.symbol` = тікер застосунку (`"BTC"`), quote = USDT | усі адаптери нормалізують символ до base-тікера; формат біржі будують адаптери |
| `legacy_*` колонки в нових таблицях | ідемпотентний backfill; прибираються в кроці d |
| `futures_positions` не переноситься | у коді немає жодного запису в цю таблицю, це застиглий дубль `open_positions` (фантомні позиції) |
| `transactions` не переноситься | код її ніколи не пише (`insertTransaction` не викликався); рядки, якщо є, ідуть на ручний розгляд |

## Breaking changes (API / фронтенд)

JSON-формат відповідей збережено: `leverage` лишився рядком `"10x"` / `"0x"`, для спот-ордерів `""`.
Нові поля лише додаються: `credential_id`, `market_id`, `free`, `locked`, `bot_type`,
`client_order_id`, `pos_side`, `archived_at`. Змінюється таке:

1. **Id змінюються після міграції.** `GET /api/portfolio`: `assets[].id` — це тепер `balances.id`,
   `positions[].id` / `history[].id` — `positions.id`. DCA-боти отримали нові id у `bots`.
   Фронтенд бере id з тих самих відповідей, тож це безпечно, але закешовані чи збережені id
   (закладки `/dca/:id`) стануть недійсними.
2. **`POST /api/bots`, `POST /api/dca`** приймають нове опційне поле `credential_id`.
   Якщо в користувача кілька активних ключів на біржі і поле не передано, буде **422**
   (`credential_id is required`). Для одного ключа поведінка не змінилась.
   **TODO фронтенд:** додати вибір акаунту в `CoinModal` / `GridBots` / `DCABots`.
3. **`DELETE /api/portfolio/credentials/:id`.** Якщо в ключа є історія, ключ **деактивується**
   (`is_active = 0`): зникає зі списків і синку, баланси й відкриті позиції видаляються,
   історія лишається. Відповідь та сама.
4. Дані користувачів із кількома ключами на одній біржі не видно, поки не розібрано
   `_migration_manual_review`.
5. Ордери (ручні та від смарт-ордерів) тепер передають на біржу `client_order_id`:
   Binance `newClientOrderId`, OKX `clOrdId`, Bybit `orderLinkId`.

## Знайдені баги (не виправлені в межах рефакторингу)

| ID | Що | Де |
|-|-|-|
| P-SYNC-MARGIN | SQL `transferMarginToHistory` у v3 некоректний (`WHERE` перед `SET` → 1064), помилку ігнорували: маржа ніколи не переносилась. Перенесено 1:1 як задокументований no-op. Пропонований фікс: `UPDATE positions ph JOIN positions op ON op.credential_id=ph.credential_id AND op.market_id=ph.market_id AND op.side=ph.side AND op.status='open' JOIN (SELECT credential_id, market_id, side, MAX(closed_at) mc FROM positions WHERE status='closed' GROUP BY 1,2,3) last ON last.credential_id=ph.credential_id AND last.market_id=ph.market_id AND last.side=ph.side AND last.mc=ph.closed_at SET ph.margin=op.margin WHERE ph.status='closed' AND ph.margin=0 AND op.margin>0 AND op.credential_id=? AND op.updated_at<?` | `services/sync_repository.go` |
| P-SYNC-LEV | Невідоме плече закритої угоди береться з відкритої позиції того ж користувача і символу **на будь-якій біржі** (фільтра біржі не було й у v3) | `services/sync_repository.go: insertHistory` |
| P-SPOT-JSON | `GET /api/spot-trades` віддає ключі в PascalCase (`ID`, `TradedAt`), бо стара структура не мала json-тегів, а `api.ts` чекає snake_case. Контракт перенесено 1:1 | `models/trade.go: SpotTradeView` |
| P-HAS-PASS | `has_passphrase` у `GET /portfolio/credentials` завжди `false` (поле не обчислюється й у v3) | `models/portfolio.go` |
| P-SPOT-LOCALS | `GET /api/spot-trades` завжди відповідає 500: хендлер читає `c.Locals("userID")`, а middleware кладе ключ `"user_id"`. Так само на `master`, рефакторинг цього не зачіпав | `handlers/spot_trades.go` |

## TODO (свідомо не в цьому PR)

- Застосувати `migrations/manual/001` (NOT NULL) і `002` (крок d) **вручну** після перевірки продакшн-даних.
- Ціни по біржах: `markets.current_price` поки однакова для всіх бірж символу (1:1 з v3).
- Зв'язати fills з ордерами: адаптери не повертають id біржового ордера в спот-угодах,
  тому `trades.order_id` для імпорту поки `NULL`, а агрегат лишається в `orders.filled_qty/avg_price`.
- `client_order_id` для ордерів grid/DCA-ботів: вони не створюють рядків `orders`.
- `users.id` / `assets.id` → `BIGINT`, `orders.status` → `ENUM`, `CHECK` на `smart_orders`.
- `normalizeSymbol` не прибирає суфікс делістингованих інструментів OKX (`-OFFyyyymmdd-n`): такі угоди показуються з повним символом, як і у v3.
- Оновити `docs/architecture.md` / `docs/api-reference.md` під v4.

## Перевірка

- `go vet ./...` і `go build ./...` чисті; `go test ./...` зелені на MySQL 8.0.46.
  Інтеграційні тести: `internal/models`, `internal/datamigrate` (повний шлях v3 → v4 → v3), `internal/services` (два ключі однієї біржі).
- Репетиція міграції на синтетичних даних: up, повторний backfill (0 нових рядків), down на 3 кроки, знову up.
- Повний стек (`docker compose up --build`) на окремій БД `tradetracker_v4_demo`: `migrate` пройшов
  000001→000020 з backfill, усі сервіси health = ok. Наскрізна перевірка API: register/login,
  credentials, grid/DCA/smart orders, portfolio/history/futures/orders/analytics, sync,
  видалення ключа з історією (деактивовано). Два ключі Binance без `credential_id` → 422.
  `GET /api/spot-trades` → 500 — наявний баг P-SPOT-LOCALS.
- Робочу БД `tradetracker_go` ці зміни не зачіпали.
