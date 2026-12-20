# TradeTracker Go — Швидкий старт

## Вимоги

**Локальний запуск:**
- Go 1.26+
- MySQL 8.0
- NATS 2 (можна в Docker, див. нижче)
- Node.js 20+ (для frontend dev-сервера)

**Docker-запуск (рекомендовано):**
- Docker Desktop 4.x; на Windows — WSL 2 і увімкнений компонент «Платформа віртуальної машини»
  (якщо Docker не стартує — P-029 у `PROBLEMS.md`)
- Окремо встановлювати MySQL не потрібно: вона працює в контейнері

---

## Варіант 1 — Docker (все одною командою)

```bash
git clone <repo>
cd DyplomWork
cp .env.example .env   # заповнити JWT_SECRET і APP_KEY

docker compose up --build -d
```

Ім'я бази задає `DB_NAME` (за замовчуванням `tradetracker_go`). Зараз дані проєкту лежать у
`tradetracker_v4_demo`, тож стек запускається так:
`DB_NAME=tradetracker_v4_demo docker compose up --build -d`.

Що підіймається автоматично (11 контейнерів; `migrate` завершується після міграцій):

| Сервіс | URL | Призначення |
|---|---|---|
| Frontend (React/nginx) | http://localhost:3000 | SPA |
| api-gateway | http://localhost:8080 | JWT, WS, reverse-proxy |
| market-data, trading, analytics | лише в мережі Docker | назовні не відкриті, доступ через api-gateway |
| NATS monitoring | http://localhost:8222 | message bus UI |
| Prometheus | http://localhost:9090 | метрики (4 targets) |
| Grafana | http://localhost:3001 | dashboard (admin/admin) |
| MySQL | localhost:3306 | |
| Redis | localhost:6379 | |

