# TradeTracker Go — Exchange Adapters

Всі адаптери знаходяться в `internal/services/exchange/`.

---

## Інтерфейси

Усі методи з мережею приймають `ctx` першим параметром (P-060): зупинка сервісу чи клієнт,
що пішов, переривають запит і паузи між повторами після 429.

### Exchange (базовий)
```go
type Exchange interface {
    Name() string
    GetBalances(ctx context.Context, creds Credentials) ([]Balance, error)
    GetOpenPositions(ctx context.Context, creds Credentials) ([]Position, error)
    GetClosedTrades(ctx context.Context, creds Credentials, startMs, endMs int64) ([]ClosedTrade, error)
    GetPrices(ctx context.Context, symbols []string) (map[string]float64, error)
}
```

### SpotTrader (опціональний — Binance, OKX, Bybit)
```go
type SpotTrader interface {
    GetRecentTrades(ctx context.Context, creds Credentials, startMs, endMs int64) ([]SpotTrade, error)
}
// Перевірка: if st, ok := ex.(exchange.SpotTrader); ok { ... }
```

### Trader (опціональний — Binance, OKX, Bybit)
```go
type Trader interface {
    PlaceOrder(ctx context.Context, creds Credentials, req PlaceOrderRequest) (PlacedOrder, error)
    CancelOrder(ctx context.Context, creds Credentials, req CancelOrderRequest) error
    GetOrderStatus(ctx context.Context, creds Credentials, req CancelOrderRequest) (PlacedOrder, error)
}
```

### HistoryLookback (опціональний — OKX)
```go
type HistoryLookback interface {
    HistoryLookback() time.Duration  // OKX: 2 роки
}
// exchange.HistoryStartMs(ex, now) — початок вікна закритих угод для повного синку;
// без інтерфейсу — DefaultHistoryLookback = 90 днів.
```
Реалізують лише адаптери, що коректно пагінують довгі діапазони.

### ClosedOrdersImporter (опціональний — OKX)
```go
type ClosedOrdersImporter interface {
    GetClosedTradesFromOrders(creds Credentials, startMs, endMs int64) ([]ClosedTrade, error)
}
```
Відновлює закриті угоди з архіву ордерів, коли основний ендпоінт історії їх уже не віддає.
Синк викликає його один раз для кожного ключа й лише для періоду, старшого за найстарішу
збережену угоду.

### OpenOrdersLister (опціональний — Binance, OKX, Bybit)
```go
type OpenOrdersLister interface {
    OpenOrderIDs(ctx context.Context, creds Credentials, symbol string, cat OrderCategory) (map[string]bool, error)
}
```
ID усіх відкритих ордерів символу одним запитом (Binance `openOrders`, OKX `orders-pending`,
Bybit `order/realtime`). Grid-бот перевіряє статус окремо лише для ордерів, яких у списку
немає. Сторінка, обрізана лімітом (OKX 100, Bybit 50), — `ErrOpenOrdersTruncated`, і бот
перевіряє ордери по одному.

### OrderEventStreamer (опціональний — OKX)
```go
type OrderEventStreamer interface {
    StreamOrderEvents(ctx context.Context, creds Credentials, onEvent func(OrderEvent)) error
}
```
Приватний WebSocket (`wss://ws.okx.com:8443/ws/v5/private`, для Demo Trading —
`wss://wspap.okx.com:8443/ws/v5/private`): логін з підписом
`HMAC-SHA256(unix_seconds + "GET" + "/users/self/verify")`, підписка на канал `orders`.
Відхилений логін — `ErrStreamAuth`.

### TickerStream (публічні ціни)
`exchange.TickerStreams()` — потоки цін без ключів: Binance `!miniTicker@arr` (усі пари раз на
секунду), OKX `tickers` (`BASE-USDT`), Bybit spot `tickers.BASEUSDT`. Ping кожні 20 с, з'єднання
без повідомлень 90 с вважається мертвим. Bybit відхиляє весь запит підписки через один
невідомий символ (P-062), тому кожен топік — окремим запитом.

