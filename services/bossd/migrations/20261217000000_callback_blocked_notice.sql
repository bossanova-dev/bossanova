-- +goose Up
-- A merged wait hears at once when its PR can no longer merge without someone
-- acting. blocked_notice_head_sha and blocked_notice_trigger_event, on the
-- merged wait, are the head and the block (closed or checks_failed) the waiting
-- chat has already been told about, so each block is reported once per head.
-- blocked_github_callback_id marks a notice row: a triggered callback the
-- evaluator inserts for the delivery worker, naming the merged wait it reports
-- on. Removing the wait removes its notices.

ALTER TABLE github_callbacks ADD COLUMN blocked_notice_head_sha TEXT;
ALTER TABLE github_callbacks ADD COLUMN blocked_notice_trigger_event TEXT;
ALTER TABLE github_callbacks ADD COLUMN blocked_github_callback_id TEXT REFERENCES github_callbacks(id) ON DELETE CASCADE;
CREATE INDEX idx_github_callbacks_blocked_github_callback_id ON github_callbacks(blocked_github_callback_id);

-- +goose Down

DROP INDEX idx_github_callbacks_blocked_github_callback_id;
ALTER TABLE github_callbacks DROP COLUMN blocked_github_callback_id;
ALTER TABLE github_callbacks DROP COLUMN blocked_notice_trigger_event;
ALTER TABLE github_callbacks DROP COLUMN blocked_notice_head_sha;
