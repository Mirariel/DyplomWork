# TradeTracker Go — API Reference

Base URL: `http://localhost:8080`

## Автентифікація

JWT живе **30 днів** і передається в **httpOnly cookie `token`** (`SameSite=Strict`, `Path=/`,
`Secure` за HTTPS). Cookie ставлять register і login, стирає logout. У тілі відповіді
токена немає: JavaScript сторінки його не бачить, тож XSS не може його вкрасти.

Для скриптів і тестів працює й заголовок `Authorization: Bearer <token>` (значення cookie).
`JWT_SECRET` — щонайменше 32 символи і не шаблон, інакше api-gateway не стартує (P-056).

---

## Public endpoints

### POST /api/auth/register
Реєстрація нового користувача.

**Rate limit:** 10 запитів/хвилину per IP.

**Тіло:**
```json
{
  "username": "alice",
  "email": "alice@example.com",
  "password": "secret123"
}
```

**Відповідь 201** (+ `Set-Cookie: token=...; HttpOnly; SameSite=Strict`):
```json
{ "user": { "id": 1, "username": "alice", "email": "alice@example.com" } }
```

**Помилки:** 409 (email/username вже зайнятий), 422 (валідація)

---

### POST /api/auth/login
**Тіло:**
```json
{ "login": "alice@example.com", "password": "secret123" }
```

`login` — email або username.

**Відповідь 200** (+ `Set-Cookie: token=...`):
```json
{ "user": { "id": 1, "username": "alice", "email": "alice@example.com" } }
```

**Помилки:** 401 `invalid credentials` (невірний логін або пароль), 422 (порожні поля)

---

### POST /api/auth/logout
Стирає cookie `token` (ті самі атрибути, що й при вході). Відповідь 200: `{"status": "ok"}`.

---

### GET /health
```json
{ "status": "ok", "version": "0.1.0" }
```

---

### GET /metrics
Prometheus метрики (text/plain format).

Включає: HTTP request counter/histogram, WS clients gauge, active bots/smart-orders gauges, scheduler job duration histogram.

---

## Protected endpoints (JWT required)

### GET /api/auth/me
**Відповідь 200:**
```json
{ "id": 1, "username": "alice", "email": "alice@example.com", "created_at": "..." }
```

---

## Portfolio

### GET /api/portfolio/
Повний портфель: активи, відкриті позиції, остання торгова активність.

**Відповідь 200:**
```json
{
  "assets": [
    { "id": 1, "symbol": "BTC", "exchange": "binance", "balance": 0.5,
      "price": 67420, "value_usd": 33710 }
  ],
  "positions": [
    { "id": 2, "symbol": "ETH", "side": "LONG", "exchange": "bybit",
      "quantity": 1.0, "entry_price": 3100, "mark_price": 3210,
      "unrealized_pnl": 110, "pnl_pct": 3.55, "leverage": "10x" }
  ],
  "history": [...],
  "total_value": 50000.0
}
```

---

### GET /api/portfolio/history?limit=15&offset=0
Список закритих угод.

| Параметр | Тип | За замовчуванням |
|---|---|---|
| limit | int | 15 |
| offset | int | 0 |
| from | string (ISO date) | — |
| to | string (ISO date) | — |
| exchanges | string (comma-separated) | — (all) |

Параметр `exchanges` фільтрує по біржах: `exchanges=okx,binance`. Порожнє значення = всі біржі.

Кожен запис включає поле `max_size` — розмір позиції в USD (notionalUsd від OKX або qty×entryPrice як fallback).

---

### GET /api/portfolio/credentials
Список підключених бірж (без розшифрованих ключів).

**Відповідь 200:**
```json
[{
  "id": 1,
  "exchange": "binance",
  "label": "Main account",
  "api_key_hint": "abcd••••uvwx",
  "has_passphrase": false,
  "is_demo": false,
  "is_active": true,
  "last_sync_at": "2026-06-21T10:00:00Z",
  "last_sync_error": null,
  "created_at": "2026-06-20T08:00:00Z"
}]
```

`has_passphrase` — `true`, якщо для ключа збережено passphrase (OKX).
`is_demo` — ключ Demo Trading (див. нижче).

---

