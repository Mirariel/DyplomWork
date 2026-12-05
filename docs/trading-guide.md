# TradeTracker Go — Керівництво з торгівлі

## Підтримувані біржі

| Біржа | Синк | Торгівля | Боти |
|---|---|---|---|
| Binance | так | так | так |
| OKX | так | так | так |
| Bybit | так | так | так |
| Gate.io | так | ні | ні |
| Kraken | так | ні | ні |
| KuCoin | так | ні | ні |

---

## Налаштування API ключів

### 1. Підключити ключі

```bash
curl -X POST http://localhost:8080/api/portfolio/credentials \
  -H "Authorization: Bearer <token>" \
  -H "Content-Type: application/json" \
  -d '{
    "exchange":   "binance",
    "label":      "Main account",
    "api_key":    "your-binance-api-key",
    "api_secret": "your-binance-api-secret"
  }'
```

Для OKX і KuCoin додати `"passphrase"`. Це пароль, який користувач сам задав під час створення
API-ключа на біржі; це не пароль від акаунта:
```json
{
  "exchange":   "okx",
  "api_key":    "...",
  "api_secret": "...",
  "passphrase": "your-okx-passphrase"
}
```

### 2. Необхідні права API ключа

| Біржа | Потрібні дозволи |
|---|---|
| Binance | `Read Info` + `Enable Spot & Margin Trading` |
| OKX | `Read` + `Trade` |
| Bybit | `Read-Write` → `Orders` + `Positions` |

**Ніколи не вмикати `Withdrawal` — це небезпечно.**

### 3. Кілька ключів однієї біржі

Можна підключити кілька ключів однієї біржі (основний акаунт і субакаунти). Кожен ключ — окремий
біржовий акаунт: баланси, позиції, історія й ордери зберігаються окремо по `credential_id`.
Тому ордери й боти приймають `credential_id` (вибір акаунта в UI — `AccountSelect`).

Видалення ключа, у якого є історія, лише **деактивує** його: ключ зникає зі списків і синку,
поточні баланси й відкриті позиції видаляються, а історія угод, ордерів і ботів лишається.

### 4. Demo Trading (торгівля без реальних грошей)

Binance, OKX і Bybit мають режим Demo Trading з віртуальним балансом у тому самому акаунті біржі.
Щоб перевірити ордери, смарт-ордери й ботів без ризику:

1. На біржі увімкнути демо-режим і створити в ньому API-ключ (права: читання + торгівля):
   - Binance — Demo Trading → API Management;
   - OKX — Demo Trading → Personal Center → Demo Trading API;
   - Bybit — Demo Trading → API.
2. У TradeTracker: Portfolio → Credentials → Add API Key, позначити **Demo Trading key**.
   Ключ отримує позначку DEMO, у списках акаунтів — `[DEMO]`.

Усі запити з цим ключем (баланси, позиції, ордери, статуси) йдуть на демо-сервер біржі. Ціни й
правила інструментів беруться з основних серверів, тож ціна в демо може трохи відрізнятися від
показаної. Демо-ключ не працює на реальному сервері, і навпаки.

---

## Credential Groups

Credential groups дозволяють об'єднувати кілька API-ключів для мультиакаунтного виконання ордерів.

### Створити групу

```bash
curl -X POST http://localhost:8080/api/credential-groups \
  -H "Authorization: Bearer <token>" \
  -H "Content-Type: application/json" \
  -d '{ "name": "Scalping accounts" }'
```

### Список груп

```bash
curl http://localhost:8080/api/credential-groups -H "Authorization: Bearer <token>"
```

### Додати/змінити учасників групи

```bash
curl -X PUT http://localhost:8080/api/credential-groups/1/members \
  -H "Authorization: Bearer <token>" \
  -H "Content-Type: application/json" \
  -d '{ "credential_ids": [1, 3, 5] }'
```

### Видалити групу

```bash
curl -X DELETE http://localhost:8080/api/credential-groups/1 -H "Authorization: Bearer <token>"
```

---

## Звичайні ордери

Ордер завжди розміщується від конкретного акаунта: `credential_id` (ID ключа з
`GET /api/portfolio/credentials`) обов'язковий, біржа визначається ключем.

### 8 типів ордерів (Frontend)

На сторінці Unified Orders доступні 8 типів:

