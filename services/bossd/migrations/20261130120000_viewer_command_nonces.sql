-- +goose Up
CREATE TABLE viewer_command_nonces (
    viewer_device_id TEXT NOT NULL,
    nonce BLOB NOT NULL CHECK (typeof(nonce) = 'blob' AND length(nonce) = 16),
    expires_at TEXT NOT NULL,
    created_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now')),
    PRIMARY KEY (viewer_device_id, nonce)
);

CREATE INDEX idx_viewer_command_nonces_expires_at ON viewer_command_nonces (expires_at);

-- +goose Down
DROP TABLE viewer_command_nonces;
