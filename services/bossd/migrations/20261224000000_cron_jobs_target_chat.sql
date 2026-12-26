-- +goose Up
-- A cron job may wake an existing chat instead of starting a session.
-- target_chat_id is the chat's agent_session_id; '' keeps the old behaviour, so
-- existing jobs are unaffected. last_run_chat_id is the chat the last run was
-- posted into. disabled_reason says why bossd switched the job off itself.
ALTER TABLE cron_jobs ADD COLUMN target_chat_id TEXT NOT NULL DEFAULT '';
ALTER TABLE cron_jobs ADD COLUMN last_run_chat_id TEXT NOT NULL DEFAULT '';
ALTER TABLE cron_jobs ADD COLUMN disabled_reason TEXT NOT NULL DEFAULT '';

-- +goose Down
ALTER TABLE cron_jobs DROP COLUMN disabled_reason;
ALTER TABLE cron_jobs DROP COLUMN last_run_chat_id;
ALTER TABLE cron_jobs DROP COLUMN target_chat_id;
