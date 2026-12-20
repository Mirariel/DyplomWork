-- Migration 028 — безпека ордерів (P-067…P-071).
--
-- smart_orders:
--   status 'waiting' — TP/SL, прикріплений до ордера (order_id), чекає його
--                      виконання; активується з кількістю, що справді виконалась.
--   oco_group        — пов'язані TP і SL: спрацював один, інший скасовується.
--   reduce_only      — futures: лише закрити позицію, не відкрити нову.
--   margin_mode      — режим маржі позиції (OKX вимагає його в кожному ордері).
--
-- bot_grids.client_order_id — id спроби виставити рівень. Записується ДО запиту
--   на біржу: якщо відповіді немає, бот шукає ордер за цим id, а не ставить другий.
-- Ціни — 14 знаків: у DECIMAL(20,8) стоп на 0.000000005 ставав 0.00000001 (удвічі вище).
-- orders.status 'unknown' — біржа не відповіла, чи прийняла ордер; статус з'ясовується.
ALTER TABLE orders
    MODIFY status ENUM('new','partial','filled','cancelled','rejected','unknown') NOT NULL DEFAULT 'new',
    MODIFY price     DECIMAL(30,14) NOT NULL DEFAULT 0,
    MODIFY avg_price DECIMAL(30,14) NOT NULL DEFAULT 0;

ALTER TABLE smart_orders
    MODIFY status ENUM('waiting','active','triggered','cancelled','failed') NOT NULL DEFAULT 'active',
    MODIFY trigger_price DECIMAL(30,14) NOT NULL DEFAULT 0,
    MODIFY peak_price    DECIMAL(30,14) NOT NULL DEFAULT 0,
    ADD COLUMN oco_group   VARCHAR(32) NULL AFTER position_id,
    ADD COLUMN reduce_only TINYINT(1)  NOT NULL DEFAULT 0 AFTER leverage,
    ADD COLUMN margin_mode VARCHAR(10) NULL AFTER reduce_only,
    ADD INDEX idx_smart_orders_oco (oco_group);

ALTER TABLE bot_grids
    ADD COLUMN client_order_id VARCHAR(36) NULL AFTER exchange_order_id;
