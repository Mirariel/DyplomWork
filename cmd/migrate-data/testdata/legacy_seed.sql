-- Синтетичні дані у СТАРІЙ схемі (після 000017) для репетиції v4-міграції
-- і для smoke-тесту cmd/migrate-data. Сценарії:
--   user 1 (alice): по ОДНОМУ ключу на binance і okx  -> автоматичний backfill
--   user 2 (bob)  : ДВА ключі binance + один bybit     -> binance-рядки йдуть
--                   у _migration_manual_review, bybit — автоматично
--   user 3 (carol): ключ є, але неактивний (is_active=0) -> все одно однозначний
--   user 4 (dave) : дані є, ключа на біржу немає        -> manual review без кандидатів
SET FOREIGN_KEY_CHECKS = 0;

INSERT INTO users (id, username, email, password) VALUES
 (1,'alice','alice@test.local','x'),
 (2,'bob','bob@test.local','x'),
 (3,'carol','carol@test.local','x'),
 (4,'dave','dave@test.local','x');

INSERT INTO external_api_credentials
 (id, user_id, exchange, label, api_key_hint, api_key_encrypted, api_secret_encrypted, passphrase_encrypted, is_active) VALUES
 (1, 1, 'binance', 'main',   'abcd••••0001', 'enc', 'enc', NULL,  1),
 (2, 1, 'okx',     '',       'abcd••••0002', 'enc', 'enc', 'enc', 1),
 (3, 2, 'binance', 'main',   'abcd••••0003', 'enc', 'enc', NULL,  1),
 (4, 2, 'binance', 'hedge',  'abcd••••0004', 'enc', 'enc', NULL,  1),
 (5, 2, 'bybit',   '',       'abcd••••0005', 'enc', 'enc', NULL,  1),
 (6, 3, 'okx',     'old',    'abcd••••0006', 'enc', 'enc', 'enc', 0);

UPDATE assets SET current_price = 65000 WHERE symbol = 'BTC';
UPDATE assets SET current_price = 3000  WHERE symbol = 'ETH';
UPDATE assets SET current_price = 1     WHERE symbol = 'USDT';
INSERT INTO assets (symbol, name, current_price) VALUES ('ZZZ','ZZZ', 0.5);

-- user_portfolios
INSERT INTO user_portfolios (id, user_id, asset_id, exchange, quantity, avg_buy_price, manually_set) VALUES
 (1, 1, (SELECT id FROM assets WHERE symbol='BTC'),  'binance', 0.5,  40000, 0),
 (2, 1, (SELECT id FROM assets WHERE symbol='USDT'), 'okx',     1200, 1,     0),
 (3, 2, (SELECT id FROM assets WHERE symbol='ETH'),  'binance', 3,    2500,  1),
 (4, 2, (SELECT id FROM assets WHERE symbol='ZZZ'),  'bybit',   100,  0.4,   0),
 (5, 4, (SELECT id FROM assets WHERE symbol='BTC'),  'gate',    0.1,  0,     0);

-- open_positions
INSERT INTO open_positions (id, user_id, asset_id, symbol, exchange, side, margin_mode, entry_price, mark_price, quantity, pnl, leverage, liq_price, margin, trade_size, comment) VALUES
 (1, 1, (SELECT id FROM assets WHERE symbol='BTC'), 'BTC', 'okx',     'LONG',  'isolated', 60000, 65000, 0.1, 500, '10x', 55000, 600, 6000, 'swing'),
 (2, 2, (SELECT id FROM assets WHERE symbol='ETH'), 'ETH', 'binance', 'SHORT', 'cross',    3200,  3000,  1,   200, '5x',  0,     640, 3200, NULL),
 (3, 2, (SELECT id FROM assets WHERE symbol='ETH'), 'ETH', 'bybit',   'LONG',  'CROSS',    2900,  3000,  2,   200, '0x',  0,     0,   5800, NULL);

-- position_history
INSERT INTO position_history (id, user_id, symbol, side, margin_mode, leverage, entry_price, exit_price, quantity, realized_pnl, fee, max_size, margin, opened_at, closed_at, exchange, comment) VALUES
 (1, 1, 'BTC', 'LONG',  'isolated', '10x', 50000, 55000, 0.1, 500,  2.5, 5000, 500, '2026-10-01 10:00:00', '2026-10-02 10:00:00', 'okx',     'tp hit'),
 (2, 1, 'BTC', 'SHORT', 'cross',    '0x',  56000, 57000, 0.1, -100, 1.1, 5600, 0,   NULL,                  '2026-10-03 10:00:00', 'okx',     NULL),
 (3, 2, 'ETH', 'LONG',  'cross',    '3x',  2000,  2100,  1,   100,  0.5, 2000, 666.66666667, '2026-10-01 09:00:00', '2026-10-05 09:00:00', 'binance', NULL),
 (4, 3, 'SOL', 'LONG',  'isolated', '2.5x',100,   110,   10,  100,  0.2, 1000, 400, '2026-09-01 09:00:00', '2026-09-02 09:00:00', 'okx',     NULL);

