-- +goose Up
ALTER TABLE repos DROP COLUMN mark_icon;
ALTER TABLE repos DROP COLUMN mark_color;

-- +goose Down
-- Non-reversible: the chosen values are discarded. Recreate the columns with
-- empty defaults so older binaries can start after a rollback.
ALTER TABLE repos ADD COLUMN mark_color TEXT NOT NULL DEFAULT '';
ALTER TABLE repos ADD COLUMN mark_icon TEXT NOT NULL DEFAULT '';
