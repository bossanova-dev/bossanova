// Package task is `boss task`: what agent chats need a person for.
package task

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/spf13/cobra"

	"github.com/recurser/boss/api/cli/cliutil"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
)

// Client is the daemon, or with --remote the cloud, that holds the tasks.
type Client interface {
	CreateHumanTask(context.Context, *pb.CreateHumanTaskRequest) (*pb.HumanTask, error)
	GetHumanTask(context.Context, string) (*pb.HumanTask, error)
	ListHumanTasks(context.Context, *pb.ListHumanTasksRequest) ([]*pb.HumanTask, error)
	AnswerHumanTask(context.Context, *pb.AnswerHumanTaskRequest) (*pb.HumanTask, error)
	CancelHumanTask(context.Context, string) (*pb.HumanTask, error)
	AssignHumanTask(ctx context.Context, id, assignee string) (*pb.HumanTask, error)
}

// taskJSON is the stable schema of `boss task ... --json`. Field names are part
// of the contract scripts depend on. Timestamps are RFC3339, or empty.
type taskJSON struct {
	ID             string   `json:"id"`
	RepoID         string   `json:"repo_id"`
	SessionID      string   `json:"session_id"`
	ChatID         string   `json:"chat_id"`
	Title          string   `json:"title"`
	Body           string   `json:"body"`
	Options        []string `json:"options"`
	State          string   `json:"state"`
	CreatedAt      string   `json:"created_at"`
	Answer         string   `json:"answer"`
	AnsweredAt     string   `json:"answered_at"`
	AnsweredByChat string   `json:"answered_by_chat_id"`
	// ConfidenceReason is set when an agent answered for the person.
	ConfidenceReason string `json:"confidence_reason"`
	DeliveryState    string `json:"delivery_state"`
	DeliveryReason   string `json:"delivery_reason"`
	// AssigneeUserID is empty while the task waits for whoever started the chat.
	AssigneeUserID string `json:"assignee_user_id"`
	AssigneeName   string `json:"assignee_name"`
}

func toJSON(t *pb.HumanTask) taskJSON {
	options := t.GetOptions()
	if options == nil {
		options = []string{}
	}
	return taskJSON{
		ID: t.GetId(), RepoID: t.GetRepoId(), SessionID: t.GetSessionId(), ChatID: t.GetAgentSessionId(),
		Title: t.GetTitle(), Body: t.GetBody(), Options: options, State: stateName(t),
		CreatedAt: cliutil.Rfc3339OrEmpty(t.GetCreatedAt()), Answer: t.GetAnswer(), AnsweredAt: cliutil.Rfc3339OrEmpty(t.GetAnsweredAt()),
		AnsweredByChat: t.GetAnsweredByAgentSessionId(), ConfidenceReason: t.GetConfidenceReason(),
		DeliveryState: deliveryName(t), DeliveryReason: t.GetDeliveryReason(),
		AssigneeUserID: t.GetAssigneeUserId(), AssigneeName: t.GetAssigneeName(),
	}
}

func stateName(t *pb.HumanTask) string {
	return enumName(t.GetState().String(), "HUMAN_TASK_STATE_")
}

func deliveryName(t *pb.HumanTask) string {
	return enumName(t.GetDeliveryState().String(), "HUMAN_TASK_DELIVERY_STATE_")
}

func enumName(value, prefix string) string {
	if name := strings.ToLower(strings.TrimPrefix(value, prefix)); name != "unspecified" {
		return name
	}
	return ""
}

type group struct {
	newClient cliutil.ClientFactory[Client]
	getenv    func(string) string
}

// New constructs `boss task`.
func New(factory cliutil.ClientFactory[Client], getenv func(string) string) *cobra.Command {
	g := &group{newClient: factory, getenv: getenv}
	task := &cobra.Command{
		Use:   "task",
		Short: "Ask a person for something, and answer what agents ask",
		Long: "A task is something an agent chat needs a person for: a decision, an action or an answer. " +
			"Open tasks show in Needs you and Catch up in every app. The answer goes back to the chat " +
			"that asked as a message, and wakes it.",
	}
	task.AddCommand(g.add(), g.list(), g.show(), g.answer(), g.cancel(), g.assign())
	return task
}

func withJSON(cmd *cobra.Command) *cobra.Command {
	cmd.Flags().Bool("json", false, "Emit a stable JSON schema")
	return cmd
}

