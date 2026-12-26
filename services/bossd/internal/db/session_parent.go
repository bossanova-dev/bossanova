package db

import (
	"context"
	"fmt"

	"github.com/recurser/bossalib/machine"
	"github.com/recurser/bossalib/models"
	"github.com/recurser/bossd/internal/db/sqlcgen"
	"github.com/recurser/bossd/internal/domain"
)

// SetParentTracker records the parent of the session's ticket, or clears it
// when parentTrackerID is empty. It writes only while the session still carries
// expectedTrackerID, so a lookup that answers after the link changed writes
// nothing. It leaves updated_at alone: nesting is not a change to the work.
func (s *SQLiteSessionStore) SetParentTracker(ctx context.Context, id, expectedTrackerID, parentTrackerID string) (bool, error) {
	var parent *string
	if parentTrackerID != "" {
		parent = &parentTrackerID
	}
	n, err := sqlcgen.New(s.db).SetSessionParentTracker(ctx, sqlcgen.SetSessionParentTrackerParams{
		ParentTrackerID: parent, ID: id, TrackerID: &expectedTrackerID,
	})
	if err != nil {
		return false, fmt.Errorf("set parent tracker: %w", err)
	}
	return n == 1, nil
}

// ListByTrackerID returns the unarchived sessions linked to trackerID, oldest
// first.
func (s *SQLiteSessionStore) ListByTrackerID(ctx context.Context, trackerID string) ([]*models.Session, error) {
	rows, err := sqlcgen.New(s.db).ListSessionsByTrackerID(ctx, &trackerID)
	if err != nil {
		return nil, fmt.Errorf("list sessions by tracker id: %w", err)
	}
	return mapRows(rows, sessionFromRow), nil
}

// ListArchivedMerged returns the merged, archived sessions that name a parent,
// counted by the parent sources they share.
func (s *SQLiteSessionStore) ListArchivedMerged(ctx context.Context) ([]domain.ArchivedSubSessions, error) {
	rows, err := sqlcgen.New(s.db).ListArchivedNesting(ctx, int64(machine.Merged))
	if err != nil {
		return nil, fmt.Errorf("list archived merged sessions: %w", err)
	}
	return mapRows(rows, func(row sqlcgen.ListArchivedNestingRow) domain.ArchivedSubSessions {
		return domain.ArchivedSubSessions{
			Like: &models.Session{
				RepoID:          row.RepoID,
				ParentSessionID: row.ParentSessionID,
				EpicTrackerID:   row.EpicTrackerID,
				ParentTrackerID: row.ParentTrackerID,
			},
			Count: int(row.SessionCount),
		}
	}), nil
}
