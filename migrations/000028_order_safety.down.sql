UPDATE orders SET status = 'new' WHERE status = 'unknown';
ALTER TABLE orders
    MODIFY status ENUM('new','partial','filled','cancelled','rejected') NOT NULL DEFAULT 'new',
    MODIFY price     DECIMAL(20,8) NOT NULL DEFAULT 0,
    MODIFY avg_price DECIMAL(20,8) NOT NULL DEFAULT 0;

UPDATE smart_orders SET status = 'cancelled' WHERE status = 'waiting';

ALTER TABLE smart_orders
    MODIFY status ENUM('active','triggered','cancelled','failed') NOT NULL DEFAULT 'active',
    MODIFY trigger_price DECIMAL(20,8) NOT NULL DEFAULT 0,
    MODIFY peak_price    DECIMAL(20,8) NOT NULL DEFAULT 0,
    DROP INDEX idx_smart_orders_oco,
    DROP COLUMN margin_mode,
    DROP COLUMN reduce_only,
    DROP COLUMN oco_group;

ALTER TABLE bot_grids DROP COLUMN client_order_id;
