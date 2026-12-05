-- Видалення бота: позначка замість DELETE. Ордери бота (orders.bot_id, FK без CASCADE)
-- лишаються в історії, а бот зникає зі списків.
ALTER TABLE bots ADD COLUMN deleted_at DATETIME NULL AFTER error_message;

-- Раніше «видалений» бот отримував status = 'stopped' і error_message = 'deleted'.
UPDATE bots SET deleted_at = updated_at, error_message = NULL
WHERE status = 'stopped' AND error_message = 'deleted';
