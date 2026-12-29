-- +goose Up
-- What the person said about a repository's suggested merge rules.
CREATE TABLE merge_rules (
    repo_id TEXT PRIMARY KEY REFERENCES repos(id) ON DELETE CASCADE,
    -- The directory of the open suggestion, and since when it is shown; empty before the first.
    suggested_path TEXT NOT NULL DEFAULT '',
    suggested_at TEXT NOT NULL DEFAULT '',
    -- The directories never to suggest, as JSON.
    dismissed_paths TEXT NOT NULL DEFAULT '[]',
    -- The session whose pull request changes the rules.
    change_session_id TEXT NOT NULL DEFAULT ''
);

-- +goose Down
DROP TABLE merge_rules;
