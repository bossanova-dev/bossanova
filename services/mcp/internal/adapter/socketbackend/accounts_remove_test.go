package socketbackend

import (
	"context"
	"errors"
	"testing"

	"connectrpc.com/connect"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
)

func (f *fakeDaemon) RemoveAgentAccount(_ context.Context, req *connect.Request[pb.RemoveAgentAccountRequest]) (*connect.Response[pb.RemoveAgentAccountResponse], error) {
	f.removeAccountReq = req.Msg
	if f.removeAccountErr != nil {
		return nil, f.removeAccountErr
	}
	return connect.NewResponse(&pb.RemoveAgentAccountResponse{}), nil
}

func TestRemoveAccountScope(t *testing.T) {
	t.Parallel()
	fake := &fakeDaemon{}
	backend, err := New(serveFakeDaemon(t, fake))
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	scopes := []pb.SyncedAgentAccountRemovalScope{
		pb.SyncedAgentAccountRemovalScope_SYNCED_AGENT_ACCOUNT_REMOVAL_SCOPE_UNSPECIFIED,
		pb.SyncedAgentAccountRemovalScope_SYNCED_AGENT_ACCOUNT_REMOVAL_SCOPE_THIS_DAEMON,
		pb.SyncedAgentAccountRemovalScope_SYNCED_AGENT_ACCOUNT_REMOVAL_SCOPE_EVERYWHERE,
	}

	for _, scope := range scopes {
		if err := backend.RemoveAgentAccount(context.Background(), "acct-1", scope); err != nil {
			t.Fatalf("RemoveAgentAccount(%v): %v", scope, err)
		}
		if fake.removeAccountReq.GetId() != "acct-1" {
			t.Fatalf("id = %q, want %q", fake.removeAccountReq.GetId(), "acct-1")
		}
		if fake.removeAccountReq.GetScope() != scope {
			t.Fatalf("scope = %v, want %v", fake.removeAccountReq.GetScope(), scope)
		}
	}

	fake.removeAccountErr = connect.NewError(connect.CodeNotFound, errors.New("missing"))
	if err := backend.RemoveAgentAccount(context.Background(), "acct-1", pb.SyncedAgentAccountRemovalScope_SYNCED_AGENT_ACCOUNT_REMOVAL_SCOPE_EVERYWHERE); err == nil {
		t.Fatalf("RemoveAgentAccount = nil, want error")
	}
}