-- futures_positions (мертва таблиця, але дані перевіряємо)
INSERT INTO futures_positions (user_id, exchange, symbol, side, size, entry_price, mark_price, unrealized_pnl, leverage, margin_type) VALUES
 (1, 'okx', 'BTC', 'LONG', 0.1, 60000, 65000, 500, 10, 'isolated');

-- spot_trades
INSERT INTO spot_trades (id, user_id, exchange, symbol, side, quantity, price, fee, fee_asset, traded_at) VALUES
 (1, 1, 'binance', 'BTC', 'buy',  0.5, 40000, 0.0005, 'BTC', 1759312800123),
 (2, 2, 'binance', 'ETH', 'buy',  3,   2500,  0.003,  'ETH', 1759312800456),
 (3, 2, 'bybit',   'ZZZ', 'sell', 10,  0.4,   0.004,  'USDT',1759312801000),
 (4, 1, 'binance', 'BTC', 'sell', 0.1, 0,     0,      '',    0);

-- orders (у частини вже є credential_id з 000014, у частини — ні)
INSERT INTO orders (id, user_id, credential_id, exchange, exchange_order_id, symbol, side, type, category, leverage, quantity, price, filled_qty, avg_price, status) VALUES
 (1, 1, 1,    'binance', 'B-1', 'BTC', 'buy',  'market', 'spot',    '',    0.5, 0,     0.5, 40000, 'filled'),
 (2, 1, NULL, 'okx',     'O-1', 'BTC', 'buy',  'limit',  'futures', '10x', 0.1, 60000, 0,   0,     'new'),
 (3, 2, NULL, 'binance', 'B-2', 'ETH', 'sell', 'limit',  'futures', '5x',  1,   3300,  0,   0,     'cancelled'),
 (4, 2, 4,    'binance', NULL,  'ETH', 'buy',  'market', 'spot',    '',    1,   0,     0,   0,     'rejected');

-- smart_orders
INSERT INTO smart_orders (id, user_id, credential_id, exchange, symbol, side, category, leverage, quantity, type, trigger_price, callback_rate, peak_price, status, triggered_order_id) VALUES
 (1, 1, 2,    'okx',     'BTC', 'sell', 'futures', '10x', 0.1, 'stop_loss',     55000, 0,   0,    'active',    NULL),
 (2, 2, NULL, 'binance', 'ETH', 'buy',  'spot',    '',    1,   'trailing_stop', 0,     1.5, 2900, 'active',    NULL),
 (3, 1, NULL, 'binance', 'BTC', 'sell', 'spot',    '',    0.5, 'take_profit',   70000, 0,   0,    'triggered', 1);

-- bots (grid) + bot_grids
INSERT INTO bots (id, user_id, exchange, symbol, category, price_low, price_high, grids, qty_per_grid, status, total_profit) VALUES
 (1, 1, 'binance', 'BTC', 'spot', 60000, 70000, 10, 0.001, 'stopped', 12.5),
 (2, 2, 'binance', 'ETH', 'spot', 2000,  3000,  5,  0.1,   'running', 3);
INSERT INTO bot_grids (bot_id, level, price, side, exchange_order_id, status) VALUES
 (1, 0, 60000, 'buy',  NULL,  'cancelled'),
 (2, 0, 2000,  'buy',  'G-1', 'open'),
 (2, 1, 2250,  'sell', 'G-2', 'open');

-- dca_bots (id збігаються з bots.id — перевірка, що злиття не ламає FK bot_grids)
INSERT INTO dca_bots (id, user_id, exchange, symbol, category, amount_usd, interval_hours, next_buy_at, status, total_invested, total_quantity, orders_placed) VALUES
 (1, 1, 'okx',     'ETH', 'spot', 50, 24, '2026-12-01 00:00:00', 'running', 500, 0.2, 10),
 (2, 2, 'binance', 'BTC', 'spot', 20, 12, '2026-12-01 00:00:00', 'stopped', 40,  0.001, 2);

-- portfolio_snapshots — не змінюється
INSERT INTO portfolio_snapshots (user_id, exchange, total_value, spot_value, futures_pnl, snapshot_at) VALUES
 (1, 'binance', 32500, 32500, 0, '2026-11-01 00:00:00');

SET FOREIGN_KEY_CHECKS = 1;

-- Довгий символ делістингованого інструменту OKX (28 симв.): у v3 зберігався
-- в position_history.symbol VARCHAR(30); у v4 мусить пройти через assets/markets.
SET FOREIGN_KEY_CHECKS = 0;
INSERT INTO position_history (id, user_id, symbol, side, margin_mode, leverage, entry_price, exit_price, quantity, realized_pnl, fee, max_size, margin, opened_at, closed_at, exchange) VALUES
 (5, 1, 'GRAM-USDT-SWAP-OFF20260616-2', 'SHORT', 'cross', '30x', 2.355, 2.353, 248, 0.0616652, 0.58, 584.04, 19.47, '2026-05-11 10:00:00', '2026-05-12 10:00:00', 'okx');
SET FOREIGN_KEY_CHECKS = 1;
