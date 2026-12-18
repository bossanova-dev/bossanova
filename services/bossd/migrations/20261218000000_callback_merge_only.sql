-- +goose Up
-- is_merge_only marks a merged wait that a chat reclaim kept. The reclaim
-- hands the chat's work to its replacement and keeps only the wait on the
-- session's own PR, which can wake nothing but the merge. Such a wait queues no
-- blocked notice, so it never tells the replaced chat to fix and push beside
-- the chat that replaced it, even after a relaunch clears the reclaim mark.

ALTER TABLE github_callbacks ADD COLUMN is_merge_only INTEGER NOT NULL DEFAULT 0;

-- +goose Down

ALTER TABLE github_callbacks DROP COLUMN is_merge_only;
