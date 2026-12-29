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

// MergeRuleStore keeps what the person said about suggested merge rules.
type MergeRuleStore struct {
	db *sql.DB
}

// NewMergeRuleStore creates a SQLite-backed MergeRuleStore.
func NewMergeRuleStore(db *sql.DB) *MergeRuleStore { return &MergeRuleStore{db: db} }

// Get returns a repository's row; one without a row is not an error.
func (s *MergeRuleStore) Get(ctx context.Context, repoID string) (domain.MergeRuleAnswers, error) {
	row, err := sqlcgen.New(s.db).GetMergeRuleAnswers(ctx, repoID)
	if errors.Is(err, sql.ErrNoRows) {
		return domain.MergeRuleAnswers{RepoID: repoID}, nil
	}
	if err != nil {
		return domain.MergeRuleAnswers{}, fmt.Errorf("get what was said about merge rules: %w", err)
	}
	out := domain.MergeRuleAnswers{RepoID: row.RepoID, SuggestedPath: row.SuggestedPath, ChangeSessionID: row.ChangeSessionID}
	if row.SuggestedAt != "" {
		out.SuggestedAt = textTime(row.SuggestedAt)
	}
	if err := json.Unmarshal([]byte(row.DismissedPaths), &out.Dismissed); err != nil {
		return domain.MergeRuleAnswers{}, fmt.Errorf("read the paths never to suggest: %w", err)
	}
	return out, nil
}

// Upsert records answers, replacing the repository's earlier row.
func (s *MergeRuleStore) Upsert(ctx context.Context, answers domain.MergeRuleAnswers) error {
	dismissed, err := json.Marshal(append([]string{}, answers.Dismissed...))
	if err != nil {
		return fmt.Errorf("write the paths never to suggest: %w", err)
	}
	params := sqlcgen.UpsertMergeRuleAnswersParams{
		RepoID: answers.RepoID, SuggestedPath: answers.SuggestedPath, DismissedPaths: string(dismissed), ChangeSessionID: answers.ChangeSessionID,
	}
	if !answers.SuggestedAt.IsZero() {
		params.SuggestedAt = sqlutil.FormatTime(answers.SuggestedAt)
	}
	if err := sqlcgen.New(s.db).UpsertMergeRuleAnswers(ctx, params); err != nil {
		return fmt.Errorf("save what was said about merge rules: %w", err)
	}
	return nil
}

// GetLastSuggestion returns when any repository last got a new suggestion, the
// zero time when none ever did.
func (s *MergeRuleStore) GetLastSuggestion(ctx context.Context) (time.Time, error) {
	at, err := sqlcgen.New(s.db).GetLastMergeRuleSuggestion(ctx)
	if err != nil {
		return time.Time{}, fmt.Errorf("get the last suggested merge rule: %w", err)
	}
	if at == "" {
		return time.Time{}, nil
	}
	return textTime(at), nil
}

// ListReplies returns when the person last wrote to the agents of pull requests
// that were ready.
func (s *MergeRuleStore) ListReplies(ctx context.Context, repoID string) ([]domain.PRReply, error) {
	rows, err := sqlcgen.New(s.db).ListRepliesToReadyPRs(ctx, repoID)
	if err != nil {
		return nil, fmt.Errorf("list replies about ready pull requests: %w", err)
	}
	return mapRows(rows, func(row sqlcgen.ListRepliesToReadyPRsRow) domain.PRReply {
		return domain.PRReply{Number: int(row.PrNumber), At: textTime(row.RepliedAt)}
	}), nil
}
