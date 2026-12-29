package db

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"math"

	rostercontract "github.com/recurser/bossalib/contract/cloud/deviceroster"
	"github.com/recurser/bossalib/contract/cloud/sqlutil"
	"github.com/recurser/bossd/internal/db/sqlcgen"
	"github.com/recurser/bossd/internal/domain"
)

type DeviceRosterStore struct {
	db    *sql.DB
	scope string
}

func NewDeviceRosterStore(database *sql.DB, scope string) *DeviceRosterStore {
	return &DeviceRosterStore{db: database, scope: scope}
}

func (s *DeviceRosterStore) Get(ctx context.Context) (domain.DeviceRosterSnapshot, error) {
	var snapshot domain.DeviceRosterSnapshot
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return snapshot, err
	}
	defer func() { _ = tx.Rollback() }()
	q := sqlcgen.New(tx)
	head, err := q.GetDeviceRosterHead(ctx, s.scope)
	if errors.Is(err, sql.ErrNoRows) {
		return snapshot, nil
	}
	if err != nil {
		return snapshot, fmt.Errorf("get device roster head: %w", err)
	}
	if head.Seq < 0 || len(head.EntryHash) != 32 {
		return snapshot, errors.New("invalid stored roster head")
	}
	snapshot.Head = &domain.DeviceRosterHead{Seq: uint64(head.Seq), EntryHash: [32]byte(head.EntryHash), VerifiedAt: sqlutil.ParseTime(head.VerifiedAt)}
	rows, err := q.ListDeviceRosterEntries(ctx, s.scope)
	if err != nil {
		return snapshot, fmt.Errorf("list device roster: %w", err)
	}
	for _, r := range rows {
		if r.Seq < 0 || len(r.EntryHash) != 32 {
			return domain.DeviceRosterSnapshot{}, errors.New("invalid stored roster entry")
		}
		snapshot.Entries = append(snapshot.Entries, domain.DeviceRosterEntry{Seq: uint64(r.Seq), Entry: r.Entry, Signature: r.Signature, EntryHash: [32]byte(r.EntryHash), CreatedAt: sqlutil.ParseTime(r.CreatedAt)})
	}
	if snapshot.NewDevicePolicy, err = getNewDevicePolicy(ctx, q, s.scope); err != nil {
		return domain.DeviceRosterSnapshot{}, err
	}
	return snapshot, tx.Commit()
}

func getNewDevicePolicy(ctx context.Context, q *sqlcgen.Queries, scope string) (*rostercontract.SignedNewDevicePolicy, error) {
	row, err := q.GetNewDevicePolicy(ctx, scope)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("get new device policy: %w", err)
	}
	return &rostercontract.SignedNewDevicePolicy{
		NewDevicePolicy: rostercontract.NewDevicePolicy{
			UserScope: row.SignedUserScope, Revision: uint64(row.Revision), LetsIn: row.IsLettingIn, SetAt: uint64(row.SetAtUnix), SignerDeviceID: row.SignerDeviceID,
		},
		Signature: row.Signature,
	}, nil
}

func setNewDevicePolicy(ctx context.Context, q *sqlcgen.Queries, scope string, p rostercontract.SignedNewDevicePolicy) error {
	if p.Revision > math.MaxInt64 || p.SetAt > math.MaxInt64 {
		return errors.New("invalid new device policy")
	}
	if err := q.UpsertNewDevicePolicy(ctx, sqlcgen.UpsertNewDevicePolicyParams{
		UserScope: scope, SignedUserScope: p.UserScope, Revision: int64(p.Revision), IsLettingIn: p.LetsIn, SetAtUnix: int64(p.SetAt), SignerDeviceID: p.SignerDeviceID, Signature: p.Signature,
	}); err != nil {
		return fmt.Errorf("set new device policy: %w", err)
	}
	return nil
}

func (s *DeviceRosterStore) Set(ctx context.Context, snapshot domain.DeviceRosterSnapshot) error {
	if s.scope == "" || snapshot.Head == nil || len(snapshot.Entries) == 0 || snapshot.Head.Seq > math.MaxInt64 {
		return errors.New("invalid device roster snapshot")
	}
	last := snapshot.Entries[len(snapshot.Entries)-1]
	if last.Seq != snapshot.Head.Seq || last.EntryHash != snapshot.Head.EntryHash {
		return errors.New("device roster head does not match entries")
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	q := sqlcgen.New(tx)
	if err := q.DeleteDeviceRosterEntries(ctx, s.scope); err != nil {
		return err
	}
	for i, entry := range snapshot.Entries {
		if entry.Seq != uint64(i) || entry.Seq > math.MaxInt64 {
			return errors.New("invalid device roster sequence")
		}
		if err := q.CreateDeviceRosterEntry(ctx, sqlcgen.CreateDeviceRosterEntryParams{UserScope: s.scope, Seq: int64(entry.Seq), Entry: entry.Entry, Signature: entry.Signature, EntryHash: entry.EntryHash[:], CreatedAt: sqlutil.FormatTime(entry.CreatedAt)}); err != nil {
			return fmt.Errorf("create device roster entry: %w", err)
		}
	}
	if err := q.UpsertDeviceRosterHead(ctx, sqlcgen.UpsertDeviceRosterHeadParams{UserScope: s.scope, Seq: int64(snapshot.Head.Seq), EntryHash: snapshot.Head.EntryHash[:], VerifiedAt: sqlutil.FormatTime(snapshot.Head.VerifiedAt)}); err != nil {
		return err
	}
	if snapshot.NewDevicePolicy != nil {
		if err := setNewDevicePolicy(ctx, q, s.scope, *snapshot.NewDevicePolicy); err != nil {
			return err
		}
	}
	return tx.Commit()
}
