-- +goose Up
CREATE TABLE organization_roster_heads (
    account_scope TEXT NOT NULL,
    organization_id TEXT NOT NULL,
    seq INTEGER NOT NULL CHECK (seq >= 0),
    entry_hash BLOB NOT NULL CHECK (length(entry_hash) = 32),
    snapshot BLOB NOT NULL,
    verified_at TEXT NOT NULL,
    PRIMARY KEY (account_scope, organization_id)
);

-- +goose Down
DROP TABLE organization_roster_heads;
