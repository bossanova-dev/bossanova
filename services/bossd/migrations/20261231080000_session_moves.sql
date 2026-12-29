-- +goose Up
-- The last move of a session to or from another computer of the same person.
-- No foreign key: a session that went has no row here any more, and one that is
-- being got ready has none yet.
CREATE TABLE session_moves (
    session_id      TEXT PRIMARY KEY,
    -- Outgoing: moving, handing_over, gone, failed.
    -- Incoming: preparing, ready, unprepared, arrived.
    state           TEXT NOT NULL
        CHECK (state IN ('moving', 'handing_over', 'gone', 'failed', 'preparing', 'ready', 'unprepared', 'arrived')),
    peer_daemon_id  TEXT NOT NULL,
    peer_name       TEXT NOT NULL DEFAULT '',
    error           TEXT NOT NULL DEFAULT '',
    -- The chats that were at work when an outgoing session was stopped.
    working_chats_json TEXT NOT NULL DEFAULT '[]',
    -- Incoming, until it has arrived: what the other computer sent, and where
    -- its worktree is.
    manifest        BLOB,
    worktree_path   TEXT NOT NULL DEFAULT '',
    created_at      TEXT NOT NULL,
    updated_at      TEXT NOT NULL
);

-- +goose Down
DROP TABLE session_moves;
