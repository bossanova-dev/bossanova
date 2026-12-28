-- name: CreateHumanTask :execrows
INSERT INTO human_tasks (id, agent_chat_id, title, body, options_json, idempotency_key, assignee_user_id, assignee_name, created_at)
SELECT sqlc.arg(id), c.id, sqlc.arg(title), sqlc.arg(body), sqlc.arg(options_json), sqlc.arg(idempotency_key),
    sqlc.arg(assignee_user_id), sqlc.arg(assignee_name), sqlc.arg(created_at)
FROM agent_chats c JOIN sessions s ON s.id = c.session_id
WHERE c.agent_session_id = sqlc.arg(agent_session_id) AND c.trashed_at IS NULL AND s.archived_at IS NULL
LIMIT 1;

-- name: GetHumanTask :one
SELECT sqlc.embed(t), c.agent_session_id, c.session_id, s.repo_id,
    CAST(COALESCE(h.state, '') AS TEXT) AS held_state, CAST(COALESCE(h.reason, '') AS TEXT) AS held_reason
FROM human_tasks t
JOIN agent_chats c ON c.id = t.agent_chat_id
JOIN sessions s ON s.id = c.session_id
LEFT JOIN held_replies h ON h.id = t.held_reply_id
WHERE t.id = sqlc.arg(id) AND c.trashed_at IS NULL;

-- name: GetHumanTaskIDByIdempotencyKey :one
SELECT t.id FROM human_tasks t JOIN agent_chats c ON c.id = t.agent_chat_id
WHERE c.agent_session_id = sqlc.arg(agent_session_id) AND t.idempotency_key = sqlc.arg(idempotency_key);

-- name: CountHumanTasksOpen :one
SELECT COUNT(*) FROM human_tasks t JOIN agent_chats c ON c.id = t.agent_chat_id
WHERE c.agent_session_id = sqlc.arg(agent_session_id) AND t.state = 'open';

-- An empty session_id lists every session. A trashed chat and an archived
-- session keep their tasks for a restore, but nobody is asked for them.
-- name: ListHumanTasks :many
SELECT sqlc.embed(t), c.agent_session_id, c.session_id, s.repo_id,
    CAST(COALESCE(h.state, '') AS TEXT) AS held_state, CAST(COALESCE(h.reason, '') AS TEXT) AS held_reason
FROM human_tasks t
JOIN agent_chats c ON c.id = t.agent_chat_id
JOIN sessions s ON s.id = c.session_id
LEFT JOIN held_replies h ON h.id = t.held_reply_id
WHERE c.trashed_at IS NULL AND s.archived_at IS NULL
    AND (sqlc.arg(session_id) = '' OR c.session_id = sqlc.arg(session_id))
    AND (t.state = 'open' OR sqlc.arg(should_include_closed))
ORDER BY t.created_at, t.rowid;

-- name: MarkHumanTaskClosed :execrows
UPDATE human_tasks SET state = sqlc.arg(state), answer = sqlc.arg(answer),
    answered_by_agent_session_id = sqlc.arg(answered_by_agent_session_id), confidence_reason = sqlc.arg(confidence_reason),
    held_reply_id = sqlc.arg(held_reply_id), closed_at = sqlc.arg(closed_at)
WHERE id = sqlc.arg(id) AND state = 'open';

-- name: UpdateHumanTaskAssignee :execrows
UPDATE human_tasks SET assignee_user_id = sqlc.arg(assignee_user_id), assignee_name = sqlc.arg(assignee_name)
WHERE id = sqlc.arg(id) AND state = 'open';

-- name: MarkHumanTaskDelivered :exec
UPDATE human_tasks SET delivered_at = sqlc.arg(delivered_at) WHERE held_reply_id = sqlc.arg(held_reply_id) AND held_reply_id <> '';

-- name: UpdateHumanTasksChat :exec
UPDATE human_tasks SET agent_chat_id = (SELECT c.id FROM agent_chats c WHERE c.agent_session_id = sqlc.arg(new_agent_session_id))
WHERE agent_chat_id IN (SELECT c.id FROM agent_chats c WHERE c.agent_session_id = sqlc.arg(old_agent_session_id));
