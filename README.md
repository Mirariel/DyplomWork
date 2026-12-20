# TradeTracker

Мультибіржовий криптовалютний портфельний трекер з торгівлею, smart orders, grid- і DCA-ботами
та аналітикою. Дипломний проєкт.

- **Біржі:** Binance, OKX, Bybit (синк і торгівля); Gate.io, Kraken, KuCoin (синк портфеля)
- **Backend:** Go, 4 сервіси зі спільною БД (api-gateway, market-data, trading, analytics), Fiber, sqlx, NATS
- **Сховища:** MySQL 8 (основне), Redis (кеш цін)
- **Frontend:** React 18, Vite, TypeScript, Tailwind
- **Моніторинг:** Prometheus, Grafana

## Швидкий старт

```bash
cp .env.example .env          # заповнити JWT_SECRET (від 32 символів) і APP_KEY (рівно 32)
docker compose up --build -d  # 11 контейнерів, міграції застосовуються автоматично
```

Відкрити http://localhost:3000, зареєструватися й додати API-ключ біржі (лише права на читання й
торгівлю, без виведення коштів).

## Документація

| Документ | Зміст |
|---|---|
| [docs/getting-started.md](docs/getting-started.md) | Запуск, тести, міграції |
| [docs/architecture.md](docs/architecture.md) | Архітектура, структура коду, база даних |
| [docs/api-reference.md](docs/api-reference.md) | HTTP- і WebSocket-API |
| [docs/trading-guide.md](docs/trading-guide.md) | Ордери, smart orders, боти |
| [docs/exchange-adapters.md](docs/exchange-adapters.md) | Інтеграція бірж |
| [docs/schema-v4-migration.md](docs/schema-v4-migration.md) | Перехід на схему БД v4 |
| [DescriptionsProject.md](DescriptionsProject.md) | Стан проєкту, технічний борг, наступні кроки |
| [PROBLEMS.md](PROBLEMS.md) | Проблеми, з якими стикались, і уроки |
