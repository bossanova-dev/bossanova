-- +goose Up
-- Fires that never reached a session (agent start failed, repo unreadable,
-- agent logged out). consecutive_failed_fire_count resets on the next
-- successful spawn; last_fire_error and last_fire_failed_at keep the most
-- recent failure for diagnosis.
ALTER TABLE cron_jobs ADD COLUMN consecutive_failed_fire_count INTEGER NOT NULL DEFAULT 0 CHECK (consecutive_failed_fire_count >= 0);
ALTER TABLE cron_jobs ADD COLUMN last_fire_error TEXT NOT NULL DEFAULT '';
ALTER TABLE cron_jobs ADD COLUMN last_fire_failed_at TEXT;

-- +goose Down
ALTER TABLE cron_jobs DROP COLUMN last_fire_failed_at;
ALTER TABLE cron_jobs DROP COLUMN last_fire_error;
ALTER TABLE cron_jobs DROP COLUMN consecutive_failed_fire_count;
