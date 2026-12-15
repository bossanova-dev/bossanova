-- +goose Up
ALTER TABLE agent_accounts ADD COLUMN upstream_name TEXT NOT NULL DEFAULT '';
ALTER TABLE agent_accounts ADD COLUMN upstream_base_url TEXT NOT NULL DEFAULT '';

-- +goose Down
ALTER TABLE agent_accounts DROP COLUMN upstream_base_url;
ALTER TABLE agent_accounts DROP COLUMN upstream_name;
