package upstream

import (
	"context"
	"errors"
	"testing"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"

	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/kit/config"
	"github.com/recurser/bossalib/kit/daemoncaps"
	"github.com/recurser/bossalib/kit/envelope"
)

type fakeAddedAgents struct {
	saved   *pb.SaveAgentRequest
	removed string
	err     error
}

func (f *fakeAddedAgents) ListAddableAgents(context.Context, *connect.Request[pb.ListAddableAgentsRequest]) (*connect.Response[pb.ListAddableAgentsResponse], error) {
	return connect.NewResponse(&pb.ListAddableAgentsResponse{Agents: []*pb.AddableAgent{{Name: "goose"}}}), f.err
}

func (f *fakeAddedAgents) SaveAgent(_ context.Context, req *connect.Request[pb.SaveAgentRequest]) (*connect.Response[pb.SaveAgentResponse], error) {
	f.saved = req.Msg
	return connect.NewResponse(&pb.SaveAgentResponse{Name: req.Msg.GetName()}), f.err
}

func (f *fakeAddedAgents) RemoveAgent(_ context.Context, req *connect.Request[pb.RemoveAgentRequest]) (*connect.Response[pb.RemoveAgentResponse], error) {
	f.removed = req.Msg.GetName()
	return connect.NewResponse(&pb.RemoveAgentResponse{}), f.err
}

func addedAgentsClient(server *fakeAddedAgents) *StreamClient {
	c, _, _ := sealingClient()
	c.cloudControl = fixedCloudControl(config.CloudControlFull)
	c.addedAgents = func() AddedAgentServer { return server }
	return c
}

func TestDispatch_AddedAgents(t *testing.T) {
	server := &fakeAddedAgents{}
	c := addedAgentsClient(server)
	got := dispatchDaemonSettings(t, c, &pb.OrchestratorCommand{CommandId: "l", Cmd: &pb.OrchestratorCommand_ListAddableAgents{ListAddableAgents: &pb.ListAddableAgentsCommand{}}})
	if !got.GetOk() || got.GetListAddableAgents().GetAgents()[0].GetName() != "goose" {
		t.Fatalf("list = %v", got)
	}
	got = dispatchDaemonSettings(t, c, &pb.OrchestratorCommand{CommandId: "r", Cmd: &pb.OrchestratorCommand_RemoveAgent{RemoveAgent: &pb.RemoveAgentCommand{Name: "goose"}}})
	if !got.GetOk() || server.removed != "goose" {
		t.Fatalf("remove = %v, removed %q", got, server.removed)
	}
	server.err = connect.NewError(connect.CodeFailedPrecondition, errors.New("Install uv there."))
	got = dispatchDaemonSettings(t, c, &pb.OrchestratorCommand{CommandId: "r", Cmd: &pb.OrchestratorCommand_RemoveAgent{RemoveAgent: &pb.RemoveAgentCommand{Name: "goose"}}})
	if got.GetError() != "Install uv there." || got.GetErrorCode() != pb.CommandResult_ERROR_CODE_FAILED_PRECONDITION {
		t.Fatalf("refusal = %v", got)
	}
}

// A list and a removal arrive unsealed, and their errors still reach the
// person's own devices when this machine sends the cloud nothing it can read.
func TestAnAddedAgentsErrorIsSealedForItsOwner(t *testing.T) {
	const words = "The list of agents couldn’t be read."
	c := addedAgentsClient(&fakeAddedAgents{err: connect.NewError(connect.CodeFailedPrecondition, errors.New(words))})
	c.cloudControl = switchOnPolicy(targetPolicy{machine: config.CloudControlFull})
	out := make(chan *pb.DaemonEvent, 1)
	c.dispatchAddedAgents(t.Context(), "l", &pb.OrchestratorCommand{CommandId: "l", Cmd: &pb.OrchestratorCommand_ListAddableAgents{ListAddableAgents: &pb.ListAddableAgentsCommand{}}}, out)
	ev := recvEvent(t, out)
	redactor := c.newCloudRedactor()
	redactor.scope, redactor.sealedScope, redactor.keepErrorText = c.takeResultScope(ev)
	redactor.redactForCloud(t.Context(), ev)
	got := ev.GetResult()
	if got.GetError() != "" || got.GetSealedError().GetSealedBody() == nil {
		t.Fatalf("list = %v, want a sealed error", got)
	}
	opened, err := envelope.Open(got.GetSealedError(), commandErrorIdentityFields, cloudBodySealer{key: sealKeyUser})
	if err != nil || opened.GetError() != words {
		t.Fatalf("opened %v, %v", opened, err)
	}
}

// The relay reads which agent a key is for, but never the key: one it could
// have read is refused before anything keeps it.
func TestAnAgentsKeyArrivesOnlySealed_Settings_AC541905(t *testing.T) {
	server := &fakeAddedAgents{}
	c := addedAgentsClient(server)
	got := dispatchDaemonSettings(t, c, &pb.OrchestratorCommand{CommandId: "s", Cmd: &pb.OrchestratorCommand_SaveAgent{SaveAgent: &pb.SaveAgentCommand{
		Name: "goose", VariableName: "KEY", VariableValue: "k",
	}}})
	if got.GetError() != daemoncaps.AgentVariableUnsealedText || server.saved != nil {
		t.Fatalf("an unsealed key gave %v and saved %v", got, server.saved)
	}

	ref := &pb.ContentKeyRef{ScopeKind: pb.ContentKeyScope_CONTENT_KEY_SCOPE_USER, ScopeId: "user-1", KeyVersion: 1}
	sealed, err := envelope.Seal(&pb.ProxySaveAgentRequest{DaemonId: "d", Name: "goose", IsFromRegistry: true, VariableName: "KEY", VariableValue: "k"},
		ref, []string{"name"}, cloudBodySealer{key: sealKeyUser})
	if err != nil {
		t.Fatal(err)
	}
	got = dispatchDaemonSettings(t, c, &pb.OrchestratorCommand{CommandId: "s", Cmd: &pb.OrchestratorCommand_SaveAgent{SaveAgent: &pb.SaveAgentCommand{
		Name: "goose", IsFromRegistry: true, SealedBody: sealed.GetSealedBody(),
	}}})
	want := &pb.SaveAgentRequest{Name: "goose", IsFromRegistry: true, VariableName: "KEY", VariableValue: "k"}
	if !got.GetOk() || !proto.Equal(server.saved, want) {
		t.Fatalf("a sealed key gave %v and saved %v", got, server.saved)
	}
}
