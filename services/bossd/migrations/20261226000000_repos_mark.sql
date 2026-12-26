-- +goose Up
-- The repository's chosen mark: a colour token name and an icon name, '' for
-- the default derived from its owner and name.
ALTER TABLE repos ADD COLUMN mark_color TEXT NOT NULL DEFAULT '';
ALTER TABLE repos ADD COLUMN mark_icon TEXT NOT NULL DEFAULT '';

-- +goose Down
ALTER TABLE repos DROP COLUMN mark_icon;
ALTER TABLE repos DROP COLUMN mark_color;