Назовні (з інших комп'ютерів) доступні лише 3000 і 8080. БД, Redis, NATS, Prometheus і Grafana
прив'язані до `127.0.0.1`. Внутрішні сервіси довіряють заголовку `X-Internal-User-ID`, тому їхні
порти публікувати не можна (P-067). Перевірити внутрішній сервіс:
`docker compose exec trading wget -qO- http://localhost:8082/health`.

> Застосунок працює по HTTP. Для публічного сервера поставте перед ним reverse-proxy з HTTPS
> (Caddy, nginx + Let's Encrypt) і закрийте 3000 та 8080 фаєрволом.

Міграції 000001–000028 застосовуються автоматично (одноразовий контейнер `migrate`), разом з
Go-backfill схеми v4 між 000019 і 000020. Ручні кроки `migrations/manual/` не застосовуються.

```bash
# Корисні команди
make docker-logs          # tail логів всіх сервісів
make docker-down          # зупинити
make docker-reset         # зупинити + видалити volumes (скидає БД)
make frontend-redeploy    # перезібрати і оновити frontend (без depends_on)
make backend-redeploy     # перезібрати і оновити всі Go-сервіси
```

> **Важливо:** `docker compose up -d <сервіс>` тягне за собою `depends_on`.
> Якщо сусідній сервіс не збирається, оновлення тихо не застосується.
> Завжди використовуйте `make frontend-redeploy` / `make backend-redeploy`
> для оновлення окремих сервісів (див. P-036).

---

## Варіант 2 — Локальний запуск

### 1. Клонування і залежності

```bash
git clone <repo>
cd DyplomWork
go mod download
```

### 2. Конфігурація

```bash
cp .env.example .env
```

Заповнити `.env`:
```env
APP_PORT=8080
APP_DEBUG=true

# випадковий рядок від 32 символів: openssl rand -hex 32
JWT_SECRET=change_this_to_random_string_min_32_chars

DB_HOST=127.0.0.1
DB_PORT=3306
DB_USER=root
DB_PASSWORD=
DB_NAME=tradetracker

# AES-256-GCM ключ — рівно 32 символи!
APP_KEY=your-32-character-encryption-key!

# Redis (опціонально — без нього in-memory cache)
REDIS_URL=

# Telegram сповіщення (опціонально)
TELEGRAM_BOT_TOKEN=
TELEGRAM_CHAT_ID=

# Опціонально: NATS_URL, MARKET_DATA_URL / TRADING_URL / ANALYTICS_URL,
# SYNC_LIVE_INTERVAL (20s), SYNC_DEEP_INTERVAL (15m), ANTHROPIC_API_KEY (AI-порадник),
# COINGECKO_API_KEY (demo-ключ, швидше оновлення довідника токенів для арбітражу),
# CORS_ORIGINS (http://localhost:3000,http://localhost:5173) — origin фронтенду для api-gateway
# PRICE_STREAMS (true) — WebSocket-потоки цін бірж; false — лише REST раз на 30 с
```

Повний список змінних — `DescriptionsProject.md`, розділ «Змінні середовища».

### 3. База даних

```sql
-- В MySQL:
CREATE DATABASE tradetracker CHARACTER SET utf8mb4 COLLATE utf8mb4_unicode_ci;
```

```bash
make migrate-up
# або: go run ./cmd/migrate/... -cmd up
```

### 4. Запуск сервісів

```bash
# Запуск всіх 4 сервісів одночасно (різні термінали)
APP_PORT=8080 NATS_URL=nats://localhost:4222 MARKET_DATA_URL=http://localhost:8081 TRADING_URL=http://localhost:8082 ANALYTICS_URL=http://localhost:8083 go run ./cmd/api-gateway/...
APP_PORT=8081 NATS_URL=nats://localhost:4222 go run ./cmd/market-data/...
APP_PORT=8082 NATS_URL=nats://localhost:4222 go run ./cmd/trading/...
APP_PORT=8083 go run ./cmd/analytics/...
```

> Для локального запуску потрібен NATS сервер: `docker run -p 4222:4222 -p 8222:8222 nats:2-alpine -m 8222`

Перевірка всіх сервісів:
```bash
curl http://localhost:8080/health  # {"service":"api-gateway","status":"ok"}
curl http://localhost:8081/health  # {"service":"market-data","status":"ok"}
curl http://localhost:8082/health  # {"service":"trading","status":"ok"}
curl http://localhost:8083/health  # {"service":"analytics","status":"ok"}
```

### 5. Frontend (dev-сервер)

```bash
cd frontend
npm install
npm run dev
# → http://localhost:5173
```

---

## Перший запит (API)

### 1. Зареєструватись
```bash
curl -X POST http://localhost:8080/api/auth/register \
  -H "Content-Type: application/json" \
  -d '{"username":"alice","email":"alice@test.com","password":"secret123"}'
```

Збережіть `token` з відповіді.

### 2. Підключити API ключі біржі
```bash
curl -X POST http://localhost:8080/api/portfolio/credentials \
  -H "Authorization: Bearer <token>" \
  -H "Content-Type: application/json" \
  -d '{"exchange":"binance","label":"Main","api_key":"...","api_secret":"..."}'
```

### 3. Синхронізувати портфель
```bash
curl -X POST http://localhost:8080/api/sync/full \
  -H "Authorization: Bearer <token>"
```

### 4. Переглянути портфель
```bash
curl http://localhost:8080/api/portfolio/ \
  -H "Authorization: Bearer <token>"
```

---

## Тести

```bash
# Unit-тести (без MySQL)
go test ./internal/services/exchange/...
go test ./internal/ws/...

# Інтеграційні тести (потрібна MySQL): репозиторії, синк, міграція v3 → v4 → v3
go test ./internal/models/... ./internal/services/... ./internal/datamigrate/...

# Усі тести
go test ./...

# Frontend (vitest)
cd frontend && npm test
```

Інтеграційні тести самі створюють тестову БД і застосовують міграції.
Для нестандартного DSN: `TEST_DB_DSN=user:pass@tcp(host:port)/tradetracker_test?parseTime=true&multiStatements=true`
і `TEST_ADMIN_DSN=user:pass@tcp(host:port)/?parseTime=true` (без імені БД; `parseTime` потрібен тестам `datamigrate`).
MySQL з Docker Compose підходить (порт 3306, пароль з `DB_PASSWORD`, за замовчуванням `tradetracker`).

---

## Міграції

```bash
make migrate-up        # застосувати всі нові
make migrate-down      # відкотити останню
make migrate-version   # поточна версія (має бути 22)
make migrate-force     # примусово встановити версію (якщо dirty=true)

go run ./cmd/migrate-data -report          # що чекає ручного розбору після переходу на v4
go run ./cmd/migrate-data -apply-resolved  # застосувати розібрані рядки
```

Перехід існуючої бази на v4 (бекап, перевірки, ручні кроки) — `docs/schema-v4-migration.md`.

---

## Структура логів

**Dev режим** (`APP_DEBUG=true`) — human-readable:
```
time=2026-06-21T10:00:00 level=INFO msg="order: placed" user_id=1 exchange=binance symbol=BTC
```

**Prod режим** (`APP_DEBUG=false`) — JSON:
```json
{"time":"2026-06-21T10:00:00Z","level":"INFO","msg":"order: placed","user_id":1,"exchange":"binance"}
```

---

## Зупинка

`Ctrl+C` — graceful shutdown: закінчує поточні запити (до 5 секунд), закриває БД.

---

## Документація

| Файл | Зміст |
|---|---|
| `docs/architecture.md` | Архітектура, паттерни, структура коду |
| `docs/api-reference.md` | Всі HTTP та WebSocket ендпоінти |
| `docs/exchange-adapters.md` | Деталі інтеграції кожної біржі |
| `docs/trading-guide.md` | Ордери, боти, smart orders |
| `docs/schema-v4-migration.md` | Перехід на схему БД v4 |
| `DescriptionsProject.md` | Живий стан проєкту (фази, roadmap) |
| `PROBLEMS.md` | Відомі проблеми і рішення |
