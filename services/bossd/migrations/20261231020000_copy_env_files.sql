-- +goose Up
-- Off for every repository: the files can hold secrets, so a person turns it on.
ALTER TABLE repos ADD COLUMN should_copy_env_files INTEGER NOT NULL DEFAULT 0;

-- +goose Down
ALTER TABLE repos DROP COLUMN should_copy_env_files;
