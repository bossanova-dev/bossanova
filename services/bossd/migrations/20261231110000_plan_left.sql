-- +goose Up
-- What is left of an account's weekly limit before its reset.
CREATE TABLE plan_left (
    account_id TEXT PRIMARY KEY REFERENCES agent_accounts(id) ON DELETE CASCADE,
    -- The work that makes up a whole weekly limit, from when it was last known.
    weekly_work REAL NOT NULL DEFAULT 0,
    -- The reset the person last answered for; empty before the first answer.
    answered_reset_at TEXT NOT NULL DEFAULT '',
    -- The tickets they chose, as JSON.
    tickets TEXT NOT NULL DEFAULT '[]'
);

-- +goose Down
DROP TABLE plan_left;
