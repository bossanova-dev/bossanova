package upstream

import (
	"context"
	"errors"
	"fmt"

	"connectrpc.com/connect"
	"github.com/recurser/bossalib/agentcred"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
)

type accountRemovalCommands interface {
	RemoveAgentAccount(ctx context.Context, id string, scope pb.SyncedAgentAccountRemovalScope) error
	PurgeSyncedAgentAccount(ctx context.Context, localID, syncedID string) error
}

type accountRemovalServer interface {
	RemoveAgentAccount(context.Context, *connect.Request[pb.RemoveAgentAccountRequest]) (*connect.Response[pb.RemoveAgentAccountResponse], error)
	PurgeSyncedAgentAccount(ctx context.Context, localID, syncedID string) error
}

// errUpstreamProfileOverCloud refuses a third-party profile on every cloud
// command path that has no sealed body to carry it. A profile's key must stay
// between the operator's browser or machine, the daemon keyring and the vendor;
// the one cloud path that may carry it is an add inside a sealed command body
// on a machine that requires encryption (admitVendorCredential). Refresh, and
// any add that did not pass that check, are refused; add such accounts over the
// local socket.
var errUpstreamProfileOverCloud = connect.NewError(connect.CodeFailedPrecondition,
	errors.New("third-party upstream accounts can only be added on the daemon's machine (boss account add --upstream), or from the web over a sealed command, not through the cloud in plaintext"))

// AddAgentAccount implements SessionCommandHandler.AddAgentAccount, translating the stream
// command into the daemon's AddAgentAccountRequest. The credential blob is inbound
// only — forwarded verbatim into the keyring by the daemon handler and never
// logged or echoed here.
func (a *CommandHandlerAdapter) AddAgentAccount(ctx context.Context, cmd *pb.AddAgentAccountCommand) (*pb.AddAgentAccountResponse, error) {
	if a.Commands == nil {
		return nil, errors.New("add_account: command server not wired")
	}
	if err := vendorCredentialRefusal(ctx, cmd.GetCredential()); err != nil {
		return nil, err
	}
	resp, err := a.Commands.AddAgentAccount(ctx, connect.NewRequest(&pb.AddAgentAccountRequest{
		Provider:   cmd.GetProvider(),
		Label:      cmd.GetLabel(),
		Priority:   cmd.GetPriority(),
		Credential: cmd.GetCredential(),
	}))
	if err != nil {
		return nil, fmt.Errorf("add account: %w", err)
	}
	return resp.Msg, nil
}

// RefreshAgentAccount implements SessionCommandHandler.RefreshAgentAccount, translating the
// stream command into the daemon's RefreshAgentAccountRequest. The credential is
// inbound only; test_after_save is copied through so the daemon runs the smoke
// check when requested.
func (a *CommandHandlerAdapter) RefreshAgentAccount(ctx context.Context, cmd *pb.RefreshAgentAccountCommand) (*pb.RefreshAgentAccountResponse, error) {
	if a.Commands == nil {
		return nil, errors.New("refresh_account: command server not wired")
	}
	if agentcred.DeclaresUpstreamProfile(cmd.GetCredential()) {
		return nil, errUpstreamProfileOverCloud
	}
	resp, err := a.Commands.RefreshAgentAccount(ctx, connect.NewRequest(&pb.RefreshAgentAccountRequest{
		Id:            cmd.GetId(),
		Credential:    cmd.GetCredential(),
		TestAfterSave: cmd.GetTestAfterSave(),
	}))
	if err != nil {
		return nil, fmt.Errorf("refresh account: %w", err)
	}
	return resp.Msg, nil
}

// UpdateAgentAccount implements SessionCommandHandler.UpdateAgentAccount, translating the
// stream command into the daemon's UpdateAgentAccountRequest. The optional label /
// priority / status pointers are forwarded 1:1 so the daemon applies present-only
// semantics; allowed_models (repeated, no presence) is passed straight through.
func (a *CommandHandlerAdapter) UpdateAgentAccount(ctx context.Context, cmd *pb.UpdateAgentAccountCommand) (*pb.UpdateAgentAccountResponse, error) {
	if a.Commands == nil {
		return nil, errors.New("update_account: command server not wired")
	}
	resp, err := a.Commands.UpdateAgentAccount(ctx, connect.NewRequest(&pb.UpdateAgentAccountRequest{
		Id:             cmd.GetId(),
		Label:          cmd.Label,
		Priority:       cmd.Priority,
		Status:         cmd.Status,
		AllowedModels:  cmd.GetAllowedModels(),
		PlanLeftAnswer: cmd.GetPlanLeftAnswer(),
	}))
	if err != nil {
		return nil, fmt.Errorf("update account: %w", err)
	}
	return resp.Msg, nil
}

// RemoveAgentAccount implements SessionCommandHandler.RemoveAgentAccount by delegating to
// the daemon's RemoveAgentAccount connect handler. The RemoveAgentAccountResponse carries
// no payload, so the response is discarded.
func (a *CommandHandlerAdapter) RemoveAgentAccount(ctx context.Context, id string, scope pb.SyncedAgentAccountRemovalScope) error {
	if a.Commands == nil {
		return errors.New("remove_account: command server not wired")
	}
	if _, err := a.Commands.RemoveAgentAccount(ctx, connect.NewRequest(&pb.RemoveAgentAccountRequest{
		Id:    id,
		Scope: scope,
	})); err != nil {
		return fmt.Errorf("remove account: %w", err)
	}
	return nil
}

func (a *CommandHandlerAdapter) PurgeSyncedAgentAccount(ctx context.Context, localID, syncedID string) error {
	if a.Commands == nil {
		return errors.New("remove_synced_agent_account: command server not wired")
	}
	if err := a.Commands.PurgeSyncedAgentAccount(ctx, localID, syncedID); err != nil {
		return fmt.Errorf("purge synced agent account: %w", err)
	}
	return nil
}

// TestAgentAccount implements SessionCommandHandler.TestAgentAccount by delegating to the
// daemon's TestAgentAccount connect handler and unwrapping the response message.
func (a *CommandHandlerAdapter) TestAgentAccount(ctx context.Context, cmd *pb.TestAgentAccountCommand) (*pb.TestAgentAccountResponse, error) {
	if a.Commands == nil {
		return nil, errors.New("test_account: command server not wired")
	}
	resp, err := a.Commands.TestAgentAccount(ctx, connect.NewRequest(&pb.TestAgentAccountRequest{Id: cmd.GetId()}))
	if err != nil {
		return nil, fmt.Errorf("test account: %w", err)
	}
	return resp.Msg, nil
}
