package upstream

import (
	"context"
	"errors"
	"testing"

	"connectrpc.com/connect"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"google.golang.org/protobuf/proto"
)

func (f *fakeSessionCommandServer) SendBackToRepair(_ context.Context, req *connect.Request[pb.SendBackToRepairRequest]) (*connect.Response[pb.SendBackToRepairResponse], error) {
	return connect.NewResponse(&pb.SendBackToRepairResponse{IsSentBack: true, CommentUrl: req.Msg.GetNote()}), nil
}
func (e *errCommandServer) SendBackToRepair(context.Context, *connect.Request[pb.SendBackToRepairRequest]) (*connect.Response[pb.SendBackToRepairResponse], error) {
	return nil, e.err
}
func (f *fakeCommandHandler) SendBackToRepair(_ context.Context, req *pb.SendBackToRepairRequest) (*pb.SendBackToRepairResponse, error) {
	f.sendBackReq = req
	return &pb.SendBackToRepairResponse{IsSentBack: true, CommentUrl: "https://example/comment", IsAutoRepairEnabled: true}, f.returnErr
}

func (f *fakeSessionCommandServer) MarkDraftReady(_ context.Context, req *connect.Request[pb.MarkDraftReadyRequest]) (*connect.Response[pb.MarkDraftReadyResponse], error) {
	f.lastMarkReadySession = req.Msg.GetSessionId()
	return connect.NewResponse(&pb.MarkDraftReadyResponse{}), nil
}
func (e *errCommandServer) MarkDraftReady(context.Context, *connect.Request[pb.MarkDraftReadyRequest]) (*connect.Response[pb.MarkDraftReadyResponse], error) {
	return nil, e.err
}
func (f *fakeCommandHandler) MarkDraftReady(_ context.Context, sessionID string) error {
	f.markReadySession = sessionID
	return f.returnErr
}

func TestDispatchMarkDraftReady(t *testing.T) {
	command := &pb.OrchestratorCommand{CommandId: "mark-ready", Cmd: &pb.OrchestratorCommand_MarkDraftReady{MarkDraftReady: &pb.MarkDraftReadyCommand{SessionId: "s1"}}}
	server := &fakeSessionCommandServer{}
	out := make(chan *pb.DaemonEvent, 1)
	if ev := newDispatcherClient(&CommandHandlerAdapter{Commands: server}, nil, nil).dispatchCommand(context.Background(), command, out); ev != nil {
		t.Fatalf("answered on reader: %v", ev)
	}
	if res := (<-out).GetResult(); !res.GetOk() || server.lastMarkReadySession != "s1" {
		t.Fatalf("result = %v, session %q", res, server.lastMarkReadySession)
	}
	refused := &CommandHandlerAdapter{Commands: &errCommandServer{err: connect.NewError(connect.CodeFailedPrecondition, errors.New("the session has no pull request"))}}
	newDispatcherClient(refused, nil, nil).dispatchCommand(context.Background(), command, out)
	if res := (<-out).GetResult(); res.GetOk() || res.GetErrorCode() != pb.CommandResult_ERROR_CODE_FAILED_PRECONDITION {
		t.Fatalf("refusal = %v", res)
	}
}

func TestDispatchSendBackToRepair(t *testing.T) {
	h := &fakeCommandHandler{}
	command := &pb.OrchestratorCommand{CommandId: "send-back", Cmd: &pb.OrchestratorCommand_SendBackToRepair{SendBackToRepair: &pb.SendBackToRepairCommand{SessionId: "s1", ExpectedHeadSha: "head", ExpectedProofDigest: "digest", Note: "note"}}}
	out := make(chan *pb.DaemonEvent, 1)
	if ev := newDispatcherClient(h, nil, nil).dispatchCommand(context.Background(), command, out); ev != nil {
		t.Fatalf("answered on reader: %v", ev)
	}
	result := recvEvent(t, out).GetResult()
	if !result.GetOk() || !result.GetSendBackToRepair().GetIsSentBack() || result.GetCommandId() != "send-back" {
		t.Fatalf("result: %v", result)
	}
	if want := (&pb.SendBackToRepairRequest{Id: "s1", ExpectedHeadSha: "head", ExpectedProofDigest: "digest", Note: "note"}); !proto.Equal(h.sendBackReq, want) {
		t.Fatalf("request: %v", h.sendBackReq)
	}
}
