-- +goose Up
-- One row for each time another agent took a chat over: what the chat ran on
-- until then, so its earlier turns can still be read and that agent can come
-- back to its own conversation, and what the new agent was given.
CREATE TABLE chat_handovers (
    id                       INTEGER PRIMARY KEY AUTOINCREMENT,
    chat_id                  TEXT NOT NULL REFERENCES agent_chats(id) ON DELETE CASCADE,
    from_agent_name          TEXT NOT NULL,
    from_provider_session_id TEXT,
    from_account_id          TEXT,
    from_model               TEXT NOT NULL DEFAULT '',
    from_effort              TEXT NOT NULL DEFAULT '',
    to_agent_name            TEXT NOT NULL,
    is_automatic             INTEGER NOT NULL DEFAULT 0,
    facts_json               TEXT NOT NULL DEFAULT '[]',
    created_at               TEXT NOT NULL
);
CREATE INDEX idx_chat_handovers_chat_id ON chat_handovers(chat_id);

-- Chats at a usage limit that go on by themselves once it ends.
CREATE TABLE chat_limit_waits (
    agent_session_id TEXT PRIMARY KEY,
    session_id       TEXT NOT NULL REFERENCES sessions(id) ON DELETE CASCADE,
    resume_at        TEXT NOT NULL
);

-- +goose Down
DROP TABLE chat_limit_waits;
DROP TABLE chat_handovers;
