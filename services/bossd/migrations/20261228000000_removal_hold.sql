-- +goose Up
-- Set when an unattended removal (not the automatic archive rules) put the
-- reason in auto_archive_hold, so the rules keep it shown while the worktree
-- still holds the work (BOS-3091).
ALTER TABLE sessions ADD COLUMN is_removal_held INTEGER NOT NULL DEFAULT 0;

-- +goose Down
ALTER TABLE sessions DROP COLUMN is_removal_held;
