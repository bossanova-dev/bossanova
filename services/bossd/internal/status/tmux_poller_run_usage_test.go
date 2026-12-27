package status

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/rs/zerolog"
	"google.golang.org/grpc/codes"
	grpcstatus "google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/timestamppb"

	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/models"
	"github.com/recurser/bossd/internal/agent"
	"github.com/recurser/bossd/internal/domain"
)

type pollerRunUsageFake struct {
	*claudeFakeClient
	usageResp  *pb.TallyAgentRunUsageResponse
	usageErr   error
	usageReq   *pb.TallyAgentRunUsageRequest
	usageCalls int
}

func (f *pollerRunUsageFake) TallyAgentRunUsage(_ context.Context, req *pb.TallyAgentRunUsageRequest) (*pb.TallyAgentRunUsageResponse, error) {
	f.usageCalls++
	f.usageReq = req
	return f.usageResp, f.usageErr
}

func TestTallyInteractiveAgentRunAsksPlugin_DaemonLifecycle_AC261801(t *testing.T) {
	t.Run("antigravity chat records plugin counts", func(t *testing.T) {
		startedAt := time.Date(2026, 11, 20, 10, 19, 0, 0, time.UTC)
		lastOut := time.Date(2026, 11, 20, 10, 19, 38, 0, time.UTC)
		tokens := int64(190)
		providerID := "agy-conv-uuid"

		agyFake := &pollerRunUsageFake{
			claudeFakeClient: &claudeFakeClient{},
			usageResp: &pb.TallyAgentRunUsageResponse{
				IsKnown:          true,
				ModelCallCount:   2,
				ToolCallCount:    1,
				OutputTokenCount: &tokens,
				LastOutputAt:     timestamppb.New(lastOut),
			},
		}
		sessions := &mockSessionStore{
			sessions: map[string]*models.Session{
				"sess-1": {ID: "sess-1", WorktreePath: "/work/agy"},
			},
		}
		runs := &fakeAgentRunStopStore{
			runs: []domain.AgentRun{
				{
					ID:             "run-1",
					SessionID:      "sess-1",
					AgentSessionID: "chat-agy-1",
					AgentName:      "antigravity",
					StartedAt:      startedAt,
				},
			},
		}
		poller := NewTmuxStatusPoller(
			NewTracker(),
			&mockChatStore{},
			sessions,
			nil,
			agent.NewClients(map[string]agent.RunnerClient{"antigravity": agyFake}),
			zerolog.Nop(),
		)
		poller.SetAgentRunStore(runs)

		chat := &domain.AgentChat{
			SessionID:         "sess-1",
			AgentSessionID:    "chat-agy-1",
			ProviderSessionID: &providerID,
			AgentName:         "antigravity",
		}
		poller.recordAgentRunTelemetry(context.Background(), chat, runs.runs[0])

		if agyFake.usageCalls != 1 {
			t.Fatalf("TallyAgentRunUsage calls = %d, want 1", agyFake.usageCalls)
		}
		if agyFake.usageReq == nil {
			t.Fatal("expected TallyAgentRunUsage request")
		}
		if agyFake.usageReq.GetWorkDir() != "/work/agy" || agyFake.usageReq.GetAgentSessionId() != providerID {
			t.Errorf("req workdir/session = %q/%q, want /work/agy / %q", agyFake.usageReq.GetWorkDir(), agyFake.usageReq.GetAgentSessionId(), providerID)
		}
		if agyFake.usageReq.Since == nil || !agyFake.usageReq.Since.AsTime().Equal(startedAt) {
			t.Errorf("req since = %v, want %v", agyFake.usageReq.Since, startedAt)
		}
		if agyFake.usageReq.Until != nil {
			t.Errorf("req until = %v, want nil", agyFake.usageReq.Until)
		}

		runs.mu.Lock()
		defer runs.mu.Unlock()
		if len(runs.telemetry) != 1 {
			t.Fatalf("recorded telemetry count = %d, want 1", len(runs.telemetry))
		}
		got := runs.telemetry[0].telemetry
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

	t.Run("claude chat never calls plugin TallyAgentRunUsage", func(t *testing.T) {
		claudeFake := &pollerRunUsageFake{
			claudeFakeClient: &claudeFakeClient{},
			usageResp: &pb.TallyAgentRunUsageResponse{
				IsKnown:        true,
				ModelCallCount: 99,
			},
		}
		chat := &domain.AgentChat{
			SessionID:      "sess-claude",
			AgentSessionID: "claude-sid-missing",
			AgentName:      "claude",
		}
		_, _ = tallyInteractiveAgentRun(context.Background(), claudeFake, t.TempDir(), chat, time.Now())
		if claudeFake.usageCalls != 0 {
			t.Fatalf("claude chat called TallyAgentRunUsage %d times, want 0", claudeFake.usageCalls)
		}
	})

	t.Run("plugin without answer returns os.ErrNotExist", func(t *testing.T) {
		agyFake := &pollerRunUsageFake{
			claudeFakeClient: &claudeFakeClient{},
			usageErr:         grpcstatus.Error(codes.Unimplemented, "not implemented"),
		}
		chat := &domain.AgentChat{
			SessionID:      "sess-agy",
			AgentSessionID: "agy-unknown",
			AgentName:      "antigravity",
		}
		_, err := tallyInteractiveAgentRun(context.Background(), agyFake, "/work/agy", chat, time.Now())
		if !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("err = %v, want os.ErrNotExist", err)
		}
		if agyFake.usageCalls != 1 {
			t.Fatalf("TallyAgentRunUsage calls = %d, want 1", agyFake.usageCalls)
		}
	})
}
