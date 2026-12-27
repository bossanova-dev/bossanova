package server

import (
	"context"
	"errors"
	"os"
	"sync"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/rs/zerolog"
	"google.golang.org/grpc/codes"
	grpcstatus "google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/timestamppb"

	bossanovav1 "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/models"
	"github.com/recurser/bossd/internal/agent"
	"github.com/recurser/bossd/internal/db"
	"github.com/recurser/bossd/internal/domain"
	"github.com/recurser/bossd/internal/status"
)

type daemonRunUsageFake struct {
	agent.RunnerClient
	mu         sync.Mutex
	usageResp  *bossanovav1.TallyAgentRunUsageResponse
	usageErr   error
	usageReq   *bossanovav1.TallyAgentRunUsageRequest
	usageCalls int
}

func (f *daemonRunUsageFake) TallyAgentRunUsage(_ context.Context, req *bossanovav1.TallyAgentRunUsageRequest) (*bossanovav1.TallyAgentRunUsageResponse, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.usageCalls++
	f.usageReq = req
	return f.usageResp, f.usageErr
}

func (f *daemonRunUsageFake) calls() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.usageCalls
}

func (f *daemonRunUsageFake) lastReq() *bossanovav1.TallyAgentRunUsageRequest {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.usageReq
}

type daemonRunUsageStoreFake struct {
	runs      []domain.AgentRun
	recorded  map[string]domain.AgentRunTelemetry
	stoppedID string
}

func (f *daemonRunUsageStoreFake) Create(_ context.Context, run domain.AgentRun) (domain.AgentRun, error) {
	return run, nil
}
func (f *daemonRunUsageStoreFake) MarkStoppedByAgentSessionID(context.Context, string, string, time.Time) error {
	return nil
}
func (f *daemonRunUsageStoreFake) MarkStopped(_ context.Context, runID, _ string, _ time.Time) error {
	f.stoppedID = runID
	return nil
}
func (f *daemonRunUsageStoreFake) RecordTelemetry(_ context.Context, runID string, telemetry domain.AgentRunTelemetry) error {
	if f.recorded == nil {
		f.recorded = map[string]domain.AgentRunTelemetry{}
	}
	f.recorded[runID] = telemetry
	return nil
}
func (f *daemonRunUsageStoreFake) RecordTelemetryByAgentSessionID(context.Context, string, domain.AgentRunTelemetry) error {
	return nil
}
func (f *daemonRunUsageStoreFake) MarkOpenStopped(context.Context, time.Time, []string) (int64, error) {
	return 0, nil
}
func (f *daemonRunUsageStoreFake) List(_ context.Context, _ domain.AgentRunFilter) ([]domain.AgentRun, error) {
	return f.runs, nil
}
func (f *daemonRunUsageStoreFake) CreateBackfilled(context.Context, domain.AgentRunBackfillParams) (domain.AgentRunBackfillSummary, error) {
	return domain.AgentRunBackfillSummary{}, nil
}

