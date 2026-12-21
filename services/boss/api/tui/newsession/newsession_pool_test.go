package newsession

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/recurser/boss/internal/domain/rpc"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
)

func (s *stubClient) ListAgentAccounts(_ context.Context, provider string, _ bool) ([]*pb.AgentAccount, error) {
	s.accountsProvider = provider
	return s.accounts, s.accountsErr
}

func (s *stubClient) SupportsUpstreamPool(context.Context) (bool, error) {
	return s.poolSupport, s.poolSupportErr
}

// vendorAccounts returns one healthy third-party account per pool name.
func vendorAccounts(pools ...string) []*pb.AgentAccount {
	out := make([]*pb.AgentAccount, 0, len(pools))
	for _, name := range pools {
		out = append(out, &pb.AgentAccount{
			Id: "key-" + name, Provider: "claude", Status: "active", Health: "ok",
			UpstreamName: name, UpstreamBaseUrl: "https://" + name + ".example/anthropic",
		})
	}
	return out
}

func claudeClient(pools ...string) *stubClient {
	return &stubClient{
		repos:       oneRepo(),
		agents:      []rpc.AgentInfo{{Name: "claude", Version: "v1"}},
		accounts:    append(twoAccounts(), vendorAccounts(pools...)...),
		poolSupport: true,
		created:     &pb.Session{Id: "session-1"},
	}
}

// driveToPoolStep runs the wizard's own fetch commands for the pools, then
// feeds the agents and repos the way startup does.
func driveToPoolStep(t *testing.T, sc *stubClient) Model {
	t.Helper()
	m := NewModel(sc, context.Background())
	m = sendMsg(t, m, fetchPools(sc, context.Background())())
	m = sendMsg(t, m, agentsMsg{agents: sc.agents})
	return sendMsg(t, m, ReposMsg{Repos: sc.repos})
}

func enter(t *testing.T, m Model) Model { return sendSpecialKey(t, m, tea.KeyEnter) }
func down(t *testing.T, m Model) Model  { return sendSpecialKey(t, m, tea.KeyDown) }
func esc(t *testing.T, m Model) Model   { return sendSpecialKey(t, m, tea.KeyEscape) }

func createdRequest(t *testing.T, sc *stubClient, m Model) *pb.CreateSessionRequest {
	t.Helper()
	m.selectedType = sessionTypeQuickChat
	cmd := m.startCreating()
	if cmd == nil {
		t.Fatal("startCreating returned nil cmd")
	}
	cmd()
	if sc.createReq == nil {
		t.Fatal("CreateSession was not called")
	}
	return sc.createReq
}

func rowOrder(t *testing.T, view string, labels ...string) {
	t.Helper()
	last := -1
	for _, l := range labels {
		i := strings.Index(view, l)
		if i < 0 {
			t.Fatalf("view has no %q:\n%s", l, view)
		}
		if i < last {
			t.Fatalf("%q is out of order in:\n%s", l, view)
		}
		last = i
	}
}

func TestPoolStep_ShownForClaudeWithAVendorPool(t *testing.T) {
	sc := claudeClient("glm")
	m := driveToPoolStep(t, sc)

	if m.phase != newSessionPhasePoolSelect {
		t.Fatalf("phase = %d, want the main pool picker (%d)", m.phase, newSessionPhasePoolSelect)
	}
	if sc.accountsProvider != "claude" {
		t.Errorf("pools listed for provider %q, want claude", sc.accountsProvider)
	}
	view := m.View().Content
	for _, want := range []string{"Anthropic (rotating)", "glm", "pool this agent runs on"} {
		if !strings.Contains(view, want) {
			t.Errorf("main pool view missing %q:\n%s", want, view)
		}
	}
	if strings.Contains(view, "Same as main agent") {
		t.Errorf("main pool view offers the subagent choice:\n%s", view)
	}
}

