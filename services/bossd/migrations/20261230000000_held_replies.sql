-- +goose Up
-- A person's reply the agent's terminal could not take yet, kept until it is
-- delivered or taken back.
CREATE TABLE held_replies (
    id                    TEXT PRIMARY KEY,
    agent_chat_id         TEXT NOT NULL REFERENCES agent_chats(id) ON DELETE CASCADE,
    -- Delivery order. created_at cannot carry it: the clock can step back.
    position              INTEGER NOT NULL,
    state                 TEXT NOT NULL DEFAULT 'waiting'
        CHECK (state IN ('waiting', 'delivering', 'failed', 'unconfirmed')),
    reason                TEXT NOT NULL DEFAULT '',
    message               TEXT NOT NULL,
    attachments_json      TEXT NOT NULL DEFAULT '[]',
    uploader_id           TEXT NOT NULL DEFAULT '',
    should_wake_if_asleep INTEGER NOT NULL DEFAULT 0,
    is_from_cloud         INTEGER NOT NULL DEFAULT 0,
    created_at            TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now')),
    updated_at            TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now'))
);
CREATE INDEX idx_held_replies_agent_chat_id ON held_replies(agent_chat_id);

-- +goose Down
DROP TABLE held_replies;
