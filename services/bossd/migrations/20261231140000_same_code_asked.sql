-- +goose Up
-- A person asked for the move, so a review of the pull request does not stop it.
ALTER TABLE same_code_pairs ADD COLUMN is_asked INTEGER NOT NULL DEFAULT 0;

-- +goose Down
ALTER TABLE same_code_pairs DROP COLUMN is_asked;
