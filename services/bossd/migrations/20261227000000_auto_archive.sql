-- +goose Up
-- Rules that archive a session by themselves (BOS-3063). Both columns default
-- off, so upgrading never archives a session in a repository that already
-- exists; the CreateRepo INSERT turns them on for repositories added from now.
ALTER TABLE repos ADD COLUMN should_archive_sessions_after_pr_close INTEGER NOT NULL DEFAULT 0;
ALTER TABLE repos ADD COLUMN should_archive_idle_sessions INTEGER NOT NULL DEFAULT 0;

-- The rule that archived the row; NULL when a person or an agent did.
ALTER TABLE sessions ADD COLUMN auto_archive_reason TEXT
    CHECK (auto_archive_reason IN ('pr_closed', 'idle'));
-- Why an automatic archive last left the session alone; NULL when none has, or
-- once the reason went away.
ALTER TABLE sessions ADD COLUMN auto_archive_hold TEXT
    CHECK (auto_archive_hold IN
        ('uncommitted_changes', 'unpushed_commits', 'local_files', 'worktree_state', 'check_failed'));
-- The newest pane output, client input or agent turn the daemon has seen.
ALTER TABLE sessions ADD COLUMN last_active_at TEXT;
-- The newest time a person typed into, or sent a message to, one of its chats.
ALTER TABLE sessions ADD COLUMN person_replied_at TEXT;
-- Set only on rows that predate reply tracking: their replies before this time
-- are unknown, so the rules treat them as replied to until it ages out.
ALTER TABLE sessions ADD COLUMN reply_tracking_started_at TEXT;
UPDATE sessions SET reply_tracking_started_at = strftime('%Y-%m-%dT%H:%M:%fZ', 'now');
-- Whether the last observed chat status was a question to the person. Kept
-- here because the pane that showed it can be reclaimed or lost to a reboot.
ALTER TABLE sessions ADD COLUMN is_awaiting_answer INTEGER NOT NULL DEFAULT 0;

-- When the automatic archive loop last ran, so a daemon that was off or asleep
-- for a long time waits before it archives anything.
CREATE TABLE auto_archive_heartbeats (
    id      INTEGER PRIMARY KEY CHECK (id = 1),
    beat_at TEXT NOT NULL
);

-- +goose Down
DROP TABLE auto_archive_heartbeats;
ALTER TABLE sessions DROP COLUMN is_awaiting_answer;
ALTER TABLE sessions DROP COLUMN reply_tracking_started_at;
ALTER TABLE sessions DROP COLUMN person_replied_at;
ALTER TABLE sessions DROP COLUMN last_active_at;
ALTER TABLE sessions DROP COLUMN auto_archive_hold;
ALTER TABLE sessions DROP COLUMN auto_archive_reason;
ALTER TABLE repos DROP COLUMN should_archive_idle_sessions;
ALTER TABLE repos DROP COLUMN should_archive_sessions_after_pr_close;
