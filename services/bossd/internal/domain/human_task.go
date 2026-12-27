package domain

import (
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"
)

// HumanTaskState says whether a human task still waits for an answer.
type HumanTaskState string

const (
	HumanTaskOpen     HumanTaskState = "open"
	HumanTaskAnswered HumanTaskState = "answered"
	HumanTaskCanceled HumanTaskState = "canceled"
)

// The limits keep a session's open tasks small: they travel with the session on
// every update it sends.
const (
	maxHumanTaskTitle  = 200
	maxHumanTaskBody   = 2000
	maxHumanTaskOption = 120
	maxHumanTaskAnswer = 8000
	maxHumanTaskReason = 500
	// MaxHumanTaskOptions is how many answers a task may offer.
	MaxHumanTaskOptions = 8
	// MaxOpenHumanTasks is how many open tasks one chat may have.
	MaxOpenHumanTasks = 10
)

var (
	// ErrHumanTaskInvalid marks a request that breaks a rule its caller can fix.
	ErrHumanTaskInvalid = errors.New("invalid human task")
	// ErrHumanTaskClosed refuses to answer or cancel a task twice.
	ErrHumanTaskClosed = errors.New("this task is already answered or canceled")
	// ErrTooManyHumanTasks refuses one more open task for a chat.
	ErrTooManyHumanTasks = fmt.Errorf("this chat already has %d open tasks; cancel the ones that no longer matter first", MaxOpenHumanTasks)
)

// HumanTask is one request from an agent chat to a person.
type HumanTask struct {
	ID             string
	RepoID         string
	SessionID      string
	AgentSessionID string
	Title          string
	Body           string
	Options        []string
	State          HumanTaskState
	CreatedAt      time.Time
	// Assignee is the member it was handed to; zero while it waits for the
	// machine's owner.
	Assignee TeamMember

	Answer   string
	ClosedAt *time.Time
	// AnsweredBy is the agent chat that answered; empty when a person did.
	AnsweredBy       string
	ConfidenceReason string
	// Delivery is the state of the held reply that carries the answer, and
	// HumanTaskDelivered once the agent has it.
	Delivery       HeldReplyState
	DeliveryReason string
}

// CheckOpen refuses a task that is closed, or one that is not chatID's where that
// is set.
func (t HumanTask) CheckOpen(chatID string) error {
	if chatID != "" && chatID != t.AgentSessionID {
		return fmt.Errorf("human task of another chat: %w", ErrNotFound)
	}
	if t.State != HumanTaskOpen {
		return ErrHumanTaskClosed
	}
	return nil
}

// HumanTaskDelivered is HumanTask.Delivery once the agent has the answer. A held
// reply has no such state: its row is gone by then.
const HumanTaskDelivered HeldReplyState = "delivered"

// CreateHumanTaskParams is what a chat asks for.
type CreateHumanTaskParams struct {
	AgentSessionID string
	Title          string
	Body           string
	Options        []string
	IdempotencyKey string
	Assignee       TeamMember
}

// Normalized trims p and folds its one-line fields, or says which rule it breaks.
func (p CreateHumanTaskParams) Normalized() (CreateHumanTaskParams, error) {
	p.Title = oneLine(p.Title)
	p.Body = strings.TrimSpace(p.Body)
	p.IdempotencyKey = strings.TrimSpace(p.IdempotencyKey)
	options := make([]string, 0, len(p.Options))
	for _, option := range p.Options {
		if option = oneLine(option); option != "" {
			options = append(options, option)
		}
	}
	p.Options = options
	if p.Title == "" {
		return p, fmt.Errorf("%w: a title is required", ErrHumanTaskInvalid)
	}
	if len(options) > MaxHumanTaskOptions {
		return p, fmt.Errorf("%w: at most %d options", ErrHumanTaskInvalid, MaxHumanTaskOptions)
	}
	if err := errors.Join(withinRunes("title", p.Title, maxHumanTaskTitle), withinRunes("body", p.Body, maxHumanTaskBody), withinRunes("idempotency key", p.IdempotencyKey, maxHumanTaskTitle)); err != nil {
		return p, err
	}
	for _, option := range options {
		if err := withinRunes("option", option, maxHumanTaskOption); err != nil {
			return p, err
		}
	}
	return p, nil
}

