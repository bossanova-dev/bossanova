package db

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"math"

	org "github.com/recurser/bossalib/contract/cloud/orgroster"
	"github.com/recurser/bossalib/contract/cloud/sqlutil"
	"github.com/recurser/bossd/internal/db/sqlcgen"
	"github.com/recurser/bossd/internal/domain"
)

type OrganizationRosterHeadStore struct {
	db    *sql.DB
	scope string
}

func NewOrganizationRosterHeadStore(database *sql.DB, scope string) *OrganizationRosterHeadStore {
	return &OrganizationRosterHeadStore{db: database, scope: scope}
}

func (s *OrganizationRosterHeadStore) List(ctx context.Context) ([]domain.OrganizationRosterSnapshot, error) {
	rows, err := sqlcgen.New(s.db).ListOrganizationRosterHeads(ctx, s.scope)
	if err != nil {
		return nil, err
	}
	out := make([]domain.OrganizationRosterSnapshot, 0, len(rows))
	for _, raw := range rows {
		var snapshot domain.OrganizationRosterSnapshot
		if err := json.Unmarshal(raw, &snapshot); err != nil {
			return nil, err
		}
		out = append(out, snapshot)
	}
	return out, nil
}

func (s *OrganizationRosterHeadStore) Get(ctx context.Context, id string) (domain.OrganizationRosterSnapshot, error) {
	raw, err := sqlcgen.New(s.db).GetOrganizationRosterHead(ctx, sqlcgen.GetOrganizationRosterHeadParams{AccountScope: s.scope, OrganizationID: id})
	if errors.Is(err, sql.ErrNoRows) {
		return domain.OrganizationRosterSnapshot{}, nil
	}
	if err != nil {
		return domain.OrganizationRosterSnapshot{}, err
	}
	var out domain.OrganizationRosterSnapshot
	err = json.Unmarshal(raw, &out)
	return out, err
}

func (s *OrganizationRosterHeadStore) Set(ctx context.Context, id string, snapshot domain.OrganizationRosterSnapshot) error {
	if s.scope == "" || id == "" || snapshot.Head == nil || snapshot.Head.Seq > math.MaxInt64 || len(snapshot.Records) == 0 {
		return errors.New("invalid organization roster snapshot")
	}
	if snapshot.Head.Seq != uint64(len(snapshot.Records)-1) || snapshot.Head.EntryHash != org.EntryHash(snapshot.Records[len(snapshot.Records)-1].Entry) {
		return errors.New("organization roster head mismatch")
	}
	raw, err := json.Marshal(snapshot)
	if err != nil {
		return err
	}
	rows, err := sqlcgen.New(s.db).UpsertOrganizationRosterHead(ctx, sqlcgen.UpsertOrganizationRosterHeadParams{AccountScope: s.scope, OrganizationID: id, Seq: int64(snapshot.Head.Seq), EntryHash: snapshot.Head.EntryHash[:], Snapshot: raw, VerifiedAt: sqlutil.FormatTime(snapshot.Head.VerifiedAt)})
	if err != nil {
		return err
	}
	if rows != 1 {
		return org.ErrRollback
	}
	return nil
}
