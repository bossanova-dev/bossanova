-- +goose Up
-- The reasoning effort each fire's session runs under. '' keeps the agent's
-- default, so existing jobs are unaffected.
ALTER TABLE cron_jobs ADD COLUMN effort TEXT NOT NULL DEFAULT '';

-- +goose Down
ALTER TABLE cron_jobs DROP COLUMN effort;
