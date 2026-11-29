-- +goose Up
-- When a human or agent moved the chat to its session's trash. A trashed chat
-- is hidden from every live read; it comes back only through restore and is
-- removed only with its session (the session_id cascade). NULL means the chat
-- is not in the trash.
ALTER TABLE agent_chats ADD COLUMN trashed_at TEXT;

-- +goose Down
ALTER TABLE agent_chats DROP COLUMN trashed_at;
