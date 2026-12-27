package upstream

import (
	"context"
	"testing"

	"connectrpc.com/connect"

	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/kit/config"
	"github.com/recurser/bossalib/kit/envelope"
)

type fakeAgentSignIn struct{ code, cancelled string }

func (f *fakeAgentSignIn) signIn() *pb.AgentSignIn {
	return &pb.AgentSignIn{Id: "s1", Provider: "codex", State: pb.AgentSignInState_AGENT_SIGN_IN_STATE_WAITING, Link: "https://auth.openai.com/codex/device", Code: "PCTL-JKQPM"}
}

func (f *fakeAgentSignIn) StartAgentSignIn(context.Context, *connect.Request[pb.StartAgentSignInRequest]) (*connect.Response[pb.StartAgentSignInResponse], error) {
	return connect.NewResponse(&pb.StartAgentSignInResponse{SignIn: f.signIn()}), nil
}

func (f *fakeAgentSignIn) GetAgentSignIn(context.Context, *connect.Request[pb.GetAgentSignInRequest]) (*connect.Response[pb.GetAgentSignInResponse], error) {
	return connect.NewResponse(&pb.GetAgentSignInResponse{SignIn: f.signIn()}), nil
}

func (f *fakeAgentSignIn) SubmitAgentSignInCode(_ context.Context, req *connect.Request[pb.SubmitAgentSignInCodeRequest]) (*connect.Response[pb.SubmitAgentSignInCodeResponse], error) {
	f.code = req.Msg.GetCode()
	return connect.NewResponse(&pb.SubmitAgentSignInCodeResponse{SignIn: f.signIn()}), nil
}

func (f *fakeAgentSignIn) CancelAgentSignIn(_ context.Context, req *connect.Request[pb.CancelAgentSignInRequest]) (*connect.Response[pb.CancelAgentSignInResponse], error) {
	f.cancelled = req.Msg.GetId()
	return connect.NewResponse(&pb.CancelAgentSignInResponse{}), nil
}

// A relay that could swap the link or the code would have the person approve a
// sign-in of its own.
func TestASignInsLinkAndCodeAreSealed(t *testing.T) {
	server := &fakeAgentSignIn{}
	c, _, _ := sealingClient()
	c.cloudControl = switchOnPolicy(targetPolicy{machine: config.CloudControlFull})
	c.agentSignIn = func() AgentSignInServer { return server }
	for name, cmd := range map[string]*pb.OrchestratorCommand{
		"start":  {CommandId: "c", Cmd: &pb.OrchestratorCommand_StartAgentSignIn{StartAgentSignIn: &pb.StartAgentSignInCommand{Provider: "codex"}}},
		"get":    {CommandId: "c", Cmd: &pb.OrchestratorCommand_GetAgentSignIn{GetAgentSignIn: &pb.GetAgentSignInCommand{Id: "s1"}}},
		"submit": {CommandId: "c", Cmd: &pb.OrchestratorCommand_SubmitAgentSignInCode{SubmitAgentSignInCode: &pb.SubmitAgentSignInCodeCommand{Id: "s1", Code: "the-code"}}},
	} {
		out := make(chan *pb.DaemonEvent, 1)
		c.dispatchAgentSignIn(t.Context(), "c", cmd, out)
		ev := recvEvent(t, out)
		c.newCloudRedactor().redactForCloud(t.Context(), ev)
		got := ev.GetResult().GetAgentSignIn()
		if got.GetId() != "s1" || got.GetLink() != "" || got.GetCode() != "" || got.GetSealedBody() == nil {
			t.Fatalf("%s sent the cloud %v", name, got)
		}
		opened, err := envelope.Open(got, agentSignInIdentityFields, cloudBodySealer{key: sealKeyUser})
		if err != nil || opened.GetLink() != server.signIn().GetLink() || opened.GetCode() != "PCTL-JKQPM" {
			t.Fatalf("%s opened %v, %v", name, opened, err)
		}
	}
	out := make(chan *pb.DaemonEvent, 1)
	c.dispatchAgentSignIn(t.Context(), "c", &pb.OrchestratorCommand{CommandId: "c", Cmd: &pb.OrchestratorCommand_CancelAgentSignIn{CancelAgentSignIn: &pb.CancelAgentSignInCommand{Id: "s1"}}}, out)
	if !recvEvent(t, out).GetResult().GetOk() || server.cancelled != "s1" || server.code != "the-code" {
		t.Fatalf("the daemon was told %+v", server)
	}
}