func TestTallyInteractiveAgentRunForServerAsksPlugin_DaemonLifecycle_AC261801(t *testing.T) {
	t.Run("antigravity stale run tallies via plugin with since and until bounds", func(t *testing.T) {
		since := time.Date(2026, 11, 20, 10, 19, 0, 0, time.UTC)
		until := time.Date(2026, 11, 20, 10, 20, 0, 0, time.UTC)
		lastOut := time.Date(2026, 11, 20, 10, 19, 38, 0, time.UTC)
		tokens := int64(190)
		providerID := "agy-conv-uuid"

		agyFake := &daemonRunUsageFake{
			usageResp: &bossanovav1.TallyAgentRunUsageResponse{
				IsKnown:          true,
				ModelCallCount:   2,
				ToolCallCount:    1,
				OutputTokenCount: &tokens,
				LastOutputAt:     timestamppb.New(lastOut),
			},
		}
		runStore := &daemonRunUsageStoreFake{
			runs: []domain.AgentRun{
				{
					ID:             "run-stale-1",
					SessionID:      "sess-1",
					AgentSessionID: "chat-agy-1",
					AgentName:      "antigravity",
					StartedAt:      since,
				},
			},
		}
		srv := &Server{
			agentClients: agent.NewClients(map[string]agent.RunnerClient{"antigravity": agyFake}),
			agentRuns:    runStore,
			logger:       zerolog.Nop(),
		}
		sess := &models.Session{ID: "sess-1", WorktreePath: "/work/agy"}
		chat := &domain.AgentChat{
			SessionID:         "sess-1",
			AgentSessionID:    "chat-agy-1",
			ProviderSessionID: &providerID,
			AgentName:         "antigravity",
		}

		srv.recordStaleInteractiveAgentRunStopped(context.Background(), sess, chat, until)

		if agyFake.usageCalls != 1 {
			t.Fatalf("TallyAgentRunUsage calls = %d, want 1", agyFake.usageCalls)
		}
		if agyFake.usageReq == nil {
			t.Fatal("expected TallyAgentRunUsage request")
		}
		if agyFake.usageReq.GetWorkDir() != "/work/agy" || agyFake.usageReq.GetAgentSessionId() != providerID {
			t.Errorf("req workdir/session = %q/%q, want /work/agy / %q", agyFake.usageReq.GetWorkDir(), agyFake.usageReq.GetAgentSessionId(), providerID)
		}
		if agyFake.usageReq.Since == nil || !agyFake.usageReq.Since.AsTime().Equal(since) {
			t.Errorf("req since = %v, want %v", agyFake.usageReq.Since, since)
		}
		if agyFake.usageReq.Until == nil || !agyFake.usageReq.Until.AsTime().Equal(until) {
			t.Errorf("req until = %v, want %v", agyFake.usageReq.Until, until)
		}

		got, ok := runStore.recorded["run-stale-1"]
		if !ok {
			t.Fatal("expected telemetry recorded for run-stale-1")
		}
		if got.ParentModelCallCount != 2 || got.ToolCallCount != 1 {
			t.Errorf("calls/tools = %d/%d, want 2/1", got.ParentModelCallCount, got.ToolCallCount)
		}
		if got.OutputTokenCount == nil || *got.OutputTokenCount != 190 {
			t.Errorf("OutputTokenCount = %v, want 190", got.OutputTokenCount)
		}
		if got.ReasoningTokenCount != nil {
			t.Errorf("ReasoningTokenCount = %d, want nil", *got.ReasoningTokenCount)
		}
	})

	t.Run("claude and codex chats never call plugin", func(t *testing.T) {
		for _, agentName := range []string{"claude", "codex"} {
			fake := &daemonRunUsageFake{
				usageResp: &bossanovav1.TallyAgentRunUsageResponse{
					IsKnown:        true,
					ModelCallCount: 99,
				},
			}
			chat := &domain.AgentChat{
				SessionID:      "sess-1",
				AgentSessionID: "missing-" + agentName,
				AgentName:      agentName,
			}
			_, _ = tallyInteractiveAgentRunForServer(context.Background(), fake, t.TempDir(), chat, time.Now().Add(-time.Minute), time.Now())
			if fake.usageCalls != 0 {
				t.Errorf("%s chat called TallyAgentRunUsage %d times, want 0", agentName, fake.usageCalls)
			}
		}
	})

	t.Run("plugin without answer returns os.ErrNotExist", func(t *testing.T) {
		agyFake := &daemonRunUsageFake{
			usageErr: grpcstatus.Error(codes.Unimplemented, "not implemented"),
		}
		chat := &domain.AgentChat{
			SessionID:      "sess-1",
			AgentSessionID: "agy-unknown",
			AgentName:      "antigravity",
		}
		_, err := tallyInteractiveAgentRunForServer(context.Background(), agyFake, "/work/agy", chat, time.Now().Add(-time.Minute), time.Now())
		if !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("err = %v, want os.ErrNotExist", err)
		}
		if agyFake.usageCalls != 1 {
			t.Fatalf("TallyAgentRunUsage calls = %d, want 1", agyFake.usageCalls)
		}
	})
}

