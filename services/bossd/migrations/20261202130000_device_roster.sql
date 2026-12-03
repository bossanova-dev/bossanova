-- +goose Up
CREATE TABLE device_roster_entries (
    user_scope TEXT NOT NULL,
    seq INTEGER NOT NULL CHECK (seq >= 0),
    entry BLOB NOT NULL,
    signature BLOB NOT NULL CHECK (length(signature) = 64),
    entry_hash BLOB NOT NULL CHECK (length(entry_hash) = 32),
    created_at TEXT NOT NULL,
    PRIMARY KEY (user_scope, seq)
);

CREATE TABLE device_roster_heads (
    user_scope TEXT PRIMARY KEY,
    seq INTEGER NOT NULL CHECK (seq >= 0),
    entry_hash BLOB NOT NULL CHECK (length(entry_hash) = 32),
    verified_at TEXT NOT NULL
);

-- +goose Down
DROP TABLE device_roster_heads;
DROP TABLE device_roster_entries;
