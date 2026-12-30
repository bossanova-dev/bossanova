-- +goose Up
-- The chat of another session that opened the pull request this one looks after.
ALTER TABLE sessions ADD COLUMN builder_agent_session_id TEXT NOT NULL DEFAULT '';

-- +goose Down
ALTER TABLE sessions DROP COLUMN builder_agent_session_id;
