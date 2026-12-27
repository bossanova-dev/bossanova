-- +goose Up
-- What an agent chat asked a person for. It lives as long as its chat does, so
-- nothing prunes it.
CREATE TABLE human_tasks (
    id                           TEXT PRIMARY KEY,
    agent_chat_id                TEXT NOT NULL REFERENCES agent_chats(id) ON DELETE CASCADE,
    title                        TEXT NOT NULL,
    body                         TEXT NOT NULL DEFAULT '',
    options_json                 TEXT NOT NULL DEFAULT '[]',
    idempotency_key              TEXT NOT NULL DEFAULT '',
    state                        TEXT NOT NULL DEFAULT 'open'
        CHECK (state IN ('open', 'answered', 'canceled')),
    answer                       TEXT NOT NULL DEFAULT '',
    -- Empty when a person answered.
    answered_by_agent_session_id TEXT NOT NULL DEFAULT '',
    confidence_reason            TEXT NOT NULL DEFAULT '',
    closed_at                    TEXT,
    -- The held reply that carries the answer. Its row goes once the agent has
    -- it, so delivered_at says that it did.
    held_reply_id                TEXT NOT NULL DEFAULT '',
    delivered_at                 TEXT,
    created_at                   TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now'))
);
CREATE INDEX idx_human_tasks_agent_chat_id ON human_tasks(agent_chat_id);
CREATE UNIQUE INDEX idx_human_tasks_idempotency_key ON human_tasks(agent_chat_id, idempotency_key) WHERE idempotency_key <> '';

-- +goose Down
DROP TABLE human_tasks;
