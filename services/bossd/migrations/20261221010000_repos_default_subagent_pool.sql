-- +goose Up
-- A repo can name a vendor subagent pool (a third-party upstream such as "zai")
-- that new sessions of the repo send their no-model subagents to when the
-- request does not choose one. "" means no default, which is every repo's
-- starting value. repos has inbound foreign keys, so this is a direct ADD
-- COLUMN rather than a table rebuild.
ALTER TABLE repos ADD COLUMN default_subagent_pool TEXT NOT NULL DEFAULT '';

-- +goose Down
ALTER TABLE repos DROP COLUMN default_subagent_pool;
