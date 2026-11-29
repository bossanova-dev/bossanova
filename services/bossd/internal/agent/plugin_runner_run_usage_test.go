package agent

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
)

type pluginRunnerRunUsageFakeClient struct {
	*fakeAgentClient
	usageResp  *bossanovav1.TallyAgentRunUsageResponse
	usageErr   error
	usageReq   *bossanovav1.TallyAgentRunUsageRequest
	usageCalls int
}

func (f *pluginRunnerRunUsageFakeClient) TallyAgentRunUsage(_ context.Context, req *bossanovav1.TallyAgentRunUsageRequest) (*bossanovav1.TallyAgentRunUsageResponse, error) {
	f.usageCalls++
	f.usageReq = req
	return f.usageResp, f.usageErr
}

func TestRecordTelemetryFromLogUsesPluginUsage_DaemonLifecycle_AC261801(t *testing.T) {
	t.Run("plugin answers records plugin counts instead of log tally", func(t *testing.T) {
		base := &fakeAgentClient{startResp: &bossanovav1.StartAgentRunResponse{SessionId: "agy-conv-1"}}
		base.startFn = func(_ context.Context, req *bossanovav1.StartAgentRunRequest) (*bossanovav1.StartAgentRunResponse, error) {
			agyLog := `{"event":"message","text":"hello"}` + "\n"
			if err := os.WriteFile(req.LogPath, []byte(agyLog), 0o600); err != nil {
				return nil, err
			}
			return base.startResp, nil
		}
		fc := &pluginRunnerRunUsageFakeClient{
			fakeAgentClient: base,
			usageResp: &bossanovav1.TallyAgentRunUsageResponse{
				IsKnown:          true,
				ModelCallCount:   2,
				ToolCallCount:    1,
				OutputTokenCount: int64Ptr(190),
				LastOutputAt:     timestamppb.New(time.Date(2026, 11, 20, 10, 19, 38, 0, time.UTC)),
			},
		}
		runs := &fakeAgentRunStore{}
		pr := NewPluginRunner(fc, NewTailer(zerolog.Nop()), t.TempDir(), zerolog.Nop())
		pr.SetAgentName("antigravity")
		pr.SetAgentRunStore(runs)

		beforeStart := time.Now()
		if _, err := pr.Start(context.Background(), "/work/agy", "plan", nil, "boss-sess-1", "", "", nil); err != nil {
			t.Fatalf("Start: %v", err)
		}
		afterStart := time.Now()
		if err := pr.ExitError("agy-conv-1"); err != nil {
			t.Fatalf("ExitError: %v", err)
		}

		if fc.usageCalls != 1 {
			t.Fatalf("TallyAgentRunUsage calls = %d, want 1", fc.usageCalls)
		}
		if fc.usageReq == nil {
			t.Fatal("expected TallyAgentRunUsage request")
		}
		if fc.usageReq.GetWorkDir() != "/work/agy" || fc.usageReq.GetAgentSessionId() != "agy-conv-1" {
			t.Errorf("usage req workdir/session = %q/%q, want /work/agy / agy-conv-1", fc.usageReq.GetWorkDir(), fc.usageReq.GetAgentSessionId())
		}
		if fc.usageReq.Since == nil {
			t.Fatal("expected non-nil Since bound from remembered run start")
		}
		gotSince := fc.usageReq.Since.AsTime()
		if gotSince.Before(beforeStart) || gotSince.After(afterStart) {
			t.Errorf("Since = %v, want between %v and %v", gotSince, beforeStart, afterStart)
		}
		if fc.usageReq.Until != nil {
			t.Errorf("Until = %v, want nil", fc.usageReq.Until)
		}

		if runs.telemetryKey != "run-1" {
			t.Errorf("telemetryKey = %q, want run-1", runs.telemetryKey)
		}
		if runs.telemetry.ParentModelCallCount != 2 || runs.telemetry.ToolCallCount != 1 {
			t.Errorf("telemetry calls/tools = %d/%d, want 2/1", runs.telemetry.ParentModelCallCount, runs.telemetry.ToolCallCount)
		}
		if runs.telemetry.OutputTokenCount == nil || *runs.telemetry.OutputTokenCount != 190 {
			t.Errorf("OutputTokenCount = %v, want 190", runs.telemetry.OutputTokenCount)
		}
		if runs.telemetry.ReasoningTokenCount != nil {
			t.Errorf("ReasoningTokenCount = %d, want nil", *runs.telemetry.ReasoningTokenCount)
		}
	})

	fallbackCases := []struct {
		name      string
		usageResp *bossanovav1.TallyAgentRunUsageResponse
		usageErr  error
		plain     bool
	}{
		{
			name:     "plugin returns Unimplemented falls back to log tally",
			usageErr: grpcstatus.Error(codes.Unimplemented, "not implemented"),
		},
		{
			name:      "plugin reports is_known=false falls back to log tally",
			usageResp: &bossanovav1.TallyAgentRunUsageResponse{IsKnown: false},
		},
		{
			name:  "client without TallyAgentRunUsage falls back to log tally",
			plain: true,
		},
	}

	for _, tc := range fallbackCases {
		t.Run(tc.name, func(t *testing.T) {
			base := &fakeAgentClient{startResp: &bossanovav1.StartAgentRunResponse{SessionId: "codex-sid"}}
			base.startFn = func(_ context.Context, req *bossanovav1.StartAgentRunRequest) (*bossanovav1.StartAgentRunResponse, error) {
				line := codexAssistantLogLine(time.Now())
				if err := os.WriteFile(req.LogPath, []byte(line), 0o600); err != nil {
					return nil, err
				}
				return base.startResp, nil
			}
			var client RunnerClient = base
			var wrapper *pluginRunnerRunUsageFakeClient
			if !tc.plain {
				wrapper = &pluginRunnerRunUsageFakeClient{
					fakeAgentClient: base,
					usageResp:       tc.usageResp,
					usageErr:        tc.usageErr,
				}
				client = wrapper
			}

			runs := &fakeAgentRunStore{}
			pr := NewPluginRunner(client, NewTailer(zerolog.Nop()), t.TempDir(), zerolog.Nop())
			pr.SetAgentRunStore(runs)

			if _, err := pr.Start(context.Background(), "/work", "plan", nil, "session-1", "gpt-5", "high", nil); err != nil {
				t.Fatalf("Start: %v", err)
			}
			if err := pr.ExitError("codex-sid"); err != nil {
				t.Fatalf("ExitError: %v", err)
			}
			if wrapper != nil && wrapper.usageCalls != 1 {
				t.Errorf("TallyAgentRunUsage calls = %d, want 1", wrapper.usageCalls)
			}
			if runs.telemetryKey != "run-1" || runs.telemetry.ParentModelCallCount != 1 {
				t.Fatalf("telemetry key=%q counts=%#v, want run-1 with 1 parent model call from log fallback", runs.telemetryKey, runs.telemetry)
			}
		})
	}
}
