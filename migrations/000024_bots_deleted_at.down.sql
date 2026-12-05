UPDATE bots SET error_message = 'deleted' WHERE deleted_at IS NOT NULL;
ALTER TABLE bots DROP COLUMN deleted_at;
