-- Індекси під важкі вибірки (EXPLAIN показував повний перегляд + filesort).
--
-- Історія закритих угод і аналітика: WHERE credential_id IN (ключі користувача)
-- AND status = 'closed' [AND closed_at BETWEEN ...] ORDER BY closed_at.
-- Розширює idx_positions_hot (credential_id, status) — префікс той самий,
-- тож запити відкритих позицій теж ним користуються.
ALTER TABLE positions
    DROP INDEX idx_positions_hot,
    ADD INDEX idx_positions_hot (credential_id, status, closed_at);

-- Графік вартості портфеля: WHERE user_id = ? AND snapshot_at >= ? ORDER BY snapshot_at.
-- Таблиця росте щохвилини; старий idx_snapshots_user (user_id) — префікс нового.
ALTER TABLE portfolio_snapshots
    ADD INDEX idx_snapshots_user_time (user_id, snapshot_at),
    DROP INDEX idx_snapshots_user;
