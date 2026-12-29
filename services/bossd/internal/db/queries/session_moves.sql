-- name: UpsertSessionMove :exec
INSERT INTO session_moves (session_id, state, peer_daemon_id, peer_name, error, working_chats_json, manifest, worktree_path, is_by_sleep, should_return, created_at, updated_at)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT (session_id) DO UPDATE SET
    state = excluded.state, peer_daemon_id = excluded.peer_daemon_id, peer_name = excluded.peer_name,
    error = excluded.error, working_chats_json = excluded.working_chats_json, manifest = excluded.manifest,
    worktree_path = excluded.worktree_path,
    is_by_sleep = excluded.is_by_sleep, should_return = excluded.should_return, created_at = excluded.created_at, updated_at = excluded.updated_at;

-- name: GetSessionMove :one
SELECT * FROM session_moves WHERE session_id = ?;

-- name: ListSessionMoves :many
SELECT * FROM session_moves ORDER BY created_at, session_id;

-- name: DeleteSessionMove :exec
DELETE FROM session_moves WHERE session_id = ?;