func TestPoolStep_HiddenForOtherAgentsAndWithoutVendorPools(t *testing.T) {
	cases := map[string]func() *stubClient{
		"an agent with no Claude subagents": func() *stubClient {
			sc := claudeClient("glm")
			sc.agents = []rpc.AgentInfo{{Name: "gemini"}}
			return sc
		},
		"no vendor pool": func() *stubClient { return claudeClient() },
		"daemon cannot take a pool": func() *stubClient {
			sc := claudeClient("glm")
			sc.poolSupport = false
			return sc
		},
		"probe fails": func() *stubClient {
			sc := claudeClient("glm")
			sc.poolSupportErr = errors.New("probe failed")
			return sc
		},
		"account list fails": func() *stubClient {
			sc := claudeClient("glm")
			sc.accountsErr = errors.New("daemon busy")
			return sc
		},
	}
	for name, mk := range cases {
		t.Run(name, func(t *testing.T) {
			sc := mk()
			m := driveToPoolStep(t, sc)
			if m.phase != newSessionPhaseTypeSelect {
				t.Fatalf("phase = %d, want the type picker (%d)", m.phase, newSessionPhaseTypeSelect)
			}
			if strings.Contains(m.View().Content, "Same as main agent") {
				t.Errorf("subagent choice is on screen:\n%s", m.View().Content)
			}
			req := createdRequest(t, sc, m)
			if req.Pool != nil || req.SubagentPool != nil {
				t.Fatalf("request carries pool %v / subagent_pool %v, want neither", req.Pool, req.SubagentPool)
			}
		})
	}
}

func TestPoolStep_ExplicitAccountSkipsIt(t *testing.T) {
	sc := claudeClient("glm")
	m := NewModel(sc, context.Background())
	m.SetInitialAgentAccount("acct-work")
	m = sendMsg(t, m, fetchPools(sc, context.Background())())
	m = sendMsg(t, m, agentsMsg{agents: sc.agents})
	m = sendMsg(t, m, ReposMsg{Repos: sc.repos})

	if m.phase != newSessionPhaseTypeSelect {
		t.Fatalf("phase = %d, want the type picker", m.phase)
	}
	req := createdRequest(t, sc, m)
	if req.GetAccountId() != "acct-work" || req.Pool != nil || req.SubagentPool != nil {
		t.Fatalf("request = account %q pool %v subagent_pool %v, want the account alone", req.GetAccountId(), req.Pool, req.SubagentPool)
	}
}

func TestPoolStep_DefaultsSendNeitherField(t *testing.T) {
	sc := claudeClient("glm")
	m := driveToPoolStep(t, sc)

	m = enter(t, m) // Anthropic (rotating)
	if m.phase != newSessionPhaseSubagentPoolSelect {
		t.Fatalf("phase = %d, want the subagent picker", m.phase)
	}
	m = enter(t, m) // Same as main agent
	if m.phase != newSessionPhaseTypeSelect {
		t.Fatalf("phase = %d, want the type picker", m.phase)
	}
	req := createdRequest(t, sc, m)
	if req.Pool != nil || req.SubagentPool != nil {
		t.Fatalf("request carries pool %v / subagent_pool %v, want neither", req.Pool, req.SubagentPool)
	}
}

func TestPoolStep_MainPoolChoiceSendsPool(t *testing.T) {
	sc := claudeClient("glm", "deepseek")
	m := driveToPoolStep(t, sc)
	rowOrder(t, m.View().Content, "Anthropic (rotating)", "deepseek", "glm")

	m = down(t, m) // deepseek
	m = down(t, m) // glm
	m = enter(t, m)
	m = enter(t, m) // subagents: same as main
	req := createdRequest(t, sc, m)
	if req.GetPool() != "glm" {
		t.Errorf("pool = %q, want glm", req.GetPool())
	}
	if req.SubagentPool != nil {
		t.Errorf("subagent_pool = %q, want unset", req.GetSubagentPool())
	}
}

