-- name: UpsertChatLimitWait :exec
INSERT INTO chat_limit_waits (agent_session_id, session_id, resume_at) VALUES (?, ?, ?)
ON CONFLICT (agent_session_id) DO UPDATE SET resume_at = excluded.resume_at;

-- name: ListChatLimitWaits :many
SELECT * FROM chat_limit_waits ORDER BY resume_at;

-- name: DeleteChatLimitWait :exec
DELETE FROM chat_limit_waits WHERE agent_session_id = ?;
