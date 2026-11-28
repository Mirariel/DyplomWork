-- =====================================================================
-- 000022 — orders.status: VARCHAR(20) -> ENUM (схема v4).
-- Код пише лише нормалізовані статуси (exchange.OrderStatus):
-- new | partial | filled | cancelled | rejected. Старі рядки з іншими
-- значеннями спершу зводяться до них, щоб ALTER у STRICT-режимі не впав
-- на старті (auto-migrate). Невідоме значення -> rejected, оригінал
-- зберігається в error_message.
-- =====================================================================

UPDATE orders SET status = LOWER(TRIM(status))
WHERE status <> LOWER(TRIM(status));

UPDATE orders SET status = 'cancelled' WHERE status IN ('canceled', 'expired', 'pending_cancel', 'deactivated');
UPDATE orders SET status = 'partial'   WHERE status IN ('partially_filled', 'partiallyfilled', 'partial_filled');
UPDATE orders SET status = 'new'       WHERE status IN ('', 'open', 'live', 'pending', 'pending_new', 'created', 'untriggered', 'submitted', 'placed');

UPDATE orders
SET error_message = COALESCE(error_message, CONCAT('unknown status: ', status)),
    status        = 'rejected'
WHERE status NOT IN ('new', 'partial', 'filled', 'cancelled', 'rejected');

ALTER TABLE orders
    MODIFY status ENUM('new', 'partial', 'filled', 'cancelled', 'rejected') NOT NULL DEFAULT 'new';
