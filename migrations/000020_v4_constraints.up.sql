-- =====================================================================
-- 000020 — schema v4, крок (c): FK, UNIQUE, generated column, індекси.
-- Застосовується ПІСЛЯ backfill (000019 + cmd/migrate-data).
--
-- Свідомо НЕ додається тут:
--   * NOT NULL на credential_id (balances/trades/positions/orders/
--     smart_orders/bots) — поки _migration_manual_review не розібрана;
--     окремий ручний крок migrations/manual/001_credential_not_null.
--   * CHECK (order_id IS NOT NULL OR position_id IS NOT NULL) на
--     smart_orders — існуючі смарт-ордери прив'язані до символу, а не до
--     ордера/позиції; constraint впав би на реальних даних.
--   * orders.status VARCHAR -> ENUM — у старих даних може бути довільний
--     рядок; конверсія в STRICT-режимі зупинила б auto-migrate на старті.
-- FK на credential_id допускають NULL (рядки на ручному розборі).
-- =====================================================================

-- balances: поточний стан, CASCADE від ключа (як у схемі v4)
ALTER TABLE balances
    ADD CONSTRAINT fk_balance_cred  FOREIGN KEY (credential_id) REFERENCES api_credentials(id) ON DELETE CASCADE,
    ADD CONSTRAINT fk_balance_asset FOREIGN KEY (asset_id)      REFERENCES assets(id);

ALTER TABLE markets
    ADD CONSTRAINT fk_market_base  FOREIGN KEY (base_asset_id)  REFERENCES assets(id),
    ADD CONSTRAINT fk_market_quote FOREIGN KEY (quote_asset_id) REFERENCES assets(id);

-- bots (індекс по status вже є: idx_bots_running з 000004)
ALTER TABLE bots
    ADD CONSTRAINT fk_bot_cred   FOREIGN KEY (credential_id) REFERENCES api_credentials(id) ON DELETE RESTRICT,
    ADD CONSTRAINT fk_bot_market FOREIGN KEY (market_id)     REFERENCES markets(id),
    ADD INDEX idx_bots_cred (credential_id);

ALTER TABLE grid_bot_configs
    ADD CONSTRAINT fk_gridcfg_bot FOREIGN KEY (bot_id) REFERENCES bots(id) ON DELETE CASCADE;

ALTER TABLE dca_bot_configs
    ADD CONSTRAINT fk_dcacfg_bot FOREIGN KEY (bot_id) REFERENCES bots(id) ON DELETE CASCADE,
    ADD INDEX idx_dcacfg_next_buy (next_buy_at);

ALTER TABLE bot_grids
    ADD CONSTRAINT fk_botgrid_bot FOREIGN KEY (bot_id) REFERENCES bots(id) ON DELETE CASCADE;

-- orders
ALTER TABLE orders
    ADD CONSTRAINT fk_order_cred   FOREIGN KEY (credential_id) REFERENCES api_credentials(id) ON DELETE RESTRICT,
    ADD CONSTRAINT fk_order_market FOREIGN KEY (market_id)     REFERENCES markets(id),
    ADD CONSTRAINT fk_order_bot    FOREIGN KEY (bot_id)        REFERENCES bots(id),
    ADD UNIQUE KEY uq_orders_client_id (credential_id, client_order_id),
    ADD INDEX idx_orders_cred_status (credential_id, status),
    ADD INDEX idx_orders_archived (archived_at);

-- trades
ALTER TABLE trades
    ADD CONSTRAINT fk_trade_cred   FOREIGN KEY (credential_id) REFERENCES api_credentials(id) ON DELETE RESTRICT,
    ADD CONSTRAINT fk_trade_market FOREIGN KEY (market_id)     REFERENCES markets(id),
    ADD CONSTRAINT fk_trade_order  FOREIGN KEY (order_id)      REFERENCES orders(id) ON DELETE RESTRICT,
    -- дедуплікація імпорту з біржі (як колишній uq_spot_trade)
    ADD UNIQUE KEY uq_trades_import (credential_id, market_id, side, executed_at, executed_qty),
    ADD INDEX idx_trades_order (order_id),
    ADD INDEX idx_trades_cred_time (credential_id, executed_at),
    ADD INDEX idx_trades_cred_market_time (credential_id, market_id, executed_at);

-- positions
ALTER TABLE positions
    ADD COLUMN open_dedup_key VARCHAR(80) GENERATED ALWAYS AS (
        CASE WHEN status = 'open'
             THEN CONCAT(credential_id, '-', market_id, '-', side)
             ELSE NULL END
    ) STORED,
    ADD CONSTRAINT fk_position_cred   FOREIGN KEY (credential_id) REFERENCES api_credentials(id) ON DELETE RESTRICT,
    ADD CONSTRAINT fk_position_market FOREIGN KEY (market_id)     REFERENCES markets(id),
    ADD INDEX idx_positions_hot (credential_id, status),
    ADD UNIQUE KEY uq_positions_open_side (open_dedup_key),
    -- ідемпотентний імпорт закритих угод (як колишній uq_pos_hist);
    -- для open closed_at = NULL, тож ключ на них не діє
    ADD UNIQUE KEY uq_positions_closed (credential_id, market_id, closed_at, realized_pnl),
    ADD INDEX idx_positions_closed_at (status, closed_at);

-- smart_orders
ALTER TABLE smart_orders
    ADD CONSTRAINT fk_so_cred     FOREIGN KEY (credential_id) REFERENCES api_credentials(id) ON DELETE RESTRICT,
    ADD CONSTRAINT fk_so_market   FOREIGN KEY (market_id)     REFERENCES markets(id),
    ADD CONSTRAINT fk_so_order    FOREIGN KEY (order_id)      REFERENCES orders(id),
    ADD CONSTRAINT fk_so_position FOREIGN KEY (position_id)   REFERENCES positions(id),
    ADD CONSTRAINT fk_so_trig_ord FOREIGN KEY (triggered_order_id) REFERENCES orders(id);
