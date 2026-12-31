-- name: UpsertSameCodePair :exec
INSERT INTO same_code_pairs (session_id, other_session_id, other_branch, state, function_name, file, is_told, is_other_told, is_asked)
VALUES (sqlc.arg(session_id), sqlc.arg(other_session_id), sqlc.arg(other_branch), sqlc.arg(state), sqlc.arg(function_name), sqlc.arg(file), sqlc.arg(is_told), sqlc.arg(is_other_told), sqlc.arg(is_asked))
ON CONFLICT(session_id, other_session_id) DO UPDATE SET
    other_branch = excluded.other_branch,
    state = excluded.state,
    function_name = excluded.function_name,
    file = excluded.file,
    is_told = excluded.is_told,
    is_other_told = excluded.is_other_told,
    is_asked = excluded.is_asked,
    updated_at = strftime('%Y-%m-%dT%H:%M:%fZ', 'now');

-- name: ListSameCodePairs :many
SELECT * FROM same_code_pairs ORDER BY created_at, session_id, other_session_id;

-- name: DeleteSameCodePair :exec
DELETE FROM same_code_pairs
WHERE session_id = sqlc.arg(session_id) AND other_session_id = sqlc.arg(other_session_id);