### PlaceOrderRequest
```go
type PlaceOrderRequest struct {
    Symbol        string        // базовий тікер: "BTC" (адаптер будує символ біржі сам)
    Side          OrderSide     // buy | sell
    Type          OrderType     // market | limit
    Category      OrderCategory // spot | futures
    Quantity      float64
    Price         float64       // лише limit
    Leverage      int           // futures; 0 = не змінювати
    MarginMode    string        // futures: cross | isolated; "" = не змінювати
    ReduceOnly    bool          // futures: лише зменшити позицію
    QuoteAmount   float64       // spot market buy на суму в USDT (Quantity ігнорується)
    ClientOrderID string        // ідемпотентний id, до 32 символів [a-z0-9]
}
```

| Поле | Binance | OKX | Bybit |
|---|---|---|---|
| `ClientOrderID` | `newClientOrderId` | `clOrdId` | `orderLinkId` |
| `QuoteAmount` | `quoteOrderQty` | `tgtCcy=quote_ccy` | `marketUnit=quoteCoin` |

#### Плече й режим маржі (`leverage.go`)

Виставляються на біржі перед futures-ордером (для `ReduceOnly` — ні). Помилка → ордер не надсилається.

| Біржа | Як |
|---|---|
| Binance | `marginType` (−4046 «вже такий» ігнорується), потім `leverage` |
| OKX | `set-leverage` з `mgnMode`; режим також іде в `tdMode` ордера |
| Bybit | `set-leverage` (110043 «не змінилось» ігнорується); режим маржі один на акаунт, тому лише перевіряється |

#### Помилки розміщення (`errors.go`, P-068)

| Помилка | Значення | Що робить викликач |
|---|---|---|
| `ErrOutcomeUnknown` | запит міг дійти, відповіді немає | шукає ордер за `ClientOrderID`, нового не надсилає |
| `ErrNetwork` | біржа недоступна | повторює пізніше |
| `ErrOrderNotFound` | біржа такого ордера не знає | вважає ордер не прийнятим |

Запит на розміщення, який міг дійти до біржі, не повторюється. Інші запити після обриву
повторюються з паузою 1 / 2 / 4 с. `GetOrderStatus` без `OrderID` шукає за `ClientOrderID`.

#### Округлення під правила інструмента (`instrument.go`)

