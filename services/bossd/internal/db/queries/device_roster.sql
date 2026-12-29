-- name: ListDeviceRosterEntries :many
SELECT seq, entry, signature, entry_hash, created_at FROM device_roster_entries
WHERE user_scope = ? ORDER BY seq;

-- name: GetDeviceRosterHead :one
SELECT seq, entry_hash, verified_at FROM device_roster_heads WHERE user_scope = ?;

-- name: DeleteDeviceRosterEntries :exec
DELETE FROM device_roster_entries WHERE user_scope = ?;

-- name: CreateDeviceRosterEntry :exec
INSERT INTO device_roster_entries (user_scope, seq, entry, signature, entry_hash, created_at)
VALUES (?, ?, ?, ?, ?, ?);

-- name: UpsertDeviceRosterHead :exec
INSERT INTO device_roster_heads (user_scope, seq, entry_hash, verified_at) VALUES (?, ?, ?, ?)
ON CONFLICT (user_scope) DO UPDATE SET seq = excluded.seq, entry_hash = excluded.entry_hash, verified_at = excluded.verified_at;

-- name: GetNewDevicePolicy :one
SELECT signed_user_scope, revision, is_letting_in, set_at_unix, signer_device_id, signature
FROM new_device_policies WHERE user_scope = ?;

-- name: UpsertNewDevicePolicy :exec
INSERT INTO new_device_policies (user_scope, signed_user_scope, revision, is_letting_in, set_at_unix, signer_device_id, signature)
VALUES (?, ?, ?, ?, ?, ?, ?)
ON CONFLICT (user_scope) DO UPDATE SET signed_user_scope = excluded.signed_user_scope, revision = excluded.revision, is_letting_in = excluded.is_letting_in, set_at_unix = excluded.set_at_unix, signer_device_id = excluded.signer_device_id, signature = excluded.signature;
