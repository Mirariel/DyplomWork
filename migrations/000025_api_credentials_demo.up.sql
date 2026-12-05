-- Demo-акаунт біржі (Demo Trading: Binance, OKX, Bybit): ордери йдуть на демо-сервер
-- біржі, без реальних грошей. Ключі демо-режиму на реальному сервері не працюють.
ALTER TABLE api_credentials
    ADD COLUMN is_demo TINYINT(1) NOT NULL DEFAULT 0 AFTER passphrase_encrypted;
