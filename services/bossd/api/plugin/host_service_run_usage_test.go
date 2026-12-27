package plugin

import (
	"context"
	"os"
	"testing"
	"time"

	"google.golang.org/grpc/codes"
	grpcstatus "google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/timestamppb"

	bossanovav1 "github.com/recurser/bossalib/gen/bossanova/v1"
	bossalog "github.com/recurser/bossalib/kit/log"
	"github.com/recurser/bossalib/models"
	"github.com/recurser/bossd/internal/agent"
	"github.com/recurser/bossd/internal/domain"
)

type hostServiceRunUsageFake struct {
	*fakeAgentClient
	usageResp  *bossanovav1.TallyAgentRunUsageResponse
	usageErr   error
	usageReq   *bossanovav1.TallyAgentRunUsageRequest
	usageCalls int
}

func (f *hostServiceRunUsageFake) TallyAgentRunUsage(_ context.Context, req *bossanovav1.TallyAgentRunUsageRequest) (*bossanovav1.TallyAgentRunUsageResponse, error) {
	f.usageCalls++
	f.usageReq = req
	return f.usageResp, f.usageErr
}

func TestTallyChatRunAsksPlugin_DaemonLifecycle_AC261801(t *testing.T) {
	t.Run("records plugin counts when plugin answers", func(t *testing.T) {
		startedAt := time.Date(2026, 11, 20, 10, 19, 0, 0, time.UTC)
		lastOut := time.Date(2026, 11, 20, 10, 19, 38, 0, time.UTC)
		tokens := int64(190)

		agyFake := &hostServiceRunUsageFake{
			fakeAgentClient: newFakeAgentClient(),
			usageResp: &bossanovav1.TallyAgentRunUsageResponse{
				IsKnown:          true,
				ModelCallCount:   2,
				ToolCallCount:    1,
				OutputTokenCount: &tokens,
				LastOutputAt:     timestamppb.New(lastOut),
			},
		}
		store := &fakeRunTelemetryStore{}
		srv := newTestHostServiceServer(&mockVCSProvider{})
		srv.agentLogsDir = t.TempDir()
		srv.SetAgentRunStore(store)
		srv.SetAgentClients(agent.NewClients(map[string]agent.RunnerClient{"antigravity": agyFake}))
		srv.sessionStore = &fakeSessionStore{
			sessions: map[string]*models.Session{
				"sess-1": {ID: "sess-1", AgentName: "claude", WorktreePath: "/work/agy"},
			},
		}
		srv.agentChats = &fakeAgentChatStore{
			chatsByAgent: map[string]*domain.AgentChat{
				"agy-chat-1": {
					SessionID:      "sess-1",
					AgentSessionID: "agy-chat-1",
					AgentName:      "antigravity",
				},
			},
		}
		srv.runMu.Lock()
		srv.runSessionByID["agy-chat-1"] = "sess-1"
		srv.runMu.Unlock()

		srv.recordChatRunTelemetry(context.Background(), "agy-chat-1", activeChatRun{
			agentRunID: "run-42",
			startedAt:  startedAt,
		})

		if agyFake.usageCalls != 1 {
			t.Fatalf("TallyAgentRunUsage calls = %d, want 1", agyFake.usageCalls)
		}
		if agyFake.usageReq == nil {
			t.Fatal("expected TallyAgentRunUsage request")
		}
		if agyFake.usageReq.GetWorkDir() != "/work/agy" || agyFake.usageReq.GetAgentSessionId() != "agy-chat-1" {
			t.Errorf("req workdir/session = %q/%q, want /work/agy / agy-chat-1", agyFake.usageReq.GetWorkDir(), agyFake.usageReq.GetAgentSessionId())
		}
		if agyFake.usageReq.Since == nil || !agyFake.usageReq.Since.AsTime().Equal(startedAt) {
			t.Errorf("req since = %v, want %v", agyFake.usageReq.Since, startedAt)
		}
		if agyFake.usageReq.Until != nil {
			t.Errorf("req until = %v, want nil", agyFake.usageReq.Until)
		}

		store.mu.Lock()
		defer store.mu.Unlock()
		if store.runID != "run-42" {
			t.Errorf("recorded runID = %q, want run-42", store.runID)
		}
		if store.telemetry.ParentModelCallCount != 2 || store.telemetry.ToolCallCount != 1 {
			t.Errorf("calls/tools = %d/%d, want 2/1", store.telemetry.ParentModelCallCount, store.telemetry.ToolCallCount)
		}
		if store.telemetry.OutputTokenCount == nil || *store.telemetry.OutputTokenCount != 190 {
			t.Errorf("OutputTokenCount = %v, want 190", store.telemetry.OutputTokenCount)
		}
		if store.telemetry.ReasoningTokenCount != nil {
			t.Errorf("ReasoningTokenCount = %d, want nil", *store.telemetry.ReasoningTokenCount)
		}
	})

	t.Run("falls back to session AgentName when chat store has no row", func(t *testing.T) {
		tokens := int64(40)
		agyFake := &hostServiceRunUsageFake{
			fakeAgentClient: newFakeAgentClient(),
			usageResp: &bossanovav1.TallyAgentRunUsageResponse{
				IsKnown:          true,
				ModelCallCount:   1,
				OutputTokenCount: &tokens,
			},
		}
		store := &fakeRunTelemetryStore{}
		srv := newTestHostServiceServer(&mockVCSProvider{})
		srv.agentLogsDir = t.TempDir()
		srv.SetAgentRunStore(store)
		srv.SetAgentClients(agent.NewClients(map[string]agent.RunnerClient{"antigravity": agyFake}))
		srv.sessionStore = &fakeSessionStore{
			sessions: map[string]*models.Session{
				"sess-2": {ID: "sess-2", AgentName: "antigravity", WorktreePath: "/work/agy-2"},
			},
		}
		srv.runMu.Lock()
		srv.runSessionByID["agy-chat-2"] = "sess-2"
		srv.runMu.Unlock()

		srv.recordChatRunTelemetry(context.Background(), "agy-chat-2", activeChatRun{
			startedAt: time.Date(2026, 11, 20, 10, 11, 41, 0, time.UTC),
		})

		if agyFake.usageCalls != 1 {
			t.Fatalf("TallyAgentRunUsage calls = %d, want 1", agyFake.usageCalls)
		}
		store.mu.Lock()
		defer store.mu.Unlock()
		if store.runID != "agent:agy-chat-2" || store.telemetry.ParentModelCallCount != 1 {
			t.Fatalf("recorded runID=%q telemetry=%#v, want agent:agy-chat-2 with 1 model call", store.runID, store.telemetry)
		}
	})

	t.Run("falls back to tallyAgentLog when plugin returns Unimplemented", func(t *testing.T) {
		logsDir := t.TempDir()
		logLine := `{"type":"response_item","timestamp":"2026-11-20T10:20:00Z","payload":{"type":"message","role":"assistant","content":[{"type":"output_text","text":"ok"}]}}` + "\n"
		if err := os.WriteFile(bossalog.AgentLogFile(logsDir, "codex-chat-1"), []byte(logLine), 0o600); err != nil {
			t.Fatalf("WriteFile: %v", err)
		}

		codexFake := &hostServiceRunUsageFake{
			fakeAgentClient: newFakeAgentClient(),
			usageErr:        grpcstatus.Error(codes.Unimplemented, "not implemented"),
		}
		store := &fakeRunTelemetryStore{}
		srv := newTestHostServiceServer(&mockVCSProvider{})
		srv.agentLogsDir = logsDir
		srv.SetAgentRunStore(store)
		srv.SetAgentClients(agent.NewClients(map[string]agent.RunnerClient{"codex": codexFake}))
		srv.agentChats = &fakeAgentChatStore{
			chatsByAgent: map[string]*domain.AgentChat{
				"codex-chat-1": {
					SessionID:      "sess-3",
					AgentSessionID: "codex-chat-1",
					AgentName:      "codex",
				},
			},
		}

		srv.recordChatRunTelemetry(context.Background(), "codex-chat-1", activeChatRun{
			agentRunID: "run-99",
		})

		if codexFake.usageCalls != 1 {
			t.Fatalf("TallyAgentRunUsage calls = %d, want 1", codexFake.usageCalls)
		}
		store.mu.Lock()
		defer store.mu.Unlock()
		if store.runID != "run-99" || store.telemetry.ParentModelCallCount != 1 {
			t.Fatalf("recorded runID=%q telemetry=%#v, want run-99 with 1 model call from log fallback", store.runID, store.telemetry)
		}
	})
}
