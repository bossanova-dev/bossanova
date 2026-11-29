package plugin

import (
	"context"
	"testing"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	grpcstatus "google.golang.org/grpc/status"

	bossanovav1 "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/kit/config"
)

type runUsageErrorConn struct {
	method string
	err    error
}

func (c *runUsageErrorConn) Invoke(_ context.Context, method string, _, _ any, _ ...grpc.CallOption) error {
	c.method = method
	return c.err
}

func (*runUsageErrorConn) NewStream(context.Context, *grpc.StreamDesc, string, ...grpc.CallOption) (grpc.ClientStream, error) {
	panic("unexpected streaming RPC")
}

type runUsageTallierRunnerStub struct {
	*stubAgentRunner
	calls int
	resp  *bossanovav1.TallyAgentRunUsageResponse
	err   error
}

func (s *runUsageTallierRunnerStub) TallyAgentRunUsage(_ context.Context, _ *bossanovav1.TallyAgentRunUsageRequest) (*bossanovav1.TallyAgentRunUsageResponse, error) {
	s.calls++
	return s.resp, s.err
}

func TestAgentRunnerGRPCClientTallyAgentRunUsage(t *testing.T) {
	t.Run("routes RPC with default plugin deadline", func(t *testing.T) {
		conn := &deadlineRecordingConn{}
		runner := NewAgentRunnerClient(bossanovav1.NewAgentRunnerServiceClient(conn))
		tallier, ok := runner.(RunUsageTallier)
		if !ok {
			t.Fatalf("NewAgentRunnerClient(%T) does not implement RunUsageTallier", runner)
		}

		before := time.Now()
		if _, err := tallier.TallyAgentRunUsage(context.Background(), &bossanovav1.TallyAgentRunUsageRequest{}); err != nil {
			t.Fatalf("TallyAgentRunUsage returned error: %v", err)
		}
		after := time.Now()

		if conn.method != bossanovav1.AgentRunnerService_TallyAgentRunUsage_FullMethodName {
			t.Errorf("method = %q, want %q", conn.method, bossanovav1.AgentRunnerService_TallyAgentRunUsage_FullMethodName)
		}
		if conn.deadline.Before(before.Add(defaultPluginRPCTimeout)) || conn.deadline.After(after.Add(defaultPluginRPCTimeout)) {
			t.Fatalf("deadline = %s, want %s budget between %s and %s", conn.deadline, defaultPluginRPCTimeout, before, after)
		}
	})

	t.Run("returns Unimplemented verbatim", func(t *testing.T) {
		conn := &runUsageErrorConn{err: grpcstatus.Error(codes.Unimplemented, "unsupported")}
		tallier := NewAgentRunnerClient(bossanovav1.NewAgentRunnerServiceClient(conn)).(RunUsageTallier)

		resp, err := tallier.TallyAgentRunUsage(context.Background(), &bossanovav1.TallyAgentRunUsageRequest{})
		if err == nil || grpcstatus.Code(err) != codes.Unimplemented {
			t.Fatalf("err = %v, want codes.Unimplemented", err)
		}
		if resp != nil {
			t.Errorf("resp = %+v, want nil", resp)
		}
	})
}

func TestAgentRunnerProxyTallyAgentRunUsage(t *testing.T) {
	ctx := context.Background()

	t.Run("forwards to runner implementing RunUsageTallier", func(t *testing.T) {
		want := &bossanovav1.TallyAgentRunUsageResponse{
			IsKnown:        true,
			ModelCallCount: 2,
			ToolCallCount:  1,
		}
		live := &runUsageTallierRunnerStub{
			stubAgentRunner: &stubAgentRunner{name: "antigravity"},
			resp:            want,
		}
		h := newHostForTest([]managedPlugin{
			{cfg: config.PluginConfig{Name: "antigravity"}, agentRunner: live},
		})

		proxy, ok := h.AgentRunners()["antigravity"].(RunUsageTallier)
		if !ok {
			t.Fatal("AgentRunners proxy does not implement RunUsageTallier")
		}
		got, err := proxy.TallyAgentRunUsage(ctx, &bossanovav1.TallyAgentRunUsageRequest{AgentSessionId: "conv-1"})
		if err != nil {
			t.Fatalf("TallyAgentRunUsage returned error: %v", err)
		}
		if live.calls != 1 {
			t.Errorf("underlying calls = %d, want 1", live.calls)
		}
		if got != want {
			t.Fatalf("response = %+v, want %+v", got, want)
		}
	})

	t.Run("propagates error verbatim", func(t *testing.T) {
		live := &runUsageTallierRunnerStub{
			stubAgentRunner: &stubAgentRunner{name: "antigravity"},
			err:             grpcstatus.Error(codes.Internal, "read failed"),
		}
		h := newHostForTest([]managedPlugin{
			{cfg: config.PluginConfig{Name: "antigravity"}, agentRunner: live},
		})

		proxy := h.AgentRunners()["antigravity"].(RunUsageTallier)
		got, err := proxy.TallyAgentRunUsage(ctx, &bossanovav1.TallyAgentRunUsageRequest{})
		if err == nil || grpcstatus.Code(err) != codes.Internal {
			t.Fatalf("err = %v, want codes.Internal", err)
		}
		if got != nil {
			t.Errorf("response = %+v, want nil", got)
		}
	})

	t.Run("returns Unimplemented when runner lacks RunUsageTallier", func(t *testing.T) {
		h := newHostForTest([]managedPlugin{
			{cfg: config.PluginConfig{Name: "legacy"}, agentRunner: &stubAgentRunner{name: "legacy"}},
		})

		proxy := h.AgentRunners()["legacy"].(RunUsageTallier)
		got, err := proxy.TallyAgentRunUsage(ctx, &bossanovav1.TallyAgentRunUsageRequest{})
		if err == nil || grpcstatus.Code(err) != codes.Unimplemented {
			t.Fatalf("err = %v, want codes.Unimplemented", err)
		}
		if got != nil {
			t.Errorf("response = %+v, want nil", got)
		}
	})

	t.Run("returns Unavailable when no live runner is present", func(t *testing.T) {
		h := newHostForTest([]managedPlugin{
			{cfg: config.PluginConfig{Name: "antigravity"}, agentRunner: &stubAgentRunner{name: "antigravity"}},
		})
		proxy := h.AgentRunners()["antigravity"].(RunUsageTallier)

		h.mu.Lock()
		h.plugins = nil
		h.mu.Unlock()

		got, err := proxy.TallyAgentRunUsage(ctx, &bossanovav1.TallyAgentRunUsageRequest{})
		if err == nil || grpcstatus.Code(err) != codes.Unavailable {
			t.Fatalf("err = %v, want codes.Unavailable", err)
		}
		if got != nil {
			t.Errorf("response = %+v, want nil", got)
		}
	})
}
