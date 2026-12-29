package session

import (
	"context"
	"errors"
	"slices"
	"testing"

	bossanovav1 "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossd/internal/agent"
	"github.com/recurser/bossd/internal/domain"
)

type handoverStoreFake struct{ kept []domain.ChatHandover }

func (f *handoverStoreFake) Create(_ context.Context, h domain.ChatHandover) (domain.ChatHandover, error) {
	h.ID = int64(len(f.kept) + 1)
	f.kept = append(f.kept, h)
	return h, nil
}

func (f *handoverStoreFake) List(context.Context, string) ([]domain.ChatHandover, error) {
	return slices.Clone(f.kept), nil
}

func (f *handoverStoreFake) Delete(_ context.Context, id int64) error {
	f.kept = slices.DeleteFunc(f.kept, func(h domain.ChatHandover) bool { return h.ID == id })
	return nil
}

type brokenAgent struct{ *fakeAgentForLifecycle }

func (brokenAgent) BuildInteractiveCommand(context.Context, *bossanovav1.BuildInteractiveCommandRequest) (*bossanovav1.BuildInteractiveCommandResponse, error) {
	return nil, errors.New("codex is not installed")
}

// newContinueHarness is a chat on Claude with Codex set up beside it.
func newContinueHarness(t *testing.T) (*startTmuxChatHarness, *domain.AgentChat, *handoverStoreFake) {
	t.Helper()
	h := newSwitchHarness(t)
	h.lc.SetAgents(agent.NewClients(map[string]agent.RunnerClient{"claude": h.agentFake, "codex": h.agentFake}))
	h.lc.accountSwitchTranscripts = stubTranscriptProbe{exists: true}
	store := &handoverStoreFake{}
	h.lc.SetChatHandovers(store)
	chat := h.chats.chatsBySession["sess-1"][0]
	chat.ID, chat.AgentName, chat.Model = "row-1", "claude", "opus"
	return h, chat, store
}

func continueWith(name string) ContinueChatParams {
	return ContinueChatParams{
		SessionID: "sess-1", AgentSessionID: "agent-1", AgentName: name, AccountID: "acct-" + name,
		Brief: func(context.Context) (string, []domain.HandoverFact) {
			return "You are taking over", []domain.HandoverFact{{Name: "Changes", Text: "8 files"}}
		},
	}
}

func TestContinueChat_SameChatOnAnotherAgentAndBack_Chat_AC560401(t *testing.T) {
	h, chat, store := newContinueHarness(t)
	if err := h.lc.ContinueChat(t.Context(), continueWith("codex")); err != nil {
		t.Fatal(err)
	}
	if h.findCall("kill-session") == nil {
		t.Error("the first agent was not stopped")
	}
	if chat.AgentSessionID != "agent-1" || chat.AgentName != "codex" || chat.Model != "" || *chat.AccountID != "acct-codex" {
		t.Errorf("chat = %+v; want the same chat on codex", chat)
	}
	if len(store.kept) != 1 || store.kept[0].FromAgentName != "claude" || store.kept[0].FromModel != "opus" || len(store.kept[0].Facts) != 1 {
		t.Fatalf("handovers = %+v", store.kept)
	}
	if h.agentFake.LastBuildInteractiveCommand.GetResume() {
		t.Error("codex was told to open a conversation it never had")
	}

	if err := h.lc.ContinueChat(t.Context(), continueWith("claude")); err != nil {
		t.Fatal(err)
	}
	if chat.AgentName != "claude" || chat.Model != "opus" || !h.agentFake.LastBuildInteractiveCommand.GetResume() {
		t.Errorf("chat = %+v; want claude back in its own conversation", chat)
	}
}

func TestContinueChat_GivesTheChatBackWhenTheAgentCannotStart_Chat_AC560402(t *testing.T) {
	h, chat, store := newContinueHarness(t)
	h.lc.SetAgents(agent.NewClients(map[string]agent.RunnerClient{"claude": h.agentFake, "codex": brokenAgent{h.agentFake}}))
	if err := h.lc.ContinueChat(t.Context(), continueWith("codex")); err == nil {
		t.Fatal("want an error")
	}
	if chat.AgentName != "claude" || chat.Model != "opus" || len(store.kept) != 0 {
		t.Errorf("chat = %+v, handovers = %+v; want the chat as it was", chat, store.kept)
	}
}

func TestContinueChat_AsksBeforeStoppingWork_Chat_AC560403(t *testing.T) {
	h, chat, _ := newContinueHarness(t)
	h.lc.accountSwitchWorking = stubChatWorking{working: true}
	if err := h.lc.ContinueChat(t.Context(), continueWith("codex")); !errors.Is(err, ErrChatMidTurn) || chat.AgentName != "claude" {
		t.Fatalf("err = %v, chat on %s; want a refusal", err, chat.AgentName)
	}
	p := continueWith("codex")
	p.Force = true
	if err := h.lc.ContinueChat(t.Context(), p); err != nil || chat.AgentName != "codex" {
		t.Errorf("err = %v, chat on %s; want codex", err, chat.AgentName)
	}
}
