-- =====================================================================
-- ЗАСТОСУВАТИ ВРУЧНУ ПІСЛЯ ПЕРЕВІРКИ ПРОДАКШН-ДАНИХ.
-- Крок (d) схеми v4: видалення старих таблиць і legacy-колонок.
-- НЕЗВОРОТНО для даних — спершу mysqldump. Не класти в migrations/.
-- =====================================================================
DROP TABLE IF EXISTS spot_trades;
DROP TABLE IF EXISTS futures_positions;
DROP TABLE IF EXISTS open_positions;
DROP TABLE IF EXISTS position_history;
DROP TABLE IF EXISTS user_portfolios;
DROP TABLE IF EXISTS transactions;
DROP TABLE IF EXISTS dca_bots;

ALTER TABLE orders
    DROP INDEX idx_orders_user_id,
    DROP INDEX idx_orders_user_status,
    DROP COLUMN user_id, DROP COLUMN exchange, DROP COLUMN symbol,
    DROP COLUMN category, DROP COLUMN leverage_legacy;

ALTER TABLE smart_orders
    DROP INDEX idx_smart_orders_user,
    DROP COLUMN user_id, DROP COLUMN exchange, DROP COLUMN symbol,
    DROP COLUMN category, DROP COLUMN leverage_legacy;

ALTER TABLE bots
    DROP INDEX idx_bots_user,
    DROP COLUMN user_id, DROP COLUMN exchange, DROP COLUMN symbol, DROP COLUMN category,
    DROP COLUMN price_low, DROP COLUMN price_high, DROP COLUMN grids, DROP COLUMN qty_per_grid;

ALTER TABLE assets
    DROP COLUMN current_price,
    DROP COLUMN price_updated_at;

-- службові колонки ідемпотентного backfill
ALTER TABLE balances        DROP INDEX uq_balance_legacy,  DROP COLUMN legacy_portfolio_id;
ALTER TABLE trades          DROP INDEX uq_trades_legacy,   DROP COLUMN legacy_spot_trade_id;
ALTER TABLE positions       DROP INDEX uq_positions_legacy, DROP COLUMN legacy_source, DROP COLUMN legacy_id;
ALTER TABLE dca_bot_configs DROP INDEX uq_dcacfg_legacy,   DROP COLUMN legacy_dca_bot_id;
