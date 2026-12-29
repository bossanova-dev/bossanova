-- name: GetMergeRuleAnswers :one
SELECT * FROM merge_rules WHERE repo_id = ?;

-- name: UpsertMergeRuleAnswers :exec
INSERT INTO merge_rules (repo_id, suggested_path, suggested_at, dismissed_paths, change_session_id) VALUES (?, ?, ?, ?, ?)
ON CONFLICT (repo_id) DO UPDATE SET
    suggested_path = excluded.suggested_path, suggested_at = excluded.suggested_at,
    dismissed_paths = excluded.dismissed_paths, change_session_id = excluded.change_session_id;

-- name: GetLastMergeRuleSuggestion :one
SELECT CAST(COALESCE(MAX(suggested_at), '') AS TEXT) AS suggested_at FROM merge_rules;

-- What was written to a session after its pull request was ready.
-- name: ListRepliesToReadyPRs :many
SELECT CAST(pr_number AS INTEGER) AS pr_number, CAST(person_replied_at AS TEXT) AS replied_at FROM sessions
 WHERE repo_id = ? AND pr_number IS NOT NULL AND person_replied_at > pr_readied_at
 ORDER BY pr_number DESC LIMIT 300;
