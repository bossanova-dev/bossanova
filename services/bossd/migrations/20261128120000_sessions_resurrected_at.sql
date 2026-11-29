-- +goose Up
ALTER TABLE sessions ADD COLUMN resurrected_at TEXT;

-- +goose Down
ALTER TABLE sessions DROP COLUMN resurrected_at;
