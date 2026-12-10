-- Ідентичність токена за тікером на біржі (P-066).
-- Однаковий тікер на різних біржах буває різними токенами (ELON: Dogelon Mars
-- на KuCoin, Echelon на Gate). Таблицю раз на добу заповнює analytics з CoinGecko
-- (зіставлення тікерів бірж з coin_id) і публічних довідників Gate / KuCoin
-- (мережа і адреса контракту). Арбітраж порівнює ціни лише в межах coin_id.
CREATE TABLE token_identities (
    exchange   VARCHAR(20)  NOT NULL,
    symbol     VARCHAR(32)  NOT NULL COMMENT 'базовий тікер на біржі, напр. ELON',
    coin_id    VARCHAR(100) NULL     COMMENT 'CoinGecko id, напр. dogelon-mars',
    coin_name  VARCHAR(255) NOT NULL DEFAULT '',
    chain      VARCHAR(50)  NULL     COMMENT 'мережа контракту (з довідника біржі)',
    contract   VARCHAR(255) NULL     COMMENT 'адреса контракту (з довідника біржі)',
    source     VARCHAR(20)  NOT NULL COMMENT 'coingecko | contract | exchange',
    updated_at DATETIME     NOT NULL DEFAULT CURRENT_TIMESTAMP,
    PRIMARY KEY (exchange, symbol),
    INDEX idx_token_identities_coin (coin_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;
