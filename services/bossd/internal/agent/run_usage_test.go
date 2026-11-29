package agent

import (
	"context"
	"errors"
	"testing"
	"time"

	"google.golang.org/grpc/codes"
	grpcstatus "google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/timestamppb"

	bossanovav1 "github.com/recurser/bossalib/gen/bossanova/v1"
)

type runUsageFakeClient struct {
	resp  *bossanovav1.TallyAgentRunUsageResponse
	err   error
	req   *bossanovav1.TallyAgentRunUsageRequest
	calls int
}

func (f *runUsageFakeClient) TallyAgentRunUsage(_ context.Context, req *bossanovav1.TallyAgentRunUsageRequest) (*bossanovav1.TallyAgentRunUsageResponse, error) {
	f.calls++
	f.req = req
	return f.resp, f.err
}

type nonTallierClient struct{}

func int64Ptr(v int64) *int64 { return &v }

func TestTallyRunUsageMapsResponse(t *testing.T) {
	lastOut := time.Date(2026, 11, 20, 10, 19, 38, 0, time.UTC)
	respOut := int64(190)
	respReason := int64(42)
	client := &runUsageFakeClient{
		resp: &bossanovav1.TallyAgentRunUsageResponse{
			IsKnown:             true,
			ModelCallCount:      2,
			ToolCallCount:       1,
			OutputTokenCount:    &respOut,
			ReasoningTokenCount: &respReason,
			LastOutputAt:        timestamppb.New(lastOut),
		},
	}

	counts, ok := TallyRunUsage(context.Background(), client, "/work", "conv-1", time.Time{}, time.Time{})
	if !ok {
		t.Fatal("TallyRunUsage ok = false, want true")
	}
	if counts.ParentModelCallCount != 2 || counts.ToolCallCount != 1 {
		t.Errorf("counts calls/tools = %d/%d, want 2/1", counts.ParentModelCallCount, counts.ToolCallCount)
	}
	if counts.OutputTokenCount == nil || *counts.OutputTokenCount != 190 {
		t.Errorf("OutputTokenCount = %v, want 190", counts.OutputTokenCount)
	}
	if counts.ReasoningTokenCount == nil || *counts.ReasoningTokenCount != 42 {
		t.Errorf("ReasoningTokenCount = %v, want 42", counts.ReasoningTokenCount)
	}
	if !counts.LastOutputAt.Equal(lastOut) {
		t.Errorf("LastOutputAt = %v, want %v", counts.LastOutputAt, lastOut)
	}
	if counts.ChildModelCallCount != 0 || counts.SubagentCount != 0 || counts.DirectSubagentCount != 0 ||
		counts.ReviewerDispatchCount != 0 || counts.TerminalState != "" || len(counts.Children) != 0 {
		t.Errorf("unexpected non-zero child/subagent fields: %+v", counts)
	}
	respOut = 999
	respReason = 888
	if *counts.OutputTokenCount != 190 || *counts.ReasoningTokenCount != 42 {
		t.Errorf("Counts aliased response token pointers: out=%d reason=%d", *counts.OutputTokenCount, *counts.ReasoningTokenCount)
	}
}

func TestTallyRunUsageOptionalFields(t *testing.T) {
	t.Run("nil optional fields stay nil", func(t *testing.T) {
		client := &runUsageFakeClient{
			resp: &bossanovav1.TallyAgentRunUsageResponse{
				IsKnown:        true,
				ModelCallCount: 1,
			},
		}
		counts, ok := TallyRunUsage(context.Background(), client, "/work", "conv-1", time.Time{}, time.Time{})
		if !ok {
			t.Fatal("TallyRunUsage ok = false, want true")
		}
		if counts.OutputTokenCount != nil {
			t.Errorf("OutputTokenCount = %d, want nil", *counts.OutputTokenCount)
		}
		if counts.ReasoningTokenCount != nil {
			t.Errorf("ReasoningTokenCount = %d, want nil", *counts.ReasoningTokenCount)
		}
		if !counts.LastOutputAt.IsZero() {
			t.Errorf("LastOutputAt = %v, want zero", counts.LastOutputAt)
		}
	})

	t.Run("zero-valued optional fields stay non-nil zero", func(t *testing.T) {
		client := &runUsageFakeClient{
			resp: &bossanovav1.TallyAgentRunUsageResponse{
				IsKnown:             true,
				OutputTokenCount:    int64Ptr(0),
				ReasoningTokenCount: int64Ptr(0),
			},
		}
		counts, ok := TallyRunUsage(context.Background(), client, "/work", "conv-1", time.Time{}, time.Time{})
		if !ok {
			t.Fatal("TallyRunUsage ok = false, want true")
		}
		if counts.OutputTokenCount == nil || *counts.OutputTokenCount != 0 {
			t.Errorf("OutputTokenCount = %v, want non-nil 0", counts.OutputTokenCount)
		}
		if counts.ReasoningTokenCount == nil || *counts.ReasoningTokenCount != 0 {
			t.Errorf("ReasoningTokenCount = %v, want non-nil 0", counts.ReasoningTokenCount)
		}
	})
}

