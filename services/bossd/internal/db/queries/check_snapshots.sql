-- name: CreateCheckSnapshot :exec
INSERT INTO session_check_snapshots (session_id, polled_at, head_sha, raw_json, computed_status, status_run_started_at, verified_run_started_at)
VALUES (?, ?, ?, ?, ?, ?, ?);

-- name: ListCheckSnapshotsBySession :many
SELECT * FROM session_check_snapshots WHERE session_id = ? ORDER BY polled_at DESC, id DESC LIMIT ?;

-- name: ListCheckSnapshotsBySessionHead :many
SELECT * FROM session_check_snapshots WHERE session_id = ? AND head_sha = ? ORDER BY polled_at ASC, id ASC;

-- name: ListCheckSnapshotHeadStartsBySession :many
SELECT head_sha,
    CAST(MIN(polled_at) AS TEXT) AS first_polled_at,
    -- DisplayStatusVerifying = 12; DisplayStatusNeedsHuman = 13.
    CAST(COALESCE(MIN(CASE WHEN computed_status IN (12, 13) THEN polled_at END), '') AS TEXT) AS verify_started_at
FROM session_check_snapshots
WHERE session_id = ?
GROUP BY head_sha
ORDER BY first_polled_at, head_sha;

-- name: GetNextCheckSnapshotBySessionHead :one
SELECT * FROM session_check_snapshots
WHERE session_id = @session_id AND head_sha = @head_sha
AND (polled_at, id) < (sqlc.arg(before_polled_at), CAST(sqlc.arg(before_id) AS INTEGER))
ORDER BY polled_at DESC, id DESC LIMIT 1;

-- name: GetNextCheckSnapshotSummaryBySessionHead :one
SELECT id, session_id, polled_at, head_sha, computed_status FROM session_check_snapshots
WHERE session_id = @session_id AND head_sha = @head_sha
AND (polled_at, id) < (sqlc.arg(before_polled_at), CAST(sqlc.arg(before_id) AS INTEGER))
ORDER BY polled_at DESC, id DESC LIMIT 1;

-- name: GetNewestCheckSnapshotBySessionHead :one
SELECT * FROM session_check_snapshots
WHERE session_id = ? AND head_sha = ?
ORDER BY polled_at DESC, id DESC LIMIT 1;

-- name: GetNewestCheckSnapshotSummaryBySessionHead :one
SELECT id, session_id, polled_at, head_sha, computed_status FROM session_check_snapshots
WHERE session_id = ? AND head_sha = ?
ORDER BY polled_at DESC, id DESC LIMIT 1;

-- name: GetCheckSnapshotRunStartsBySessionHead :one
SELECT computed_status, status_run_started_at, verified_run_started_at FROM session_check_snapshots
WHERE session_id = ? AND head_sha = ?
ORDER BY polled_at DESC, id DESC LIMIT 1;

-- name: GetCheckSnapshotPredecessor :one
SELECT * FROM session_check_snapshots
WHERE session_id = @session_id AND head_sha = @head_sha AND polled_at <= @polled_at
ORDER BY polled_at DESC, id DESC LIMIT 1;

-- name: UpdateCheckSnapshotRunStarts :exec
UPDATE session_check_snapshots SET status_run_started_at = ?, verified_run_started_at = ? WHERE id = ?;

-- name: MarkCheckSnapshotRunStartsUntracked :exec
UPDATE session_check_snapshots SET status_run_started_at = NULL, verified_run_started_at = NULL
WHERE session_id = @session_id AND head_sha = @head_sha AND polled_at > @polled_at;

-- name: ListLatestCheckSnapshotsBySessions :many
-- The newest snapshot of each listed session. Driven from sessions so each
-- session is one lookup on session_check_snapshots_session_polled instead of a
-- scan of its whole poll history.
SELECT c.* FROM sessions s
JOIN session_check_snapshots c ON c.id = (
    SELECT l.id FROM session_check_snapshots l
    WHERE l.session_id = s.id
    ORDER BY l.polled_at DESC, l.id DESC
    LIMIT 1
)
WHERE s.id IN (sqlc.slice('session_ids'));
