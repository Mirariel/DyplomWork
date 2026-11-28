-- =====================================================================
-- 000021 — злиття ринків делістингованих інструментів OKX з базовим ринком.
--
-- OKX позначає делістинговані контракти суфіксом -OFFyyyymmdd[-n]
-- ("GRAM-USDT-SWAP-OFF20260616-2"). Раніше normalizeSymbol його не прибирав,
-- і такі угоди потрапляли в окремий ринок з повним символом. Тепер символ
-- нормалізується до "GRAM", тож без злиття повторний синк історії записав би
-- ті самі угоди вдруге — під базовим ринком.
--
-- Рядки, що після переносу дублювали б уже наявні (UNIQUE), видаляються:
-- це ті самі угоди. Коментар дубліката переходить у рядок, що лишається.
-- Незворотна зміна даних: down — no-op.
-- =====================================================================

-- 1. Відповідність старий ринок → базовий символ
CREATE TEMPORARY TABLE _delisted_map (
    old_id   BIGINT UNSIGNED NOT NULL PRIMARY KEY,
    exchange VARCHAR(50)     NOT NULL,
    mtype    VARCHAR(20)     NOT NULL,
    quote_id INT UNSIGNED    NOT NULL,
    base     VARCHAR(30)     NOT NULL,
    new_id   BIGINT UNSIGNED NULL
) DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;

INSERT INTO _delisted_map (old_id, exchange, mtype, quote_id, base)
SELECT id, exchange, market_type, quote_asset_id,
       REGEXP_REPLACE(
           REGEXP_REPLACE(symbol, '-OFF[0-9]{8}(-[0-9]+)?$', ''),
           '(-USDT-SWAP|-USDC-SWAP|-USD-SWAP|-USDT|-USDC|-USD)$', '')
FROM markets
WHERE symbol REGEXP '-OFF[0-9]{8}(-[0-9]+)?$';

-- 2. Базові активи та ринки (якщо їх ще немає)
INSERT INTO assets (symbol, name)
SELECT DISTINCT base, base FROM _delisted_map
ON DUPLICATE KEY UPDATE id = id;

INSERT IGNORE INTO markets (exchange, symbol, base_asset_id, quote_asset_id, market_type)
SELECT d.exchange, d.base, a.id, d.quote_id, d.mtype
FROM _delisted_map d
JOIN assets a ON a.symbol = d.base;

UPDATE _delisted_map d
JOIN markets m ON m.exchange = d.exchange AND m.symbol = d.base AND m.market_type = d.mtype
SET d.new_id = m.id;

-- 3. positions: перенос; дублікати (uq_positions_closed / open_dedup_key) лишаються на старому ринку
UPDATE IGNORE positions p
JOIN _delisted_map d ON d.old_id = p.market_id
SET p.market_id = d.new_id;

UPDATE positions keep
JOIN _delisted_map d ON d.new_id = keep.market_id
JOIN positions dup
  ON dup.market_id = d.old_id AND dup.credential_id <=> keep.credential_id
 AND dup.status = keep.status AND dup.side = keep.side
 AND dup.closed_at <=> keep.closed_at AND dup.realized_pnl = keep.realized_pnl
SET keep.comment = dup.comment
WHERE (keep.comment IS NULL OR keep.comment = '')
  AND dup.comment IS NOT NULL AND dup.comment != '';

UPDATE smart_orders so
JOIN positions p ON p.id = so.position_id
JOIN _delisted_map d ON d.old_id = p.market_id
SET so.position_id = NULL;

DELETE p FROM positions p JOIN _delisted_map d ON d.old_id = p.market_id;

-- 4. trades: те саме (uq_trades_import)
UPDATE IGNORE trades t
JOIN _delisted_map d ON d.old_id = t.market_id
SET t.market_id = d.new_id;

DELETE t FROM trades t JOIN _delisted_map d ON d.old_id = t.market_id;

-- 5. Таблиці без UNIQUE на market_id
UPDATE orders o       JOIN _delisted_map d ON d.old_id = o.market_id  SET o.market_id  = d.new_id;
UPDATE smart_orders s JOIN _delisted_map d ON d.old_id = s.market_id  SET s.market_id  = d.new_id;
UPDATE bots b         JOIN _delisted_map d ON d.old_id = b.market_id  SET b.market_id  = d.new_id;

-- 6. Старі ринки більше ніхто не використовує
DELETE m FROM markets m JOIN _delisted_map d ON d.old_id = m.id;

DROP TEMPORARY TABLE _delisted_map;
