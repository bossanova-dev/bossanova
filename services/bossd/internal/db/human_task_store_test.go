package db

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/recurser/bossd/internal/domain"
)

func (f heldReplyFixture) ask(t *testing.T, tasks *SQLiteHumanTaskStore, chat, title string) domain.HumanTask {
	t.Helper()
	task, _, err := tasks.Create(t.Context(), domain.CreateHumanTaskParams{AgentSessionID: chat, Title: title})
	if err != nil {
		t.Fatalf("create %q: %v", title, err)
	}
	return task
}

func answerWith(id, answer string) domain.HumanTaskClose {
	return domain.HumanTaskClose{ID: id, State: domain.HumanTaskAnswered, Answer: answer, Message: func(t domain.HumanTask) string { return t.Title + " " + answer }}
}

func TestHumanTaskStore_AnswerReachesTheChatOnce(t *testing.T) {
	f := newHeldReplyFixture(t)
	tasks := NewHumanTaskStore(f.db)
	task := f.ask(t, tasks, "chat-a", "Which plan?")
	if task.State != domain.HumanTaskOpen || task.SessionID != f.session || task.RepoID == "" || task.CreatedAt.IsZero() {
		t.Fatalf("task = %+v; want it open, with where it came from", task)
	}

	answered, err := tasks.MarkClosed(t.Context(), answerWith(task.ID, "Pro"))
	if err != nil || answered.State != domain.HumanTaskAnswered || answered.Answer != "Pro" || answered.Delivery != domain.HeldReplyWaiting {
		t.Fatalf("answered = %+v, %v; want it waiting for the agent", answered, err)
	}
	if got := f.messages(t, "chat-a"); !slices.Equal(got, []string{"waiting:Which plan? Pro"}) {
		t.Fatalf("held replies = %v", got)
	}
	if _, err := tasks.MarkClosed(t.Context(), answerWith(task.ID, "Free")); !errors.Is(err, domain.ErrHumanTaskClosed) {
		t.Fatalf("second answer: err = %v, want ErrHumanTaskClosed", err)
	}
	if got := f.messages(t, "chat-a"); len(got) != 1 {
		t.Fatalf("held replies = %v; the refused answer must not reach the chat", got)
	}

	held, err := f.store.ListByAgentSessionID(t.Context(), "chat-a")
	if err != nil {
		t.Fatal(err)
	}
	if err := f.store.Delete(t.Context(), held[0].ID); err != nil {
		t.Fatalf("deliver: %v", err)
	}
	if got, err := tasks.Get(t.Context(), task.ID); err != nil || got.Delivery != domain.HumanTaskDelivered {
		t.Fatalf("task = %+v, %v; want it delivered", got, err)
	}
	if open, err := tasks.List(t.Context(), f.session, false); err != nil || len(open) != 0 {
		t.Fatalf("open = %+v, %v; want none", open, err)
	}
}

func TestHumanTaskStore_RefusesAnotherChatsTask(t *testing.T) {
	f := newHeldReplyFixture(t)
	tasks := NewHumanTaskStore(f.db)
	c := answerWith(f.ask(t, tasks, "chat-a", "Which plan?").ID, "Pro")
	c.AgentSessionID = "chat-b"
	if _, err := tasks.MarkClosed(t.Context(), c); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("err = %v, want ErrNotFound", err)
	}
}

func TestHumanTaskStore_RepeatedKeyAndOpenLimit(t *testing.T) {
	f := newHeldReplyFixture(t)
	tasks := NewHumanTaskStore(f.db)
	p := domain.CreateHumanTaskParams{AgentSessionID: "chat-a", Title: "Key?", IdempotencyKey: "k"}
	first, isNew, err := tasks.Create(t.Context(), p)
	if err != nil || !isNew {
		t.Fatalf("first = %v, %v", isNew, err)
	}
	if again, isNew, err := tasks.Create(t.Context(), p); err != nil || isNew || again.ID != first.ID {
		t.Fatalf("again = %+v, %v, %v; want the first task", again, isNew, err)
	}
	for range domain.MaxOpenHumanTasks - 1 {
		f.ask(t, tasks, "chat-a", "More")
	}
	if _, _, err := tasks.Create(t.Context(), domain.CreateHumanTaskParams{AgentSessionID: "chat-a", Title: "Too many"}); !errors.Is(err, domain.ErrTooManyHumanTasks) {
		t.Fatalf("err = %v, want ErrTooManyHumanTasks", err)
	}
	f.ask(t, tasks, "chat-b", "Another chat has its own limit")
	if _, _, err := tasks.Create(t.Context(), domain.CreateHumanTaskParams{AgentSessionID: "no-such-chat", Title: "Gone"}); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("err = %v, want ErrNotFound", err)
	}
}

// TestHumanTaskStore_FollowsItsChat keeps a task with the chat that replaced its
// own, as its held replies are.
func TestHumanTaskStore_FollowsItsChat(t *testing.T) {
	f := newHeldReplyFixture(t)
	tasks := NewHumanTaskStore(f.db)
	task := f.ask(t, tasks, "chat-a", "Which plan?")
	replaced := "chat-a"
	if _, err := f.chats.Create(t.Context(), CreateAgentChatParams{SessionID: f.session, AgentSessionID: "chat-a2", ReplacesAgentSessionID: replaced}); err != nil {
		t.Fatalf("replace chat: %v", err)
	}
	if got, err := tasks.Get(t.Context(), task.ID); err != nil || got.AgentSessionID != "chat-a2" {
		t.Fatalf("task = %+v, %v; want it on chat-a2", got, err)
	}
}

func TestHumanTaskStore_OptionsSurvive(t *testing.T) {
	f := newHeldReplyFixture(t)
	options := []string{"Yes", "No, \"later\""}
	task, _, err := NewHumanTaskStore(f.db).Create(t.Context(), domain.CreateHumanTaskParams{AgentSessionID: "chat-a", Title: "Ship?", Body: strings.Repeat("b", 2000), Options: options})
	if err != nil || !slices.Equal(task.Options, options) || len(task.Body) != 2000 {
		t.Fatalf("task = %+v, %v", task, err)
	}
}
