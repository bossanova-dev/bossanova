-- +goose Up
CREATE TABLE new_device_policies (
    user_scope TEXT PRIMARY KEY,
    signed_user_scope TEXT NOT NULL,
    revision INTEGER NOT NULL CHECK (revision > 0),
    is_letting_in INTEGER NOT NULL CHECK (is_letting_in IN (0, 1)),
    set_at_unix INTEGER NOT NULL,
    signer_device_id TEXT NOT NULL,
    signature BLOB NOT NULL CHECK (length(signature) = 64)
);

-- +goose Down
DROP TABLE new_device_policies;
