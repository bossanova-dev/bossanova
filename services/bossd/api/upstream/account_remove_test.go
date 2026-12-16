package upstream

import (
	"context"
	"errors"
	"strings"
	"testing"

	"connectrpc.com/connect"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/kit/config"
	"github.com/rs/zerolog"
)

type accountRemoveRecord struct {
	removeScope  pb.SyncedAgentAccountRemovalScope
	purgeLocalID string
	purgeSyncID  string
	purgeCalls   int
	purgeErr     error
}

func (f *fakeCommandHandler) PurgeSyncedAgentAccount(_ context.Context, localID, syncedID string) error {
	f.accountRemove.purgeCalls++
	f.accountRemove.purgeLocalID = localID
	f.accountRemove.purgeSyncID = syncedID
	if f.accountRemove.purgeErr != nil {
		return f.accountRemove.purgeErr
	}
	return f.returnErr
}

func (f *fakeSessionCommandServer) PurgeSyncedAgentAccount(_ context.Context, localID, syncedID string) error {
	f.lastPurgeSyncedLocalID = localID
	f.lastPurgeSyncedID = syncedID
	return nil
}

func (e *errCommandServer) PurgeSyncedAgentAccount(context.Context, string, string) error {
	return e.err
}

func TestRemoveSyncedAgentAccountCommandDispatchesToHandler_Accounts_AC304602(t *testing.T) {
	handler := &fakeCommandHandler{}
	client := NewStreamClient(StreamClientConfig{
		Logger:         zerolog.Nop(),
		Hostname:       "mac-mini",
		CommandHandler: handler,
		CloudControl:   targetPolicy{machine: config.CloudControlFull, encryptionRequired: true},
	})
	out := make(chan *pb.DaemonEvent, 4)
	ev := client.dispatchCommand(context.Background(), &pb.OrchestratorCommand{
		CommandId: "c-purge-1",
		Cmd: &pb.OrchestratorCommand_RemoveSyncedAgentAccount{
			RemoveSyncedAgentAccount: &pb.RemoveSyncedAgentAccountCommand{
				LocalAgentAccountId:  "local-acc-1",
				SyncedAgentAccountId: "synced-acc-1",
			},
		},
	}, out)
	if ev != nil {
		t.Fatalf("expected async dispatch (nil inline event), got %+v", ev)
	}
	res := recvEvent(t, out).GetResult()
	if res == nil || !res.GetOk() || res.GetCommandId() != "c-purge-1" || res.GetPayload() != nil {
		t.Fatalf("result = %+v, want Ok=true with no payload", res)
	}
	if handler.accountRemove.purgeCalls != 1 {
		t.Fatalf("purgeCalls = %d, want 1", handler.accountRemove.purgeCalls)
	}
	if handler.accountRemove.purgeLocalID != "local-acc-1" || handler.accountRemove.purgeSyncID != "synced-acc-1" {
		t.Fatalf("PurgeSyncedAgentAccount(%q, %q), want (local-acc-1, synced-acc-1)",
			handler.accountRemove.purgeLocalID, handler.accountRemove.purgeSyncID)
	}
}

func TestRemoveSyncedAgentAccountCommandRefusedInRestrictedModes_Accounts_AC304602(t *testing.T) {
	for _, mode := range []config.CloudControlMode{config.CloudControlReadOnly, config.CloudControlPrivate} {
		t.Run(string(mode), func(t *testing.T) {
			handler := &fakeCommandHandler{}
			client := NewStreamClient(StreamClientConfig{
				Logger:         zerolog.Nop(),
				Hostname:       "mac-mini",
				CommandHandler: handler,
				CloudControl:   targetPolicy{machine: mode, encryptionRequired: true},
			})
			out := make(chan *pb.DaemonEvent, 4)
			ev := client.dispatchCommand(context.Background(), &pb.OrchestratorCommand{
				CommandId: "c-purge-refused",
				Cmd: &pb.OrchestratorCommand_RemoveSyncedAgentAccount{
					RemoveSyncedAgentAccount: &pb.RemoveSyncedAgentAccountCommand{
						LocalAgentAccountId:  "local-acc-1",
						SyncedAgentAccountId: "synced-acc-1",
					},
				},
			}, out)
			res := ev.GetResult()
			if res == nil || res.GetOk() || res.GetErrorCode() != pb.CommandResult_ERROR_CODE_CLOUD_CONTROL_DISABLED {
				t.Fatalf("result = %+v, want CLOUD_CONTROL_DISABLED", res)
			}
			if handler.accountRemove.purgeCalls != 0 {
				t.Fatalf("purgeCalls = %d, want 0", handler.accountRemove.purgeCalls)
			}
		})
	}
}

