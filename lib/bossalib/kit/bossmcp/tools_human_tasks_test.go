package bossmcp

import (
	"context"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	pb "github.com/recurser/bossalib/gen/bossanova/v1"
)

type humanTaskFakeBackend struct {
	*fakeBackend
	HumanTaskBackend
	created  *pb.CreateHumanTaskRequest
	answered *pb.AnswerHumanTaskRequest
}

func (f *humanTaskFakeBackend) CreateHumanTask(_ context.Context, req *pb.CreateHumanTaskRequest) (*pb.HumanTask, error) {
	f.created = req
	return &pb.HumanTask{Id: "t-1", Title: req.GetTitle()}, nil
}

func (f *humanTaskFakeBackend) AnswerHumanTask(_ context.Context, req *pb.AnswerHumanTaskRequest) (*pb.HumanTask, error) {
	f.answered = req
	return &pb.HumanTask{Id: req.GetId()}, nil
}

func (f *humanTaskFakeBackend) ListHumanTasks(context.Context, *pb.ListHumanTasksRequest) ([]*pb.HumanTask, error) {
	return []*pb.HumanTask{{Id: "t-1", Title: "Which plan?"}}, nil
}

func TestHumanTaskTools(t *testing.T) {
	backend := &humanTaskFakeBackend{fakeBackend: &fakeBackend{}}
	cs := newConnectedClient(t, backend, Options{})
	call := func(name string, args map[string]any) *mcp.CallToolResult {
		t.Helper()
		res, err := cs.CallTool(t.Context(), &mcp.CallToolParams{Name: name, Arguments: args})
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		return res
	}
	if res := call("create_human_task", map[string]any{"title": "Which plan?", "options": []string{"Pro"}}); res.IsError || backend.created.GetTitle() != "Which plan?" || len(backend.created.GetOptions()) != 1 {
		t.Fatalf("create sent %v: %s", backend.created, textOf(t, res))
	}
	if res := call("list_human_tasks", nil); res.IsError || !strings.Contains(textOf(t, res), "Which plan?") {
		t.Fatalf("list = %s", textOf(t, res))
	}
	if res := call("answer_human_task", map[string]any{"id": "t-1", "answer": "Pro", "confidence_reason": " "}); !res.IsError || backend.answered != nil {
		t.Fatalf("an answer without a reason was sent: %v", backend.answered)
	}
	if res := call("answer_human_task", map[string]any{"id": "t-1", "answer": "Pro", "confidence_reason": "They said so"}); res.IsError || backend.answered.GetConfidenceReason() != "They said so" {
		t.Fatalf("answer sent %v: %s", backend.answered, textOf(t, res))
	}

	bare := newConnectedClient(t, &fakeBackend{}, Options{})
	res, err := bare.CallTool(t.Context(), &mcp.CallToolParams{Name: "list_human_tasks"})
	if err != nil || !res.IsError {
		t.Fatalf("a backend without human tasks answered %v, %v", res, err)
	}
}
