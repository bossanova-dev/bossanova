-- name: CreateRotationEvent :exec
INSERT INTO rotation_events (id, session_id, chat_id, provider, trigger_kind, from_account, to_account, reset_at, outcome, detail, created_at)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?);

-- name: ListRotationEventsBySession :many
SELECT * FROM rotation_events WHERE session_id = ? ORDER BY created_at DESC, id DESC LIMIT ?;

-- name: GetRotationEventByConfirmedAuthInvalidationSince :one
SELECT 1 FROM rotation_events
WHERE session_id = ? AND chat_id = ?
AND trigger_kind = 'ROTATION_TRIGGER_AUTH_INVALIDATED'
AND outcome NOT IN ('', 'ROTATION_OUTCOME_UNSPECIFIED', 'ROTATION_OUTCOME_STATUS_ONLY_DISABLED')
AND created_at >= ?
ORDER BY created_at DESC, id DESC LIMIT 1;

-- name: ListRotationEventsBySessions :many
-- Newest-first events per session, capped per session: an event is kept when
-- fewer than the cap events of its session are newer. Rotation events are audit
-- rows written only when an account rotates, so a session's history is small.
SELECT * FROM rotation_events e
WHERE e.session_id IN (sqlc.slice('session_ids'))
  AND (
    SELECT COUNT(*) FROM rotation_events newer
    WHERE newer.session_id = e.session_id
      AND (newer.created_at > e.created_at OR (newer.created_at = e.created_at AND newer.id > e.id))
  ) < CAST(? AS INTEGER)
ORDER BY e.session_id, e.created_at DESC, e.id DESC;
