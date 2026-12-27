package domain_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/recurser/bossd/internal/domain"
)

func humanTaskCaller(chat, session string) *domain.CallerPrincipal {
	return &domain.CallerPrincipal{Kind: domain.CallerAgentChat, AgentSessionID: chat, SessionID: session}
}

func TestAnswerHumanTask_WhoMayAnswer(t *testing.T) {
	task := domain.HumanTask{ID: "t1", AgentSessionID: "asker", SessionID: "s1", Title: "Which plan?"}
	for name, caller := range map[string]*domain.CallerPrincipal{"cloud": nil, "operator": {Kind: domain.CallerOperator}} {
		c, err := domain.AnswerHumanTask(caller, task, " Pro ", "")
		if err != nil || c.AnsweredBy != "" || !strings.Contains(c.Message(task), "from a person:\n\nPro") {
			t.Errorf("%s: close = %+v, %v; want a person's answer", name, c, err)
		}
	}
	if _, err := domain.AnswerHumanTask(humanTaskCaller("asker", "s1"), task, "Pro", "sure"); !errors.Is(err, domain.ErrHumanTaskAuthority) {
		t.Errorf("own task: err = %v, want a refusal", err)
	}
	if _, err := domain.AnswerHumanTask(humanTaskCaller("other", "s2"), task, "Pro", " "); !errors.Is(err, domain.ErrHumanTaskAuthority) {
		t.Errorf("no reason: err = %v, want a refusal", err)
	}
	c, err := domain.AnswerHumanTask(humanTaskCaller("other", "s2"), task, "Pro", "They said so today")
	if err != nil || c.AnsweredBy != "other" {
		t.Fatalf("sure agent: close = %+v, %v", c, err)
	}
	if msg := c.Message(task); !strings.Contains(msg, "from agent chat other") || !strings.Contains(msg, "They said so today") {
		t.Errorf("message = %q; the chat must know an agent answered, and why", msg)
	}
}

func TestCancelHumanTask_WhoMayCancel(t *testing.T) {
	task := domain.HumanTask{ID: "t1", AgentSessionID: "asker", SessionID: "s1", Title: "Which plan?"}
	if c, err := domain.CancelHumanTask(humanTaskCaller("asker", "s1"), task); err != nil || c.Message != nil {
		t.Errorf("own task: %+v, %v; want it canceled without telling the chat", c, err)
	}
	if c, err := domain.CancelHumanTask(humanTaskCaller("sibling", "s1"), task); err != nil || c.Message == nil {
		t.Errorf("same session: %+v, %v; want it canceled and the chat told", c, err)
	}
	if _, err := domain.CancelHumanTask(humanTaskCaller("other", "s2"), task); !errors.Is(err, domain.ErrHumanTaskAuthority) {
		t.Errorf("another session: err = %v, want a refusal", err)
	}
	if c, err := domain.CancelHumanTask(nil, task); err != nil || c.Message == nil {
		t.Errorf("person: %+v, %v; want it canceled and the chat told", c, err)
	}
}

func TestCreateHumanTaskParams_Normalized(t *testing.T) {
	p, err := domain.CreateHumanTaskParams{Title: " Which\n plan? ", Options: []string{" Pro ", ""}}.Normalized()
	if err != nil || p.Title != "Which plan?" || len(p.Options) != 1 || p.Options[0] != "Pro" {
		t.Fatalf("normalized = %+v, %v", p, err)
	}
	for name, bad := range map[string]domain.CreateHumanTaskParams{
		"no title":         {Title: " "},
		"long title":       {Title: strings.Repeat("é", 201)},
		"long body":        {Title: "a", Body: strings.Repeat("b", 2001)},
		"too many options": {Title: "a", Options: strings.Split("1,2,3,4,5,6,7,8,9", ",")},
		"long option":      {Title: "a", Options: []string{strings.Repeat("o", 121)}},
	} {
		if _, err := bad.Normalized(); !errors.Is(err, domain.ErrHumanTaskInvalid) {
			t.Errorf("%s: err = %v, want ErrHumanTaskInvalid", name, err)
		}
	}
}
