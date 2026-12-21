package socketbackend

import (
	"context"
	"testing"

	"connectrpc.com/connect"

	pb "github.com/recurser/bossalib/gen/bossanova/v1"
)

func (f *fakeDaemon) RecordChat(context.Context, *connect.Request[pb.RecordChatRequest]) (*connect.Response[pb.RecordChatResponse], error) {
	f.poolCalls++
	return connect.NewResponse(&pb.RecordChatResponse{Chat: &pb.AgentChat{}}), nil
}

func (f *fakeDaemon) SwitchSessionAgentAccount(context.Context, *connect.Request[pb.SwitchSessionAgentAccountRequest]) (*connect.Response[pb.SwitchSessionAgentAccountResponse], error) {
	f.poolCalls++
	return connect.NewResponse(&pb.SwitchSessionAgentAccountResponse{}), nil
}

// TestPoolRequestsNeedTheDaemonCapability_Accounts_AC301521: an MCP call that
// names a pool never reaches a daemon that would drop the field, since it would
// start the chat on the default pool or read a subagent-pool switch as a switch
// to the system default account.
func TestPoolRequestsNeedTheDaemonCapability_Accounts_AC301521(t *testing.T) {
	pool := "deepseek"
	for name, supported := range map[string]bool{"unsupported": false, "supported": true} {
		t.Run(name, func(t *testing.T) {
			fake := &fakeDaemon{sessionPoolsCapability: supported}
			socketPath := shortSocketPath(t)
			serveFakeDaemonAt(t, fake, socketPath)
			backend, err := New(socketPath)
			if err != nil {
				t.Fatal(err)
			}
			ctx := context.Background()
			_, recordErr := backend.RecordChat(ctx, &pb.RecordChatRequest{Pool: &pool})
			_, switchErr := backend.SwitchSessionAgentAccount(ctx, &pb.SwitchSessionAgentAccountRequest{SessionId: "s", SubagentPool: &pool})
			if supported {
				if recordErr != nil || switchErr != nil || fake.poolCalls != 2 {
					t.Fatalf("supporting daemon: record %v, switch %v, calls %d", recordErr, switchErr, fake.poolCalls)
				}
				return
			}
			if recordErr == nil || switchErr == nil {
				t.Fatalf("unsupporting daemon accepted a pool: record %v, switch %v", recordErr, switchErr)
			}
			if fake.poolCalls != 0 {
				t.Fatalf("%d pool calls reached an unsupporting daemon", fake.poolCalls)
			}
		})
	}
}
