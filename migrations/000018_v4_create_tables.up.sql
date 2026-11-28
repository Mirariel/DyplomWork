-- =====================================================================
-- 000018 — schema v4, крок (a): нові таблиці + нові колонки.
-- Старі таблиці НЕ видаляються (це крок d, migrations/manual/).
-- FK / UNIQUE / generated column додаються в 000020 (крок c) — ПІСЛЯ
-- backfill (000019 + cmd/migrate-data), щоб constraints не блокували його.
--
-- Відхилення від schema_v4_recommended.sql (свідомі, див. PR):
--   * users.id та assets.id лишаються INT UNSIGNED (таблиці не в мапінгу;
--     зміна типу PK зачепила б усі FK на них). Тому asset_id/user_id — INT.
--   * credential_id* колонки NULLABLE до ручного розбору
--     _migration_manual_review (NOT NULL — migrations/manual/).
--   * positions.notional_usd — зберігає open_positions.trade_size /
--     position_history.max_size (інакше ці дані втрачаються, а формула
--     margin у 000017 від них залежить).
--   * trades.executed_at — DATETIME(3): spot_trades.traded_at був у мс,
--     а TIMESTAMP не приймає 0 і втрачає мілісекунди (дедуплікація).
--   * orders/smart_orders.leverage лишається (DECIMAL), бо UI показує
--     плече ордера; smart_orders.side/quantity лишаються — без них
--     сервіс не може розмістити ордер при спрацюванні.
-- =====================================================================

-- ---------------------------------------------------------------------
-- 0. assets.symbol 20 -> 30 символів.
--    У v3 історія/позиції зберігали символ у власних VARCHAR(30) і не
--    залежали від assets; у v4 кожен ринок має base_asset_id, тож символ
--    ринку (markets.symbol, 30) мусить влазити в assets.symbol. Інакше
--    INSERT IGNORE обрізає довгі символи біржі (напр. делістингований OKX
--    "GRAM-USDT-SWAP-OFF20260616-2", 28 симв.) і backfill/синк втрачають угоди.
-- ---------------------------------------------------------------------
ALTER TABLE assets MODIFY symbol VARCHAR(30) NOT NULL;

-- ---------------------------------------------------------------------
-- 1. external_api_credentials -> api_credentials (перейменування) + BIGINT id
-- ---------------------------------------------------------------------
ALTER TABLE credential_group_members DROP FOREIGN KEY fk_cgm_cred;

RENAME TABLE external_api_credentials TO api_credentials;

ALTER TABLE api_credentials
    MODIFY id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
    ADD INDEX idx_cred_exchange (exchange);

ALTER TABLE credential_group_members
    MODIFY credential_id BIGINT UNSIGNED NOT NULL;

ALTER TABLE credential_group_members
    ADD CONSTRAINT fk_cgm_cred FOREIGN KEY (credential_id)
        REFERENCES api_credentials(id) ON DELETE CASCADE;

