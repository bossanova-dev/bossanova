package bossmcp

import (
	"context"
	"errors"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
)

var errHumanTasksUnsupported = errors.New("human tasks are not available here")

// ListHumanTasksArgs is the typed argument struct for list_human_tasks.
type ListHumanTasksArgs struct {
	ID            string `json:"id,omitempty" jsonschema:"only this task"`
	SessionID     string `json:"session_id,omitempty"`
	IncludeClosed bool   `json:"include_closed,omitempty" jsonschema:"answered and canceled ones too"`
}

// CreateHumanTaskArgs is the typed argument struct for create_human_task.
type CreateHumanTaskArgs struct {
	Title          string   `json:"title" jsonschema:"one line, max 200 characters"`
	Body           string   `json:"body,omitempty" jsonschema:"what they need to decide without opening the chat, max 2000 characters"`
	Options        []string `json:"options,omitempty" jsonschema:"suggested answers, max 8"`
	AgentSessionID string   `json:"agent_session_id,omitempty" jsonschema:"the asking chat; default yours"`
	IdempotencyKey string   `json:"idempotency_key,omitempty"`
	Assignee       string   `json:"assignee,omitempty" jsonschema:"ask this organization member instead of the chat's starter"`
}

// AnswerHumanTaskArgs is the typed argument struct for answer_human_task.
type AnswerHumanTaskArgs struct {
	ID               string `json:"id"`
	Answer           string `json:"answer"`
	ConfidenceReason string `json:"confidence_reason" jsonschema:"how you know this is what the person wants"`
}

// CancelHumanTaskArgs is the typed argument struct for cancel_human_task.
type CancelHumanTaskArgs struct {
	ID string `json:"id"`
}

// AssignHumanTaskArgs is the typed argument struct for assign_human_task.
type AssignHumanTaskArgs struct {
	ID       string `json:"id"`
	Assignee string `json:"assignee,omitempty" jsonschema:"email, name or user id; omit for the chat's starter"`
}

func registerHumanTaskReadTool(server *mcp.Server, backend Backend, opts Options) {
	addTool(server, opts, &mcp.Tool{
		Name:        "list_human_tasks",
		Description: "List what agent chats need a person for, oldest first.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true},
	}, func(ctx context.Context, _ *mcp.CallToolRequest, args ListHumanTasksArgs) (*mcp.CallToolResult, any, error) {
		return withHumanTasks(backend, func(tasks HumanTaskBackend) (any, error) {
			if args.ID != "" {
				task, err := tasks.GetHumanTask(ctx, args.ID)
				if err != nil {
					return nil, err
				}
				return []*pb.HumanTask{task}, nil
			}
			return tasks.ListHumanTasks(ctx, &pb.ListHumanTasksRequest{SessionId: args.SessionID, ShouldIncludeClosed: args.IncludeClosed})
		})
	})
}

func registerHumanTaskWriteTools(server *mcp.Server, backend Backend, opts Options) {
	addTool(server, opts, &mcp.Tool{
		Name:        "create_human_task",
		Description: "Ask a person for a decision, an action or an answer. The answer arrives in the chat as a message, so do not poll. No secrets.",
		Annotations: &mcp.ToolAnnotations{},
	}, func(ctx context.Context, _ *mcp.CallToolRequest, args CreateHumanTaskArgs) (*mcp.CallToolResult, any, error) {
		return withHumanTasks(backend, func(tasks HumanTaskBackend) (any, error) {
			return tasks.CreateHumanTask(ctx, &pb.CreateHumanTaskRequest{
				AgentSessionId: args.AgentSessionID, Title: args.Title, Body: args.Body, Options: args.Options, IdempotencyKey: args.IdempotencyKey, Assignee: args.Assignee,
			})
		})
	})
	addTool(server, opts, &mcp.Tool{
		Name:        "answer_human_task",
		Description: "Answer another chat's task for the person, only if you are sure what they want. The chat is told an agent answered, and why.",
		Annotations: &mcp.ToolAnnotations{},
	}, func(ctx context.Context, _ *mcp.CallToolRequest, args AnswerHumanTaskArgs) (*mcp.CallToolResult, any, error) {
		return withHumanTasks(backend, func(tasks HumanTaskBackend) (any, error) {
			if strings.TrimSpace(args.ConfidenceReason) == "" {
				return nil, errors.New("confidence_reason is required: say how you know, or leave the task for the person")
			}
			return tasks.AnswerHumanTask(ctx, &pb.AnswerHumanTaskRequest{Id: args.ID, Answer: args.Answer, ConfidenceReason: args.ConfidenceReason})
		})
	})
	addTool(server, opts, &mcp.Tool{
		Name:        "cancel_human_task",
		Description: "Withdraw a task that no longer needs a person.",
		Annotations: &mcp.ToolAnnotations{},
	}, func(ctx context.Context, _ *mcp.CallToolRequest, args CancelHumanTaskArgs) (*mcp.CallToolResult, any, error) {
		return withHumanTasks(backend, func(tasks HumanTaskBackend) (any, error) {
			return tasks.CancelHumanTask(ctx, args.ID)
		})
	})
	addTool(server, opts, &mcp.Tool{
		Name:        "assign_human_task",
		Description: "Hand an open task to another member of the organization.",
		Annotations: &mcp.ToolAnnotations{},
	}, func(ctx context.Context, _ *mcp.CallToolRequest, args AssignHumanTaskArgs) (*mcp.CallToolResult, any, error) {
		return withHumanTasks(backend, func(tasks HumanTaskBackend) (any, error) {
			return tasks.AssignHumanTask(ctx, args.ID, args.Assignee)
		})
	})
}

func withHumanTasks(backend Backend, do func(HumanTaskBackend) (any, error)) (*mcp.CallToolResult, any, error) {
	tasks, ok := backend.(HumanTaskBackend)
	if !ok {
		return errorResult(errHumanTasksUnsupported), nil, nil
	}
	out, err := do(tasks)
	if err != nil {
		return errorResult(err), nil, nil
	}
	r, err := jsonResult(out)
	return r, nil, err
}
