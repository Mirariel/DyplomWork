-- 000019 down: відкат кроку (b).
-- 1) Заповнює legacy-колонки orders/smart_orders/bots з нових колонок
--    (рядки, створені вже кодом v4, мають їх NULL) — інакше 000018 down
--    не зможе повернути NOT NULL.
-- 2) DCA-боти, створені після переходу на v4, переносяться назад у dca_bots.
-- 3) Видаляє дані, заповнені backfill'ом (структура — в 000018 down).
-- orders.credential_id, проставлений backfill'ом, лишається: колонка
-- існувала і до v4, значення коректні.

UPDATE orders o
JOIN api_credentials c ON c.id = o.credential_id
JOIN markets m         ON m.id = o.market_id
SET o.user_id  = COALESCE(o.user_id, c.user_id),
    o.exchange = COALESCE(o.exchange, c.exchange),
    o.symbol   = COALESCE(o.symbol, m.symbol),
    o.category = COALESCE(o.category, m.market_type),
    o.leverage_legacy = COALESCE(o.leverage_legacy,
        IF(o.leverage IS NULL, '', CONCAT(TRIM(TRAILING '.' FROM TRIM(TRAILING '0' FROM o.leverage)), 'x')));

UPDATE smart_orders s
JOIN api_credentials c ON c.id = s.credential_id
JOIN markets m         ON m.id = s.market_id
SET s.user_id  = COALESCE(s.user_id, c.user_id),
    s.exchange = COALESCE(s.exchange, c.exchange),
    s.symbol   = COALESCE(s.symbol, m.symbol),
    s.category = COALESCE(s.category, m.market_type),
    s.leverage_legacy = COALESCE(s.leverage_legacy,
        IF(s.leverage IS NULL, '', CONCAT(TRIM(TRAILING '.' FROM TRIM(TRAILING '0' FROM s.leverage)), 'x')));

UPDATE orders       SET leverage_legacy = '' WHERE leverage_legacy IS NULL;
UPDATE smart_orders SET leverage_legacy = '' WHERE leverage_legacy IS NULL;

-- grid-боти, створені кодом v4
UPDATE bots b
JOIN api_credentials c  ON c.id = b.credential_id
JOIN markets m          ON m.id = b.market_id
JOIN grid_bot_configs g ON g.bot_id = b.id
SET b.user_id      = COALESCE(b.user_id, c.user_id),
    b.exchange     = COALESCE(b.exchange, c.exchange),
    b.symbol       = COALESCE(b.symbol, m.symbol),
    b.category     = COALESCE(b.category, m.market_type),
    b.price_low    = COALESCE(b.price_low, g.price_low),
    b.price_high   = COALESCE(b.price_high, g.price_high),
    b.grids        = COALESCE(b.grids, g.grids_count),
    b.qty_per_grid = COALESCE(b.qty_per_grid, g.qty_per_grid)
WHERE b.bot_type = 'grid';

-- DCA-боти, створені кодом v4 (legacy_dca_bot_id IS NULL), — назад у dca_bots;
-- для мігрованих — актуалізуємо статистику в dca_bots
INSERT INTO dca_bots (user_id, exchange, symbol, category, amount_usd, interval_hours, next_buy_at,
                      status, total_invested, total_quantity, orders_placed, error_message, created_at)
SELECT c.user_id, c.exchange, m.symbol, m.market_type, d.amount_usd, d.interval_hours, d.next_buy_at,
       IF(b.status = 'running', 'running', 'stopped'), d.total_invested, d.total_quantity, d.orders_placed,
       b.error_message, b.created_at
FROM bots b
JOIN dca_bot_configs d ON d.bot_id = b.id
JOIN api_credentials c ON c.id = b.credential_id
JOIN markets m         ON m.id = b.market_id
WHERE b.bot_type = 'dca' AND d.legacy_dca_bot_id IS NULL;

UPDATE dca_bots o
JOIN dca_bot_configs d ON d.legacy_dca_bot_id = o.id
JOIN bots b            ON b.id = d.bot_id
SET o.status = IF(b.status = 'running', 'running', 'stopped'),
    o.next_buy_at = d.next_buy_at,
    o.total_invested = d.total_invested,
    o.total_quantity = d.total_quantity,
    o.orders_placed = d.orders_placed,
    o.error_message = b.error_message;

-- bots, яким не вдалося відновити legacy-колонки (credential_id NULL і т.п.),
-- та всі DCA-рядки в bots прибираються; grid-боти до v4 мали ці колонки.
DELETE FROM dca_bot_configs;
DELETE FROM grid_bot_configs;
DELETE FROM bots WHERE bot_type <> 'grid' OR price_low IS NULL OR user_id IS NULL;

DELETE FROM _migration_manual_review;
DELETE FROM trades;
DELETE FROM positions;
DELETE FROM balances;
UPDATE orders       SET market_id = NULL, leverage = NULL;
UPDATE smart_orders SET market_id = NULL, leverage = NULL;
UPDATE bots         SET market_id = NULL, credential_id = NULL;
DELETE FROM markets;