func (g *group) add() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "add <title>",
		Short: "Ask a person for something",
		Long: "Ask a person for something. The title is one line of at most 200 characters; put what they need " +
			"to decide without opening the chat in --body. An agent chat always asks as itself. " +
			"The answer arrives in the chat as a message, so there is nothing to poll.",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			req := &pb.CreateHumanTaskRequest{Title: args[0]}
			req.Body, _ = cmd.Flags().GetString("body")
			req.Options, _ = cmd.Flags().GetStringArray("option")
			req.Assignee, _ = cmd.Flags().GetString("for")
			req.IdempotencyKey, _ = cmd.Flags().GetString("idempotency-key")
			req.AgentSessionId, _ = cmd.Flags().GetString("chat")
			if req.AgentSessionId == "" {
				req.AgentSessionId = g.getenv("BOSS_AGENT_SESSION_ID")
			}
			if req.AgentSessionId == "" {
				return errors.New("cannot determine the chat that asks: pass --chat <chat-id>")
			}
			return g.one(cmd, "Asked", func(c Client) (*pb.HumanTask, error) { return c.CreateHumanTask(cmd.Context(), req) })
		},
	}
	cmd.Flags().String("body", "", "What the person needs to decide without opening the chat (at most 2000 characters)")
	cmd.Flags().StringArray("option", nil, "A suggested answer; repeat for up to 8")
	cmd.Flags().String("for", "", "Ask this member of the organization, by email address, name or user id (default: whoever started the chat)")
	cmd.Flags().String("chat", "", "The chat that asks (default: $BOSS_AGENT_SESSION_ID)")
	cmd.Flags().String("idempotency-key", "", "Return the chat's existing task with this key instead of asking twice")
	return withJSON(cmd)
}

func (g *group) list() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "ls",
		Short: "List open tasks, oldest first",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			c, err := g.newClient(cmd)
			if err != nil {
				return err
			}
			req := &pb.ListHumanTasksRequest{}
			req.SessionId, _ = cmd.Flags().GetString("session")
			req.ShouldIncludeClosed, _ = cmd.Flags().GetBool("all")
			tasks, err := c.ListHumanTasks(cmd.Context(), req)
			if err != nil {
				return fmt.Errorf("list tasks: %w", err)
			}
			if asJSON, _ := cmd.Flags().GetBool("json"); asJSON {
				out := make([]taskJSON, len(tasks))
				for i, t := range tasks {
					out[i] = toJSON(t)
				}
				return cliutil.EmitJSON(cmd, out)
			}
			if len(tasks) == 0 {
				_, _ = fmt.Fprintln(cmd.OutOrStdout(), "Nothing needs you.")
				return nil
			}
			rows := make([][]string, len(tasks))
			for i, t := range tasks {
				rows[i] = []string{t.GetId(), stateName(t), assigneeName(t), t.GetSessionId(), cliutil.Rfc3339OrEmpty(t.GetCreatedAt()), cliutil.TruncateString(t.GetTitle(), 80)}
			}
			cliutil.RenderCLITable(cmd, []string{"ID", "STATE", "FOR", "SESSION", "ASKED", "TITLE"}, rows)
			return nil
		},
	}
	cmd.Flags().String("session", "", "Only this session's tasks")
	cmd.Flags().Bool("all", false, "Answered and canceled tasks too")
	return withJSON(cmd)
}

func (g *group) show() *cobra.Command {
	return withJSON(&cobra.Command{
		Use:   "show <task-id>",
		Short: "Show one task in full",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return g.one(cmd, "", func(c Client) (*pb.HumanTask, error) { return c.GetHumanTask(cmd.Context(), args[0]) })
		},
	})
}

func (g *group) answer() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "answer <task-id> <answer>",
		Short: "Answer a task and send the answer to the chat that asked",
		Long: "Answer a task. Give the words themselves, the number of one of its options with --option, or - to read " +
			"the answer from standard input. An agent chat may answer another chat's task only when it is sure what " +
			"the person wants, and says why with --confidence-reason; the chat that asked is told so.",
		Args: cobra.RangeArgs(1, 2),
		RunE: func(cmd *cobra.Command, args []string) error {
			option, _ := cmd.Flags().GetInt("option")
			if (len(args) == 2) == cmd.Flags().Changed("option") {
				return errors.New("give either an answer or --option <number>")
			}
			reason, _ := cmd.Flags().GetString("confidence-reason")
			return g.one(cmd, "Answered", func(c Client) (*pb.HumanTask, error) {
				answer, err := g.answerText(cmd, c, args, option)
				if err != nil {
					return nil, err
				}
				return c.AnswerHumanTask(cmd.Context(), &pb.AnswerHumanTaskRequest{Id: args[0], Answer: answer, ConfidenceReason: reason})
			})
		},
	}
	cmd.Flags().Int("option", 0, "Answer with this option of the task, counted from 1")
	cmd.Flags().String("confidence-reason", "", "For an agent that answers for the person: how it knows what they want")
	return withJSON(cmd)
}

