package bossmcp

import (
	"context"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
)

func TestSessionToolsSendTheParent_Sessions_AC306311(t *testing.T) {
	var created *pb.CreateSessionRequest
	var updated *pb.UpdateSessionRequest
	backend := &fakeBackend{
		createSession: func(_ context.Context, req *pb.CreateSessionRequest) (*CreateSessionResult, error) {
			created = req
			return &CreateSessionResult{Session: &pb.Session{Id: "sess-1"}}, nil
		},
		updateSession: func(_ context.Context, req *pb.UpdateSessionRequest) (*pb.Session, error) {
			updated = req
			return &pb.Session{Id: req.GetId()}, nil
		},
	}
	call := func(opts Options, tool string, args map[string]any) {
		t.Helper()
		res, err := newConnectedClient(t, backend, opts).CallTool(context.Background(), &mcp.CallToolParams{Name: tool, Arguments: args})
		if err != nil || res.IsError {
			t.Fatalf("call %s: %v %v", tool, err, res)
		}
	}
	create := map[string]any{"repo_id": "r1", "prompt": "build"}

	call(Options{}, "create_session", create)
	if created.CreatorSessionId != nil || created.EpicTrackerId != nil {
		t.Errorf("request = %v, want no parent from a server outside any session", created)
	}

	create["parent_ticket"] = "ABC-1"
	call(Options{CreatorSessionID: "sess-orchestrator"}, "create_session", create)
	if created.GetCreatorSessionId() != "sess-orchestrator" || created.GetEpicTrackerId() != "ABC-1" {
		t.Errorf("request = %v, want creator sess-orchestrator under ABC-1", created)
	}

	call(Options{}, "update_session", map[string]any{"id": "sess-1", "parent_ticket": "ABC-2"})
	if updated.GetEpicTrackerId() != "ABC-2" || updated.StackOn != nil {
		t.Errorf("request = %v, want only epic_tracker_id ABC-2", updated)
	}
}

// Zero is a request of its own: back onto the default branch.
func TestUpdateSessionStacksOnAPR_Sessions_AC559108(t *testing.T) {
	var got *pb.StackOnRequest
	backend := &fakeBackend{updateSession: func(_ context.Context, req *pb.UpdateSessionRequest) (*pb.Session, error) {
		got = req.StackOn
		return &pb.Session{Id: req.GetId()}, nil
	}}
	client := newConnectedClient(t, backend, Options{CreatorSessionID: "sess-1"})
	for _, pr := range []int32{7, 0} {
		res, err := client.CallTool(context.Background(), &mcp.CallToolParams{Name: "update_session", Arguments: map[string]any{"id": "sess-1", "stack_on_pr": pr}})
		if err != nil || res.IsError {
			t.Fatalf("call: %v %v", err, res)
		}
		if got == nil || got.GetPrNumber() != pr || got.GetCallerSessionId() != "sess-1" {
			t.Errorf("stack_on = %v; want PR %d asked by sess-1", got, pr)
		}
	}
}
