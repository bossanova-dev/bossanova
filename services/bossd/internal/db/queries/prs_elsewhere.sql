-- name: ListPRsElsewhere :many
SELECT pr_number FROM prs_elsewhere WHERE repo_id = ? ORDER BY pr_number;

-- name: RecordPRElsewhere :exec
INSERT INTO prs_elsewhere (repo_id, pr_number) VALUES (?, ?)
ON CONFLICT (repo_id, pr_number) DO NOTHING;