| Тип | Опис |
|---|---|
| `market` | Ринковий ордер — негайне виконання |
| `limit` | Лімітний ордер — виконання за вказаною ціною |
| `tp_sl` | Take-Profit + Stop-Loss (OCO) — парний ордер |
| `chase` | Chase — слідує за ціною з офсетом |
| `advanced_limit` | Лімітний з post_only / FOK / IOC time-in-force |
| `trailing_stop` | Трейлінг-стоп — стоп що слідує за ціною |
| `trigger` | Тригерний ордер — активується при досягненні ціни |
| `scaled` | TWAP — розбиття великого ордеру на частини |

Zod-валідація на фронтенді: `frontend/src/orders/schemas/index.ts`
OKX adapter: `frontend/src/orders/adapters/okx.ts`

### Market ордер

```bash
curl -X POST http://localhost:8080/api/orders \
  -H "Authorization: Bearer <token>" \
  -H "Content-Type: application/json" \
  -d '{
    "credential_id": 1,
    "symbol":    "BTC",
    "side":      "buy",
    "type":      "market",
    "category":  "spot",
    "quantity":  0.001
  }'
```

### Limit ордер

```bash
curl -X POST http://localhost:8080/api/orders \
  -H "Authorization: Bearer <token>" \
  -H "Content-Type: application/json" \
  -d '{
    "credential_id": 2,
    "symbol":    "ETH",
    "side":      "buy",
    "type":      "limit",
    "category":  "spot",
    "quantity":  0.1,
    "price":     3000
  }'
```

### Futures ордер з leverage

```bash
curl -X POST http://localhost:8080/api/orders \
  -H "Authorization: Bearer <token>" \
  -H "Content-Type: application/json" \
  -d '{
    "credential_id": 3,
    "symbol":    "BTC",
    "side":      "buy",
    "type":      "market",
    "category":  "futures",
    "quantity":  0.01,
    "leverage":  10
  }'
```

### Ордер з % від депозиту

Замість абсолютної кількості можна вказати `amount_pct` — відсоток від доступного балансу:

```bash
curl -X POST http://localhost:8080/api/orders \
  -H "Authorization: Bearer <token>" \
  -H "Content-Type: application/json" \
  -d '{
    "credential_id": 1,
    "symbol":    "ETH",
    "side":      "buy",
    "type":      "market",
    "category":  "spot",
    "amount_pct": 25
  }'
```

### Управління ордерами

```bash
# Перевірити статус (живий запит до біржі)
curl http://localhost:8080/api/orders/42 -H "Authorization: Bearer <token>"

# Всі ордери / фільтр по статусу
curl "http://localhost:8080/api/orders?status=new" -H "Authorization: Bearer <token>"

# Скасувати
curl -X DELETE http://localhost:8080/api/orders/42 -H "Authorization: Bearer <token>"
```

### Статуси ордерів

| Статус | Опис |
|---|---|
| `new` | Прийнятий біржею, чекає виконання |
| `partial` | Частково виконаний |
| `filled` | Повністю виконаний |
| `cancelled` | Скасований |
| `rejected` | Відхилений біржею (помилка або недостатньо коштів) |

### Lifecycle ордеру

```
POST /api/orders → Валідація → Decrypt credentials
    → NewClientOrderID() + INSERT orders (status=new, client_order_id) — запис завжди є в БД
    → PlaceOrder на біржі (client_order_id передається як newClientOrderId / clOrdId / orderLinkId)
        ├── Успіх → UpdateStatus(exchange_order_id, "new")
        └── Помилка → MarkFailed("rejected", errMsg) → 502
```

`client_order_id` генерується **до** звернення до біржі. Якщо запит повторюється після мережевого
таймауту, біржа відхиляє дублікат з тим самим id, тож другий ордер не з'являється.
Так само працюють ордери смарт-ордерів і ботів (у ботів є ще `bot_id`).

Синк спот-угод прив'язує фактичні виконання (fills) до свого ордера: `trades.order_id`.

Планувальник `order-status` (trading, кожні 20 с) опитує біржу щодо відкритих ручних ордерів
(`new` / `partial` з `exchange_order_id`) і записує новий статус. Ордер, виконаний або скасований
безпосередньо на біржі, теж зникає зі сторінки Orders. Ордери ботів оновлює сам бот.

Сторінка Orders показує лише відкриті ордери (`GET /api/orders?status=open`) і активні смарт-ордери.
Відхилений біржею ордер (наприклад, ключ без права торгівлі) там не з'являється; причину видно
в повідомленні форми, а запис зі статусом `rejected` і `error_message` лишається в БД.

