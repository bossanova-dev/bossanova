-- +goose Up
-- How the open pull requests that no session made are looked after, as JSON;
-- empty until the person has answered or changed anything.
ALTER TABLE repos ADD COLUMN look_after_prs TEXT NOT NULL DEFAULT '';
-- The daemon picked up its pull request, which was opened without a session.
ALTER TABLE sessions ADD COLUMN is_opened_outside INTEGER NOT NULL DEFAULT 0;
-- It works in a clone of its own rather than in a worktree of the checkout.
ALTER TABLE sessions ADD COLUMN has_own_clone INTEGER NOT NULL DEFAULT 0;
-- The commit its last automatic review was started for.
ALTER TABLE sessions ADD COLUMN reviewed_head_sha TEXT NOT NULL DEFAULT '';
-- Pull requests once seen with a session on another of the person's computers,
-- which says nothing while it is asleep.
CREATE TABLE prs_elsewhere (
    repo_id TEXT NOT NULL REFERENCES repos(id) ON DELETE CASCADE,
    pr_number INTEGER NOT NULL,
    PRIMARY KEY (repo_id, pr_number)
);

-- +goose Down
DROP TABLE prs_elsewhere;
ALTER TABLE sessions DROP COLUMN reviewed_head_sha;
ALTER TABLE sessions DROP COLUMN has_own_clone;
ALTER TABLE sessions DROP COLUMN is_opened_outside;
ALTER TABLE repos DROP COLUMN look_after_prs;