Перед відправкою `PlaceOrder` підганяє ордер під правила біржі (кеш у пам'яті, 6 год):

| | Binance | OKX | Bybit |
|---|---|---|---|
| Джерело | `/api/v3/exchangeInfo`, `/fapi/v1/exchangeInfo` | `/api/v5/public/instruments` | `/v5/market/instruments-info` |
| Крок ціни | `PRICE_FILTER.tickSize` | `tickSz` | `priceFilter.tickSize` |
| Крок / мінімум кількості | `LOT_SIZE.stepSize` / `minQty` | `lotSz` / `minSz` | `qtyStep` (spot: `basePrecision`) / `minOrderQty` |

- Кількість округлюється **вниз** до кроку, ціна limit — до найближчого кроку; рядки в тілі запиту мають точність кроку.
- **OKX swap**: `Quantity` (монети) ділиться на `ctVal` → `sz` у контрактах (BTC-USDT-SWAP: 1 контракт = 0.01 BTC). `GetOrderStatus` переводить `sz` / `accFillSz` назад у монети.
- Кількість менша за мінімум біржі → помилка до запиту на біржу (ордер `rejected` з поясненням).
- Правила недоступні (мережа) → ордер іде як є; для OKX swap — помилка (без `ctVal` одиниці були б неправильні).
- `PlacedOrder.Quantity` / `Price` — уже округлені; `orders.quantity` / `price` оновлюються ними (`SetPlacedQtyPrice`).

### Credentials
```go
type Credentials struct {
    APIKey     string
    APISecret  string
    Passphrase string  // OKX і KuCoin
    Demo       bool    // ключ Demo Trading: підписані запити — на демо-сервер біржі
}
```

**Demo Trading** (`api_credentials.is_demo`, лише Binance, OKX, Bybit): запити з ключем ідуть на
демо-сервери — Binance `demo-api.binance.com` / `demo-fapi.binance.com`, Bybit `api-demo.bybit.com`,
OKX — той самий сервер із заголовком `x-simulated-trading: 1` (`demo.go`). Публічні дані (ціни,
правила інструментів, ctVal) беруться з основних серверів.

### ClosedTrade
```go
type ClosedTrade struct {
    Symbol      string
    Side        string  // "LONG" | "SHORT"
    Quantity    float64 // кількість контрактів (OKX SWAP) або монет
    EntryPrice  float64
    ClosePrice  float64
    PnL         float64
    Leverage    int     // 0 = невідомо (cross-margin OKX завжди повертає 0)
    MarginMode  string  // "cross" | "isolated" (з біржового API)
    Fee         float64 // абсолютне значення USDT
    NotionalUsd float64 // повний розмір позиції в USD (ctVal вже врахований)
    OpenedAt    int64   // Unix timestamp ms, 0 = невідомо
    ClosedAt    int64   // Unix timestamp ms
}
```

**Важливо (OKX SWAP):** `Quantity` — це `closeTotalPos` (кількість контрактів), не базова монета.
`NotionalUsd` = `qty × ctVal × entryPrice` — вже правильне значення в USD. Використовувати саме його.

### Position (open)
```go
type Position struct {
    Symbol          string
    Side            string  // "LONG" | "SHORT"
    Quantity        float64
    EntryPrice      float64
    MarkPrice       float64
    PnL             float64
    Leverage        int
    MarginType      string  // "cross" | "isolated"
    Margin          float64 // фактична маржа з біржі (може включати долиту)
    InitialMargin   float64 // imr з біржі
    NotionalEntryUsd float64 // trade_size = qty × ctVal × entryPrice
}
```
`ClosedTrade` має також `NotionalEntryUsd`, а `SpotTrade` — `ExchangeOrderID` і `ExchangeTradeID`
(прив'язка fill до рядка `orders` і `trades.exchange_trade_id`).

### InitialMargin helper
```go
// exchange.InitialMargin — єдина точка обчислення початкової маржі.
// Використовується в processPositions, processHistory, WS broadcast.
func InitialMargin(notionalEntry float64, leverage int) float64 {
    if leverage <= 0 || notionalEntry <= 0 { return 0 }
    return notionalEntry / float64(leverage)
}
```
**ROI** = `PnL / InitialMargin(notional, leverage) × 100` — збігається з формулою OKX.

---

## Підтримувані біржі

| Біржа | Читання | Торгівля | SpotTrader | Підпис |
|---|---|---|---|---|
| Binance | Spot + Futures | так | так | HMAC-SHA256 query string |
| OKX | Spot + Futures + Earn | так | так | HMAC-SHA256 Base64 + passphrase |
| Bybit | UTA (spot + futures) | так | так | HMAC-SHA256 body string |
| Gate.io | Spot + USDT-M Futures | ні | ні | HMAC-SHA512 |
| Kraken | Spot | ні | ні | HMAC-SHA512 + Base64 decode secret |
| KuCoin | Spot | ні | ні | HMAC-SHA256 Base64 |

---

## Binance

**Файли:** `binance.go`, `binance_trade.go`

**Auth схема (GET):**
```
payload  = queryString + "&timestamp=" + ts
signature = HMAC-SHA256(apiSecret, payload)
```
Підпис додається як `?signature=...` в query string.

**Auth схема (POST):**
```go
params := url.Values{}
params.Set("symbol", "BTCUSDT")
params.Set("timestamp", ts)
params.Set("signature", hmacSHA256(secret, params.Encode()))
// POST body: application/x-www-form-urlencoded
```

**Ендпоінти:**
| Дія | URL |
|---|---|
| Spot баланси | `GET /api/v3/account` |
| Futures позиції | `GET /fapi/v2/positionRisk` |
| Закриті угоди | `GET /fapi/v1/userTrades` |
| Spot trades | `GET /api/v3/myTrades` |
| Ціни | `GET /api/v3/ticker/price` |
| Розмістити spot | `POST /api/v3/order` |
| Розмістити futures | `POST /fapi/v1/order` |
| Скасувати spot | `DELETE /api/v3/order` |
| Статус spot | `GET /api/v3/order` |

**Особливості:**
- Futures позиції: фільтруємо де `|positionAmt| > 0`
- `symbol`: `"BTC"` → `"BTCUSDT"` (функція `binanceSymbol`)
- `recvWindow=5000` для допуску розсинхрону часу

---

## OKX

**Файли:** `okx.go`, `okx_trade.go`, `okx_orders_history.go`

**Auth схема:**
```
timestamp  = "2025-01-15T10:00:00.000Z"  (ISO 8601 UTC)
prehash    = timestamp + "GET" + "/api/v5/account/balance" + ""
signature  = Base64(HMAC-SHA256(apiSecret, prehash))
```

**Headers:**
```
OK-ACCESS-KEY: <apiKey>
OK-ACCESS-SIGN: <signature>
OK-ACCESS-TIMESTAMP: <timestamp>
OK-ACCESS-PASSPHRASE: <rawPassphrase>
```

**Ендпоінти:**
| Дія | URL |
|---|---|
| Баланси (Trading) | `GET /api/v5/account/balance` |
| Баланси (Funding) | `GET /api/v5/asset/balances` |
| Earn (Savings) | `GET /api/v5/finance/savings/balance` |
| Earn (Staking) | `GET /api/v5/finance/fixed-income/staking-data` |
| Earn (ETH2) | `GET /api/v5/finance/ethstaking/balance` |
| Відкриті позиції | `GET /api/v5/account/positions` |
| **Закриті угоди** | `GET /api/v5/account/positions-history?limit=100&after=<uTime>` (пагінація) |
| **Архів ордерів** | `GET /api/v5/trade/orders-history-archive` (старіші закриті угоди) |
| Leverage info | `GET /api/v5/account/leverage-info?instId={}&mgnMode={}` |
| **Contract info** | `GET /api/v5/public/instruments?instType=SWAP&instId={}` |
| Spot trades | `GET /api/v5/trade/fills?instType=SPOT` |
| Ціни | `GET /api/v5/market/tickers?instType=SPOT` |
| PlaceOrder | `POST /api/v5/trade/order` |
| CancelOrder | `POST /api/v5/trade/cancel-order` |

**Особливості — КРИТИЧНО для positions-history:**

### Пагінація і глибина історії (P-049)
- Одна сторінка — максимум 100 записів. Наступна запитується курсором `after` = найменший `uTime`
  попередньої сторінки + 1, щоб не загубити записи з однаковим `uTime`. Повтори відкидаються за
  `posId + uTime`, між сторінками робиться пауза під rate limit. Запобіжник — 50 сторінок
  (5000 позицій). Якщо падає не перша сторінка, повертається вже отримане, а наступний синк
  дотягне решту.
- `HistoryLookback` = 2 роки. Документація обіцяє 3 місяці, але на реальному акаунті
  `positions-history` віддав 7+ місяців. Пагінація зупиняється, коли записи закінчуються.
  Старіші угоди (до ~1 року) відновлюються з `orders-history-archive` за закривальними
  ордерами. Ціна входу виводиться з PnL.
- Даних старших ~1 року OKX через API не віддає.

### Делістинговані інструменти
Символи на кшталт `GRAM-USDT-SWAP-OFF20260616-2`: `normalizeSymbol` відкидає суфікс
`-OFFyyyymmdd-n`, тож угоди потрапляють на базовий ринок (P-047, міграція 000021).

### ctVal (contract value)
`closeTotalPos` — це кількість **контрактів**, не монет. Кожен інструмент має `ctVal`:
- `ONDO-USDT-SWAP`: ctVal = 10 → 1 контракт = 10 ONDO
- `ZEC-USDT-SWAP`: ctVal = 0.01 → 1 контракт = 0.01 ZEC
- `BTC-USDT-SWAP`: ctVal = 0.01 → 1 контракт = 0.01 BTC

**Правильний розрахунок notional:**
```go
notionalUsd = qty_contracts × ctVal × entryPrice
```
Або використати поле `notionalUsd` з відповіді (якщо не 0).

**Fallback (коли `notionalUsd = 0`):**
```go
// Фетчимо ctVal з публічного API (без авторизації)
GET /api/v5/public/instruments?instType=SWAP&instId=ONDO-USDT-SWAP
// → data[0].ctVal = "10"
notionalUsd = math.Abs(qty) * ctVal * entryPrice
```

### Leverage для cross-margin
`positions-history` завжди повертає `lever: "0"` для cross-margin угод.

**Fallback:**
```go
// Фетчимо поточне налаштування плеча
GET /api/v5/account/leverage-info?instId=ONDO-USDT-SWAP&mgnMode=cross
// → data[0].lever = "10" (поточне, не на момент угоди)
```

Якщо leverage невідомий → зберігати `"0x"` (sentinel). У UI показувати `"Cross"`.

### Структура відповіді positions-history
| OKX поле | Наш тип | Примітка |
|---|---|---|
| `instId` | Symbol | нормалізується через `normalizeSymbol()` |
| `posSide` | Side | "long"/"short"/"net" → "LONG"/"SHORT" |
| `mgnMode` | MarginMode | "cross"/"isolated" |
| `lever` | Leverage | "0" для cross-margin → fallback |
| `openAvgPx` | EntryPrice | ціна входу |
| `closeAvgPx` | ClosePrice | ціна виходу |
| `closeTotalPos` | Quantity | **кількість контрактів**, не монет! |
| `notionalUsd` | NotionalUsd | USD value (якщо 0 → ctVal lookup) |
| `realizedPnl` | PnL | реалізований PnL |
| `fee` | Fee | від'ємне значення → беремо abs() |
| `cTime` | OpenedAt | Unix ms — час відкриття |
| `uTime` | ClosedAt | Unix ms — час закриття |

---

## Bybit

**Файли:** `bybit.go`, `bybit_trade.go`

**Auth схема (GET):**
```
queryString = "category=linear&limit=50"
payload     = timestamp + apiKey + recvWindow + queryString
signature   = HMAC-SHA256(apiSecret, payload)
```

**Auth схема (POST — відрізняється!):**
```
jsonBody    = '{"category":"spot","symbol":"BTCUSDT",...}'
payload     = timestamp + apiKey + recvWindow + jsonBody
signature   = HMAC-SHA256(apiSecret, payload)
```

**Headers:**
```
X-BAPI-API-KEY: <apiKey>
X-BAPI-TIMESTAMP: <ts>
X-BAPI-RECV-WINDOW: 5000
X-BAPI-SIGN: <signature>
Content-Type: application/json  (тільки для POST)
```

**Ендпоінти (V5 UTA):**
| Дія | URL |
|---|---|
| Баланси | `GET /v5/account/wallet-balance?accountType=UNIFIED` |
| Позиції | `GET /v5/position/list?category=linear` |
| Закриті угоди | `GET /v5/position/closed-pnl?category=linear` |
| Ціни | `GET /v5/market/tickers?category=spot` |
| PlaceOrder | `POST /v5/order/create` |
| CancelOrder | `POST /v5/order/cancel` |
| GetOrderStatus | `GET /v5/order/realtime` |

**Особливості:**
- Закриті угоди: діапазон ріжеться на вікна по 7 днів (ліміт API), у кожному — пагінація через `cursor`
- `margin_mode` closed-pnl не повертає, тож зберігається `cross`
- `category`: `"spot"` або `"linear"` (USDT perpetual futures)
- `side`: `"Buy"` або `"Sell"` (капіталізація!)
- `orderType`: `"Market"` або `"Limit"` (капіталізація!)

---

## Gate.io

**Файл:** `gate.go`

**Auth схема:**
```
timestamp    = "1736934000"  (Unix секунди, рядок)
bodyHash     = SHA512Hex("")  (порожній body для GET)
signPayload  = "GET\n/api/v4/spot/accounts\n\n" + bodyHash + "\n" + timestamp
signature    = HMAC-SHA512(apiSecret, signPayload)
```

**Headers:**
```
KEY: <apiKey>
SIGN: <signature>
Timestamp: <timestamp>
```

**Ендпоінти:**
| Дія | URL |
|---|---|
| Spot баланси | `GET /api/v4/spot/accounts` |
| Futures позиції | `GET /api/v4/futures/usdt/positions` |
| Закриті позиції | `GET /api/v4/futures/usdt/position_close` |
| Ціни | `GET /api/v4/spot/tickers` |

**Особливості:**
- Час у закритих позиціях — Unix секунди → × 1000 для мілісекунд
- Gate не підтримує Trader і SpotTrader інтерфейси

---

## Kraken

**Файл:** `kraken.go`

**Auth схема (унікальна!):**
```
nonce      = strconv.FormatInt(nowMs(), 10)
postData   = "nonce=" + nonce + "&" + otherParams
prehash    = SHA256(nonce + postData)         (бінарно)
keyBytes   = Base64Decode(apiSecret)          // ← Kraken зберігає secret у base64!
signature  = Base64(HMAC-SHA512(keyBytes, path + prehash))
```

**Headers:**
```
API-Key: <apiKey>
API-Sign: <signature>
Content-Type: application/x-www-form-urlencoded
```

**Ендпоінти:**
| Дія | URL |
|---|---|
| Баланси | `POST /0/private/Balance` |
| Угоди | `POST /0/private/TradesHistory` |

**Особливості:**
- Kraken не має публічного API futures → `GetOpenPositions()` повертає `[]`
- `GetPrices()` повертає `{}` (Binance/OKX покривають ціни)
- Нормалізація активів: `XXBT` → `BTC`, `ZUSD` → `USD`, `XETH` → `ETH`
- Використовує `postForm` (не `postJSON`)
- Не підтримує Trader і SpotTrader інтерфейси

---

## KuCoin

**Файл:** `kucoin.go`

**Auth схема:**
```
timestamp  = strconv.FormatInt(nowMs(), 10)
prehash    = timestamp + "GET" + "/api/v1/fills" + ""
signature  = Base64(HMAC-SHA256(apiSecret, prehash))
passphrase = Base64(HMAC-SHA256(apiSecret, rawPassphrase))
```

**Headers:**
```
KC-API-KEY: <apiKey>
KC-API-SIGN: <signature>
KC-API-TIMESTAMP: <timestamp>
KC-API-PASSPHRASE: <signedPassphrase>
KC-API-KEY-VERSION: 2
```

**Ендпоінти:**
| Дія | URL |
|---|---|
| Баланси | `GET /api/v1/accounts?type=trade` |
| Угоди (fills) | `GET /api/v1/fills` |
| Ціни | `GET /api/v1/market/allTickers` |

**Особливості:**
- KuCoin не має публічного USDT futures → `GetOpenPositions()` повертає `[]`
- `KC-API-KEY-VERSION: 2` — обов'язковий для підписаної passphrase
- Не підтримує Trader і SpotTrader інтерфейси

---

## Додавання нової біржі

1. Створити файл `internal/services/exchange/newexchange.go`
2. Реалізувати `Exchange` інтерфейс (або також `Trader` і/або `SpotTrader`)
3. Додати compile-time check:
   ```go
   var _ exchange.Exchange = (*NewExchange)(nil)
   ```
4. Зареєструвати в `registry.go`:
   ```go
   func Registry() map[string]Exchange {
       return map[string]Exchange{
           "newexchange": NewNewExchange(),
           // ...
       }
   }
   ```
5. Якщо підтримує торгівлю — реалізувати `Trader` (з `ClientOrderID` і, для спота,
   `QuoteAmount`) і додати біржу в `oneof` полів `exchange` у `handlers/bot.go` та
   `handlers/dca.go`. Ручні ордери (`handlers/order.go`) приймають `credential_id`, тож там
   нічого міняти не треба.
6. Якщо підтримує SpotTrader — додати compile-time check:
   ```go
   var _ exchange.SpotTrader = (*NewExchange)(nil)
   ```
7. Якщо API віддає історію довше 90 днів з коректною пагінацією — реалізувати `HistoryLookback`.
8. Символи нормалізувати до базового тікера (`normalizeSymbol`), бо ринки в БД зберігаються як
   `markets (exchange, "BTC", spot|futures)`.
