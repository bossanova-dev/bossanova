package cron

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/recurser/bossalib/contract/plugin/agenterr"
	"github.com/recurser/bossalib/models"
	"github.com/recurser/bossd/internal/domain"
	"github.com/rs/zerolog"
)

// FailedFiresToAlert is how many fires in a row must fail to start a session
// before the scheduler leaves the operator a note. A failed fire creates no
// session, so without the note a cron can fail for days with nothing on any
// screen (the 2026-12 codex outage: 49 failed fires over two days).
const FailedFiresToAlert = 3

// fireErrorSummaryRunes bounds the stored error summary. The cause of a failed
// agent start sits at the END of the error (the pane tail), so the summary
// keeps both ends of a long message.
const fireErrorSummaryRunes = 400

// NoteCreator records an operator note. Satisfied by db.NoteStore.
type NoteCreator interface {
	Create(ctx context.Context, params domain.CreateNoteParams) (*domain.Note, error)
}

// AgentAccountAuthFailures fails an agent account whose credential the provider
// refused, so it stops being chosen for new sessions until the operator signs
// in again.
type AgentAccountAuthFailures interface {
	RecordAuthFailure(ctx context.Context, accountID, reason string) error
}

// agentAccountScopedError is a start failure that names the agent account it ran
// on (session.DeliveryUnconfirmedError).
type agentAccountScopedError interface {
	error
	AgentAccountID() string
}

var whitespaceRun = regexp.MustCompile(`\s+`)

// summarizeFireError renders err as one redacted line of at most
// fireErrorSummaryRunes, keeping the head (what failed) and the tail (why).
func summarizeFireError(err error) string {
	if err == nil {
		return ""
	}
	s := string(agenterr.Redact([]byte(err.Error())))
	s = strings.TrimSpace(whitespaceRun.ReplaceAllString(s, " "))
	r := []rune(s)
	if len(r) <= fireErrorSummaryRunes {
		return s
	}
	half := (fireErrorSummaryRunes - 1) / 2
	return string(r[:half]) + "…" + string(r[len(r)-half:])
}

// authFailedAccount returns the account a start failure ran on when the
// failure says the provider refused that account's credential.
func authFailedAccount(err error, now time.Time) (string, bool) {
	var scoped agentAccountScopedError
	if !errors.As(err, &scoped) || scoped.AgentAccountID() == "" {
		return "", false
	}
	if agenterr.Classify(scoped.Error(), now).Kind != agenterr.KindAuthInvalidated {
		return "", false
	}
	return scoped.AgentAccountID(), true
}

// recordFireFailure counts a fire that never reached a session, alerts the
// operator once the streak reaches FailedFiresToAlert, and fails the account
// whose credential the start failure names as refused. Every write is best
// effort: the fire has already failed and its error is returned regardless.
func (s *Scheduler) recordFireFailure(ctx context.Context, job *domain.CronJob, failedAt time.Time, cause error, logger zerolog.Logger) {
	summary := summarizeFireError(cause)
	count, err := s.store.RecordFireFailure(ctx, job.ID, failedAt, summary)
	if err != nil {
		logger.Warn().Err(err).Msg("fire: could not record the failed fire")
	} else if count == FailedFiresToAlert {
		s.noteFailingCron(ctx, job, count, failedAt, summary, logger)
	}
	if accountID, ok := authFailedAccount(cause, failedAt); ok && s.refusals != nil {
		reason := "agent start refused the credential: " + summary
		if err := s.refusals.RecordAuthFailure(ctx, accountID, reason); err != nil {
			logger.Warn().Err(err).Str("account_id", accountID).Msg("fire: could not fail the refused account")
		} else {
			logger.Warn().Str("account_id", accountID).Msg("fire: agent start refused the account's credential; account health failed")
		}
	}
}

// noteFailingCron leaves the operator a repo note tagged cron-failing. One
// note per failure streak: it is written when the count first reaches the
// threshold, and the idempotency key pins it to that moment.
func (s *Scheduler) noteFailingCron(ctx context.Context, job *domain.CronJob, count int, failedAt time.Time, summary string, logger zerolog.Logger) {
	before := "a session started"
	if job.TargetChatID != "" {
		before = "its chat was posted to"
	}
	logger.Error().Int("consecutive_failed_fires", count).Str("last_fire_error", summary).
		Msg("fire: cron keeps failing")
	if s.notes == nil {
		return
	}
	key := fmt.Sprintf("cron-failing:%s:%s", job.ID, failedAt.UTC().Format(time.RFC3339))
	body := fmt.Sprintf("Cron %s failed %d fires in a row before %s.\n\nLast error: %s\n\nOpen it in Settings, under Scheduler, and check the agent account it runs on.",
		job.Name, count, before, summary)
	if _, err := s.notes.Create(ctx, domain.CreateNoteParams{
		RepoID:         job.RepoID,
		Body:           body,
		Tags:           []string{"cron", models.NoteTagCronFailing},
		IdempotencyKey: &key,
	}); err != nil {
		logger.Warn().Err(err).Msg("fire: could not note the failing cron")
	}
}
