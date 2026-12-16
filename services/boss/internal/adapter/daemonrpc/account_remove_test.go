package daemonrpc

import (
	"context"
	"errors"
	"testing"

	"connectrpc.com/connect"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
)

func (f *fakeDaemonRPC) RemoveAgentAccount(_ context.Context, req *connect.Request[pb.RemoveAgentAccountRequest]) (*connect.Response[pb.RemoveAgentAccountResponse], error) {
	f.lastRemoveAccountReq = req.Msg
	return sessionResp(f, func() *pb.RemoveAgentAccountResponse {
		return &pb.RemoveAgentAccountResponse{}
	})
}

func TestLocalClientRemoveAgentAccountForwardsScope(t *testing.T) {
	cases := []struct {
		name  string
		scope pb.SyncedAgentAccountRemovalScope
	}{
		{"unspecified", pb.SyncedAgentAccountRemovalScope_SYNCED_AGENT_ACCOUNT_REMOVAL_SCOPE_UNSPECIFIED},
		{"this_daemon", pb.SyncedAgentAccountRemovalScope_SYNCED_AGENT_ACCOUNT_REMOVAL_SCOPE_THIS_DAEMON},
		{"everywhere", pb.SyncedAgentAccountRemovalScope_SYNCED_AGENT_ACCOUNT_REMOVAL_SCOPE_EVERYWHERE},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rpc := &fakeDaemonRPC{}
			c := &LocalClient{rpc: rpc}
			if err := c.RemoveAgentAccount(context.Background(), "acct-1", tc.scope); err != nil {
				t.Fatalf("RemoveAgentAccount: %v", err)
			}
			if rpc.lastRemoveAccountReq.GetId() != "acct-1" {
				t.Fatalf("id = %q, want %q", rpc.lastRemoveAccountReq.GetId(), "acct-1")
			}
			if rpc.lastRemoveAccountReq.GetScope() != tc.scope {
				t.Fatalf("scope = %v, want %v", rpc.lastRemoveAccountReq.GetScope(), tc.scope)
			}
		})
	}

	t.Run("error", func(t *testing.T) {
		wantErr := errors.New("boom")
		c := &LocalClient{rpc: &fakeDaemonRPC{err: wantErr}}
		if err := c.RemoveAgentAccount(context.Background(), "acct-1", pb.SyncedAgentAccountRemovalScope_SYNCED_AGENT_ACCOUNT_REMOVAL_SCOPE_EVERYWHERE); !errors.Is(err, wantErr) {
			t.Fatalf("err = %v, want %v", err, wantErr)
		}
	})
}