### POST /api/portfolio/credentials
**Тіло:**
```json
{
  "exchange":   "binance",
  "label":      "Main account",
  "api_key":    "your-api-key-min-16-chars",
  "api_secret": "your-api-secret-min-16-chars",
  "passphrase": "",
  "is_demo":    false
}
```
`label` — довільна мітка для зручності (необов'язкове).
`passphrase` обов'язковий тільки для OKX і KuCoin.
`api_key` та `api_secret` — мінімум 16 символів.
`is_demo: true` — ключ, створений у режимі **Demo Trading** біржі (лише binance, okx, bybit;
інакше **422**). Запити з ключем (баланси, позиції, ордери) йдуть на демо-сервер біржі з
віртуальним балансом: Binance `demo-api` / `demo-fapi.binance.com`, Bybit `api-demo.bybit.com`,
OKX — заголовок `x-simulated-trading: 1`. Публічні дані (ціни, правила інструментів) — з
основних серверів.

**Відповідь 201:** щойно створений запис; `api_key_hint` = перші 4 + `••••` + останні 4 символи ключа.

---

### DELETE /api/portfolio/credentials/:id
**Відповідь 200:** `{"message": "deleted"}`

---

### PATCH /api/positions/:id/comment
### PATCH /api/history/:id/comment
**Тіло:** `{ "comment": "Хеджувальна позиція" }`

---

### PATCH /api/portfolio/assets/:id/price
Вручну оновити середню ціну покупки активу.

**Тіло:**
```json
{ "avg_buy_price": 45000.0, "manually_set": true }
```

---

## Sync

Автоматичний синк: `sync-live` (позиції й баланси користувачів з відкритим WebSocket, кожні 20 с)
і `sync-deep` (повний синк усіх, кожні 15 хв). Ендпоінти нижче — ручний запуск.
Синк іде окремо по кожному ключу (`credential_id`).

### POST /api/sync/full
Повний синк: баланси, позиції, спот-угоди (90 днів) і закриті угоди. Глибина історії закритих
угод: OKX — до 2 років (з пагінацією), інші біржі — 90 днів. Для OKX додатково один раз
імпортуються старіші угоди з архіву ордерів (до ~1 року). Збережена історія не видаляється.

**Відповідь 200:**
```json
{ "synced": ["binance", "bybit"], "errors": { "okx": "invalid api key" } }
```

---

### POST /api/sync/positions
Тільки відкриті позиції (швидше).

---

### POST /api/sync/history?days=7
Закриті угоди за останні N днів.

---

### GET /api/sync/prices
Оновити ціни для всіх активів з кешу.

---

## Orders

Тільки для бірж Binance, OKX, Bybit.

### POST /api/orders
**Тіло:**
```json
{
  "credential_id": 1,
  "symbol":      "BTC",
  "side":        "buy",
  "type":        "limit",
  "category":    "futures",
  "quantity":    0.001,
  "price":       65000,
  "leverage":    "10x",
  "margin_mode": "isolated",
  "take_profit": 70000,
  "stop_loss":   62000
}
```

| Поле | Тип | Обов'язкове | Допустимі значення |
|---|---|---|---|
| credential_id | int | так | ID з `/api/portfolio/credentials` (біржа визначається ключем) |
| symbol | string | так | BTC, ETH, SOL... |
| side | string | так | buy, sell |
| type | string | так | market, limit |
| category | string | так | spot, futures |
| quantity | float | так* | > 0, у монетах |
| amount_pct | float | так* | до 100 (% від вартості акаунту; альтернатива quantity) |
| price | float | для limit | > 0 |
| leverage | string | ні | `"10x"` (futures); виставляється на біржі перед ордером |
| margin_mode | string | ні | cross, isolated (futures) |
| reduce_only | bool | ні | futures: лише зменшити позицію |
| take_profit, stop_loss | float | ні | захист, що вмикається після виконання ордера |

\* Одне з `quantity` або `amount_pct`.

**Відповідь 201:**
```json
{
  "id": 42, "credential_id": 1, "market_id": 89, "exchange": "binance",
  "exchange_order_id": "3847291", "client_order_id": "tt6fc9…",
  "symbol": "BTC", "side": "buy", "type": "limit", "category": "futures",
  "quantity": 0.001, "price": 65000, "leverage": "10x",
  "filled_qty": 0, "avg_price": 0,
  "status": "new", "created_at": "2026-12-20T10:00:00Z"
}
```

**202** — біржа не відповіла: ордер зі `status: "unknown"` може бути живим, надсилати ще раз не
можна. Статус з'ясовує задача `order-status`.

**Помилки:** 400 (немає credentials або біржа без торгівлі), 422 (валідація, ціни TP/SL не на тому
боці, нульовий баланс для `amount_pct`), 502 (біржа відхилила → `rejected`).

`status` — один з `new`, `partial`, `filled`, `cancelled`, `rejected`, `unknown`. Ордери grid- і
DCA-ботів мають додаткове поле `bot_id`.

---

### GET /api/orders?status=open&credential_ids=1,2,3
Список ордерів (останні 100; для `open` — 200). Фільтри:
- `status` — `open | new | partial | filled | cancelled | rejected`.
  `open` — ордери, що висять на біржі: є `exchange_order_id`, статус `new` або `partial`, акаунт не архівовано.
  Відхилені біржею (`rejected`) лишаються в БД, але в `open` не входять. Сторінка Orders використовує `open`.
  Без `status` — усі ордери.
- `credential_ids` — список credential ID через кому (наприклад `1,2,3`)

### GET /api/orders/:id
Статус ордеру (живий запит до біржі якщо є `exchange_order_id`).

### DELETE /api/orders/:id
Скасувати ордер. **Відповідь 200:** `{ "status": "cancelled", "id": 42 }`

**Помилки:** 409 — ордер уже `filled` / `cancelled` / `rejected` або ще без `exchange_order_id`.
Якщо біржа не скасувала ордер, бо він уже виконаний чи скасований там, статус у БД оновлюється
і повертається 409 `order is already <status> on the exchange`. Інша помилка біржі — 502.

---

## Smart Orders

Умовні ордери: Stop-Loss, Take-Profit, Trailing Stop. Перевіряються при кожному оновленні цін (NATS `market.prices.updated`, ~30 с) і fallback-таймером кожні 30 с. Тригер — ціна біржі самого ринку.

### POST /api/smart-orders
**Тіло:**
```json
{
  "credential_id": 1,
  "symbol":        "BTC",
  "side":          "sell",
  "category":      "futures",
  "type":          "stop_loss",
  "quantity":      0.001,
  "trigger_price": 60000,
  "reduce_only":   true
}
```

| Поле | Тип | Допустимі значення |
|---|---|---|
| credential_id | int | обов'язкове; біржа має підтримувати торгівлю |
| symbol, side, category | string | як у `POST /api/orders`; обов'язкові |
| quantity | float | > 0, у монетах; обов'язкове |
| type | string | stop_loss, take_profit, trailing_stop, tp_sl |
| trigger_price | float | > 0 (для stop_loss / take_profit) |
| callback_rate | float | > 0 (для trailing_stop — відхід від найкращої ціни, %) |
| take_profit, stop_loss | float | для tp_sl: одна ціна або обидві |
| leverage | string | `"10x"` (futures, необов'язково) |
| margin_mode | string | cross, isolated (futures) |
| reduce_only | bool | futures; для tp_sl завжди true |

**Відповідь 201:** створений смарт-ордер; для `tp_sl` — `{"orders": [...]}` зі спільним `oco_group`.
```json
{
  "id": 7, "credential_id": 1, "exchange": "binance", "symbol": "BTC", "side": "sell",
  "category": "futures", "type": "stop_loss", "quantity": 0.001, "trigger_price": 60000,
  "callback_rate": 0, "leverage": "", "reduce_only": true,
  "status": "active", "created_at": "2026-12-20T10:00:00Z"
}
```

**Помилки:** 400 (немає ключа або біржа без торгівлі), 422 (валідація; ордер спрацював би одразу).

`status` — `waiting` (прикріплений TP/SL чекає свого ордера), `active`, `triggered`, `cancelled`, `failed`.

---

### GET /api/smart-orders
Список всіх smart orders поточного користувача.

### GET /api/smart-orders/:id
Деталі одного smart order.

### DELETE /api/smart-orders/:id
Скасувати (status → cancelled).

---

**Статуси smart order:**

| Статус | Опис |
|---|---|
| `active` | Моніториться, чекає на trigger |
| `triggered` | Спрацював — виставлений ринковий ордер |
| `cancelled` | Скасований вручну |
| `failed` | Помилка при виставленні ордеру |

---

## Grid Bots

Бот автоматично купує/продає в заданому діапазоні цін. Перевірка кожні 10 секунд.
Ордери бота записуються в `orders` (`bot_id`, `client_order_id`) і видні в `GET /api/orders`.

### POST /api/bots
**Тіло:**
```json
{
  "credential_id": 1,
  "exchange":      "binance",
  "symbol":        "BTCUSDT",
  "category":      "spot",
  "price_low":     60000,
  "price_high":    70000,
  "grids":         10,
  "qty_per_grid":  0.001
}
```

| Поле | Опис |
|---|---|
| credential_id | Акаунт біржі з `/api/portfolio/credentials`. Обов'язкове, якщо на біржі кілька активних ключів (інакше **422** `credential_id is required`) |
| exchange | binance, okx, bybit |
| symbol | Базовий тікер (`BTC`); `BTCUSDT` / `BTC-USDT` зводяться до `BTC` |
| price_low / price_high | Діапазон цін сітки |
| grids | Кількість рівнів сітки (2–100) |
| qty_per_grid | Кількість монети на один рівень |

**Відповідь 201:** об'єкт бота зі статусом `stopped`.

---

### GET /api/bots
Список ботів поточного користувача.

### GET /api/bots/:id
Бот і всі його рівні сітки:
```json
{
  "bot": {
    "id": 3, "exchange": "binance", "symbol": "BTC", "status": "running",
    "price_low": 60000, "price_high": 70000, "grids": 10, "qty_per_grid": 0.001,
    "total_profit": 1.25,
    "error_message": "level 4: 5 failed attempts, cancelled"
  },
  "grids": [
    { "id": 41, "level": 5, "price": 65000, "side": "sell", "status": "open",
      "entry_price": 64000, "exchange_order_id": "123456", "attempts": 0 },
    { "id": 40, "level": 4, "price": 64000, "side": "buy", "status": "pending",
      "attempts": 2, "last_error": "insufficient balance" }
  ]
}
```

| Поле рівня | Опис |
|---|---|
| level | Номер рівня, 0 — `price_low`, `grids` — `price_high` |
| status | `pending` (ще не виставлений або чекає повтору), `open`, `filled`, `cancelled` |
| entry_price | Лише у sell, виставленого після купівлі ботом: ціна тієї купівлі |
| attempts / last_error | Невдалі спроби виставити ордер і остання помилка біржі |

`error_message` бота: попередження, поки бот `running` (рівень скасовано після 5 спроб), або
причина статусу `error`.

### POST /api/bots/:id/start
Запустити бота (status → running). Рівні сітки: `grids + 1` ціна від `price_low` до `price_high`.
Сторона рівня визначається за поточною ціною **біржі бота** (нижче — buy, вище — sell), рівень,
найближчий до ціни, лишається порожнім. Відповідь: `{"status":"running","id":3,"current_price":65120}`.

### POST /api/bots/:id/stop
Зупинити бота (status → stopped, скасовує відкриті ордери). Працює і для бота в статусі `error`.
Відповідь: `{"status":"stopped","id":3,"orders_left":0}`. `orders_left > 0` — біржа ще не підтвердила
скасування частини ордерів; бот повторює у фоні.

### DELETE /api/bots/:id
Видалити бота (`bots.deleted_at`): бот зникає зі списків, а його ордери лишаються в історії
`orders`. **409** `stop the bot before deleting`, якщо бот не зупинений (`error` теж треба спершу зупинити), або якщо
на біржі ще лишились його ордери. Запущеного DCA-бота так само не видалити: `DELETE /api/dca/:id`.

---

**Статуси бота:**

| Статус | Опис |
|---|---|
| `stopped` | Не активний |
| `running` | Активний: кожні 10 с перевіряє ордери, виставляє зустрічні, повторює невдалі рівні |
| `error` | Помилка налаштування, яку не виправить повтор: немає активного ключа, біржа без торгівлі через API (`error_message`). Виправити і запустити знову |

**Прибуток** (`total_profit`) рахується лише при виконанні sell з `entry_price`:
`(ціна продажу − entry_price) × кількість`. Деталі логіки — `docs/trading-guide.md`.

---

## DCA Bots

Dollar-Cost Averaging: автоматична купівля активу за розкладом (ціна — біржі бота).

### POST /api/dca
**Тіло:**
```json
{
  "credential_id":  1,
  "exchange":       "binance",
  "symbol":         "BTCUSDT",
  "category":       "spot",
  "amount_usd":     100,
  "interval_hours": 24
}
```

| Поле | Опис |
|---|---|
| credential_id | Як у grid-ботів: обов'язкове, якщо на біржі кілька ключів |
| amount_usd | Сума в USDT на одну покупку. Для spot — ринкова купівля **на цю суму** (Binance `quoteOrderQty`, OKX `tgtCcy=quote_ccy`, Bybit `marketUnit=quoteCoin`): біржа сама рахує кількість і округлює її до лоту |
| interval_hours | Інтервал між покупками (1–8760 год) |

**Відповідь 201:** об'єкт DCA бота зі статусом `stopped`.

---

### GET /api/dca
Список DCA ботів.

### GET /api/dca/:id
Деталі: total_invested, orders_placed, next_buy_at.

### POST /api/dca/:id/start?buy_now=true
Запустити бота. `?buy_now=true` — виконати покупку негайно при старті.

### POST /api/dca/:id/stop
Зупинити бота.

### DELETE /api/dca/:id
Видалити бота.

---

## Analytics

### GET /api/analytics/summary
Торгова статистика по всіх закритих угодах.

| Параметр | Тип | Опис |
|---|---|---|
| days | int | Останні N днів (0 = всі) |
| exchange | string | Фільтр по біржі |
| from | string (ISO date) | Початок діапазону |
| to | string (ISO date) | Кінець діапазону |

**Відповідь 200:**
```json
{
  "total_trades": 42,
  "winning_trades": 28,
  "losing_trades": 14,
  "winrate": 66.7,
  "total_realized_pnl": 1250.5,
  "avg_pnl": 29.77,
  "best_trade": 450.0,
  "worst_trade": -120.0,
  "avg_win": 89.3,
  "avg_loss": -42.5,
  "profit_factor": 2.1,
  "total_fees": 38.5
}
```

---

### GET /api/analytics/coins
Статистика по кожному активу.

**Відповідь 200:**
```json
[
  {
    "symbol": "BTC", "exchange": "binance",
    "total_trades": 15, "winning_trades": 11,
    "winrate": 73.3, "total_pnl": 800.0,
    "avg_pnl": 53.3, "best_trade": 450.0, "worst_trade": -120.0
  }
]
```

---

### GET /api/analytics/snapshots?days=30
Знімки портфеля за останні N днів.

| Параметр | Тип | Опис |
|---|---|---|
| days | int | Останні N днів |
| hours | int | Останні N годин |
| from | string (ISO) | Початок діапазону |
| to | string (ISO) | Кінець діапазону |

**Відповідь 200:**
```json
[
  { "id": 1, "user_id": 7, "total_value": 48500.0, "spot_value": 30000.0,
    "futures_pnl": -200.0, "snapshot_at": "2026-06-20T10:00:00Z" },
  { "id": 2, "user_id": 7, "total_value": 50000.0, "spot_value": 32000.0,
    "futures_pnl": 150.0,  "snapshot_at": "2026-06-21T10:00:00Z" }
]
```

---

### POST /api/analytics/snapshot
Зробити знімок портфеля вручну (автоматично — щогодини).

**Відповідь 200:** `{"message": "snapshot saved"}`

---

### GET /api/analytics/chart?range=7d&exchange=all
Дані для побудови графіку вартості портфеля (15-хвилинні бакети).

| Параметр | Тип | Допустимі значення |
|---|---|---|
| range | string | `1d`, `7d`, `30d`, `90d`, `custom` |
| exchange | string | `all`, `binance`, `okx`, `bybit`... |
| from | string (ISO) | для `range=custom` |
| to | string (ISO) | для `range=custom` |

**Відповідь 200:**
```json
[
  { "recorded_at": "2026-06-20T10:00:00Z", "value": 48500.0 },
  { "recorded_at": "2026-06-20T10:15:00Z", "value": 48720.0 }
]
```

---

### GET /api/analytics/arbitrage?min_spread=0.5
Арбітражні можливості між біржами (спотові пари до USDT, ціни з кешу market-data).

| Параметр | Тип | За замовчуванням |
|---|---|---|
| min_spread | float | 0.5 (%) |

Ціни порівнюються за ідентичністю токена, а не за тікером (P-066). Джерело — довідник
`token_identities`: `coin_id` CoinGecko і адреса контракту для кожної пари біржа + тікер.
Під одним тікером може бути кілька токенів (ELON: Dogelon Mars і Echelon), і кожен дає
окремий рядок. Біржа без ідентичності приєднується до токена з ціною в межах 15%; такий рядок
має `verified: false`. Усередині токена біржа з далекою ціною (замерзлий ринок) іде в
`excluded`. Якщо ідентичність невідома й більшості цін немає, рядок повертається з
`mismatch: true` у кінці списку (P-065).

| Поле | Опис |
|---|---|
| coin_id, coin_name | Токен (CoinGecko id і назва), якщо відомий |
| verified | Токен на обох біржах визначено за `coin_id` / контрактом |
| other_tokens | Інші токени з тим самим тікером: `{coin_id, coin_name, exchanges}` |
| excluded | Біржі цього токена з ціною, далекою від решти |
| mismatch | Різні ціни без більшості, ідентичність невідома |

**Відповідь 200:**
```json
[
  {
    "symbol": "EDGE",
    "coin_id": "edgex",
    "coin_name": "edgeX",
    "buy_exchange": "bybit",
    "buy_price": 0.1692,
    "sell_exchange": "kucoin",
    "sell_price": 0.1721,
    "spread_usd": 0.0029,
    "spread_pct": 1.71,
    "verified": true,
    "mismatch": false,
    "other_tokens": [{ "coin_id": "definitive", "coin_name": "Definitive", "exchanges": ["gate"] }]
  },
  {
    "symbol": "ACE",
    "coin_id": "endurance",
    "coin_name": "Fusionist",
    "buy_exchange": "gate",
    "buy_price": 0.07553,
    "sell_exchange": "binance",
    "sell_price": 0.0759,
    "spread_usd": 0.00037,
    "spread_pct": 0.49,
    "verified": false,
    "mismatch": false,
    "excluded": [{ "exchange": "kucoin", "price": 0.04087 }]
  }
]
```

---

## Futures Positions

### GET /api/futures/positions
Відкриті ф'ючерсні позиції (з БД, оновлюються при синку).

| Параметр | Тип | Опис |
|---|---|---|
| exchange | string | Фільтр по біржі (необов'язково) |

**Відповідь 200:**
```json
{
  "positions": [
    {
      "id": 1, "user_id": 7, "exchange": "okx",
      "symbol": "BTCUSDT", "side": "LONG",
      "size": 0.01, "entry_price": 65000, "mark_price": 67000,
      "unrealized_pnl": 20.0, "leverage": 10,
      "margin_type": "isolated",
      "margin": 650.0,
      "margin_mode": "isolated",
      "trade_size": 6500.0,
      "quantity": 0.1,
      "synced_at": "2026-06-24T10:00:00Z"
    }
  ],
  "total_unrealized_pnl": 20.0
}
```

---

## Spot Trades

### GET /api/spot-trades
Список спот-угод (таблиця `trades`, синхронізуються при `/sync/history`), найновіші першими, до 500. Ключі — snake_case; `traded_at` — Unix ms.

| Параметр | Тип | Опис |
|---|---|---|
| exchange | string | Фільтр по біржі (необов'язково) |

**Відповідь 200:**
```json
{
  "trades": [
    {
      "id": 1, "user_id": 7, "exchange": "okx",
      "symbol": "BTC", "side": "buy",
      "quantity": 0.001, "price": 65000,
      "fee": 0.065, "fee_asset": "USDT",
      "traded_at": 1719216000000
    }
  ]
}
```

---

## Credential Groups

Групування API-ключів для мультиакаунтного виконання ордерів.

### POST /api/credential-groups
Створити нову групу.

**Тіло:**
```json
{ "name": "Scalping accounts" }
```

**Відповідь 201:**
```json
{ "id": 1, "user_id": 7, "name": "Scalping accounts", "created_at": "2026-07-20T10:00:00Z" }
```

---

### GET /api/credential-groups
Список усіх груп поточного користувача (з учасниками).

**Відповідь 200:**
```json
[
  {
    "id": 1, "name": "Scalping accounts",
    "members": [
      { "credential_id": 1, "exchange": "binance", "label": "Main" },
      { "credential_id": 3, "exchange": "okx", "label": "OKX sub" }
    ],
    "created_at": "2026-07-20T10:00:00Z"
  }
]
```

---

### DELETE /api/credential-groups/:id
Видалити групу.

**Відповідь 200:** `{"message": "deleted"}`

---

### PUT /api/credential-groups/:id/members
Встановити список учасників групи (повна заміна).

**Тіло:**
```json
{ "member_ids": [1, 3, 5] }
```

**Відповідь 200:** `{"message": "members updated"}`; **404** — група або акаунт належить іншому користувачу

---

## Market Data

### GET /api/market/top-symbols
Список топ-символів за обсягом (для WS-стрічки цін).

**Відповідь 200:** `["BTCUSDT", "ETHUSDT", "SOLUSDT", ...]`

---

## AI Advisor

### POST /api/ai/ask
Запит до AI-радника (аналіз ринку, стратегії, Q&A). Використовує Claude API (`claude-opus-5-5`).
У контекст додається статистика закритих угод користувача; якщо її не вдалося прочитати з БД — 500.
Без `ANTHROPIC_API_KEY` — 503. Історія обрізається до останніх 10 повідомлень.

**Тіло:**
```json
{
  "message": "Яка твоя думка про поточну ситуацію з BTC?",
  "history": [
    { "role": "user", "content": "попереднє питання" },
    { "role": "assistant", "content": "попередня відповідь" }
  ]
}
```

**Відповідь 200:**
```json
{ "reply": "На мою думку, BTC зараз..." }
```

---

## WebSocket

**URL:** `ws://localhost:8080/ws`

### Протокол

```
1. Клієнт підключається; браузер сам надсилає cookie `token` з upgrade-запитом
2. Сервер перевіряє JWT і відповідає { "type": "auth_success", "user_id": 7 }
   (невалідний або відсутній cookie — { "type": "auth_error", ... } і закриття з'єднання)
3. Сервер надсилає update кожні 2 секунди
```

Клієнт нічого не надсилає: токена в JavaScript немає.

**Повідомлення оновлення (кожні 2s):**
```json
{
  "type": "update",
  "positions": [
    {
      "symbol": "BTC", "side": "LONG", "exchange": "bybit",
      "margin_mode": "isolated", "leverage": "10x",
      "entry_price": 65000, "mark_price": 67420,
      "quantity": 0.01, "trade_size": 6500.0, "margin": 650.0,
      "pnl": 241.5, "pnl_pct": 1.85
    }
  ],
  "spot_prices": {
    "BTC": 67420,
    "ETH": 3210,
    "SOL": 145.0
  },
  "spot_prices_by_exchange": {
    "binance": { "BTC": 67420, "ETH": 3210 },
    "okx": { "BTC": 67415, "ETH": 3208 }
  },
  "top_symbols": ["BTC", "ETH", "SOL", "BNB", "XRP"]
}
```

---

## Коди помилок

| Код | Значення |
|---|---|
| 400 | Некоректний запит (invalid body, немає credentials) |
| 401 | Потрібна автентифікація |
| 404 | Ресурс не знайдений |
| 409 | Конфлікт стану (ордер вже виконаний) |
| 422 | Помилка валідації полів |
| 429 | Перевищено rate limit |
| 500 | Помилка сервера |
| 502 | Помилка зовнішнього API біржі |

**Формат помилки:**
```json
{ "error": "price is required for limit orders" }
```
