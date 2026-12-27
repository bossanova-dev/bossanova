-- name: CreateHeldReply :execrows
INSERT INTO held_replies (id, agent_chat_id, position, state, reason, message, attachments_json, uploader_id, should_wake_if_asleep, is_from_cloud, created_at, updated_at)
SELECT sqlc.arg(id), c.id, (SELECT COALESCE(MAX(h.position), 0) + 1 FROM held_replies h), 'waiting', sqlc.arg(reason), sqlc.arg(message),
    sqlc.arg(attachments_json), sqlc.arg(uploader_id), sqlc.arg(should_wake_if_asleep), sqlc.arg(is_from_cloud), sqlc.arg(created_at), sqlc.arg(created_at)
FROM agent_chats c JOIN sessions s ON s.id = c.session_id
WHERE c.agent_session_id = sqlc.arg(agent_session_id) AND c.trashed_at IS NULL AND s.archived_at IS NULL
LIMIT 1;

-- name: GetHeldReply :one
SELECT sqlc.embed(h), c.agent_session_id FROM held_replies h JOIN agent_chats c ON c.id = h.agent_chat_id
WHERE h.id = sqlc.arg(id);

-- name: ListHeldReplyWaitingChats :many
SELECT DISTINCT c.agent_session_id FROM held_replies h JOIN agent_chats c ON c.id = h.agent_chat_id
WHERE h.state = 'waiting';

-- name: ListHeldReplyTurns :many
SELECT h.id, h.should_wake_if_asleep, h.is_from_cloud FROM held_replies h JOIN agent_chats c ON c.id = h.agent_chat_id
WHERE c.agent_session_id = sqlc.arg(agent_session_id) AND h.state = 'waiting'
ORDER BY h.position;

-- name: CountHeldRepliesUnsettled :one
SELECT COUNT(*) FROM held_replies h JOIN agent_chats c ON c.id = h.agent_chat_id
WHERE c.agent_session_id = sqlc.arg(agent_session_id) AND h.state IN ('waiting', 'delivering');

-- name: ListHeldReplyAttachments :many
SELECT attachments_json FROM held_replies WHERE attachments_json <> '[]';

-- name: ListHeldRepliesByAgentSessionID :many
SELECT sqlc.embed(h), c.agent_session_id FROM held_replies h JOIN agent_chats c ON c.id = h.agent_chat_id
WHERE c.agent_session_id = sqlc.arg(agent_session_id)
ORDER BY h.position;

-- name: MarkHeldReplyDelivering :execrows
UPDATE held_replies SET state = 'delivering', reason = '', updated_at = sqlc.arg(updated_at)
WHERE id = sqlc.arg(id) AND state = 'waiting';

-- name: UpdateHeldReplyWaitingReason :exec
UPDATE held_replies SET reason = sqlc.arg(reason), updated_at = sqlc.arg(updated_at)
WHERE id = sqlc.arg(id) AND state = 'waiting' AND reason <> sqlc.arg(reason);

-- name: MarkHeldReplyUndelivered :exec
UPDATE held_replies SET state = sqlc.arg(state), reason = sqlc.arg(reason), updated_at = sqlc.arg(updated_at)
WHERE id = sqlc.arg(id);

-- name: MarkHeldRepliesAsleep :exec
UPDATE held_replies SET should_wake_if_asleep = 0, reason = sqlc.arg(reason), updated_at = sqlc.arg(updated_at)
WHERE state = 'waiting' AND agent_chat_id IN (SELECT c.id FROM agent_chats c WHERE c.agent_session_id = sqlc.arg(agent_session_id));

-- name: UpdateHeldRepliesChat :exec
UPDATE held_replies SET agent_chat_id = (SELECT c.id FROM agent_chats c WHERE c.agent_session_id = sqlc.arg(new_agent_session_id))
WHERE agent_chat_id IN (SELECT c.id FROM agent_chats c WHERE c.agent_session_id = sqlc.arg(old_agent_session_id));

-- name: MarkHeldReplyFilesExpired :exec
UPDATE held_replies SET attachments_json = '[]', reason = reason || sqlc.arg(notice)
WHERE state IN ('failed', 'unconfirmed') AND attachments_json <> '[]' AND updated_at < sqlc.arg(settled_before);

-- name: MarkHeldRepliesInterrupted :exec
UPDATE held_replies SET state = 'unconfirmed', reason = sqlc.arg(reason), updated_at = sqlc.arg(updated_at)
WHERE state = 'delivering';

-- name: DeleteHeldReply :exec
DELETE FROM held_replies WHERE id = sqlc.arg(id);

-- name: DeleteHeldReplyWithdrawn :one
DELETE FROM held_replies
WHERE held_replies.id = sqlc.arg(id) AND state <> 'delivering'
    AND agent_chat_id IN (SELECT c.id FROM agent_chats c WHERE c.session_id = sqlc.arg(session_id))
RETURNING *;

-- name: GetHeldReplyIDInSession :one
SELECT h.id FROM held_replies h JOIN agent_chats c ON c.id = h.agent_chat_id
WHERE h.id = sqlc.arg(id) AND c.session_id = sqlc.arg(session_id);

-- name: DeleteHeldRepliesByAgentSessionID :exec
DELETE FROM held_replies
WHERE agent_chat_id IN (SELECT c.id FROM agent_chats c WHERE c.agent_session_id = sqlc.arg(agent_session_id));

-- name: DeleteHeldRepliesBySessionID :exec
DELETE FROM held_replies
WHERE agent_chat_id IN (SELECT c.id FROM agent_chats c WHERE c.session_id = sqlc.arg(session_id));
