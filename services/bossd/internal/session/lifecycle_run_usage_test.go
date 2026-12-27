package session

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/rs/zerolog"
	"google.golang.org/grpc/codes"
	grpcstatus "google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/timestamppb"

	bossanovav1 "github.com/recurser/bossalib/gen/bossanova/v1"
	bossalog "github.com/recurser/bossalib/kit/log"
	"github.com/recurser/bossalib/models"
	"github.com/recurser/bossd/internal/agent"
	"github.com/recurser/bossd/internal/domain"
)

type lifecycleRunUsageFake struct {
	*fakeAgentForLifecycle
	usageResp  *bossanovav1.TallyAgentRunUsageResponse
	usageErr   error
	usageReq   *bossanovav1.TallyAgentRunUsageRequest
	usageCalls int
}

func (f *lifecycleRunUsageFake) TallyAgentRunUsage(_ context.Context, req *bossanovav1.TallyAgentRunUsageRequest) (*bossanovav1.TallyAgentRunUsageResponse, error) {
	f.usageCalls++
	f.usageReq = req
	return f.usageResp, f.usageErr
}

func TestTallyAgentRunLogAsksPlugin_DaemonLifecycle_AC261801(t *testing.T) {
	t.Run("antigravity completion records plugin counts via RecordTelemetryByAgentSessionID", func(t *testing.T) {
		startedAt := time.Date(2026, 11, 20, 10, 19, 0, 0, time.UTC)
		lastOut := time.Date(2026, 11, 20, 10, 19, 38, 0, time.UTC)
		tokens := int64(190)

		sessions := &mockSessionStore{
			sessions: map[string]*models.Session{
				"sess-1": {
					ID:           "sess-1",
					AgentName:    "claude",
					WorktreePath: "/work/agy",
				},
			},
		}
		chats := &mockAgentChatStore{
			chatsBySession: map[string][]*domain.AgentChat{
				"sess-1": {
					{
						SessionID:      "sess-1",
						AgentSessionID: "agy-conv-1",
						AgentName:      "antigravity",
					},
				},
			},
		}
		runs := &fakeLifecycleAgentRunStore{
			started: []domain.AgentRun{
				{
					ID:             "run-1",
					SessionID:      "sess-1",
					AgentSessionID: "agy-conv-1",
					AgentName:      "antigravity",
					StartedAt:      startedAt,
				},
			},
		}
		agyFake := &lifecycleRunUsageFake{
			fakeAgentForLifecycle: newFakeAgent(),
			usageResp: &bossanovav1.TallyAgentRunUsageResponse{
				IsKnown:          true,
				ModelCallCount:   2,
				ToolCallCount:    1,
				OutputTokenCount: &tokens,
				LastOutputAt:     timestamppb.New(lastOut),
			},
		}

		lc := newTestLifecycle(sessions, nil, chats, nil, nil, nil, nil, nil, zerolog.Nop())
		lc.SetAgentLogsDir(t.TempDir())
		lc.SetAgentRunStore(runs)
		lc.SetAgents(agent.NewClients(map[string]agent.RunnerClient{"antigravity": agyFake}))

		lc.recordAgentRunCompletion(context.Background(), "sess-1", "agy-conv-1", "")

		if agyFake.usageCalls != 1 {
			t.Fatalf("TallyAgentRunUsage calls = %d, want 1", agyFake.usageCalls)
		}
		if agyFake.usageReq == nil {
			t.Fatal("expected TallyAgentRunUsage request")
		}
		if agyFake.usageReq.GetWorkDir() != "/work/agy" || agyFake.usageReq.GetAgentSessionId() != "agy-conv-1" {
			t.Errorf("req workdir/session = %q/%q, want /work/agy / agy-conv-1", agyFake.usageReq.GetWorkDir(), agyFake.usageReq.GetAgentSessionId())
		}
		if agyFake.usageReq.Since == nil || !agyFake.usageReq.Since.AsTime().Equal(startedAt) {
			t.Errorf("req since = %v, want %v", agyFake.usageReq.Since, startedAt)
		}
		if agyFake.usageReq.Until != nil {
			t.Errorf("req until = %v, want nil", agyFake.usageReq.Until)
		}

		if len(runs.telemetryByAgent) != 1 {
			t.Fatalf("RecordTelemetryByAgentSessionID calls = %d, want 1", len(runs.telemetryByAgent))
		}
		got := runs.telemetryByAgent[0]
		if got.key != "agy-conv-1" {
			t.Errorf("telemetry key = %q, want agy-conv-1", got.key)
		}
		if got.telemetry.ParentModelCallCount != 2 || got.telemetry.ToolCallCount != 1 {
			t.Errorf("calls/tools = %d/%d, want 2/1", got.telemetry.ParentModelCallCount, got.telemetry.ToolCallCount)
		}
		if got.telemetry.OutputTokenCount == nil || *got.telemetry.OutputTokenCount != 190 {
			t.Errorf("OutputTokenCount = %v, want 190", got.telemetry.OutputTokenCount)
		}
		if got.telemetry.ReasoningTokenCount != nil {
			t.Errorf("ReasoningTokenCount = %d, want nil", *got.telemetry.ReasoningTokenCount)
		}
	})

	t.Run("falls back to session AgentName when chat row is absent", func(t *testing.T) {
		tokens := int64(40)
		sessions := &mockSessionStore{
			sessions: map[string]*models.Session{
				"sess-2": {
					ID:           "sess-2",
					AgentName:    "antigravity",
					WorktreePath: "/work/agy-2",
				},
			},
		}
		runs := &fakeLifecycleAgentRunStore{}
		agyFake := &lifecycleRunUsageFake{
			fakeAgentForLifecycle: newFakeAgent(),
			usageResp: &bossanovav1.TallyAgentRunUsageResponse{
				IsKnown:          true,
				ModelCallCount:   1,
				OutputTokenCount: &tokens,
			},
		}

		lc := newTestLifecycle(sessions, nil, nil, nil, nil, nil, nil, nil, zerolog.Nop())
		lc.SetAgentRunStore(runs)
		lc.SetAgents(agent.NewClients(map[string]agent.RunnerClient{"antigravity": agyFake}))

		lc.recordAgentRunCompletion(context.Background(), "sess-2", "agy-conv-2", "")

		if agyFake.usageCalls != 1 {
			t.Fatalf("TallyAgentRunUsage calls = %d, want 1", agyFake.usageCalls)
		}
		if len(runs.telemetryByAgent) != 1 || runs.telemetryByAgent[0].telemetry.ParentModelCallCount != 1 {
			t.Fatalf("telemetryByAgent = %#v, want 1 entry with 1 model call", runs.telemetryByAgent)
		}
	})

	t.Run("falls back to log tally when plugin has no answer", func(t *testing.T) {
		logsDir := t.TempDir()
		logLine := `{"type":"response_item","timestamp":"2026-11-20T10:20:00Z","payload":{"type":"message","role":"assistant","content":[{"type":"output_text","text":"done"}]}}` + "\n"
		if err := os.WriteFile(bossalog.AgentLogFile(logsDir, "codex-run-1"), []byte(logLine), 0o600); err != nil {
			t.Fatalf("WriteFile: %v", err)
		}

		sessions := &mockSessionStore{
			sessions: map[string]*models.Session{
				"sess-3": {
					ID:           "sess-3",
					AgentName:    "codex",
					WorktreePath: "/work/codex",
				},
			},
		}
		runs := &fakeLifecycleAgentRunStore{}
		codexFake := &lifecycleRunUsageFake{
			fakeAgentForLifecycle: newFakeAgent(),
			usageErr:              grpcstatus.Error(codes.Unimplemented, "not implemented"),
		}

		lc := newTestLifecycle(sessions, nil, nil, nil, nil, nil, nil, nil, zerolog.Nop())
		lc.SetAgentLogsDir(logsDir)
		lc.SetAgentRunStore(runs)
		lc.SetAgents(agent.NewClients(map[string]agent.RunnerClient{"codex": codexFake}))

		lc.recordAgentRunCompletion(context.Background(), "sess-3", "codex-run-1", "")

		if codexFake.usageCalls != 1 {
			t.Fatalf("TallyAgentRunUsage calls = %d, want 1", codexFake.usageCalls)
		}
		if len(runs.telemetryByAgent) != 1 || runs.telemetryByAgent[0].telemetry.ParentModelCallCount != 1 {
			t.Fatalf("telemetryByAgent = %#v, want 1 entry with 1 model call from log fallback", runs.telemetryByAgent)
		}
	})
}
