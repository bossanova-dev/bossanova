-- +goose Up
-- A Claude session or chat can send its no-model subagents to a different pool
-- of accounts than its main agent. The binding is three columns, on each of the
-- two rows an account binding can live on:
--
--   subagent_pool_name   the pool: a third-party upstream name, or "anthropic";
--                        "" means the same pool as the main agent
--   subagent_account_id  the account in that pool the subagents run on now; it
--                        follows rotation inside the pool
--   subagent_model       the model id that marks subagent traffic: it is written
--                        into the pane's settings and matched by the failover
--                        proxy, byte for byte
--
-- On agent_chats a NULL pool name inherits the session's binding, exactly as a
-- NULL account_id does; "" is a chat that explicitly runs its subagents on its
-- main pool.
ALTER TABLE sessions ADD COLUMN subagent_pool_name TEXT NOT NULL DEFAULT '';
ALTER TABLE sessions ADD COLUMN subagent_account_id TEXT;
ALTER TABLE sessions ADD COLUMN subagent_model TEXT NOT NULL DEFAULT '';
ALTER TABLE agent_chats ADD COLUMN subagent_pool_name TEXT;
ALTER TABLE agent_chats ADD COLUMN subagent_account_id TEXT;
ALTER TABLE agent_chats ADD COLUMN subagent_model TEXT NOT NULL DEFAULT '';

-- +goose Down
ALTER TABLE agent_chats DROP COLUMN subagent_model;
ALTER TABLE agent_chats DROP COLUMN subagent_account_id;
ALTER TABLE agent_chats DROP COLUMN subagent_pool_name;
ALTER TABLE sessions DROP COLUMN subagent_model;
ALTER TABLE sessions DROP COLUMN subagent_account_id;
ALTER TABLE sessions DROP COLUMN subagent_pool_name;
