-- name: RecordViewerCommandNonce :execrows
INSERT INTO viewer_command_nonces (viewer_device_id, nonce, expires_at, created_at)
VALUES (?, ?, ?, ?)
ON CONFLICT (viewer_device_id, nonce) DO NOTHING;

-- name: DeleteExpiredViewerCommandNonces :exec
DELETE FROM viewer_command_nonces
WHERE expires_at <= ?;
