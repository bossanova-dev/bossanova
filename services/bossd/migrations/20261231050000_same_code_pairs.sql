-- +goose Up
-- Two sessions that change the same function, and what was decided about them:
-- the newer one, session_id, is stacked on the older one or left where it is.
CREATE TABLE same_code_pairs (
    session_id       TEXT NOT NULL REFERENCES sessions(id) ON DELETE CASCADE,
    other_session_id TEXT NOT NULL REFERENCES sessions(id) ON DELETE CASCADE,
    other_branch     TEXT NOT NULL DEFAULT '',
    state            TEXT NOT NULL
        CHECK (state IN ('ignored', 'stacking', 'conflicting', 'stacked')),
    function_name    TEXT NOT NULL,
    file             TEXT NOT NULL,
    is_told          INTEGER NOT NULL DEFAULT 0,
    is_other_told    INTEGER NOT NULL DEFAULT 0,
    created_at       TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now')),
    updated_at       TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now')),
    PRIMARY KEY (session_id, other_session_id)
);
CREATE INDEX idx_same_code_pairs_other_session_id ON same_code_pairs(other_session_id);

-- +goose Down
DROP TABLE same_code_pairs;
