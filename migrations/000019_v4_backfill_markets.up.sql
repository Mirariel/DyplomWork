-- =====================================================================
-- 000019 — schema v4, крок (b), однозначна частина backfill (чистий SQL).
-- Пара (exchange, symbol, market_type) однозначно визначає ринок, тому
-- просто INSERT IGNORE унікальних комбінацій з усіх старих таблиць.
-- Неоднозначна частина (credential_id) — Go-інструмент cmd/migrate-data,
-- який cmd/migrate викликає МІЖ 000019 і 000020.
--
-- markets.symbol = канонічний тікер застосунку ("BTC"), quote = USDT
-- (усі адаптери нормалізують символ до base-тікера, котирування — USDT).
-- Ідемпотентно: повторний прогін нічого не дублює.
-- =====================================================================

INSERT IGNORE INTO assets (symbol, name) VALUES ('USDT', 'Tether');

-- Усі символи, що трапляються в старих таблицях, мають існувати в assets
INSERT IGNORE INTO assets (symbol, name)
SELECT DISTINCT s.symbol, s.symbol FROM (
    SELECT symbol FROM open_positions
    UNION SELECT symbol FROM position_history
    UNION SELECT symbol FROM futures_positions
    UNION SELECT symbol FROM spot_trades
    UNION SELECT symbol FROM orders       WHERE symbol IS NOT NULL
    UNION SELECT symbol FROM smart_orders WHERE symbol IS NOT NULL
    UNION SELECT symbol FROM bots         WHERE symbol IS NOT NULL
    UNION SELECT symbol FROM dca_bots
) s
WHERE s.symbol <> '';

-- Унікальні ринки (exchange, symbol, market_type)
INSERT IGNORE INTO markets (exchange, symbol, base_asset_id, quote_asset_id, market_type)
SELECT src.exchange, src.symbol, a.id, q.id, src.market_type
FROM (
    SELECT up.exchange, a2.symbol, 'spot' AS market_type
      FROM user_portfolios up JOIN assets a2 ON a2.id = up.asset_id
    UNION SELECT exchange, symbol, 'futures' FROM open_positions
    UNION SELECT exchange, symbol, 'futures' FROM position_history
    UNION SELECT exchange, symbol, 'futures' FROM futures_positions
    UNION SELECT exchange, symbol, 'spot'    FROM spot_trades
    UNION SELECT exchange, symbol, COALESCE(category, 'spot') FROM orders       WHERE symbol IS NOT NULL AND exchange IS NOT NULL
    UNION SELECT exchange, symbol, COALESCE(category, 'spot') FROM smart_orders WHERE symbol IS NOT NULL AND exchange IS NOT NULL
    UNION SELECT exchange, symbol, COALESCE(category, 'spot') FROM bots         WHERE symbol IS NOT NULL AND exchange IS NOT NULL
    UNION SELECT exchange, symbol, category FROM dca_bots
) src
JOIN assets a ON a.symbol = src.symbol
JOIN assets q ON q.symbol = 'USDT'
WHERE src.symbol <> '';

-- Ціни переїжджають з assets у markets (ціна була глобальна на символ —
-- переносимо 1:1 у кожен ринок цього активу; логіку не змінюємо)
UPDATE markets m
JOIN assets a ON a.id = m.base_asset_id
SET m.current_price    = a.current_price,
    m.price_updated_at = a.price_updated_at
WHERE m.current_price = 0;
