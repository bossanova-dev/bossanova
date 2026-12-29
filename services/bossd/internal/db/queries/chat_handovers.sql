-- name: CreateChatHandover :one
INSERT INTO chat_handovers (chat_id, from_agent_name, from_provider_session_id, from_account_id, from_model, from_effort, to_agent_name, is_automatic, facts_json, created_at)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?) RETURNING id;

-- name: ListChatHandovers :many
SELECT * FROM chat_handovers WHERE chat_id = ? ORDER BY id;

-- name: DeleteChatHandover :exec
DELETE FROM chat_handovers WHERE id = ?;
