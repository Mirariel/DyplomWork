-- Migration 023 — grid-бот: облік прибутку й повтор зустрічних ордерів.
--
-- entry_price — ціна купівлі, з якої виставлено цей sell (зустрічний ордер
--               після виконання buy). Прибуток = (ціна продажу - entry_price) * qty
--               рахується лише при виконанні такого sell. NULL — sell зі старту
--               сітки (монета не куплена ботом) або buy.
-- attempts / last_error — рівень у статусі pending, який не вдалося виставити
--               на біржу: бот повторює спробу, після ліміту зупиняється з помилкою.

ALTER TABLE bot_grids
    ADD COLUMN entry_price DECIMAL(20,8)   NULL AFTER price,
    ADD COLUMN attempts    INT UNSIGNED    NOT NULL DEFAULT 0 AFTER status,
    ADD COLUMN last_error  VARCHAR(500)    NULL AFTER attempts;
