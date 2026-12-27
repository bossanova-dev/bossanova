package db

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/recurser/bossalib/contract/cloud/sqlutil"
	"github.com/recurser/bossd/internal/db/sqlcgen"
	"github.com/recurser/bossd/internal/domain"
)

// MarkArchived archives the session and, in the same transaction, disables any
// cron job that wakes one of its chats, recording why, and deletes the replies
// held for its chats, which a restore must not send.
func (s *SQLiteSessionStore) MarkArchived(ctx context.Context, id string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin transaction: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	queries := sqlcgen.New(tx)

	now := sqlutil.TimeNow()
	n, err := queries.MarkSessionArchived(ctx, sqlcgen.MarkSessionArchivedParams{ID: id, ArchivedAt: &now, UpdatedAt: now})
	if err != nil {
		return fmt.Errorf("archive session: %w", err)
	}
	if n == 0 {
		return notFound(sql.ErrNoRows)
	}
	if err := disableCronJobsTargetingSession(ctx, queries, id, domain.CronDisabledSessionArchived); err != nil {
		return err
	}
	if err := queries.DeleteHeldRepliesBySessionID(ctx, id); err != nil {
		return fmt.Errorf("delete held_replies of archived session: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit transaction: %w", err)
	}
	return nil
}

func disableCronJobsTargetingSession(ctx context.Context, queries *sqlcgen.Queries, sessionID, reason string) error {
	if err := queries.UpdateCronJobsDisabledByTargetSession(ctx, sqlcgen.UpdateCronJobsDisabledByTargetSessionParams{
		SessionID: sessionID, DisabledReason: reason, UpdatedAt: sqlutil.TimeNow(),
	}); err != nil {
		return fmt.Errorf("disable cron jobs targeting session: %w", err)
	}
	return nil
}
