package server

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"

	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/models"
	"github.com/recurser/bossd/internal/agent"
	"github.com/recurser/bossd/internal/domain"
	"github.com/recurser/bossd/internal/session"
	"github.com/recurser/bossd/internal/status"
)

type handoversFake []domain.ChatHandover

func (f handoversFake) List(context.Context, string) ([]domain.ChatHandover, error) { return f, nil }

type limitWaitsFake struct{ kept []domain.ChatLimitWait }

func (f *limitWaitsFake) Upsert(_ context.Context, w domain.ChatLimitWait) error {
	f.kept = append(f.kept, w)
	return nil
}

func (f *limitWaitsFake) List(context.Context) ([]domain.ChatLimitWait, error) {
	return slices.Clone(f.kept), nil
}

func (f *limitWaitsFake) Delete(_ context.Context, id string) error {
	f.kept = slices.DeleteFunc(f.kept, func(w domain.ChatLimitWait) bool { return w.AgentSessionID == id })
	return nil
}

type accountsFake struct {
	agentAccountStore
	accounts []*domain.AgentAccount
}

func (f accountsFake) List(context.Context) ([]*domain.AgentAccount, error) { return f.accounts, nil }

type tasksFake struct {
	humanTaskStore
	tasks []domain.HumanTask
}

func (f tasksFake) List(context.Context, string, bool) ([]domain.HumanTask, error) {
	return f.tasks, nil
}

type changedFilesFake struct{ changed, uncommitted []string }

func (f changedFilesFake) ChangedFiles(context.Context, string, string, string) (changed, uncommitted []string, err error) {
	return f.changed, f.uncommitted, nil
}

func said(role, text string, at time.Time) *pb.ChatMessage {
	return &pb.ChatMessage{Role: role, Kind: "text", Text: text, Timestamp: at.UTC().Format(time.RFC3339)}
}

func ran(command string, isError bool, at time.Time) *pb.ChatMessage {
	return &pb.ChatMessage{Role: "assistant", Kind: "tool", Timestamp: at.UTC().Format(time.RFC3339), Step: &pb.ChatStep{Verb: "Ran", Object: command, IsError: isError}}
}

func usedAccount(provider string, used float64, resets time.Time) *domain.AgentAccount {
	now := time.Now()
	return &domain.AgentAccount{
		Provider: domain.AgentAccountProvider(provider), Status: domain.AgentAccountStatusActive, Health: domain.AgentAccountHealthOK,
		Usage: &domain.UsageSnapshot{Util7d: used, Reset7d: &resets, FetchedAt: &now},
	}
}

// newContinueServer is a chat that Claude began, Codex took over and Claude has
// again, with Claude's two accounts used up.
func newContinueServer(t *testing.T) (*Server, time.Time) {
	t.Helper()
	start := time.Now().Add(-time.Hour).Truncate(time.Second)
	toCodex, toClaude := start.Add(10*time.Minute), start.Add(20*time.Minute)
	resets := time.Now().Add(2 * time.Hour).Truncate(time.Second)
	claude := &transcriptAgentClient{resp: &pb.ReadTranscriptResponse{Exists: true, Messages: []*pb.ChatMessage{
		said("user", "Build the cart", start), said("assistant", "The cart adds up", start.Add(time.Minute)),
		said("user", "<pasted_content id=\"7c9e\">\n"+handoverOpening+"Codex. Carry on\n</pasted_content id=\"7c9e\">", toClaude.Add(time.Second)), ran("go test ./cart", true, toClaude.Add(time.Minute)),
		said("assistant", "One test fails", toClaude.Add(2*time.Minute)),
	}}}
	codex := &transcriptAgentClient{resp: &pb.ReadTranscriptResponse{Exists: true, Messages: []*pb.ChatMessage{
		said("user", "You are running inside a chat.\n\n"+handoverOpening+"Claude. Carry on", toCodex.Add(time.Second)), said("assistant", "The coupon works", toCodex.Add(time.Minute)),
	}}}
	idle := &transcriptAgentClient{}
	tracker := status.NewTracker()
	tracker.UpdateLimited("agent-1", resets, time.Now())
	ticket := "ACM-207"
	s := &Server{
		agentChats: &chatStoreFake{chat: &domain.AgentChat{ID: "row-1", AgentSessionID: "agent-1", SessionID: "s1", AgentName: "claude", Role: domain.AgentChatRoleBuild}},
		sessions: &sessionStoreFake{sess: &models.Session{
			ID: "s1", Title: "Coupons", TrackerID: &ticket, WorktreePath: t.TempDir(), BranchName: "coupons", BaseBranch: "main", Plan: "Add coupons",
		}},
		agentClients: agent.NewClients(map[string]agent.RunnerClient{"claude": claude, "codex": codex, "grok": idle, "opencode": idle}),
		chatStatus:   tracker,
		accounts: accountsFake{accounts: []*domain.AgentAccount{
			usedAccount("claude", 1, resets), usedAccount("claude", 1, resets.Add(time.Hour)),
			usedAccount("codex", 0.38, resets), usedAccount("codex", 1, resets), usedAccount("grok", 0.95, resets),
		}},
		humanTasks: tasksFake{tasks: []domain.HumanTask{
			{Title: "Which code wins?", Answer: "The older one", State: domain.HumanTaskAnswered},
			{Title: "Which is kept?", Answer: "Keep the code that saves the shopper more", State: domain.HumanTaskAnswered},
			{Title: "Open", State: domain.HumanTaskOpen},
		}},
	}
	s.SetChatHandovers(handoversFake{
		{ID: 1, FromAgentName: "claude", ToAgentName: "codex", CreatedAt: toCodex, Facts: []domain.HandoverFact{{Name: "Changes", Text: "8 files"}}},
		{ID: 2, FromAgentName: "codex", ToAgentName: "claude", CreatedAt: toClaude, IsAutomatic: true},
	}, changedFilesFake{changed: []string{"cart.go", "coupon.go"}, uncommitted: []string{"coupon.go"}}, &limitWaitsFake{})
	return s, resets
}

