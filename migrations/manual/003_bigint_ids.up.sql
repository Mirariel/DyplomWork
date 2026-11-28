-- =====================================================================
-- ЗАСТОСУВАТИ ВРУЧНУ ПІСЛЯ 002 (legacy-таблиці вже видалені).
-- users.id та assets.id: INT UNSIGNED -> BIGINT UNSIGNED, як решта id схеми v4.
-- До 002 на users/assets посилаються ще 10 FK legacy-таблиць, тому крок не
-- в migrations/ (auto-migrate на старті впав би або чіпав би legacy-таблиці).
--
-- Додатково: portfolio_snapshots.user_id отримує FK на users (CASCADE);
-- знімки видалених користувачів (без власника) видаляються.
-- =====================================================================

ALTER TABLE api_credentials   DROP FOREIGN KEY fk_creds_user;
ALTER TABLE credential_groups DROP FOREIGN KEY fk_cred_group_user;
ALTER TABLE balances          DROP FOREIGN KEY fk_balance_asset;
ALTER TABLE markets           DROP FOREIGN KEY fk_market_base, DROP FOREIGN KEY fk_market_quote;

ALTER TABLE users  MODIFY id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT;
ALTER TABLE assets MODIFY id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT;

ALTER TABLE api_credentials   MODIFY user_id BIGINT UNSIGNED NOT NULL;
ALTER TABLE credential_groups MODIFY user_id BIGINT UNSIGNED NOT NULL;
ALTER TABLE balances          MODIFY asset_id BIGINT UNSIGNED NOT NULL;
ALTER TABLE markets
    MODIFY base_asset_id  BIGINT UNSIGNED NOT NULL,
    MODIFY quote_asset_id BIGINT UNSIGNED NOT NULL;

ALTER TABLE api_credentials
    ADD CONSTRAINT fk_creds_user FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE;
ALTER TABLE credential_groups
    ADD CONSTRAINT fk_cred_group_user FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE;
ALTER TABLE balances
    ADD CONSTRAINT fk_balance_asset FOREIGN KEY (asset_id) REFERENCES assets(id);
ALTER TABLE markets
    ADD CONSTRAINT fk_market_base  FOREIGN KEY (base_asset_id)  REFERENCES assets(id),
    ADD CONSTRAINT fk_market_quote FOREIGN KEY (quote_asset_id) REFERENCES assets(id);

DELETE s FROM portfolio_snapshots s LEFT JOIN users u ON u.id = s.user_id WHERE u.id IS NULL;
ALTER TABLE portfolio_snapshots
    ADD CONSTRAINT fk_snapshot_user FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE;
