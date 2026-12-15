-- +goose Up
-- Model and token telemetry: which model the provider reported serving a run
-- and each child span, and the input-side token kinds beside output and
-- reasoning. `agent_runs.model` stays the requested model; `resolved_model` is
-- the one the transcript names. Token kinds are nullable like the existing
-- ones, so NULL means "not reported" and existing rows are not rewritten.
ALTER TABLE agent_runs ADD COLUMN resolved_model TEXT NOT NULL DEFAULT '';
ALTER TABLE agent_runs ADD COLUMN input_token_count INTEGER;
ALTER TABLE agent_runs ADD COLUMN cache_read_token_count INTEGER;
ALTER TABLE agent_runs ADD COLUMN cache_creation_token_count INTEGER;

ALTER TABLE agent_run_children ADD COLUMN model TEXT NOT NULL DEFAULT '';
ALTER TABLE agent_run_children ADD COLUMN input_token_count INTEGER;
ALTER TABLE agent_run_children ADD COLUMN cache_read_token_count INTEGER;
ALTER TABLE agent_run_children ADD COLUMN cache_creation_token_count INTEGER;

-- +goose Down
ALTER TABLE agent_run_children DROP COLUMN cache_creation_token_count;
ALTER TABLE agent_run_children DROP COLUMN cache_read_token_count;
ALTER TABLE agent_run_children DROP COLUMN input_token_count;
ALTER TABLE agent_run_children DROP COLUMN model;

ALTER TABLE agent_runs DROP COLUMN cache_creation_token_count;
ALTER TABLE agent_runs DROP COLUMN cache_read_token_count;
ALTER TABLE agent_runs DROP COLUMN input_token_count;
ALTER TABLE agent_runs DROP COLUMN resolved_model;