func TestPoolStep_SubagentOptionsHideTheMainPool(t *testing.T) {
	t.Run("main on Anthropic", func(t *testing.T) {
		m := driveToPoolStep(t, claudeClient("glm", "deepseek"))
		m = enter(t, m)
		view := m.View().Content
		rowOrder(t, view, "Same as main agent", "deepseek", "glm")
		if strings.Contains(view, "Anthropic") {
			t.Errorf("Anthropic is offered as a subagent pool while it is the main pool:\n%s", view)
		}
	})
	t.Run("main on a vendor pool", func(t *testing.T) {
		m := driveToPoolStep(t, claudeClient("glm", "deepseek"))
		m = down(t, m)
		m = down(t, m) // glm
		m = enter(t, m)
		view := m.View().Content
		rowOrder(t, view, "Same as main agent", "Anthropic", "deepseek")
		if strings.Contains(view, "glm") {
			t.Errorf("the main pool is offered to subagents:\n%s", view)
		}
	})
}

func TestPoolStep_SubagentChoiceSendsSubagentPool(t *testing.T) {
	t.Run("vendor subagents on an Anthropic main", func(t *testing.T) {
		sc := claudeClient("glm")
		m := driveToPoolStep(t, sc)
		m = enter(t, m)
		m = down(t, m) // glm
		m = enter(t, m)
		req := createdRequest(t, sc, m)
		if req.Pool != nil || req.GetSubagentPool() != "glm" {
			t.Fatalf("request = pool %v subagent_pool %q, want subagent_pool glm alone", req.Pool, req.GetSubagentPool())
		}
	})
	t.Run("Anthropic subagents on a vendor main", func(t *testing.T) {
		sc := claudeClient("glm")
		m := driveToPoolStep(t, sc)
		m = down(t, m) // glm
		m = enter(t, m)
		m = down(t, m) // Anthropic
		m = enter(t, m)
		req := createdRequest(t, sc, m)
		if req.GetPool() != "glm" || req.GetSubagentPool() != "anthropic" {
			t.Fatalf("request = pool %q subagent_pool %q, want glm and anthropic", req.GetPool(), req.GetSubagentPool())
		}
	})
}

func TestPoolStep_MainChangeDropsAStaleSubagentChoice(t *testing.T) {
	sc := claudeClient("glm")
	m := driveToPoolStep(t, sc)
	m = enter(t, m)
	m = down(t, m) // glm
	m = enter(t, m)
	m = esc(t, m) // type -> subagent
	m = esc(t, m) // subagent -> main
	if m.phase != newSessionPhasePoolSelect {
		t.Fatalf("phase = %d, want the main pool picker", m.phase)
	}
	m = down(t, m) // glm becomes the main pool
	m = enter(t, m)
	if strings.Contains(m.View().Content, "glm") {
		t.Fatalf("glm is offered to subagents while it is the main pool:\n%s", m.View().Content)
	}
	m = enter(t, m)
	req := createdRequest(t, sc, m)
	if req.GetPool() != "glm" || req.SubagentPool != nil {
		t.Fatalf("request = pool %q subagent_pool %v, want pool glm with no subagent pool", req.GetPool(), req.SubagentPool)
	}
}

func TestPoolStep_BackNavigation(t *testing.T) {
	sc := claudeClient("glm")
	sc.repos = twoRepos()
	m := NewModel(sc, context.Background())
	m = sendMsg(t, m, fetchPools(sc, context.Background())())
	m = sendMsg(t, m, agentsMsg{agents: sc.agents})
	m = sendMsg(t, m, ReposMsg{Repos: sc.repos})
	m = enter(t, m) // repo alpha
	if m.phase != newSessionPhasePoolSelect {
		t.Fatalf("phase = %d, want the main pool picker", m.phase)
	}
	m = enter(t, m)
	m = enter(t, m)
	if m.phase != newSessionPhaseTypeSelect {
		t.Fatalf("phase = %d, want the type picker", m.phase)
	}
	for _, want := range []newSessionPhase{newSessionPhaseSubagentPoolSelect, newSessionPhasePoolSelect, newSessionPhaseRepoSelect} {
		m = esc(t, m)
		if m.phase != want {
			t.Fatalf("phase after esc = %d, want %d", m.phase, want)
		}
	}
}

