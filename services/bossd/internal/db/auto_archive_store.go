package db

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/recurser/bossalib/contract/cloud/sqlutil"
	"github.com/recurser/bossalib/models"
	"github.com/recurser/bossd/internal/db/sqlcgen"
)

// SQLiteAutoArchiveStore holds what the automatic archive rules record about
// sessions, and the worker's heartbeat.
type SQLiteAutoArchiveStore struct{ db *sql.DB }

// NewAutoArchiveStore returns a store over db.
func NewAutoArchiveStore(db *sql.DB) *SQLiteAutoArchiveStore {
	return &SQLiteAutoArchiveStore{db: db}
}

// GetHeartbeat returns when the archive worker last ran, or the zero time when
// it never has.
func (s *SQLiteAutoArchiveStore) GetHeartbeat(ctx context.Context) (time.Time, error) {
	value, err := sqlcgen.New(s.db).GetAutoArchiveHeartbeat(ctx)
	if errors.Is(err, sql.ErrNoRows) {
		return time.Time{}, nil
	}
	if err != nil {
		return time.Time{}, fmt.Errorf("get auto-archive heartbeat: %w", err)
	}
	return textTime(value), nil
}

// SetHeartbeat records that the archive worker ran at at.
func (s *SQLiteAutoArchiveStore) SetHeartbeat(ctx context.Context, at time.Time) error {
	if err := sqlcgen.New(s.db).UpsertAutoArchiveHeartbeat(ctx, sqlutil.FormatTime(at)); err != nil {
		return fmt.Errorf("set auto-archive heartbeat: %w", err)
	}
	return nil
}

// SetReason records which rule archived the session. It reports
// domain.ErrNotFound when the session is not archived.
func (s *SQLiteAutoArchiveStore) SetReason(ctx context.Context, sessionID string, reason models.AutoArchiveReason) error {
	n, err := sqlcgen.New(s.db).SetSessionAutoArchiveReason(ctx, sqlcgen.SetSessionAutoArchiveReasonParams{
		ID: sessionID, AutoArchiveReason: optionalText(string(reason)), UpdatedAt: sqlutil.TimeNow(),
	})
	if err != nil {
		return fmt.Errorf("set auto-archive reason: %w", err)
	}
	if n == 0 {
		return notFound(sql.ErrNoRows)
	}
	return nil
}

// RecordActivity moves the session's last-active time forward to at.
func (s *SQLiteAutoArchiveStore) RecordActivity(ctx context.Context, sessionID string, at time.Time) error {
	if err := sqlcgen.New(s.db).UpdateSessionLastActive(ctx, sqlcgen.UpdateSessionLastActiveParams{
		ID: sessionID, At: timeText(&at),
	}); err != nil {
		return fmt.Errorf("record session activity: %w", err)
	}
	return nil
}

// RecordPersonReply moves the time a person last typed into the session forward
// to at, and clears any question that was waiting on them.
func (s *SQLiteAutoArchiveStore) RecordPersonReply(ctx context.Context, sessionID string, at time.Time) error {
	if err := sqlcgen.New(s.db).UpdateSessionPersonReplied(ctx, sqlcgen.UpdateSessionPersonRepliedParams{
		ID: sessionID, At: timeText(&at),
	}); err != nil {
		return fmt.Errorf("record person reply: %w", err)
	}
	return nil
}

// SetAwaitingAnswer records whether the session's last observed state was a
// question to the person.
func (s *SQLiteAutoArchiveStore) SetAwaitingAnswer(ctx context.Context, sessionID string, awaiting bool) error {
	if err := sqlcgen.New(s.db).SetSessionAwaitingAnswer(ctx, sqlcgen.SetSessionAwaitingAnswerParams{
		ID: sessionID, IsAwaitingAnswer: awaiting,
	}); err != nil {
		return fmt.Errorf("set awaiting answer: %w", err)
	}
	return nil
}

// SetHold records why an automatic archive left a live session alone, or clears
// it. It reports whether the stored value changed.
func (s *SQLiteAutoArchiveStore) SetHold(ctx context.Context, sessionID string, hold models.AutoArchiveHold) (bool, error) {
	n, err := sqlcgen.New(s.db).SetSessionAutoArchiveHold(ctx, sqlcgen.SetSessionAutoArchiveHoldParams{
		ID: sessionID, AutoArchiveHold: optionalText(string(hold)), UpdatedAt: sqlutil.TimeNow(),
	})
	if err != nil {
		return false, fmt.Errorf("set auto-archive hold: %w", err)
	}
	return n > 0, nil
}

// SetRemovalHold records why an unattended removal kept a live session. It
// reports whether there was such a session.
func (s *SQLiteAutoArchiveStore) SetRemovalHold(ctx context.Context, sessionID string, hold models.AutoArchiveHold) (bool, error) {
	n, err := sqlcgen.New(s.db).SetSessionRemovalHold(ctx, sqlcgen.SetSessionRemovalHoldParams{
		ID: sessionID, AutoArchiveHold: optionalText(string(hold)), UpdatedAt: sqlutil.TimeNow(),
	})
	if err != nil {
		return false, fmt.Errorf("set removal hold: %w", err)
	}
	return n > 0, nil
}
