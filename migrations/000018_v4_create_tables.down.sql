-- 000018 down: прибирає нові таблиці/колонки й повертає старі назви/типи.
-- Перед цим 000019 down уже заповнив legacy-колонки orders/smart_orders/
-- bots з нових (щоб NOT NULL нижче не впав) і переніс нові DCA-боти
-- назад у dca_bots.
-- УВАГА: дані, записані ПІСЛЯ переходу на v4 лише в нові таблиці
-- (balances/positions/trades), назад у старі таблиці не копіюються —
-- старі таблиці лишаються знімком на момент міграції; після rollback
-- їх оновить звичайний синк з бірж.

DROP TABLE IF EXISTS _migration_manual_review;
DROP TABLE IF EXISTS dca_bot_configs;
DROP TABLE IF EXISTS grid_bot_configs;
DROP TABLE IF EXISTS positions;
DROP TABLE IF EXISTS trades;
DROP TABLE IF EXISTS balances;
DROP TABLE IF EXISTS markets;

ALTER TABLE bots
    DROP COLUMN params,
    DROP COLUMN bot_type,
    DROP COLUMN market_id,
    DROP COLUMN credential_id,
    MODIFY user_id      BIGINT UNSIGNED NOT NULL,
    MODIFY exchange     VARCHAR(50) NOT NULL,
    MODIFY symbol       VARCHAR(20) NOT NULL,
    MODIFY category     ENUM('spot','futures') NOT NULL DEFAULT 'spot',
    MODIFY price_low    DECIMAL(20,8) NOT NULL,
    MODIFY price_high   DECIMAL(20,8) NOT NULL,
    MODIFY grids        INT UNSIGNED NOT NULL,
    MODIFY qty_per_grid DECIMAL(20,8) NOT NULL;

ALTER TABLE smart_orders
    DROP COLUMN leverage,
    DROP COLUMN position_id,
    DROP COLUMN order_id,
    DROP COLUMN market_id,
    CHANGE leverage_legacy leverage VARCHAR(10) NOT NULL DEFAULT '' AFTER category,
    MODIFY user_id   BIGINT UNSIGNED NOT NULL,
    MODIFY exchange  VARCHAR(50) NOT NULL,
    MODIFY symbol    VARCHAR(20) NOT NULL,
    MODIFY category  ENUM('spot','futures') NOT NULL DEFAULT 'spot',
    MODIFY credential_id INT UNSIGNED NULL;

ALTER TABLE orders
    DROP COLUMN archived_at,
    DROP COLUMN leverage,
    DROP COLUMN pos_side,
    DROP COLUMN client_order_id,
    DROP COLUMN bot_id,
    DROP COLUMN market_id,
    CHANGE leverage_legacy leverage VARCHAR(10) NOT NULL DEFAULT '' AFTER category,
    MODIFY type      ENUM('market','limit') NOT NULL,
    MODIFY user_id   BIGINT UNSIGNED NOT NULL,
    MODIFY exchange  VARCHAR(50) NOT NULL,
    MODIFY symbol    VARCHAR(20) NOT NULL,
    MODIFY category  ENUM('spot','futures') NOT NULL DEFAULT 'spot',
    MODIFY credential_id INT UNSIGNED NULL;

ALTER TABLE credential_group_members DROP FOREIGN KEY fk_cgm_cred;
ALTER TABLE credential_group_members MODIFY credential_id INT UNSIGNED NOT NULL;

ALTER TABLE api_credentials
    DROP INDEX idx_cred_exchange,
    MODIFY id INT UNSIGNED NOT NULL AUTO_INCREMENT;

RENAME TABLE api_credentials TO external_api_credentials;

ALTER TABLE credential_group_members
    ADD CONSTRAINT fk_cgm_cred FOREIGN KEY (credential_id)
        REFERENCES external_api_credentials(id) ON DELETE CASCADE;

-- assets.symbol назад до 20 символів: довші символи з'являються лише у v4
-- (до цього їх обрізав INSERT IGNORE), на них уже ніщо не посилається —
-- markets/balances видалені вище.
DELETE FROM assets WHERE CHAR_LENGTH(symbol) > 20;
ALTER TABLE assets MODIFY symbol VARCHAR(20) NOT NULL;
