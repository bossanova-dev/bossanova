package db

import (
	"context"
	"testing"
	"time"

	"github.com/recurser/bossd/internal/domain"
)

// A job aimed at a chat is switched off, with the reason, by the same write
// that takes its chat's session away.
func TestSessionStore_ArchiveAndDeleteDisableChatJobs(t *testing.T) {
	for _, tt := range []struct {
		name   string
		remove func(*SQLiteSessionStore, context.Context, string) error
		reason string
	}{
		{"archive", (*SQLiteSessionStore).MarkArchived, domain.CronDisabledSessionArchived},
		{"delete", (*SQLiteSessionStore).Delete, domain.CronDisabledSessionDeleted},
	} {
		t.Run(tt.name, func(t *testing.T) {
			database := setupTestDB(t)
			sessions := NewSessionStore(database)
			jobs := NewCronJobStore(database)
			ctx := context.Background()
			repo := createTestRepo(t, NewRepoStore(database))
			sess := createTestSession(t, sessions, repo.ID)
			if _, err := NewAgentChatStore(database).Create(ctx, CreateAgentChatParams{SessionID: sess.ID, AgentSessionID: "chat-1", Title: "Coordinator"}); err != nil {
				t.Fatalf("create chat: %v", err)
			}
			next := time.Now().Add(time.Hour)
			aimed, err := jobs.Create(ctx, CreateCronJobParams{
				RepoID: repo.ID, Name: "morning", Prompt: "Report", Schedule: "0 8 * * *",
				IsEnabled: true, TargetChatID: "chat-1",
			})
			if err != nil {
				t.Fatalf("create chat job: %v", err)
			}
			nextRun := &next
			if _, err := jobs.Update(ctx, aimed.ID, UpdateCronJobParams{NextRunAt: &nextRun}); err != nil {
				t.Fatalf("set next run: %v", err)
			}
			other := createTestCronJob(t, jobs, repo.ID, "sweep")

			if err := tt.remove(sessions, ctx, sess.ID); err != nil {
				t.Fatalf("%s session: %v", tt.name, err)
			}

			got, err := jobs.Get(ctx, aimed.ID)
			if err != nil {
				t.Fatalf("get chat job: %v", err)
			}
			if got.IsEnabled || got.DisabledReason != tt.reason || got.NextRunAt != nil || got.TargetChatID != "chat-1" {
				t.Fatalf("chat job = enabled %v, reason %q, next %v, target %q; want disabled with %q",
					got.IsEnabled, got.DisabledReason, got.NextRunAt, got.TargetChatID, tt.reason)
			}
			untouched, err := jobs.Get(ctx, other.ID)
			if err != nil || !untouched.IsEnabled || untouched.DisabledReason != "" {
				t.Fatalf("job with no target = %+v (%v), want it left enabled", untouched, err)
			}
		})
	}
}

// A run posted into a chat replaces the last run's session with the chat.
func TestCronJobStore_UpdateLastRunRecordsTheChat(t *testing.T) {
	database := setupTestDB(t)
	jobs := NewCronJobStore(database)
	ctx := context.Background()
	repo := createTestRepo(t, NewRepoStore(database))
	sess := createTestSession(t, NewSessionStore(database), repo.ID)
	job := createTestCronJob(t, jobs, repo.ID, "morning")
	if err := jobs.MarkFireStarted(ctx, job.ID, sess.ID, "claude", time.Now(), nil); err != nil {
		t.Fatalf("mark fire started: %v", err)
	}

	chat := "chat-1"
	if err := jobs.UpdateLastRun(ctx, job.ID, UpdateCronJobLastRunParams{
		RanAt: time.Now(), Outcome: domain.CronJobOutcomeChatDelivered, ChatID: &chat,
	}); err != nil {
		t.Fatalf("record chat run: %v", err)
	}

	got, err := jobs.Get(ctx, job.ID)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if got.LastRunChatID != chat || got.LastRunSessionID != nil || got.LastRunAt == nil {
		t.Fatalf("job = chat %q, session %v, ran %v; want the chat and no session", got.LastRunChatID, got.LastRunSessionID, got.LastRunAt)
	}
	if got.LastRunOutcome == nil || *got.LastRunOutcome != domain.CronJobOutcomeChatDelivered {
		t.Fatalf("outcome = %v", got.LastRunOutcome)
	}
}
