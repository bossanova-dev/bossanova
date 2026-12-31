-- +goose Up
-- Whether sessions that change the same function are stacked without asking.
ALTER TABLE repos ADD COLUMN should_stack_same_code INTEGER NOT NULL DEFAULT 1;

-- +goose Down
ALTER TABLE repos DROP COLUMN should_stack_same_code;
