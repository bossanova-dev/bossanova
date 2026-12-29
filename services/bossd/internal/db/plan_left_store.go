package db

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/recurser/bossalib/contract/cloud/sqlutil"
	"github.com/recurser/bossd/internal/db/sqlcgen"
	"github.com/recurser/bossd/internal/domain"
)

// PlanLeftStore keeps what the person answered about the end of each account's
// weekly limit, and reads what earlier builds used.
type PlanLeftStore struct {
	db *sql.DB
}

// NewPlanLeftStore creates a SQLite-backed PlanLeftStore.
func NewPlanLeftStore(db *sql.DB) *PlanLeftStore { return &PlanLeftStore{db: db} }

// Get returns an account's row; one without a row is not an error.
func (s *PlanLeftStore) Get(ctx context.Context, accountID string) (domain.PlanLeft, error) {
	row, err := sqlcgen.New(s.db).GetPlanLeft(ctx, accountID)
	if errors.Is(err, sql.ErrNoRows) {
		return domain.PlanLeft{AccountID: accountID}, nil
	}
	if err != nil {
		return domain.PlanLeft{}, fmt.Errorf("get what is left of a plan: %w", err)
	}
	out := domain.PlanLeft{AccountID: row.AccountID, WeeklyWork: row.WeeklyWork}
	if row.AnsweredResetAt != "" {
		out.AnsweredResetAt = textTime(row.AnsweredResetAt)
	}
	if err := json.Unmarshal([]byte(row.Tickets), &out.Tickets); err != nil {
		return domain.PlanLeft{}, fmt.Errorf("read the chosen tickets: %w", err)
	}
	return out, nil
}

// Upsert records left, replacing the account's earlier row.
func (s *PlanLeftStore) Upsert(ctx context.Context, left domain.PlanLeft) error {
	tickets := []byte("[]")
	if len(left.Tickets) > 0 {
		var err error
		if tickets, err = json.Marshal(left.Tickets); err != nil {
			return fmt.Errorf("write the chosen tickets: %w", err)
		}
	}
	params := sqlcgen.UpsertPlanLeftParams{AccountID: left.AccountID, WeeklyWork: left.WeeklyWork, Tickets: string(tickets)}
	if !left.AnsweredResetAt.IsZero() {
		params.AnsweredResetAt = sqlutil.FormatTime(left.AnsweredResetAt)
	}
	if err := sqlcgen.New(s.db).UpsertPlanLeft(ctx, params); err != nil {
		return fmt.Errorf("save what is left of a plan: %w", err)
	}
	return nil
}

// ListBuilds returns the builds of tickets that ended in a pull request, the
// newest first.
func (s *PlanLeftStore) ListBuilds(ctx context.Context, since time.Time) ([]domain.TicketBuild, error) {
	rows, err := sqlcgen.New(s.db).ListTicketBuilds(ctx, sqlutil.FormatTime(since))
	if err != nil {
		return nil, fmt.Errorf("list ticket builds: %w", err)
	}
	return mapRows(rows, func(row sqlcgen.ListTicketBuildsRow) domain.TicketBuild {
		return domain.TicketBuild{RepoID: row.RepoID, TicketID: row.TicketID, Work: row.Work}
	}), nil
}

// GetWork returns the work this computer did on an account.
func (s *PlanLeftStore) GetWork(ctx context.Context, accountID string, since time.Time) (float64, error) {
	work, err := sqlcgen.New(s.db).GetAccountWork(ctx, sqlcgen.GetAccountWorkParams{AccountID: &accountID, Since: sqlutil.FormatTime(since)})
	if err != nil {
		return 0, fmt.Errorf("get the work on an account: %w", err)
	}
	return work, nil
}
