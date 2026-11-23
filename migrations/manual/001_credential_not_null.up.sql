-- РУЧНИЙ КРОК. Застосовувати лише коли _migration_manual_review розібрана.
-- Запобіжник: якщо лишились нерозібрані рядки — SIGNAL зупиняє скрипт.
DROP PROCEDURE IF EXISTS _v4_assert_review_done;
DELIMITER //
CREATE PROCEDURE _v4_assert_review_done()
BEGIN
    IF (SELECT COUNT(*) FROM _migration_manual_review WHERE resolved_at IS NULL) > 0 THEN
        SIGNAL SQLSTATE '45000' SET MESSAGE_TEXT = '_migration_manual_review has unresolved rows';
    END IF;
END//
DELIMITER ;
CALL _v4_assert_review_done();
DROP PROCEDURE _v4_assert_review_done;

-- Рядки, свідомо вирішені як "видалити" (resolution_note LIKE 'drop%'),
-- людина видаляє сама до цього кроку. Тут — лише NOT NULL.
ALTER TABLE balances     MODIFY credential_id BIGINT UNSIGNED NOT NULL;
ALTER TABLE trades       MODIFY credential_id BIGINT UNSIGNED NOT NULL;
ALTER TABLE positions    MODIFY credential_id BIGINT UNSIGNED NOT NULL;
ALTER TABLE orders       MODIFY credential_id BIGINT UNSIGNED NOT NULL,
                         MODIFY market_id     BIGINT UNSIGNED NOT NULL;
ALTER TABLE smart_orders MODIFY credential_id BIGINT UNSIGNED NOT NULL,
                         MODIFY market_id     BIGINT UNSIGNED NOT NULL;
ALTER TABLE bots         MODIFY credential_id BIGINT UNSIGNED NOT NULL,
                         MODIFY market_id     BIGINT UNSIGNED NOT NULL;
