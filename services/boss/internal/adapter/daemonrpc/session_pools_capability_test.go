package daemonrpc

import (
	"context"
	"errors"
	"testing"

	"connectrpc.com/connect"

	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/kit/daemoncaps"
)

var errPoolCallReached = errors.New("pool call reached the daemon")

type poolCapabilityRPC struct {
	capabilityRPC
	records  int
	switches int
}

func (f *poolCapabilityRPC) RecordChat(context.Context, *connect.Request[pb.RecordChatRequest]) (*connect.Response[pb.RecordChatResponse], error) {
	f.records++
	return nil, errPoolCallReached
}

func (f *poolCapabilityRPC) SwitchSessionAgentAccount(context.Context, *connect.Request[pb.SwitchSessionAgentAccountRequest]) (*connect.Response[pb.SwitchSessionAgentAccountResponse], error) {
	f.switches++
	return nil, errPoolCallReached
}

// TestLocalClient_PoolRequestsNeedTheCapability_Accounts_AC301521: a request
// naming a pool never reaches a daemon that would drop the field (and start the
// session on the default pool, or take a subagent-pool switch for a main switch
// to the system default); one naming none needs no probe.
func TestLocalClient_PoolRequestsNeedTheCapability_Accounts_AC301521(t *testing.T) {
	pool := "deepseek"
	for name, caps := range map[string][]string{"missing": {daemoncaps.CreateSessionPolicyRef}, "none": nil} {
		rpc := &poolCapabilityRPC{capabilityRPC: capabilityRPC{capabilities: caps}}
		c := &LocalClient{rpc: rpc}
		ctx := context.Background()
		if _, err := c.CreateSession(ctx, &pb.CreateSessionRequest{SubagentPool: &pool}); err == nil || errors.Is(err, errCreateReached) {
			t.Errorf("%s: create reached an unsupporting daemon: %v", name, err)
		}
		if _, err := c.RecordChat(ctx, &pb.RecordChatRequest{Pool: &pool}); err == nil || errors.Is(err, errPoolCallReached) {
			t.Errorf("%s: chat record reached an unsupporting daemon: %v", name, err)
		}
		if _, err := c.SwitchSessionAgentAccount(ctx, &pb.SwitchSessionAgentAccountRequest{SessionId: "s", SubagentPool: &pool}); err == nil || errors.Is(err, errPoolCallReached) {
			t.Errorf("%s: switch reached an unsupporting daemon: %v", name, err)
		}
		if rpc.records+rpc.switches+rpc.creates != 0 {
			t.Errorf("%s: %d calls reached the daemon", name, rpc.records+rpc.switches+rpc.creates)
		}
	}

	rpc := &poolCapabilityRPC{capabilityRPC: capabilityRPC{capabilities: []string{daemoncaps.SessionPools}}}
	c := &LocalClient{rpc: rpc}
	ctx := context.Background()
	if _, err := c.SwitchSessionAgentAccount(ctx, &pb.SwitchSessionAgentAccountRequest{SessionId: "s", SubagentPool: &pool}); !errors.Is(err, errPoolCallReached) {
		t.Fatalf("a supporting daemon must be reached, got %v", err)
	}
	probes := rpc.probes
	if _, err := c.SwitchSessionAgentAccount(ctx, &pb.SwitchSessionAgentAccountRequest{SessionId: "s", AccountId: "a"}); !errors.Is(err, errPoolCallReached) {
		t.Fatalf("a plain switch must be reached, got %v", err)
	}
	if rpc.probes != probes {
		t.Errorf("a request naming no pool probed the daemon")
	}
}
