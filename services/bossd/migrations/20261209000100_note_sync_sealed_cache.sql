-- +goose Up
ALTER TABLE note_sync_states ADD COLUMN synced_content_digest TEXT;
ALTER TABLE note_sync_states ADD COLUMN synced_sealed_body BLOB;
ALTER TABLE note_sync_states ADD COLUMN synced_tag_hashes TEXT;

UPDATE note_sync_states
SET sync_state = 'pending',
    source_version = source_version + 1,
    next_attempt_at = NULL,
    attempt_count = 0,
    last_error = NULL
WHERE is_deleted = 0
  AND sync_state IN ('synced', 'failed', 'rate_limited', 'rejected');

-- +goose Down
ALTER TABLE note_sync_states DROP COLUMN synced_tag_hashes;
ALTER TABLE note_sync_states DROP COLUMN synced_sealed_body;
ALTER TABLE note_sync_states DROP COLUMN synced_content_digest;
