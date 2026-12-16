-- name: UpsertProofPageLink :exec
INSERT INTO proof_page_links (repo_id, pr_number, head_sha, page_url, published_at)
VALUES (?, ?, ?, ?, ?)
ON CONFLICT (repo_id, pr_number, head_sha) DO UPDATE SET page_url = excluded.page_url, published_at = excluded.published_at;

-- name: GetLatestProofPageLink :one
SELECT * FROM proof_page_links
WHERE repo_id = ? AND pr_number = ?
ORDER BY published_at DESC, head_sha DESC
LIMIT 1;

-- name: GetProofPageLink :one
SELECT * FROM proof_page_links
WHERE repo_id = ? AND pr_number = ? AND head_sha = ?;

-- name: ListProofPageLinksByHeads :many
-- A superset of the (repo, pull request, head) triples asked for: the three
-- value lists are matched independently on the primary key, and the caller
-- keeps the exact triples.
SELECT * FROM proof_page_links
WHERE repo_id IN (sqlc.slice('repo_ids'))
  AND pr_number IN (sqlc.slice('pr_numbers'))
  AND head_sha IN (sqlc.slice('head_shas'));
