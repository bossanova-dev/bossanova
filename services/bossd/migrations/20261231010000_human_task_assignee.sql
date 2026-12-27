-- +goose Up
-- The member of the organization a task was handed to. Empty while it waits for
-- the machine's owner, who started the chat. The name is the one the member had
-- then, so the task can be read while bosso cannot be reached.
ALTER TABLE human_tasks ADD COLUMN assignee_user_id TEXT NOT NULL DEFAULT '';
ALTER TABLE human_tasks ADD COLUMN assignee_name TEXT NOT NULL DEFAULT '';

-- +goose Down
ALTER TABLE human_tasks DROP COLUMN assignee_name;
ALTER TABLE human_tasks DROP COLUMN assignee_user_id;
