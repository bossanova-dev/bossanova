package db

import (
	"context"
	"testing"
	"time"

	"github.com/recurser/bossd/internal/domain"
	"github.com/recurser/bossd/internal/domain/agenttelemetry"
)

func tokens(input, cacheRead, cacheCreation, output int64) agenttelemetry.TokenUsage {
	return agenttelemetry.TokenUsage{
		InputTokenCount:         &input,
		CacheReadTokenCount:     &cacheRead,
		CacheCreationTokenCount: &cacheCreation,
		OutputTokenCount:        &output,
	}
}

func TestAgentRunStoreRecordsResolvedModelTokenKindsAndStage(t *testing.T) {
	database := setupTestDB(t)
	ctx := context.Background()
	repo := createTestRepo(t, NewRepoStore(database))
	sessions := NewSessionStore(database)
	sess := createTestSession(t, sessions, repo.ID)
	job := createTestCronJob(t, NewCronJobStore(database), repo.ID, "bs-build")
	jobID := &job.ID
	if _, err := sessions.Update(ctx, sess.ID, UpdateSessionParams{CronJobID: &jobID}); err != nil {
		t.Fatalf("link cron job: %v", err)
	}
	provider := "provider-1"
	if _, err := NewAgentChatStore(database).Create(ctx, CreateAgentChatParams{
		SessionID: sess.ID, AgentSessionID: "agent-1", ProviderSessionID: &provider, Title: "t", Role: domain.AgentChatRoleBuild,
	}); err != nil {
		t.Fatalf("create chat: %v", err)
	}
	store := NewAgentRunStore(database)
	started := time.Date(2026, 12, 15, 1, 0, 0, 0, time.UTC)
	live, err := store.Create(ctx, domain.AgentRun{SessionID: sess.ID, AgentSessionID: "agent-1", Model: "opus[1m]", StartedAt: started})
	if err != nil {
		t.Fatalf("create live run: %v", err)
	}
	childStop := started.Add(2 * time.Minute)
	record := domain.AgentRunTelemetry{
		ResolvedModel: "claude-opus-5-5",
		TokenUsage:    tokens(10, 400, 70, 50),
		Children: []domain.AgentRunChild{{
			AgentSessionID: "agent-x", SpawnDepth: 1, StartedAt: started.Add(time.Minute), StoppedAt: &childStop,
			Model: "claude-sonnet-5", TokenUsage: tokens(7, 50, 20, 15),
		}},
	}
	if err := store.RecordTelemetry(ctx, live.ID, record); err != nil {
		t.Fatalf("RecordTelemetry: %v", err)
	}
	// A later recorder that sees neither the model nor the input-side kinds,
	// on the run or its children, keeps what the earlier one recorded.
	blind := record
	blind.ResolvedModel = ""
	output, childOutput := int64(50), int64(15)
	blind.TokenUsage = agenttelemetry.TokenUsage{OutputTokenCount: &output}
	blindChild := record.Children[0]
	blindChild.Model = ""
	blindChild.TokenUsage = agenttelemetry.TokenUsage{OutputTokenCount: &childOutput}
	blind.Children = []domain.AgentRunChild{blindChild}
	if err := store.RecordTelemetry(ctx, live.ID, blind); err != nil {
		t.Fatalf("RecordTelemetry without model or input kinds: %v", err)
	}
	if err := store.MarkStopped(ctx, live.ID, AgentRunStopClean, started.Add(5*time.Minute)); err != nil {
		t.Fatalf("stop: %v", err)
	}
	// A backfilled run is keyed by the provider's session id.
	backfilledStop := started.Add(time.Hour + time.Minute)
	if _, err := store.Create(ctx, domain.AgentRun{
		SessionID: sess.ID, AgentSessionID: provider, StartedAt: started.Add(time.Hour), StoppedAt: &backfilledStop,
		StopReason: AgentRunStopClean, IsBackfilled: true,
	}); err != nil {
		t.Fatalf("create backfilled run: %v", err)
	}

	runs, err := store.List(ctx, domain.AgentRunFilter{SessionID: sess.ID, IncludeBackfilled: true})
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(runs) != 2 {
		t.Fatalf("runs = %d, want 2", len(runs))
	}
	for _, run := range runs {
		if run.ChatRole != domain.AgentChatRoleBuild || run.CronJobName != "bs-build" {
			t.Errorf("run %s stage = role %q cron %q, want build/bs-build", run.AgentSessionID, run.ChatRole, run.CronJobName)
		}
	}
	got := runs[1]
	if got.ID != live.ID {
		t.Fatalf("second run = %s, want the live run %s", got.ID, live.ID)
	}
	if got.Model != "opus[1m]" || got.ResolvedModel != "claude-opus-5-5" {
		t.Errorf("models = requested %q resolved %q, want opus[1m]/claude-opus-5-5", got.Model, got.ResolvedModel)
	}
	if got.InputTokenCount == nil || *got.InputTokenCount != 10 || got.CacheReadTokenCount == nil || *got.CacheReadTokenCount != 400 ||
		got.CacheCreationTokenCount == nil || *got.CacheCreationTokenCount != 70 {
		t.Errorf("run input kinds = %v/%v/%v, want 10/400/70", got.InputTokenCount, got.CacheReadTokenCount, got.CacheCreationTokenCount)
	}
	if len(got.Children) != 1 {
		t.Fatalf("children = %d, want 1", len(got.Children))
	}
	child := got.Children[0]
	if child.Model != "claude-sonnet-5" || child.CacheReadTokenCount == nil || *child.CacheReadTokenCount != 50 ||
		child.CacheCreationTokenCount == nil || *child.CacheCreationTokenCount != 20 || child.InputTokenCount == nil || *child.InputTokenCount != 7 {
		t.Errorf("child = model %q input %v cache read %v cache creation %v, want claude-sonnet-5 7/50/20",
			child.Model, child.InputTokenCount, child.CacheReadTokenCount, child.CacheCreationTokenCount)
	}
}

func TestAgentRunStoreRejectsNegativeInputTokenKinds(t *testing.T) {
	database := setupTestDB(t)
	ctx := context.Background()
	repo := createTestRepo(t, NewRepoStore(database))
	sess := createTestSession(t, NewSessionStore(database), repo.ID)
	store := NewAgentRunStore(database)
	run, err := store.Create(ctx, domain.AgentRun{SessionID: sess.ID, AgentSessionID: "agent-1"})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if err := store.RecordTelemetry(ctx, run.ID, domain.AgentRunTelemetry{TokenUsage: tokens(1, -1, 0, 0)}); err == nil {
		t.Fatal("RecordTelemetry accepted a negative cache-read count")
	}
}
