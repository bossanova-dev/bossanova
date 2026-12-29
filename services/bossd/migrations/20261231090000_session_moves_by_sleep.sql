-- +goose Up
-- Whether the session left its computer because that went to sleep.
ALTER TABLE session_moves ADD COLUMN is_by_sleep INTEGER NOT NULL DEFAULT 0;
-- Incoming: the computer it came from wants it back once its agent pauses.
ALTER TABLE session_moves ADD COLUMN should_return INTEGER NOT NULL DEFAULT 0;

-- +goose Down
ALTER TABLE session_moves DROP COLUMN should_return;
ALTER TABLE session_moves DROP COLUMN is_by_sleep;
