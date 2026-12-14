package upstream

import (
	"context"
	"testing"

	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/kit/envelope"
	"google.golang.org/protobuf/types/known/timestamppb"
)

type sessionResultsHandler struct {
	*fakeCommandHandler
	timeline *pb.GetSessionTimelineResponse
	serve    *pb.SessionServe
}

func (h *sessionResultsHandler) GetSessionTimeline(context.Context, string) (*pb.GetSessionTimelineResponse, error) {
	return h.timeline, nil
}

func (h *sessionResultsHandler) StartSessionServe(context.Context, string) (*pb.SessionServe, error) {
	return h.serve, nil
}

func (h *sessionResultsHandler) StopSessionServe(context.Context, string) (*pb.SessionServe, error) {
	return h.serve, nil
}

func newSessionServe() *pb.SessionServe {
	return &pb.SessionServe{
		IsRunning:       true,
		ServiceLinks:    []*pb.ServiceLink{{Name: "web secret", Url: "https://secret.example"}},
		LastError:       "serve error secret",
		StartedAt:       timestamppb.Now(),
		TmuxSessionName: "boss-serve-sa",
	}
}

func TestSessionResultsAreSealed(t *testing.T) {
	c, fake, _ := sealingClient()
	at := timestamppb.Now()
	fake.listCheckSnapshotsResult = &pb.ListCheckSnapshotsResponse{Snapshots: []*pb.CheckSnapshot{{
		PolledAt: at, HeadSha: "abc123", RawJson: `[{"name":"ci secret"}]`, ComputedStatus: pb.DisplayStatus_DISPLAY_STATUS_PASSING,
	}}}
	c.commandHandler = &sessionResultsHandler{
		fakeCommandHandler: fake,
		timeline: &pb.GetSessionTimelineResponse{Steps: []*pb.TimelineStep{{
			At: at, Title: "step secret", Detail: "detail secret", State: pb.TimelineStepState_TIMELINE_STEP_STATE_DONE,
		}}},
		serve: newSessionServe(),
	}

	steps := dispatchResult(t, c, &pb.OrchestratorCommand{CommandId: "tl", Cmd: &pb.OrchestratorCommand_GetSessionTimeline{GetSessionTimeline: &pb.GetSessionTimelineCommand{SessionId: "sa"}}}).GetGetSessionTimeline().GetSteps()
	if len(steps) != 1 {
		t.Fatalf("timeline steps = %v, want 1", steps)
	}
	step := steps[0]
	if step.GetTitle() != "" || step.GetDetail() != "" || step.GetSealedBody() == nil || !step.GetAt().AsTime().Equal(at.AsTime()) || step.GetState() != pb.TimelineStepState_TIMELINE_STEP_STATE_DONE {
		t.Fatalf("timeline step left bossd in plaintext or dropped header: %v", step)
	}
	if got := openResult(t, step, timelineStepIdentityFields); got.GetTitle() != "step secret" || got.GetDetail() != "detail secret" {
		t.Fatalf("opened timeline step = %v", got)
	}

	for _, cmd := range []*pb.OrchestratorCommand{
		{CommandId: "start", Cmd: &pb.OrchestratorCommand_StartSessionServe{StartSessionServe: &pb.StartSessionServeCommand{SessionId: "sa"}}},
		{CommandId: "stop", Cmd: &pb.OrchestratorCommand_StopSessionServe{StopSessionServe: &pb.StopSessionServeCommand{SessionId: "sa"}}},
	} {
		serve := dispatchResult(t, c, cmd).GetSessionServe()
		if len(serve.GetServiceLinks()) != 0 || serve.GetLastError() != "" || serve.GetSealedBody() == nil || !serve.GetIsRunning() || serve.GetTmuxSessionName() != "boss-serve-sa" || serve.GetStartedAt() == nil {
			t.Fatalf("%s serve left bossd in plaintext or dropped header: %v", cmd.GetCommandId(), serve)
		}
		got := openResult(t, serve, sessionServeIdentityFields)
		if got.GetLastError() != "serve error secret" || len(got.GetServiceLinks()) != 1 || got.GetServiceLinks()[0].GetUrl() != "https://secret.example" || got.GetServiceLinks()[0].GetName() != "web secret" {
			t.Fatalf("opened %s serve = %v", cmd.GetCommandId(), got)
		}
	}

	snapshots := dispatchResult(t, c, &pb.OrchestratorCommand{CommandId: "cs", Cmd: &pb.OrchestratorCommand_ListCheckSnapshots{ListCheckSnapshots: &pb.ListCheckSnapshotsCommand{SessionId: "sa"}}}).GetListCheckSnapshots().GetSnapshots()
	if len(snapshots) != 1 {
		t.Fatalf("check snapshots = %v, want 1", snapshots)
	}
	snapshot := snapshots[0]
	if snapshot.GetRawJson() != "" || snapshot.GetSealedBody() == nil || snapshot.GetHeadSha() != "abc123" || snapshot.GetComputedStatus() != pb.DisplayStatus_DISPLAY_STATUS_PASSING || snapshot.GetPolledAt() == nil {
		t.Fatalf("check snapshot left bossd in plaintext or dropped header: %v", snapshot)
	}
	if got := openResult(t, snapshot, checkSnapshotIdentityFields); got.GetRawJson() != `[{"name":"ci secret"}]` {
		t.Fatalf("opened check snapshot = %v", got)
	}
	snapshot.HeadSha = "def456"
	if _, err := envelope.Open(snapshot, checkSnapshotIdentityFields, cloudBodySealer{key: sealKeyA}); err == nil {
		t.Fatal("a check snapshot opened under another head SHA")
	}

	privClient, _, _ := sealingClient()
	privClient.cloudControl = fixedCloudControl("private")
	privRedactor := privClient.newCloudRedactor()
	privRedactor.scope = []string{"a"}
	privServe := newSessionServe()
	privRedactor.redactForCloud(t.Context(), privServe)
	if len(privServe.GetServiceLinks()) != 0 || privServe.GetLastError() != "" || privServe.GetSealedBody() != nil || !privServe.GetIsRunning() {
		t.Fatalf("private serve leaked or sealed: %v", privServe)
	}
}