func TestTallyRunUsageForwardsWindow(t *testing.T) {
	since := time.Date(2026, 11, 20, 10, 11, 41, 0, time.UTC)
	until := time.Date(2026, 11, 20, 10, 19, 20, 0, time.UTC)

	tests := []struct {
		name      string
		since     time.Time
		until     time.Time
		wantSince bool
		wantUntil bool
	}{
		{name: "both unset", wantSince: false, wantUntil: false},
		{name: "only since", since: since, wantSince: true, wantUntil: false},
		{name: "both set", since: since, until: until, wantSince: true, wantUntil: true},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			client := &runUsageFakeClient{
				resp: &bossanovav1.TallyAgentRunUsageResponse{IsKnown: true},
			}
			_, ok := TallyRunUsage(context.Background(), client, "/repo/wt", "conv-uuid", tc.since, tc.until)
			if !ok {
				t.Fatal("TallyRunUsage ok = false, want true")
			}
			if client.req == nil {
				t.Fatal("expected request to be recorded")
			}
			if client.req.GetWorkDir() != "/repo/wt" || client.req.GetAgentSessionId() != "conv-uuid" {
				t.Errorf("req workdir/session = %q/%q, want /repo/wt / conv-uuid", client.req.GetWorkDir(), client.req.GetAgentSessionId())
			}
			if tc.wantSince {
				if client.req.Since == nil || !client.req.Since.AsTime().Equal(tc.since) {
					t.Errorf("req.Since = %v, want %v", client.req.Since, tc.since)
				}
			} else if client.req.Since != nil {
				t.Errorf("req.Since = %v, want nil", client.req.Since)
			}
			if tc.wantUntil {
				if client.req.Until == nil || !client.req.Until.AsTime().Equal(tc.until) {
					t.Errorf("req.Until = %v, want %v", client.req.Until, tc.until)
				}
			} else if client.req.Until != nil {
				t.Errorf("req.Until = %v, want nil", client.req.Until)
			}
		})
	}
}

func TestTallyRunUsageNoAnswerReturnsFalse(t *testing.T) {
	tests := []struct {
		name   string
		client any
	}{
		{name: "nil client", client: nil},
		{name: "client without method", client: &nonTallierClient{}},
		{name: "unimplemented error", client: &runUsageFakeClient{err: grpcstatus.Error(codes.Unimplemented, "unsupported")}},
		{name: "other error", client: &runUsageFakeClient{err: errors.New("boom")}},
		{name: "nil response", client: &runUsageFakeClient{resp: nil}},
		{name: "is_known false", client: &runUsageFakeClient{
			resp: &bossanovav1.TallyAgentRunUsageResponse{
				IsKnown:          false,
				ModelCallCount:   5,
				OutputTokenCount: int64Ptr(100),
			},
		}},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			counts, ok := TallyRunUsage(context.Background(), tc.client, "/work", "conv-1", time.Time{}, time.Time{})
			if ok {
				t.Fatalf("TallyRunUsage ok = true (counts=%+v), want false", counts)
			}
			if counts.ParentModelCallCount != 0 || counts.ToolCallCount != 0 || counts.OutputTokenCount != nil || counts.ReasoningTokenCount != nil {
				t.Errorf("expected zero Counts on ok=false, got %+v", counts)
			}
		})
	}
}
