-- name: SetSessionAutoArchiveReason :execrows
UPDATE sessions SET auto_archive_reason = sqlc.arg(auto_archive_reason), updated_at = sqlc.arg(updated_at)
WHERE id = sqlc.arg(id) AND archived_at IS NOT NULL;

-- The two signal writers below leave updated_at alone: they are bookkeeping no
-- client reads, and a session list must not move because a pane printed.

-- name: UpdateSessionLastActive :exec
UPDATE sessions SET last_active_at = sqlc.arg(at)
WHERE id = sqlc.arg(id) AND (last_active_at IS NULL OR last_active_at < sqlc.arg(at));

-- name: UpdateSessionPersonReplied :exec
UPDATE sessions SET person_replied_at = sqlc.arg(at), is_awaiting_answer = 0
WHERE id = sqlc.arg(id) AND (person_replied_at IS NULL OR person_replied_at < sqlc.arg(at));

-- name: SetSessionAwaitingAnswer :exec
UPDATE sessions SET is_awaiting_answer = sqlc.arg(is_awaiting_answer) WHERE id = sqlc.arg(id);

-- name: GetAutoArchiveHeartbeat :one
SELECT beat_at FROM auto_archive_heartbeats WHERE id = 1;

-- name: UpsertAutoArchiveHeartbeat :exec
INSERT INTO auto_archive_heartbeats (id, beat_at) VALUES (1, sqlc.arg(beat_at))
ON CONFLICT (id) DO UPDATE SET beat_at = excluded.beat_at;

-- Clearing the reason also forgets that a removal set it.
-- name: SetSessionAutoArchiveHold :execrows
UPDATE sessions SET
    auto_archive_hold = sqlc.narg(auto_archive_hold),
    is_removal_held = CASE WHEN sqlc.narg(auto_archive_hold) IS NULL THEN 0 ELSE is_removal_held END,
    updated_at = sqlc.arg(updated_at)
WHERE id = sqlc.arg(id) AND archived_at IS NULL AND auto_archive_hold IS NOT sqlc.narg(auto_archive_hold);

-- An unattended removal kept the session (BOS-3091).
-- name: SetSessionRemovalHold :execrows
UPDATE sessions SET auto_archive_hold = sqlc.arg(auto_archive_hold), is_removal_held = 1, updated_at = sqlc.arg(updated_at)
WHERE id = sqlc.arg(id) AND archived_at IS NULL;
