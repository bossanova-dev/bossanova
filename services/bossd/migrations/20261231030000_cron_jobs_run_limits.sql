-- +goose Up
-- max_concurrent_run_count caps how many of an allow_concurrent job's runs may
-- be working at once; 0 is no limit. should_respect_system_load makes a
-- scheduled fire wait while the computer is short of processor or memory. The
-- defaults keep existing jobs firing as they did.
ALTER TABLE cron_jobs ADD COLUMN max_concurrent_run_count INTEGER NOT NULL DEFAULT 0 CHECK (max_concurrent_run_count >= 0);
ALTER TABLE cron_jobs ADD COLUMN should_respect_system_load INTEGER NOT NULL DEFAULT 0 CHECK (should_respect_system_load IN (0, 1));

-- +goose Down
ALTER TABLE cron_jobs DROP COLUMN should_respect_system_load;
ALTER TABLE cron_jobs DROP COLUMN max_concurrent_run_count;