func TestPoolStep_ChoiceDoesNotSurviveSwitchingToAnotherAgent(t *testing.T) {
	sc := claudeClient("glm")
	sc.agents = []rpc.AgentInfo{{Name: "claude"}, {Name: "codex"}}
	m := driveToPoolStep(t, sc)
	if m.phase != newSessionPhaseAgentSelect {
		t.Fatalf("phase = %d, want the agent picker", m.phase)
	}
	m = enter(t, m) // claude (first row)
	m = down(t, m)  // glm
	m = enter(t, m)
	m = enter(t, m) // subagents: same
	m = esc(t, m)
	m = esc(t, m)
	m = esc(t, m) // back to the agent picker
	if m.phase != newSessionPhaseAgentSelect {
		t.Fatalf("phase = %d, want the agent picker", m.phase)
	}
	m = down(t, m) // codex
	m = enter(t, m)
	if m.phase != newSessionPhaseSubagentPoolSelect {
		t.Fatalf("phase = %d, want the subagent pool picker for codex", m.phase)
	}
	m = enter(t, m) // Anthropic (default)
	req := createdRequest(t, sc, m)
	if req.GetAgentName() != "codex" || req.Pool != nil || req.SubagentPool != nil {
		t.Fatalf("request = agent %q pool %v subagent_pool %v, want codex with neither", req.GetAgentName(), req.Pool, req.SubagentPool)
	}
}

func TestPoolStep_PoolsArrivingAfterTheTypePickerStillOfferTheStep(t *testing.T) {
	sc := claudeClient("glm")
	m := NewModel(sc, context.Background())
	m = sendMsg(t, m, agentsMsg{agents: sc.agents})
	m = sendMsg(t, m, ReposMsg{Repos: sc.repos})
	if m.phase != newSessionPhaseTypeSelect {
		t.Fatalf("phase = %d, want the type picker before pools load", m.phase)
	}
	m = sendMsg(t, m, fetchPools(sc, context.Background())())
	if m.phase != newSessionPhasePoolSelect {
		t.Fatalf("phase = %d, want the pool picker once pools load", m.phase)
	}
}

func TestPoolStep_ShowsKeyCountAndHealth(t *testing.T) {
	sc := claudeClient("glm")
	sc.accounts = append(sc.accounts, &pb.AgentAccount{
		Id: "key-glm-2", Provider: "claude", Status: "active", Health: "failed",
		UpstreamName: "glm", UpstreamBaseUrl: "https://glm.example/anthropic",
	})
	m := driveToPoolStep(t, sc)
	m = sendMsg(t, m, tea.WindowSizeMsg{Width: 120, Height: 40})
	view := m.View().Content
	for _, want := range []string{"KEYS", "READY", "HEALTH", "degraded"} {
		if !strings.Contains(view, want) {
			t.Errorf("pool view missing %q:\n%s", want, view)
		}
	}
	line := ""
	for _, l := range strings.Split(view, "\n") {
		if strings.Contains(l, "glm") {
			line = l
		}
	}
	if !slices.Contains(strings.Fields(ansi.Strip(line)), "2") || !slices.Contains(strings.Fields(ansi.Strip(line)), "1") {
		t.Errorf("glm row does not show 2 keys and 1 ready: %q", line)
	}
}

func TestPoolStep_ResizeKeepsTheSelection(t *testing.T) {
	m := driveToPoolStep(t, claudeClient("glm"))
	m = down(t, m)
	m = sendMsg(t, m, tea.WindowSizeMsg{Width: 40, Height: 20})
	m = sendMsg(t, m, tea.WindowSizeMsg{Width: 120, Height: 40})
	if got := m.poolTable.Cursor(); got != 1 {
		t.Fatalf("cursor after resize = %d, want 1", got)
	}
}

