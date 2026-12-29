package db

import (
	"testing"
	"time"

	"github.com/recurser/bossd/internal/domain"
	"github.com/recurser/bossd/internal/domain/agenttelemetry"
)

func TestPlanLeftStoreReadsEarlierBuilds(t *testing.T) {
	database, ctx := setupTestDB(t), t.Context()
	account, err := NewAgentAccountStore(database).Create(ctx, CreateAgentAccountParams{Provider: "claude", Label: "work"})
	if err != nil {
		t.Fatal(err)
	}
	repo, sessions, runs := createTestRepo(t, NewRepoStore(database)), NewSessionStore(database), NewAgentRunStore(database)
	started := time.Date(2026, 12, 29, 9, 0, 0, 0, time.UTC)
	// run records one agent run of 100 fresh, 1000 cached and 10 written tokens.
	run := func(sessionID, name, endedAs string) {
		t.Helper()
		run, err := runs.Create(ctx, domain.AgentRun{SessionID: sessionID, AgentSessionID: name, StartedAt: started})
		if err != nil {
			t.Fatal(err)
		}
		if err := runs.RecordTelemetry(ctx, run.ID, domain.AgentRunTelemetry{
			TokenUsage:    agenttelemetry.TokenUsage{InputTokenCount: new(int64(100)), CacheReadTokenCount: new(int64(1000)), OutputTokenCount: new(int64(10))},
			TerminalState: endedAs,
		}); err != nil {
			t.Fatal(err)
		}
	}
	build, chat := createTestSession(t, sessions, repo.ID), createTestSession(t, sessions, repo.ID)
	ticket, bound := new("ACM-1"), &account.ID
	if _, err := sessions.Update(ctx, build.ID, UpdateSessionParams{TrackerID: &ticket, AccountID: &bound}); err != nil {
		t.Fatal(err)
	}
	run(build.ID, "build", "REVIEW_READY")
	run(build.ID, "repair", "")
	run(chat.ID, "chat", "")

	store := NewPlanLeftStore(database)
	builds, err := store.ListBuilds(ctx, started.AddDate(-1, 0, 0))
	if err != nil {
		t.Fatal(err)
	}
	if want := (domain.TicketBuild{RepoID: repo.ID, TicketID: "ACM-1", Work: 500}); len(builds) != 1 || builds[0] != want {
		t.Errorf("builds = %+v, want only %+v", builds, want)
	}
	if work, err := store.GetWork(ctx, account.ID, started); err != nil || work != 500 {
		t.Errorf("work on the account = %v, %v, want 500", work, err)
	}

	row, err := store.Get(ctx, account.ID)
	if err != nil || !row.AnsweredResetAt.IsZero() || row.Tickets != nil {
		t.Fatalf("first row = %+v, %v", row, err)
	}
	row.WeeklyWork, row.AnsweredResetAt = 1000, started
	row.Tickets = []domain.PlanLeftTicket{{ID: "ACM-2", RepoID: repo.ID, Share: 0.06, State: domain.PlanLeftWaiting}}
	if err := store.Upsert(ctx, row); err != nil {
		t.Fatal(err)
	}
	got, err := store.Get(ctx, account.ID)
	if err != nil || got.WeeklyWork != 1000 || !got.AnsweredResetAt.Equal(started) || len(got.Tickets) != 1 || got.Tickets[0] != row.Tickets[0] {
		t.Errorf("row = %+v, %v", got, err)
	}
}