-- ---------------------------------------------------------------------
-- 2. markets — торгові пари, прив'язані до конкретної біржі.
--    symbol = канонічний тікер застосунку ("BTC"); формат біржі
--    ("BTCUSDT", "BTC-USDT-SWAP") будують адаптери в services/exchange.
-- ---------------------------------------------------------------------
CREATE TABLE IF NOT EXISTS markets (
    id                  BIGINT UNSIGNED NOT NULL AUTO_INCREMENT PRIMARY KEY,
    exchange            VARCHAR(50)     NOT NULL,
    symbol              VARCHAR(30)     NOT NULL,
    base_asset_id       INT UNSIGNED    NOT NULL,
    quote_asset_id      INT UNSIGNED    NOT NULL,
    market_type         ENUM('spot','futures') NOT NULL DEFAULT 'spot',
    tick_size           DECIMAL(20,8)   NOT NULL DEFAULT 0,
    min_notional        DECIMAL(20,8)   NOT NULL DEFAULT 0,
    contract_multiplier DECIMAL(20,8)   NOT NULL DEFAULT 1,
    current_price       DECIMAL(20,8)   NOT NULL DEFAULT 0,
    price_updated_at    TIMESTAMP       NULL DEFAULT NULL,
    UNIQUE KEY uq_market_exchange_symbol (exchange, symbol, market_type)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;

-- ---------------------------------------------------------------------
-- 3. balances (замінює user_portfolios)
-- ---------------------------------------------------------------------
CREATE TABLE IF NOT EXISTS balances (
    id                BIGINT UNSIGNED NOT NULL AUTO_INCREMENT PRIMARY KEY,
    credential_id     BIGINT UNSIGNED NULL,     -- NULL лише для рядків у _migration_manual_review
    asset_id          INT UNSIGNED    NOT NULL,
    free              DECIMAL(20,8)   NOT NULL DEFAULT 0,
    locked            DECIMAL(20,8)   NOT NULL DEFAULT 0,
    avg_buy_price     DECIMAL(20,8)   NOT NULL DEFAULT 0,
    manually_set      TINYINT(1)      NOT NULL DEFAULT 0,
    updated_at        TIMESTAMP       NOT NULL DEFAULT CURRENT_TIMESTAMP ON UPDATE CURRENT_TIMESTAMP,
    legacy_portfolio_id INT UNSIGNED  NULL,     -- user_portfolios.id (ідемпотентний backfill)
    UNIQUE KEY uq_balance (credential_id, asset_id),
    UNIQUE KEY uq_balance_legacy (legacy_portfolio_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;

-- ---------------------------------------------------------------------
-- 4. trades — fills власних ордерів + імпортовані спот-угоди (order_id NULL)
-- ---------------------------------------------------------------------
CREATE TABLE IF NOT EXISTS trades (
    id                BIGINT UNSIGNED NOT NULL AUTO_INCREMENT PRIMARY KEY,
    credential_id     BIGINT UNSIGNED NULL,
    market_id         BIGINT UNSIGNED NOT NULL,
    order_id          BIGINT UNSIGNED NULL,
    exchange_trade_id VARCHAR(128)    DEFAULT NULL,
    side              ENUM('buy','sell') NOT NULL,
    execution_price   DECIMAL(20,8)   NOT NULL,
    executed_qty      DECIMAL(20,8)   NOT NULL,
    fee               DECIMAL(20,8)   NOT NULL DEFAULT 0,
    fee_asset         VARCHAR(20)     NOT NULL DEFAULT '',
    executed_at       DATETIME(3)     NOT NULL,
    legacy_spot_trade_id INT UNSIGNED NULL,
    UNIQUE KEY uq_trades_legacy (legacy_spot_trade_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;

-- ---------------------------------------------------------------------
-- 5. positions — open + closed в одній таблиці
-- ---------------------------------------------------------------------
CREATE TABLE IF NOT EXISTS positions (
    id             BIGINT UNSIGNED NOT NULL AUTO_INCREMENT PRIMARY KEY,
    credential_id  BIGINT UNSIGNED NULL,
    market_id      BIGINT UNSIGNED NOT NULL,
    side           ENUM('LONG','SHORT') NOT NULL,
    margin_mode    ENUM('cross','isolated') NOT NULL DEFAULT 'cross',
    leverage       DECIMAL(6,2)    NOT NULL DEFAULT 1,
    entry_price    DECIMAL(20,8)   NOT NULL DEFAULT 0,
    exit_price     DECIMAL(20,8)   NOT NULL DEFAULT 0,
    mark_price     DECIMAL(20,8)   NOT NULL DEFAULT 0,
    liq_price      DECIMAL(20,8)   NOT NULL DEFAULT 0,
    quantity       DECIMAL(20,8)   NOT NULL DEFAULT 0,
    notional_usd   DECIMAL(20,8)   NOT NULL DEFAULT 0,
    margin         DECIMAL(20,8)   NOT NULL DEFAULT 0,
    unrealized_pnl DECIMAL(20,8)   NOT NULL DEFAULT 0,
    realized_pnl   DECIMAL(20,8)   NOT NULL DEFAULT 0,
    fee            DECIMAL(20,8)   NOT NULL DEFAULT 0,
    status         ENUM('open','closed') NOT NULL DEFAULT 'open',
    comment        TEXT            NULL,
    opened_at      DATETIME        NULL,
    closed_at      DATETIME        NULL,
    created_at     TIMESTAMP       NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at     TIMESTAMP       NOT NULL DEFAULT CURRENT_TIMESTAMP ON UPDATE CURRENT_TIMESTAMP,
    legacy_source  ENUM('open_positions','position_history') NULL,
    legacy_id      INT UNSIGNED    NULL,
    UNIQUE KEY uq_positions_legacy (legacy_source, legacy_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;

-- ---------------------------------------------------------------------
-- 6. Конфіги ботів
-- ---------------------------------------------------------------------
CREATE TABLE IF NOT EXISTS grid_bot_configs (
    bot_id       BIGINT UNSIGNED NOT NULL PRIMARY KEY,
    price_low    DECIMAL(20,8)   NOT NULL,
    price_high   DECIMAL(20,8)   NOT NULL,
    grids_count  INT UNSIGNED    NOT NULL,
    qty_per_grid DECIMAL(20,8)   NOT NULL
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;

CREATE TABLE IF NOT EXISTS dca_bot_configs (
    bot_id          BIGINT UNSIGNED NOT NULL PRIMARY KEY,
    amount_usd      DECIMAL(20,8)   NOT NULL,
    interval_hours  INT UNSIGNED    NOT NULL,
    next_buy_at     TIMESTAMP       NOT NULL DEFAULT CURRENT_TIMESTAMP,
    total_invested  DECIMAL(20,8)   NOT NULL DEFAULT 0,
    total_quantity  DECIMAL(20,8)   NOT NULL DEFAULT 0,
    orders_placed   INT UNSIGNED    NOT NULL DEFAULT 0,
    legacy_dca_bot_id BIGINT UNSIGNED NULL,   -- dca_bots.id (id бота змінюється при злитті в bots)
    UNIQUE KEY uq_dcacfg_legacy (legacy_dca_bot_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;

-- ---------------------------------------------------------------------
-- 7. Таблиці, що змінюються "на місці": нові колонки; старі колонки
--    стають NULLABLE (новий код їх не пише), видаляються в кроці d.
-- ---------------------------------------------------------------------
ALTER TABLE orders
    MODIFY credential_id BIGINT UNSIGNED NULL,
    MODIFY user_id   BIGINT UNSIGNED NULL,
    MODIFY exchange  VARCHAR(50) NULL,
    MODIFY symbol    VARCHAR(20) NULL,
    MODIFY category  ENUM('spot','futures') NULL DEFAULT NULL,
    MODIFY type      ENUM('market','limit','trailing_stop','trigger','scaled') NOT NULL,
    CHANGE leverage leverage_legacy VARCHAR(10) NULL,
    ADD COLUMN market_id       BIGINT UNSIGNED NULL AFTER credential_id,
    ADD COLUMN bot_id          BIGINT UNSIGNED NULL AFTER market_id,
    ADD COLUMN client_order_id VARCHAR(64)     NULL AFTER exchange_order_id,
    ADD COLUMN pos_side        ENUM('net','long','short') NULL DEFAULT NULL AFTER side,
    ADD COLUMN leverage        DECIMAL(6,2)    NULL AFTER type,
    ADD COLUMN archived_at     TIMESTAMP       NULL DEFAULT NULL AFTER error_message;

ALTER TABLE smart_orders
    MODIFY credential_id BIGINT UNSIGNED NULL,
    MODIFY user_id   BIGINT UNSIGNED NULL,
    MODIFY exchange  VARCHAR(50) NULL,
    MODIFY symbol    VARCHAR(20) NULL,
    MODIFY category  ENUM('spot','futures') NULL DEFAULT NULL,
    CHANGE leverage leverage_legacy VARCHAR(10) NULL,
    ADD COLUMN market_id   BIGINT UNSIGNED NULL AFTER credential_id,
    ADD COLUMN order_id    BIGINT UNSIGNED NULL AFTER market_id,
    ADD COLUMN position_id BIGINT UNSIGNED NULL AFTER order_id,
    ADD COLUMN leverage    DECIMAL(6,2)    NULL AFTER quantity;

ALTER TABLE bots
    MODIFY user_id      BIGINT UNSIGNED NULL,
    MODIFY exchange     VARCHAR(50) NULL,
    MODIFY symbol       VARCHAR(20) NULL,
    MODIFY category     ENUM('spot','futures') NULL DEFAULT NULL,
    MODIFY price_low    DECIMAL(20,8) NULL,
    MODIFY price_high   DECIMAL(20,8) NULL,
    MODIFY grids        INT UNSIGNED NULL,
    MODIFY qty_per_grid DECIMAL(20,8) NULL,
    ADD COLUMN credential_id BIGINT UNSIGNED NULL AFTER id,
    ADD COLUMN market_id     BIGINT UNSIGNED NULL AFTER credential_id,
    ADD COLUMN bot_type      ENUM('grid','dca','arbitrage','rebalancing') NOT NULL DEFAULT 'grid' AFTER market_id,
    ADD COLUMN params        JSON NULL AFTER error_message;

-- ---------------------------------------------------------------------
-- 8. Рядки, яким неможливо однозначно визначити credential_id
--    (кілька ключів однієї біржі в одного користувача). Заповнює
--    cmd/migrate-data; resolved_credential_id проставляє людина,
--    після чого `migrate-data -apply-resolved` переносить рішення.
-- ---------------------------------------------------------------------
CREATE TABLE IF NOT EXISTS _migration_manual_review (
    id                     BIGINT UNSIGNED NOT NULL AUTO_INCREMENT PRIMARY KEY,
    source_table           VARCHAR(64)     NOT NULL,   -- стара таблиця (user_portfolios, position_history, ...)
    source_id              BIGINT UNSIGNED NOT NULL,   -- id в старій таблиці
    target_table           VARCHAR(64)     NOT NULL,   -- нова таблиця (balances, positions, ...)
    target_id              BIGINT UNSIGNED NULL,       -- id нового рядка з credential_id = NULL
    user_id                BIGINT UNSIGNED NOT NULL,
    exchange               VARCHAR(50)     NOT NULL,
    candidate_credential_ids VARCHAR(255)  NOT NULL,   -- "3,7"
    resolved_credential_id BIGINT UNSIGNED NULL,
    resolution_note        VARCHAR(255)    NULL,
    resolved_at            TIMESTAMP       NULL DEFAULT NULL,
    created_at             TIMESTAMP       NOT NULL DEFAULT CURRENT_TIMESTAMP,
    UNIQUE KEY uq_review_source (source_table, source_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;
