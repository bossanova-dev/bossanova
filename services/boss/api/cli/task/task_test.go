package task

import (
	"bytes"
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/spf13/cobra"

	pb "github.com/recurser/bossalib/gen/bossanova/v1"
)

type taskClient struct {
	Client
	created  *pb.CreateHumanTaskRequest
	answered *pb.AnswerHumanTaskRequest
	assignee []string
}

func (f *taskClient) task() *pb.HumanTask {
	return &pb.HumanTask{Id: "t-1", SessionId: "s-1", AgentSessionId: "c-1", Title: "Which plan?", Body: "Two prices are live.", Options: []string{"Pro", "Free"}, State: pb.HumanTaskState_HUMAN_TASK_STATE_OPEN}
}

func (f *taskClient) CreateHumanTask(_ context.Context, req *pb.CreateHumanTaskRequest) (*pb.HumanTask, error) {
	f.created = req
	return f.task(), nil
}

func (f *taskClient) GetHumanTask(context.Context, string) (*pb.HumanTask, error) {
	return f.task(), nil
}

func (f *taskClient) ListHumanTasks(context.Context, *pb.ListHumanTasksRequest) ([]*pb.HumanTask, error) {
	return []*pb.HumanTask{f.task()}, nil
}

func (f *taskClient) AnswerHumanTask(_ context.Context, req *pb.AnswerHumanTaskRequest) (*pb.HumanTask, error) {
	f.answered = req
	return f.task(), nil
}

func (f *taskClient) AssignHumanTask(_ context.Context, _, assignee string) (*pb.HumanTask, error) {
	f.assignee = append(f.assignee, assignee)
	task := f.task()
	task.AssigneeName = assignee
	return task, nil
}

func run(t *testing.T, f *taskClient, stdin string, args ...string) (string, error) {
	t.Helper()
	cmd := New(func(*cobra.Command) (Client, error) { return f, nil }, func(name string) string {
		return map[string]string{"BOSS_AGENT_SESSION_ID": "c-env"}[name]
	})
	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetErr(&out)
	cmd.SetIn(strings.NewReader(stdin))
	cmd.SetArgs(args)
	err := cmd.Execute()
	return out.String(), err
}

func TestAdd_AsksAsTheAmbientChat(t *testing.T) {
	f := &taskClient{}
	out, err := run(t, f, "", "add", "Which plan?", "--body", "why", "--option", "Pro", "--option", "Free")
	if err != nil || !strings.Contains(out, "Asked: Which plan? (t-1)") {
		t.Fatalf("out = %q, %v", out, err)
	}
	if f.created.GetAgentSessionId() != "c-env" || f.created.GetBody() != "why" || len(f.created.GetOptions()) != 2 {
		t.Fatalf("request = %v", f.created)
	}
}

func TestAnswer_ByWordsOptionOrInput(t *testing.T) {
	for want, args := range map[string][]string{
		"Annual": {"answer", "t-1", "Annual"},
		"Free":   {"answer", "t-1", "--option", "2"},
		"typed":  {"answer", "t-1", "-"},
	} {
		f := &taskClient{}
		if _, err := run(t, f, "typed", args...); err != nil || f.answered.GetAnswer() != want {
			t.Errorf("%v: answered %v, %v; want %q", args, f.answered, err, want)
		}
	}
	for _, args := range [][]string{{"answer", "t-1"}, {"answer", "t-1", "Pro", "--option", "1"}, {"answer", "t-1", "--option", "3"}} {
		f := &taskClient{}
		if _, err := run(t, f, "", args...); err == nil || f.answered != nil {
			t.Errorf("%v: err = %v, answered %v; want a refusal", args, err, f.answered)
		}
	}
}

func TestList_JSON(t *testing.T) {
	out, err := run(t, &taskClient{}, "", "ls", "--json")
	var got []map[string]any
	if err != nil || json.Unmarshal([]byte(out), &got) != nil || len(got) != 1 || got[0]["state"] != "open" || got[0]["chat_id"] != "c-1" || got[0]["delivery_state"] != "" {
		t.Fatalf("out = %s, %v", out, err)
	}
}

func TestListAndShow_HumanTasks_AC542701(t *testing.T) {
	for _, tt := range []struct {
		args []string
		want []string
	}{
		{[]string{"ls"}, []string{"t-1", "Which plan?", "s-1"}},
		{[]string{"show", "t-1"}, []string{"Which plan?", "Two prices are live.", "1. Pro", "2. Free"}},
	} {
		out, err := run(t, &taskClient{}, "", tt.args...)
		if err != nil {
			t.Fatalf("%v: %v", tt.args, err)
		}
		for _, want := range tt.want {
			if !strings.Contains(out, want) {
				t.Errorf("%v: %q is not in %q", tt.args, want, out)
			}
		}
	}
}

func TestAssign_HandsOverAndBack(t *testing.T) {
	f := &taskClient{}
	out, err := run(t, f, "", "assign", "t-1", "sam@example.com", "--json")
	if err != nil || !strings.Contains(out, `"assignee_name": "sam@example.com"`) {
		t.Fatalf("out = %s, %v", out, err)
	}
	if _, err := run(t, f, "", "assign", "t-1"); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(f.assignee, []string{"sam@example.com", ""}) {
		t.Fatalf("assignees = %q; want Sam, then the chat's starter", f.assignee)
	}
	if _, err := run(t, f, "", "add", "Which plan?", "--for", "Sam"); err != nil || f.created.GetAssignee() != "Sam" {
		t.Fatalf("request = %v, %v", f.created, err)
	}
}
