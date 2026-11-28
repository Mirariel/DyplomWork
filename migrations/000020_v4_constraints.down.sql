ALTER TABLE smart_orders
    DROP FOREIGN KEY fk_so_cred,
    DROP FOREIGN KEY fk_so_market,
    DROP FOREIGN KEY fk_so_order,
    DROP FOREIGN KEY fk_so_position,
    DROP FOREIGN KEY fk_so_trig_ord;
ALTER TABLE smart_orders
    DROP INDEX fk_so_cred,
    DROP INDEX fk_so_market,
    DROP INDEX fk_so_order,
    DROP INDEX fk_so_position,
    DROP INDEX fk_so_trig_ord;

ALTER TABLE positions
    DROP FOREIGN KEY fk_position_cred,
    DROP FOREIGN KEY fk_position_market;
ALTER TABLE positions
    DROP INDEX uq_positions_open_side,
    DROP INDEX uq_positions_closed,
    DROP INDEX idx_positions_hot,
    DROP INDEX idx_positions_closed_at,
    DROP INDEX fk_position_market,
    DROP COLUMN open_dedup_key;

ALTER TABLE trades
    DROP FOREIGN KEY fk_trade_cred,
    DROP FOREIGN KEY fk_trade_market,
    DROP FOREIGN KEY fk_trade_order;
ALTER TABLE trades
    DROP INDEX uq_trades_import,
    DROP INDEX idx_trades_order,
    DROP INDEX idx_trades_cred_time,
    DROP INDEX idx_trades_cred_market_time,
    DROP INDEX fk_trade_market;

ALTER TABLE orders
    DROP FOREIGN KEY fk_order_cred,
    DROP FOREIGN KEY fk_order_market,
    DROP FOREIGN KEY fk_order_bot;
ALTER TABLE orders
    DROP INDEX uq_orders_client_id,
    DROP INDEX idx_orders_cred_status,
    DROP INDEX idx_orders_archived,
    DROP INDEX fk_order_market,
    DROP INDEX fk_order_bot;

ALTER TABLE bot_grids DROP FOREIGN KEY fk_botgrid_bot;
ALTER TABLE dca_bot_configs DROP FOREIGN KEY fk_dcacfg_bot;
ALTER TABLE dca_bot_configs DROP INDEX idx_dcacfg_next_buy;
ALTER TABLE grid_bot_configs DROP FOREIGN KEY fk_gridcfg_bot;

ALTER TABLE bots
    DROP FOREIGN KEY fk_bot_cred,
    DROP FOREIGN KEY fk_bot_market;
ALTER TABLE bots
    DROP INDEX idx_bots_cred,
    DROP INDEX fk_bot_market;

ALTER TABLE markets
    DROP FOREIGN KEY fk_market_base,
    DROP FOREIGN KEY fk_market_quote;
ALTER TABLE markets
    DROP INDEX fk_market_base,
    DROP INDEX fk_market_quote;

ALTER TABLE balances
    DROP FOREIGN KEY fk_balance_cred,
    DROP FOREIGN KEY fk_balance_asset;
ALTER TABLE balances
    DROP INDEX fk_balance_asset;
