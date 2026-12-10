ALTER TABLE portfolio_snapshots
    ADD INDEX idx_snapshots_user (user_id),
    DROP INDEX idx_snapshots_user_time;

ALTER TABLE positions
    DROP INDEX idx_positions_hot,
    ADD INDEX idx_positions_hot (credential_id, status);