func TestRemoveSyncedAgentAccountCommandHandlerErrorReturnsFailedResult_Accounts_AC304602(t *testing.T) {
	handler := &fakeCommandHandler{}
	handler.accountRemove.purgeErr = connect.NewError(connect.CodeInternal, errors.New("keyring locked"))
	client := newDispatcherClient(handler, nil, nil)
	out := make(chan *pb.DaemonEvent, 4)
	client.dispatchCommand(context.Background(), &pb.OrchestratorCommand{
		CommandId: "c-purge-err",
		Cmd: &pb.OrchestratorCommand_RemoveSyncedAgentAccount{
			RemoveSyncedAgentAccount: &pb.RemoveSyncedAgentAccountCommand{
				LocalAgentAccountId:  "local-acc-2",
				SyncedAgentAccountId: "synced-acc-2",
			},
		},
	}, out)
	res := recvEvent(t, out).GetResult()
	if res == nil || res.GetOk() || res.GetCommandId() != "c-purge-err" {
		t.Fatalf("result = %+v, want failed CommandResult", res)
	}
	if !strings.Contains(res.GetError(), "keyring locked") {
		t.Fatalf("result error = %q, want keyring locked", res.GetError())
	}
}

func TestRemoveSyncedAgentAccountCommandNilHandlerReturnsError_Accounts_AC304602(t *testing.T) {
	client := newDispatcherClient(nil, nil, nil)
	out := make(chan *pb.DaemonEvent, 4)
	ev := client.dispatchCommand(context.Background(), &pb.OrchestratorCommand{
		CommandId: "c-purge-nil",
		Cmd: &pb.OrchestratorCommand_RemoveSyncedAgentAccount{
			RemoveSyncedAgentAccount: &pb.RemoveSyncedAgentAccountCommand{
				LocalAgentAccountId:  "local-acc-3",
				SyncedAgentAccountId: "synced-acc-3",
			},
		},
	}, out)
	res := ev.GetResult()
	if res == nil || res.GetOk() || res.GetErrorCode() == pb.CommandResult_ERROR_CODE_UNIMPLEMENTED {
		t.Fatalf("result = %+v, want wired-handler error (not UNIMPLEMENTED)", res)
	}
}

func TestRemoveSyncedAgentAccountCommandAdapter_Accounts_AC304602(t *testing.T) {
	t.Parallel()

	t.Run("missing command server is rejected", func(t *testing.T) {
		t.Parallel()
		adapter := &CommandHandlerAdapter{}
		if err := adapter.PurgeSyncedAgentAccount(context.Background(), "local-1", "sync-1"); err == nil || !strings.Contains(err.Error(), "remove_synced_agent_account: command server not wired") {
			t.Fatalf("PurgeSyncedAgentAccount error = %v, want command server not wired", err)
		}
	})

	t.Run("command error is wrapped", func(t *testing.T) {
		t.Parallel()
		adapter := &CommandHandlerAdapter{Commands: &errCommandServer{err: errors.New("boom")}}
		if err := adapter.PurgeSyncedAgentAccount(context.Background(), "local-1", "sync-1"); err == nil || !strings.Contains(err.Error(), "purge synced agent account: boom") {
			t.Fatalf("PurgeSyncedAgentAccount error = %v, want purge synced agent account: boom", err)
		}
	})

	t.Run("forwards local and synced ids and returns nil on success", func(t *testing.T) {
		t.Parallel()
		fake := &fakeSessionCommandServer{}
		adapter := &CommandHandlerAdapter{Commands: fake}
		if err := adapter.PurgeSyncedAgentAccount(context.Background(), "local-1", "sync-1"); err != nil {
			t.Fatalf("PurgeSyncedAgentAccount returned error: %v", err)
		}
		if fake.lastPurgeSyncedLocalID != "local-1" || fake.lastPurgeSyncedID != "sync-1" {
			t.Fatalf("forwarded = (%q, %q), want (local-1, sync-1)", fake.lastPurgeSyncedLocalID, fake.lastPurgeSyncedID)
		}
	})
}

func TestDispatchRemoveAccountForwardsScope_Accounts_AC304603(t *testing.T) {
	scopes := []pb.SyncedAgentAccountRemovalScope{
		pb.SyncedAgentAccountRemovalScope_SYNCED_AGENT_ACCOUNT_REMOVAL_SCOPE_UNSPECIFIED,
		pb.SyncedAgentAccountRemovalScope_SYNCED_AGENT_ACCOUNT_REMOVAL_SCOPE_THIS_DAEMON,
		pb.SyncedAgentAccountRemovalScope_SYNCED_AGENT_ACCOUNT_REMOVAL_SCOPE_EVERYWHERE,
	}
	for _, scope := range scopes {
		t.Run(scope.String(), func(t *testing.T) {
			handler := &fakeCommandHandler{}
			client := newDispatcherClient(handler, nil, nil)
			out := make(chan *pb.DaemonEvent, 4)
			client.dispatchCommand(context.Background(), &pb.OrchestratorCommand{
				CommandId: "c-rem-scope",
				Cmd: &pb.OrchestratorCommand_RemoveAccount{
					RemoveAccount: &pb.RemoveAgentAccountCommand{
						Id:    "acc-scope",
						Scope: scope,
					},
				},
			}, out)
			res := recvEvent(t, out).GetResult()
			if res == nil || !res.GetOk() {
				t.Fatalf("result = %+v, want Ok=true", res)
			}
			if handler.removeAccountID != "acc-scope" || handler.accountRemove.removeScope != scope {
				t.Fatalf("RemoveAgentAccount(%q, %v), want (acc-scope, %v)",
					handler.removeAccountID, handler.accountRemove.removeScope, scope)
			}
		})
	}
}