func TestGetChatTranscript_JoinsEveryAgentsPart_Chat_AC560406(t *testing.T) {
	s, resets := newContinueServer(t)
	resp, err := s.GetChatTranscript(t.Context(), connect.NewRequest(&pb.GetChatTranscriptRequest{AgentSessionId: "agent-1", MaxMessages: 50, ShouldIncludeActivity: true}))
	if err != nil {
		t.Fatal(err)
	}
	var texts []string
	for _, m := range resp.Msg.GetMessages() {
		texts = append(texts, m.GetText())
	}
	want := []string{"Build the cart", "The cart adds up", "Codex took over from Claude", "The coupon works", "Claude took over from Codex", "", "One test fails"}
	if !slices.Equal(texts, want) {
		t.Fatalf("messages = %q; want %q", texts, want)
	}
	card := resp.Msg.GetMessages()[2].GetEvent().GetHandover()
	if card.GetToAgentName() != "codex" || len(card.GetFacts()) != 1 || card.GetFacts()[0].GetText() != "8 files" {
		t.Errorf("card = %v", card)
	}

	// The one with the most left first, the one nothing is known of last.
	var names []string
	for _, o := range resp.Msg.GetAgentOptions() {
		names = append(names, o.GetAgentName())
	}
	if !slices.Equal(names, []string{"codex", "grok", "opencode"}) {
		t.Errorf("options = %q", names)
	}
	if limit := resp.Msg.GetAgentLimit(); limit.GetUsedUpAccountCount() != 2 || !limit.GetResetsAt().AsTime().Equal(resets) {
		t.Errorf("limit = %v; want two accounts until %v", limit, resets)
	}
}

// Each agent folds its own part, so what the daemon knows of the whole chat has
// to reach them: that the person wrote in it, and that agents did.
func TestGetChatTranscript_FoldsAcrossAHandover_Chat_AC572302(t *testing.T) {
	s, _ := newContinueServer(t)
	claude, _ := s.agentClients.Lookup("claude")
	codex, _ := s.agentClients.Lookup("codex")
	codex.(*transcriptAgentClient).resp.HasAgentTurns, codex.(*transcriptAgentClient).resp.HasPersonTurns = true, true
	resp, err := s.GetChatTranscript(t.Context(), connect.NewRequest(&pb.GetChatTranscriptRequest{
		AgentSessionId: "agent-1", MaxMessages: 1, ShouldIncludeActivity: true, ShouldFoldAgentTurns: true,
	}))
	if err != nil {
		t.Fatal(err)
	}
	if !resp.Msg.GetHasAgentTurns() {
		t.Error("the answer does not say that agents wrote before the handover")
	}
	if last := claude.(*transcriptAgentClient).lastReq; !last.GetHasPersonTurns() {
		t.Errorf("the new agent was asked %v, want it told that the person wrote", last)
	}
}

