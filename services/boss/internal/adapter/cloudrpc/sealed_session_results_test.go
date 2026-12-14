package cloudrpc

import (
	"bytes"
	"context"
	"net/http/httptest"
	"testing"

	"connectrpc.com/connect"
	"github.com/recurser/bossalib/contract/cloud/contentkey"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/gen/bossanova/v1/bossanovav1connect"
	"github.com/recurser/bossalib/kit/envelope"
)

type sealedSessionResultsOrchestrator struct {
	bossanovav1connect.UnimplementedOrchestratorServiceHandler
	steps     []*pb.TimelineStep
	snapshots []*pb.CheckSnapshot
	serve     *pb.SessionServe
}

func (o *sealedSessionResultsOrchestrator) ProxyGetSessionTimeline(context.Context, *connect.Request[pb.ProxyGetSessionTimelineRequest]) (*connect.Response[pb.ProxyGetSessionTimelineResponse], error) {
	return connect.NewResponse(&pb.ProxyGetSessionTimelineResponse{Steps: o.steps}), nil
}

func (o *sealedSessionResultsOrchestrator) ProxyListCheckSnapshots(context.Context, *connect.Request[pb.ProxyListCheckSnapshotsRequest]) (*connect.Response[pb.ProxyListCheckSnapshotsResponse], error) {
	return connect.NewResponse(&pb.ProxyListCheckSnapshotsResponse{Snapshots: o.snapshots}), nil
}

func (o *sealedSessionResultsOrchestrator) ProxyStartSessionServe(context.Context, *connect.Request[pb.ProxyStartSessionServeRequest]) (*connect.Response[pb.ProxyStartSessionServeResponse], error) {
	return connect.NewResponse(&pb.ProxyStartSessionServeResponse{Serve: o.serve}), nil
}

func sealSessionResult[T any, M envelope.Message[T]](t *testing.T, msg M, key []byte, fields []string) *T {
	t.Helper()
	ref := &pb.ContentKeyRef{ScopeKind: pb.ContentKeyScope_CONTENT_KEY_SCOPE_ORGANIZATION, ScopeId: "org-team", KeyVersion: 1}
	sealed, err := envelope.Seal(msg, ref, fields, bodyKeySealer{key: key})
	if err != nil {
		t.Fatal(err)
	}
	return sealed
}

func TestOpensSealedSessionResults(t *testing.T) {
	key := bytes.Repeat([]byte{0x55}, contentkey.KeySize)
	otherKey := bytes.Repeat([]byte{0x56}, contentkey.KeySize)
	fake := &sealedSessionResultsOrchestrator{
		steps: []*pb.TimelineStep{
			sealSessionResult(t, &pb.TimelineStep{Title: "step secret", Detail: "detail secret", State: pb.TimelineStepState_TIMELINE_STEP_STATE_DONE}, key, nil),
			sealSessionResult(t, &pb.TimelineStep{Title: "unopenable step", State: pb.TimelineStepState_TIMELINE_STEP_STATE_CURRENT}, otherKey, nil),
		},
		snapshots: []*pb.CheckSnapshot{
			sealSessionResult(t, &pb.CheckSnapshot{HeadSha: "abc123", RawJson: `[{"name":"ci secret"}]`}, key, []string{"head_sha"}),
		},
		serve: sealSessionResult(t, &pb.SessionServe{
			IsRunning:    true,
			ServiceLinks: []*pb.ServiceLink{{Name: "web", Url: "https://secret.example"}},
			LastError:    "serve error secret",
		}, key, nil),
	}
	_, handler := bossanovav1connect.NewOrchestratorServiceHandler(fake)
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	client := NewRemote(server.URL, "token", nil)
	client.useSealedKeys(stubSealingKeys{openKey: key})

	steps, err := client.GetSessionTimeline(t.Context(), "session-1")
	if err != nil || len(steps) != 2 {
		t.Fatalf("GetSessionTimeline = %v, %v", steps, err)
	}
	if steps[0].GetTitle() != "step secret" || steps[0].GetDetail() != "detail secret" || steps[0].GetSealedBody() != nil || steps[0].GetState() != pb.TimelineStepState_TIMELINE_STEP_STATE_DONE {
		t.Fatalf("opened step = %v", steps[0])
	}
	if steps[1].GetTitle() != "" || steps[1].GetState() != pb.TimelineStepState_TIMELINE_STEP_STATE_CURRENT {
		t.Fatalf("unopenable step = %v, want an empty title and its header kept", steps[1])
	}

	snapshots, err := client.ListCheckSnapshots(t.Context(), "session-1", 0)
	if err != nil || len(snapshots.GetSnapshots()) != 1 {
		t.Fatalf("ListCheckSnapshots = %v, %v", snapshots, err)
	}
	if got := snapshots.GetSnapshots()[0]; got.GetRawJson() != `[{"name":"ci secret"}]` || got.GetHeadSha() != "abc123" || got.GetSealedBody() != nil {
		t.Fatalf("opened snapshot = %v", got)
	}

	resp, err := client.rpc.ProxyStartSessionServe(t.Context(), connect.NewRequest(&pb.ProxyStartSessionServeRequest{Id: "session-1"}))
	if err != nil {
		t.Fatalf("ProxyStartSessionServe: %v", err)
	}
	serve := resp.Msg.GetServe()
	if !serve.GetIsRunning() || serve.GetLastError() != "serve error secret" || len(serve.GetServiceLinks()) != 1 || serve.GetServiceLinks()[0].GetUrl() != "https://secret.example" || serve.GetSealedBody() != nil {
		t.Fatalf("opened serve = %v", serve)
	}
}