---

## Smart Orders

Умовні ордери, що автоматично виконуються при досягненні ціни. Перевірка відбувається при кожному
оновленні цін (подія NATS `market.prices.updated`, приблизно раз на 30 с) і додатково
fallback-таймером кожні 30 с. Порівнюється ціна біржі самого ринку. `credential_id` обов'язковий.

### Stop-Loss

Захист від збитків — продає при падінні ціни нижче `trigger_price`.

```bash
curl -X POST http://localhost:8080/api/smart-orders \
  -H "Authorization: Bearer <token>" \
  -H "Content-Type: application/json" \
  -d '{
    "credential_id": 1,
    "symbol":        "BTC",
    "side":          "sell",
    "type":          "stop_loss",
    "quantity":      0.001,
    "trigger_price": 60000,
    "leverage":      5
  }'
```

### Take-Profit

Фіксація прибутку — продає при зростанні ціни вище `trigger_price`.

```bash
curl -X POST http://localhost:8080/api/smart-orders \
  -H "Authorization: Bearer <token>" \
  -H "Content-Type: application/json" \
  -d '{
    "credential_id": 1,
    "symbol":        "BTC",
    "side":          "sell",
    "type":          "take_profit",
    "quantity":      0.001,
    "trigger_price": 75000
  }'
```

### Trailing Stop

Стоп що слідує за ціною — виконується коли ціна відхилилась від піку на `trail_delta` USD.

```bash
curl -X POST http://localhost:8080/api/smart-orders \
  -H "Authorization: Bearer <token>" \
  -H "Content-Type: application/json" \
  -d '{
    "credential_id": 2,
    "symbol":      "ETH",
    "side":        "sell",
    "type":        "trailing_stop",
    "quantity":    0.5,
    "trail_delta": 200
  }'
```

При `trail_delta=200`: якщо ETH досяг $3500 (пік), ордер спрацює при падінні до $3300.

### Управління smart orders

```bash
# Список
curl http://localhost:8080/api/smart-orders -H "Authorization: Bearer <token>"

# Скасувати
curl -X DELETE http://localhost:8080/api/smart-orders/7 -H "Authorization: Bearer <token>"
```

### Статуси smart order

| Статус | Опис |
|---|---|
| `active` | Моніториться, чекає trigger |
| `triggered` | Спрацював — виставлений market ордер |
| `cancelled` | Скасований вручну |
| `failed` | Помилка при виставленні ордеру (Telegram сповіщення) |

---

## Grid Bot

Бот автоматично купує на нижніх рівнях сітки і продає на верхніх. Прибуток від волатильності в діапазоні.

### Створити і запустити

```bash
# Створити
curl -X POST http://localhost:8080/api/bots \
  -H "Authorization: Bearer <token>" \
  -H "Content-Type: application/json" \
  -d '{
    "credential_id": 1,
    "exchange":     "binance",
    "symbol":       "BTC",
    "category":     "spot",
    "price_low":    60000,
    "price_high":   70000,
    "grids":        10,
    "qty_per_grid": 0.001
  }'

# Запустити (buy нижче поточної ціни, sell вище)
curl -X POST http://localhost:8080/api/bots/1/start \
  -H "Authorization: Bearer <token>"
```

`credential_id` можна не передавати, якщо в користувача один активний ключ цієї біржі. Якщо ключів
кілька, без нього буде **422** `credential_id is required`. Те саме для DCA-ботів.

З параметрами вище: 10 рівнів у діапазоні $60k–$70k, по 0.001 BTC на кожен рівень.
Крок між рівнями: ($70k − $60k) / 10 = $1000.

### Логіка роботи

```
Рівні: grids+1 цін від price_low до price_high (з прикладу вище: 60k, 61k … 70k)
При старті: buy на рівнях нижче поточної ціни, sell — вище;
            найближчий до ціни рівень лишається порожнім
Кожні 10с: перевіряти виконані (filled) ордери
    → buy filled на рівні L: sell на L+1 (entry_price = ціна купівлі)
    → sell filled на рівні L: buy на L-1
```

Зустрічний ордер завжди потрапляє на порожній рівень, тож на одному рівні не буває двох ордерів.
Ордер, скасований на біржі вручну, звільняє свій рівень.