func TestGetChatTranscript_OpensAnEarlierAgentsStretchToItsLimit_Chat_AC572302(t *testing.T) {
	s, _ := newContinueServer(t)
	claude, _ := s.agentClients.Lookup("claude")
	claude.(*transcriptAgentClient).resp = &pb.ReadTranscriptResponse{Exists: true}
	resp, err := s.GetChatTranscript(t.Context(), connect.NewRequest(&pb.GetChatTranscriptRequest{
		AgentSessionId: "agent-1", MaxMessages: 1, ShouldIncludeActivity: true, AgentTurnsId: "t1",
	}))
	if err != nil {
		t.Fatal(err)
	}
	if got := resp.Msg.GetMessages(); len(got) != 1 || got[0].GetText() != "The coupon works" {
		t.Errorf("messages = %v, want the newest of Codex's", got)
	}
}

func TestBriefing_SaysWhereTheWorkStands_Chat_AC560407(t *testing.T) {
	s, _ := newContinueServer(t)
	text, facts := s.briefing(t.Context(), session.ContinueChatParams{SessionID: "s1", AgentSessionID: "agent-1"}, false)
	want := []domain.HandoverFact{
		{Name: "Ticket", Text: "ACM-207 and its plan"},
		{Name: "Changes", Text: "2 files, 1 not committed yet"},
		{Name: "Tests", Text: "Last run failed: go test"},
		{Name: "Decisions", Text: "“Keep the code that saves the shopper more” and 1 more"},
		{Name: "Chat", Text: "All 4 messages"},
	}
	if !slices.Equal(facts, want) {
		t.Errorf("facts = %+v", facts)
	}
	for _, part := range []string{handoverOpening + "Claude", "Add coupons", "- coupon.go (not committed)", "`go test ./cart`", "Which code wins?", "**Claude:** The cart adds up", "**Codex:** The coupon works"} {
		if !strings.Contains(text, part) {
			t.Errorf("the briefing does not say %q:\n%s", part, text)
		}
	}
}

// A run nobody watches goes on by itself; a chat a person uses is only offered it.
func TestContinueAtLimit_LeavesAPersonsChatAlone_Chat_AC560408(t *testing.T) {
	s, _ := newContinueServer(t)
	if s.ContinueAtLimit(t.Context(), "s1", "agent-1") {
		t.Error("a chat a person uses was handed over")
	}
	options, _ := s.agentsFor(t.Context(), &domain.AgentChat{AgentName: "claude"})
	if best := mostSpare(options); best.GetAgentName() != "codex" {
		t.Errorf("takes over = %q; want codex", best.GetAgentName())
	}
	if best := mostSpare(options[1:]); best != nil {
		t.Errorf("takes over = %q; want nobody with so little left", best.GetAgentName())
	}
}

func TestGoOnAfterLimits_StartsAWaitingChatOnce_Chat_AC560411(t *testing.T) {
	s, resets := newContinueServer(t)
	var started []string
	s.goOnAfterLimit = func(_ context.Context, w domain.ChatLimitWait) error {
		started = append(started, w.AgentSessionID)
		return nil
	}
	wait := func() {
		t.Helper()
		if _, err := s.continueChatOnRequest(t.Context(), &pb.SwitchSessionAgentAccountRequest{SessionId: "s1", ContinueWithAgent: "claude"}, "agent-1"); err != nil {
			t.Fatal(err)
		}
	}
	wait()
	resp, err := s.GetChatTranscript(t.Context(), connect.NewRequest(&pb.GetChatTranscriptRequest{AgentSessionId: "agent-1"}))
	if err != nil || !resp.Msg.GetAgentLimit().GetIsWaiting() {
		t.Errorf("limit = %v, %v; want it to say that the chat waits", resp.Msg.GetAgentLimit(), err)
	}
	if n := s.GoOnAfterLimits(t.Context(), resets); n != 0 {
		t.Errorf("%d went on before the limit had ended", n)
	}
	over := resets.Add(2 * time.Minute)
	if n := s.GoOnAfterLimits(t.Context(), over); n != 1 || s.GoOnAfterLimits(t.Context(), over) != 0 || !slices.Equal(started, []string{"agent-1"}) {
		t.Errorf("started %q; want the chat once", started)
	}

	// Somebody has written in the meantime.
	wait()
	s.chatStatus.Update("agent-1", pb.ChatStatus_CHAT_STATUS_WORKING, time.Now())
	if n := s.GoOnAfterLimits(t.Context(), over); n != 0 {
		t.Error("a chat that had gone on already was started again")
	}
}