func TestTranscriptTallyForWedge_AntigravityRecoveryAndSharedCache(t *testing.T) {
	ctx := context.Background()
	giveUpAt := at(16)
	outputAt := at(22)
	providerID := "agy-conv-wedge-1"

	sqlDB := setupServerTestDB(t)
	repos := db.NewRepoStore(sqlDB)
	sessions := db.NewSessionStore(sqlDB)
	chats := db.NewAgentChatStore(sqlDB)
	runs := db.NewAgentRunStore(sqlDB)
	events := db.NewRotationEventStore(sqlDB)

	repo, err := repos.Create(ctx, db.CreateRepoParams{
		DisplayName: "r", LocalPath: "/tmp/r", OriginURL: "https://github.com/acme/r.git",
		DefaultBaseBranch: "main", WorktreeBaseDir: "/tmp/wt",
	})
	if err != nil {
		t.Fatalf("create repo: %v", err)
	}
	sess, err := sessions.Create(ctx, db.CreateSessionParams{
		RepoID: repo.ID, Title: "agy wedge", WorktreePath: "/work/agy",
		BranchName: "feat/agy-wedge", BaseBranch: "main", AgentName: "antigravity",
	})
	if err != nil {
		t.Fatalf("create session: %v", err)
	}
	chat, err := chats.Create(ctx, db.CreateAgentChatParams{
		SessionID: sess.ID, AgentSessionID: "chat-agy-wedge-1",
		ProviderSessionID: &providerID, AgentName: "antigravity",
	})
	if err != nil {
		t.Fatalf("create chat: %v", err)
	}
	if _, err := runs.Create(ctx, domain.AgentRun{
		SessionID: sess.ID, AgentSessionID: chat.AgentSessionID,
		AgentName: "antigravity", StartedAt: at(4),
	}); err != nil {
		t.Fatalf("create run: %v", err)
	}
	if err := events.Create(ctx, db.RotationEvent{
		ID: "rot-agy-1", SessionID: sess.ID, ChatID: chat.AgentSessionID, Provider: "antigravity",
		Trigger:   bossanovav1.RotationTrigger_ROTATION_TRIGGER_AUTH_INVALIDATED.String(),
		Outcome:   bossanovav1.RotationOutcome_ROTATION_OUTCOME_RESPAWN_CAP_EXHAUSTED.String(),
		CreatedAt: giveUpAt,
	}); err != nil {
		t.Fatalf("create rotation event: %v", err)
	}

	agyFake := &daemonRunUsageFake{
		usageResp: &bossanovav1.TallyAgentRunUsageResponse{
			IsKnown:      true,
			LastOutputAt: timestamppb.New(outputAt),
		},
	}
	clients := agent.NewClients(map[string]agent.RunnerClient{"antigravity": agyFake})
	cache := clockedWedgeCache(func() time.Time { return at(30) })

	srv := New(Config{
		Repos: repos, Sessions: sessions, AgentChats: chats, AgentRuns: runs,
		RotationEvents: events, ChatStatus: status.NewTracker(),
		AgentClients: clients, WedgeActivityCache: cache,
	})

	streamSess := &bossanovav1.Session{
		Id: sess.ID, WorktreePath: sess.WorktreePath,
		RotationEvents: giveUpEvents(),
	}
	HydrateRestartProofActivity(ctx, streamSess, []*domain.AgentChat{chat}, WedgeActivity{
		Runs:  AgentRunsForWedge(runs),
		Tally: TranscriptTallyForWedge(clients),
		Cache: cache,
	})
	if ts := streamSess.GetLastAgentActivityAt(); ts == nil || !ts.AsTime().Equal(outputAt) {
		t.Fatalf("stream last_agent_activity_at = %v, want %v", ts, outputAt)
	}
	if agyFake.calls() != 1 {
		t.Fatalf("TallyAgentRunUsage calls after stream hydrate = %d, want 1", agyFake.calls())
	}
	req := agyFake.lastReq()
	if req.GetWorkDir() != "/work/agy" || req.GetAgentSessionId() != providerID || !req.GetSince().AsTime().Equal(giveUpAt) {
		t.Fatalf("TallyAgentRunUsage req = (%q, %q, %v), want (/work/agy, %q, %v)",
			req.GetWorkDir(), req.GetAgentSessionId(), req.GetSince(), providerID, giveUpAt)
	}

	got, err := srv.GetSession(ctx, connect.NewRequest(&bossanovav1.GetSessionRequest{Id: sess.ID}))
	if err != nil {
		t.Fatalf("GetSession: %v", err)
	}
	if ts := got.Msg.GetSession().GetLastAgentActivityAt(); ts == nil || !ts.AsTime().Equal(outputAt) {
		t.Fatalf("GetSession last_agent_activity_at = %v, want %v", ts, outputAt)
	}
	if agyFake.calls() != 1 {
		t.Fatalf("TallyAgentRunUsage calls after GetSession = %d, want 1 (shared cache hit)", agyFake.calls())
	}
}
