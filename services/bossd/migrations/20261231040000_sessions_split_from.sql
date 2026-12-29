-- +goose Up
-- split_from_session_id is the session whose chat wrote this one's pull request
-- and went on in the next one, stacked on it.
ALTER TABLE sessions ADD COLUMN split_from_session_id TEXT REFERENCES sessions(id) ON DELETE SET NULL;

-- +goose Down
ALTER TABLE sessions DROP COLUMN split_from_session_id;