func TestPoolStep_DaemonRefusalIsShownVerbatim(t *testing.T) {
	const refusal = "pool glm serves model \"glm-5.4\", which the main agent's pool zai also serves, so subagent requests could not be told apart"
	sc := claudeClient("glm")
	sc.createErr = errors.New(refusal)
	m := driveToPoolStep(t, sc)
	m = sendMsg(t, m, tea.WindowSizeMsg{Width: 300, Height: 40})
	m = enter(t, m)
	m = down(t, m)
	m = enter(t, m)
	m.selectedType = sessionTypeQuickChat
	cmd := m.startCreating()
	m = sendMsg(t, m, cmd())

	if m.err == nil {
		t.Fatal("the refusal was swallowed")
	}
	if view := m.View().Content; !strings.Contains(view, refusal) {
		t.Fatalf("view does not show the daemon's text:\n%s", view)
	}
}

func companionClient(agent string, pools ...string) *stubClient {
	sc := claudeClient(pools...)
	sc.agents = []rpc.AgentInfo{{Name: agent}}
	return sc
}

func TestPoolStep_CodexAndAntigravityGetOnlyTheSubagentChoice(t *testing.T) {
	for _, agent := range []string{"codex", "antigravity"} {
		t.Run(agent, func(t *testing.T) {
			sc := companionClient(agent, "glm", "deepseek")
			m := driveToPoolStep(t, sc)
			if m.phase != newSessionPhaseSubagentPoolSelect {
				t.Fatalf("phase = %d, want the subagent pool picker (%d) with no main-agent step", m.phase, newSessionPhaseSubagentPoolSelect)
			}
			view := ansi.Strip(m.View().Content)
			for _, want := range []string{"Claude subagents", "Anthropic (default)", "deepseek", "glm"} {
				if !strings.Contains(view, want) {
					t.Errorf("picker missing %q:\n%s", want, view)
				}
			}
			rowOrder(t, view, "Anthropic (default)", "deepseek", "glm")
			for _, banned := range []string{"Same as main agent", "Anthropic (rotating)", "pool this agent runs on"} {
				if strings.Contains(view, banned) {
					t.Errorf("picker offers the Claude-only %q:\n%s", banned, view)
				}
			}
		})
	}
}

func TestPoolStep_CompanionChoiceSendsOnlySubagentPool(t *testing.T) {
	sc := companionClient("codex", "glm")
	m := driveToPoolStep(t, sc)
	m = down(t, m) // glm, the only vendor pool
	m = enter(t, m)
	if m.phase != newSessionPhaseTypeSelect {
		t.Fatalf("phase = %d, want the type picker", m.phase)
	}
	req := createdRequest(t, sc, m)
	if req.GetAgentName() != "codex" || req.GetSubagentPool() != "glm" || req.Pool != nil {
		t.Fatalf("request = agent %q pool %v subagent_pool %v, want codex with subagent_pool glm only", req.GetAgentName(), req.Pool, req.SubagentPool)
	}
}

func TestPoolStep_CompanionDefaultSendsNothing(t *testing.T) {
	sc := companionClient("antigravity", "glm")
	m := enter(t, driveToPoolStep(t, sc))
	req := createdRequest(t, sc, m)
	if req.Pool != nil || req.SubagentPool != nil {
		t.Fatalf("request carries pool %v / subagent_pool %v, want neither", req.Pool, req.SubagentPool)
	}
}

func TestPoolStep_CompanionStepSurvivesAnExplicitAccount(t *testing.T) {
	sc := companionClient("codex", "glm")
	m := NewModel(sc, context.Background())
	m.SetInitialAgentAccount("acct")
	m = sendMsg(t, m, fetchPools(sc, context.Background())())
	m = sendMsg(t, m, agentsMsg{agents: sc.agents})
	m = sendMsg(t, m, ReposMsg{Repos: sc.repos})
	if m.phase != newSessionPhaseSubagentPoolSelect {
		t.Fatalf("phase = %d, want the subagent pool picker: the agent's account does not choose its subagents' pool", m.phase)
	}
}

func TestPoolStep_CompanionEscLeavesTheWizard(t *testing.T) {
	sc := companionClient("codex", "glm")
	m := driveToPoolStep(t, sc)
	m = esc(t, m)
	if !m.cancel {
		t.Fatalf("esc on the only picker should cancel the wizard (phase %d)", m.phase)
	}
}
