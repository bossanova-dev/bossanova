-- +goose Up
-- One level of session nesting (BOS-3063). Each source of a parent keeps its
-- own column, so a ticket or an epic that arrives after the session was made
-- still ranks correctly: precedence is applied when the session is read.
-- parent_session_id is the orchestrator the session was created from.
ALTER TABLE sessions ADD COLUMN parent_session_id TEXT REFERENCES sessions(id) ON DELETE SET NULL;
-- epic_tracker_id is the epic ticket an epic run named for the session.
ALTER TABLE sessions ADD COLUMN epic_tracker_id TEXT;
-- parent_tracker_id is the parent of the session's own ticket in the tracker.
ALTER TABLE sessions ADD COLUMN parent_tracker_id TEXT;
CREATE INDEX idx_sessions_parent_session_id ON sessions(parent_session_id) WHERE parent_session_id IS NOT NULL;
CREATE INDEX idx_sessions_tracker_id ON sessions(tracker_id) WHERE tracker_id IS NOT NULL;

-- +goose Down
DROP INDEX idx_sessions_tracker_id;
DROP INDEX idx_sessions_parent_session_id;
ALTER TABLE sessions DROP COLUMN parent_tracker_id;
ALTER TABLE sessions DROP COLUMN epic_tracker_id;
ALTER TABLE sessions DROP COLUMN parent_session_id;
