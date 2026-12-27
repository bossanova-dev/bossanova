package cron

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/recurser/bossalib/models"
	"github.com/recurser/bossd/internal/domain"
)

// outageStartFailure is the pane-tail cause of the 2026-12 delta outage: codex
// exited during TUI bootstrap because its refresh token had been refused.
const outageStartFailure = "first input not confirmed (agent-exited): the agent exited before submitting its first input; " +
	"diagnosis: input-file=consumed argv-carries-input=yes composer=none working=no account=c981983a4a73e555 resolve=\"\"; pane tail:\n" +
	"Error: account/read failed during TUI bootstrap: account/read failed: workspace routing discovery unauthorized (401) (code -32603)"

func (f *fakeStore) RecordFireFailure(ctx context.Context, id string, failedAt time.Time, errSummary string) (int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	j, ok := f.jobs[id]
	if !ok {
		return 0, domain.ErrNotFound
	}
	j.ConsecutiveFailedFireCount++
	j.LastFireError = errSummary
	at := failedAt
	j.LastFireFailedAt = &at
	return j.ConsecutiveFailedFireCount, nil
}

// startFailure mimics session.DeliveryUnconfirmedError: a start failure that
// names the account it ran on.
type startFailure struct{ reason, account string }

func (e *startFailure) Error() string          { return e.reason }
func (e *startFailure) AgentAccountID() string { return e.account }

type fakeNotes struct {
	mu    sync.Mutex
	notes []domain.CreateNoteParams
}

func (f *fakeNotes) Create(_ context.Context, p domain.CreateNoteParams) (*domain.Note, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.notes = append(f.notes, p)
	return &domain.Note{RepoID: p.RepoID, Body: p.Body, Tags: p.Tags}, nil
}

type fakeAgentAccountAuth struct {
	mu     sync.Mutex
	failed map[string]string
}

func (f *fakeAgentAccountAuth) RecordAuthFailure(_ context.Context, accountID, reason string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.failed == nil {
		f.failed = map[string]string{}
	}
	f.failed[accountID] = reason
	return nil
}

func wrappedStartFailure(account string) error {
	cause := &startFailure{reason: outageStartFailure, account: account}
	return fmt.Errorf("start session 7537b946802ea033: start tmux chat: agent start failed after 1 attempts: %w", cause)
}

// TestFailedFiresAreCountedAndAlerted_ScheduledJobs_AC549901 is the delta outage as the scheduler saw
// it: a codex build cron whose every fire failed before a session existed.
// Each failure is counted on the job with its cause, the operator gets one
// note when the streak reaches FailedFiresToAlert, the refused account is
// failed, and the next successful spawn clears the streak.
func TestFailedFiresAreCountedAndAlerted_ScheduledJobs_AC549901(t *testing.T) {
	store := newFakeStore()
	job := makeJob("ab4946269cef9e75", "@every 1m", true)
	job.Name = "bs-build"
	store.put(job)
	creator := newFakeCreator()
	creator.err = wrappedStartFailure("c981983a4a73e555")
	notes := &fakeNotes{}
	accounts := &fakeAgentAccountAuth{}

	s := newTestScheduler(t, store, newFakeSessionStore(), creator)
	s.notes = notes
	s.refusals = accounts
	if err := s.AddJob(job); err != nil {
		t.Fatal(err)
	}

	for i := 1; i <= FailedFiresToAlert+1; i++ {
		if _, _, err := s.fire(context.Background(), job.ID); err == nil {
			t.Fatalf("fire %d: want the start failure, got nil", i)
		}
		got, _ := store.Get(context.Background(), job.ID)
		if got.ConsecutiveFailedFireCount != i {
			t.Fatalf("after fire %d: consecutive failed fires = %d, want %d", i, got.ConsecutiveFailedFireCount, i)
		}
		if !strings.Contains(got.LastFireError, "unauthorized (401)") || got.LastFireFailedAt == nil {
			t.Fatalf("after fire %d: last fire error %q at %v does not carry the cause", i, got.LastFireError, got.LastFireFailedAt)
		}
	}

	if len(notes.notes) != 1 {
		t.Fatalf("notes = %d, want exactly one per failure streak", len(notes.notes))
	}
	note := notes.notes[0]
	if !slices.Contains(note.Tags, models.NoteTagCronFailing) || note.RepoID != job.RepoID {
		t.Errorf("note tags %v repo %q, want %q on %q", note.Tags, note.RepoID, models.NoteTagCronFailing, job.RepoID)
	}
	if !strings.Contains(note.Body, "bs-build") || !strings.Contains(note.Body, "unauthorized (401)") {
		t.Errorf("note body %q must name the cron and the cause", note.Body)
	}
	if strings.Contains(note.Body, "`boss ") {
		t.Errorf("note body %q names a command, and the apps show it as it is", note.Body)
	}
	if _, ok := accounts.failed["c981983a4a73e555"]; !ok {
		t.Errorf("refused account was not failed: %v", accounts.failed)
	}

	creator.err = nil
	if _, _, err := s.fire(context.Background(), job.ID); err != nil {
		t.Fatalf("recovered fire: %v", err)
	}
	got, _ := store.Get(context.Background(), job.ID)
	if got.ConsecutiveFailedFireCount != 0 {
		t.Errorf("after a successful spawn: consecutive failed fires = %d, want 0", got.ConsecutiveFailedFireCount)
	}
}

// TestFailedFireLeavesAccountsAloneWithoutAuthRefusal: only a failure that
// names a refused credential on a named account may fail an account.
func TestFailedFireLeavesAccountsAloneWithoutAuthRefusal(t *testing.T) {
	for name, cause := range map[string]error{
		"not an auth failure": fmt.Errorf("start tmux chat: %w", &startFailure{reason: "first input not confirmed (receipt-missing): no delivery receipt", account: "acct-1"}),
		"ambient login":       wrappedStartFailure(""),
		"no account named":    errors.New(outageStartFailure),
	} {
		t.Run(name, func(t *testing.T) {
			store := newFakeStore()
			job := makeJob("j", "@every 1m", true)
			store.put(job)
			creator := newFakeCreator()
			creator.err = cause
			accounts := &fakeAgentAccountAuth{}
			s := newTestScheduler(t, store, newFakeSessionStore(), creator)
			s.refusals = accounts
			if err := s.AddJob(job); err != nil {
				t.Fatal(err)
			}
			if _, _, err := s.fire(context.Background(), job.ID); err == nil {
				t.Fatal("want the start failure")
			}
			if len(accounts.failed) != 0 {
				t.Errorf("accounts failed = %v, want none", accounts.failed)
			}
		})
	}
}

// TestSummarizeFireErrorKeepsBothEnds: the cause of a failed start is at the
// end of a long error, so a bounded summary must keep it.
func TestSummarizeFireErrorKeepsBothEnds(t *testing.T) {
	long := errors.New("create session for cron job x: " + strings.Repeat("pane line\n", 200) + "workspace routing discovery unauthorized (401)")
	got := summarizeFireError(long)
	if n := len([]rune(got)); n > fireErrorSummaryRunes {
		t.Errorf("summary is %d runes, want at most %d", n, fireErrorSummaryRunes)
	}
	if !strings.HasPrefix(got, "create session for cron job x") || !strings.HasSuffix(got, "unauthorized (401)") {
		t.Errorf("summary %q lost an end", got)
	}
	if strings.Contains(got, "\n") {
		t.Errorf("summary %q is not one line", got)
	}
}
