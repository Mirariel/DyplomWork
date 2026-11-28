-- Відкат 003: id назад до INT UNSIGNED (впаде, якщо вже є id > 4294967295).
-- Видалені знімки без власника не відновлюються.
ALTER TABLE portfolio_snapshots DROP FOREIGN KEY fk_snapshot_user;

ALTER TABLE api_credentials   DROP FOREIGN KEY fk_creds_user;
ALTER TABLE credential_groups DROP FOREIGN KEY fk_cred_group_user;
ALTER TABLE balances          DROP FOREIGN KEY fk_balance_asset;
ALTER TABLE markets           DROP FOREIGN KEY fk_market_base, DROP FOREIGN KEY fk_market_quote;

ALTER TABLE api_credentials   MODIFY user_id INT UNSIGNED NOT NULL;
ALTER TABLE credential_groups MODIFY user_id INT UNSIGNED NOT NULL;
ALTER TABLE balances          MODIFY asset_id INT UNSIGNED NOT NULL;
ALTER TABLE markets
    MODIFY base_asset_id  INT UNSIGNED NOT NULL,
    MODIFY quote_asset_id INT UNSIGNED NOT NULL;

ALTER TABLE users  MODIFY id INT UNSIGNED NOT NULL AUTO_INCREMENT;
ALTER TABLE assets MODIFY id INT UNSIGNED NOT NULL AUTO_INCREMENT;

ALTER TABLE api_credentials
    ADD CONSTRAINT fk_creds_user FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE;
ALTER TABLE credential_groups
    ADD CONSTRAINT fk_cred_group_user FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE;
ALTER TABLE balances
    ADD CONSTRAINT fk_balance_asset FOREIGN KEY (asset_id) REFERENCES assets(id);
ALTER TABLE markets
    ADD CONSTRAINT fk_market_base  FOREIGN KEY (base_asset_id)  REFERENCES assets(id),
    ADD CONSTRAINT fk_market_quote FOREIGN KEY (quote_asset_id) REFERENCES assets(id);
