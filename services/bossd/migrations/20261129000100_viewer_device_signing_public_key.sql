-- +goose Up
ALTER TABLE viewer_device_approvals
    ADD COLUMN signing_public_key BLOB
    CHECK (signing_public_key IS NULL OR (typeof(signing_public_key) = 'blob' AND length(signing_public_key) = 32));

-- +goose Down
ALTER TABLE viewer_device_approvals DROP COLUMN signing_public_key;
