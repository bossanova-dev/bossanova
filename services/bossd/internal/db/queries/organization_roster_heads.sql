-- name: ListOrganizationRosterHeads :many
SELECT snapshot FROM organization_roster_heads WHERE account_scope = ? ORDER BY organization_id;

-- name: GetOrganizationRosterHead :one
SELECT snapshot FROM organization_roster_heads WHERE account_scope = ? AND organization_id = ?;

-- name: UpsertOrganizationRosterHead :execrows
INSERT INTO organization_roster_heads (account_scope, organization_id, seq, entry_hash, snapshot, verified_at)
VALUES (?, ?, ?, ?, ?, ?)
ON CONFLICT (account_scope, organization_id) DO UPDATE SET
    seq = excluded.seq, entry_hash = excluded.entry_hash, snapshot = excluded.snapshot, verified_at = excluded.verified_at
WHERE excluded.seq > organization_roster_heads.seq
   OR (excluded.seq = organization_roster_heads.seq AND excluded.entry_hash = organization_roster_heads.entry_hash);