**Прибуток** (`total_profit`) рахується лише при виконанні sell, виставленого після купівлі ботом:
`(ціна продажу − entry_price) × кількість`. Стартові sell (монета куплена не ботом) і buy прибутку
не додають. Комісії біржі не враховуються.

**Помилки:**

| Ситуація | Що робить бот |
|-|-|
| Біржа відхилила ордер рівня (баланс, мережа) | рівень лишається `pending`, повтор щохвилини |
| 5 невдалих спроб | рівень `cancelled`, бот працює далі, причина — в `error_message` (жовтим в UI) |
| Немає активного ключа / біржа без торгівлі | бот переходить у `error` з поясненням; `stop` скасовує його ордери, `start` перезапускає сітку |

### Управління

```bash
curl -X POST http://localhost:8080/api/bots/1/stop -H "Authorization: Bearer <token>"
curl -X DELETE http://localhost:8080/api/bots/1 -H "Authorization: Bearer <token>"
```

---

## DCA Bot

Dollar-Cost Averaging — регулярна купівля активу за розкладом незалежно від ціни.

### Створити і запустити

```bash
# Купувати BTC на $100 USDT кожні 24 години
curl -X POST http://localhost:8080/api/dca \
  -H "Authorization: Bearer <token>" \
  -H "Content-Type: application/json" \
  -d '{
    "credential_id":  1,
    "exchange":       "binance",
    "symbol":         "BTC",
    "category":       "spot",
    "amount_usd":     100,
    "interval_hours": 24
  }'

# Запустити (з негайною першою покупкою)
curl -X POST "http://localhost:8080/api/dca/1/start?buy_now=true" \
  -H "Authorization: Bearer <token>"
```

### Логіка роботи

```
Кожні 5 хвилин: перевіряти DCA-боти, де next_buy_at <= now()
    → рядок orders (bot_id, client_order_id)
    → PlaceOrder(market buy, QuoteAmount = amount_usd) — кількість рахує біржа
    → total_invested += amount_usd, orders_placed++
    → next_buy_at = now() + interval_hours
```

Купівля «на суму» (`QuoteAmount`): Binance `quoteOrderQty`, OKX `tgtCcy=quote_ccy`,
Bybit `marketUnit=quoteCoin`. Так біржа сама округлює кількість до кроку лоту.

### Моніторинг

```bash
curl http://localhost:8080/api/dca/1 -H "Authorization: Bearer <token>"
```

```json
{
  "id": 1,
  "symbol": "BTC",
  "amount_usd": 100,
  "interval_hours": 24,
  "total_invested": 700.0,
  "orders_placed": 7,
  "next_buy_at": "2026-06-22T10:00:00Z",
  "status": "running"
}
```

---

## Символи (symbol)

Передається **базовий тікер** без квотованої валюти:

| Передати | Binance | OKX | Bybit |
|---|---|---|---|
| `BTC` | `BTCUSDT` | `BTC-USDT` | `BTCUSDT` |
| `ETH` | `ETHUSDT` | `ETH-USDT` | `ETHUSDT` |
| `SOL` | `SOLUSDT` | `SOL-USDT` | `SOLUSDT` |

Для futures OKX: `BTC` → `BTC-USDT-SWAP`. Адаптер сам додає quote, тож не передавайте `BTCUSDT`
(інакше вийде `BTCUSDTUSDT`, див. P-052). Суфікс делістингованих інструментів OKX
(`-OFFyyyymmdd-n`) при синку відкидається.

---

## Обробка помилок

### 400 — немає активних credentials
```json
{ "error": "no active credentials found for binance" }
```
Рішення: `POST /api/portfolio/credentials`.

### 422 — помилка валідації
```json
{ "error": "credentialid: required; price: gt" }
```
Також 422 `credential_id is required` для ботів, якщо ключів біржі кілька.

### 502 — помилка API біржі
```json
{ "error": "binance order API: Account has insufficient balance" }
```
Ордер збережений зі статусом `rejected`. Перевірте баланс.

---

## Telegram сповіщення

Якщо задані `TELEGRAM_BOT_TOKEN` і `TELEGRAM_CHAT_ID` в `.env` — сервер надсилає сповіщення при:
- Smart Order спрацював / помилка
- DCA-бот виконав покупку

Grid-бот і помилки DCA-бота сповіщень не надсилають.

Налаштування: `POST /api/portfolio/credentials` не потрібне — береться з `.env`.