// HumanTaskClose ends an open task: with an answer, or without one.
type HumanTaskClose struct {
	ID    string
	State HumanTaskState
	// AgentSessionID, when set, must be the chat the task belongs to.
	AgentSessionID string
	Answer         string
	// AnsweredBy and ConfidenceReason are set when an agent chat answers.
	AnsweredBy       string
	ConfidenceReason string
	// Message is what the chat is told, and empty when it need not be.
	Message func(HumanTask) string
	// IsFromCloud says the request came through bosso.
	IsFromCloud bool
}

// Normalized trims c and checks an answer has words.
func (c HumanTaskClose) Normalized() (HumanTaskClose, error) {
	c.Answer, c.ConfidenceReason = strings.TrimSpace(c.Answer), oneLine(c.ConfidenceReason)
	if c.State == HumanTaskAnswered && c.Answer == "" {
		return c, fmt.Errorf("%w: an answer is required", ErrHumanTaskInvalid)
	}
	return c, errors.Join(withinRunes("answer", c.Answer, maxHumanTaskAnswer), withinRunes("confidence reason", c.ConfidenceReason, maxHumanTaskReason))
}

func withinRunes(what, text string, limit int) error {
	if n := utf8.RuneCountInString(text); n > limit {
		return fmt.Errorf("%w: the %s is %d characters; at most %d", ErrHumanTaskInvalid, what, n, limit)
	}
	return nil
}

func oneLine(text string) string { return strings.Join(strings.Fields(text), " ") }

// ErrHumanTaskAuthority refuses what an agent chat may not do to a task.
var ErrHumanTaskAuthority = errors.New("human task refused")

// AnswerHumanTask is the close that answers a task for caller. A person's answer
// carries no confidence reason. An agent answers for the person only when it is
// sure and says why: one that runs in a chat must, and never answers its own
// chat's task.
func AnswerHumanTask(caller *CallerPrincipal, task HumanTask, answer, confidenceReason string) (HumanTaskClose, error) {
	c := HumanTaskClose{ID: task.ID, State: HumanTaskAnswered, Answer: answer, ConfidenceReason: confidenceReason}
	from := "an agent"
	if caller != nil && caller.Kind == CallerAgentChat {
		if caller.AgentSessionID == task.AgentSessionID {
			return c, fmt.Errorf("%w: a chat cannot answer its own task; cancel it if you no longer need a person", ErrHumanTaskAuthority)
		}
		if oneLine(confidenceReason) == "" {
			return c, fmt.Errorf("%w: answer for the person only when you are sure of what they want, and say why in the confidence reason; otherwise leave the task for them", ErrHumanTaskAuthority)
		}
		c.AnsweredBy, from = caller.AgentSessionID, "agent chat "+caller.AgentSessionID
	}
	c.Message = func(t HumanTask) string {
		if reason := oneLine(confidenceReason); reason != "" {
			return fmt.Sprintf("Answer to your task %q (%s), from %s on the person's behalf:\n\n%s\n\nWhy it was sure: %s",
				t.Title, t.ID, from, strings.TrimSpace(answer), reason)
		}
		return fmt.Sprintf("Answer to your task %q (%s), from a person:\n\n%s", t.Title, t.ID, strings.TrimSpace(answer))
	}
	return c, nil
}

// CancelHumanTask is the close that ends a task without an answer. An agent chat
// may end only its own session's. The chat that asked is told unless it is the
// one ending it.
func CancelHumanTask(caller *CallerPrincipal, task HumanTask) (HumanTaskClose, error) {
	c := HumanTaskClose{ID: task.ID, State: HumanTaskCanceled}
	if caller != nil && caller.Kind == CallerAgentChat {
		if caller.SessionID != task.SessionID {
			return c, fmt.Errorf("%w: an agent chat may cancel only its own session's tasks", ErrHumanTaskAuthority)
		}
		if caller.AgentSessionID == task.AgentSessionID {
			return c, nil
		}
	}
	c.Message = func(t HumanTask) string {
		return fmt.Sprintf("Your task %q (%s) was dismissed without an answer. Do not ask it again unless something changed.", t.Title, t.ID)
	}
	return c, nil
}