func (g *group) answerText(cmd *cobra.Command, c Client, args []string, option int) (string, error) {
	if len(args) == 2 {
		if args[1] != "-" {
			return args[1], nil
		}
		text, err := io.ReadAll(cmd.InOrStdin())
		if err != nil {
			return "", fmt.Errorf("read the answer: %w", err)
		}
		return string(text), nil
	}
	task, err := c.GetHumanTask(cmd.Context(), args[0])
	if err != nil {
		return "", err
	}
	if option < 1 || option > len(task.GetOptions()) {
		return "", fmt.Errorf("the task has %d options; there is no option %d", len(task.GetOptions()), option)
	}
	return task.GetOptions()[option-1], nil
}

func (g *group) cancel() *cobra.Command {
	return withJSON(&cobra.Command{
		Use:   "cancel <task-id>",
		Short: "Close a task without an answer",
		Long:  "Close a task without an answer. The chat that asked is told, unless it closes the task itself. An agent chat may cancel only its own session's tasks.",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return g.one(cmd, "Canceled", func(c Client) (*pb.HumanTask, error) { return c.CancelHumanTask(cmd.Context(), args[0]) })
		},
	})
}

func (g *group) assign() *cobra.Command {
	return withJSON(&cobra.Command{
		Use:   "assign <task-id> [person]",
		Short: "Hand a task to another member of the organization",
		Long: "Hand a task to another member of the organization, by email address, name or user id. It then needs " +
			"them, and nobody else. Without a person it goes back to whoever started the chat. The organization has " +
			"to let members see each other's sessions. An agent chat may assign only its own session's tasks.",
		Args: cobra.RangeArgs(1, 2),
		RunE: func(cmd *cobra.Command, args []string) error {
			assignee := ""
			if len(args) == 2 {
				assignee = args[1]
			}
			return g.one(cmd, "Assigned", func(c Client) (*pb.HumanTask, error) { return c.AssignHumanTask(cmd.Context(), args[0], assignee) })
		},
	})
}

// assigneeName is who a task was handed to, and empty for the chat's starter.
func assigneeName(t *pb.HumanTask) string {
	if name := t.GetAssigneeName(); name != "" {
		return name
	}
	return t.GetAssigneeUserId()
}

// one runs a command about a single task and prints it: a line that says what
// was done, or without one the whole task.
func (g *group) one(cmd *cobra.Command, done string, do func(Client) (*pb.HumanTask, error)) error {
	c, err := g.newClient(cmd)
	if err != nil {
		return err
	}
	task, err := do(c)
	if err != nil {
		return err
	}
	if asJSON, _ := cmd.Flags().GetBool("json"); asJSON {
		return cliutil.EmitJSON(cmd, toJSON(task))
	}
	if done != "" {
		_, _ = fmt.Fprintf(cmd.OutOrStdout(), "%s: %s (%s)\n", done, task.GetTitle(), task.GetId())
		return nil
	}
	printTask(cmd.OutOrStdout(), task)
	return nil
}

func printTask(w io.Writer, t *pb.HumanTask) {
	line := func(name, value string) {
		if value != "" {
			_, _ = fmt.Fprintf(w, "%-10s %s\n", name+":", value)
		}
	}
	line("Task", t.GetId())
	line("Title", t.GetTitle())
	line("State", stateName(t))
	line("For", assigneeName(t))
	line("Session", t.GetSessionId())
	line("Chat", t.GetAgentSessionId())
	line("Asked", cliutil.Rfc3339OrEmpty(t.GetCreatedAt()))
	if body := t.GetBody(); body != "" {
		_, _ = fmt.Fprintf(w, "\n%s\n", body)
	}
	for i, option := range t.GetOptions() {
		if i == 0 {
			_, _ = fmt.Fprintln(w)
		}
		_, _ = fmt.Fprintf(w, "%d. %s\n", i+1, option)
	}
	if answer := t.GetAnswer(); answer != "" {
		_, _ = fmt.Fprintf(w, "\nAnswer: %s\n", answer)
		line("By agent", t.GetAnsweredByAgentSessionId())
		line("Because", t.GetConfidenceReason())
		delivery := deliveryName(t)
		if reason := t.GetDeliveryReason(); reason != "" {
			delivery += ": " + reason
		}
		line("Delivery", delivery)
	}
}
