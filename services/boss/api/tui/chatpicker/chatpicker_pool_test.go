package chatpicker

import (
	"context"
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/recurser/boss/api/tui/ui"
	"github.com/recurser/boss/internal/domain/rpc"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"google.golang.org/protobuf/proto"
)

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

// seedPoolPicker builds a picker whose session runs sessionAgent, whose daemon
// loaded the named runners and (when supported) has the named vendor pools.
func seedPoolPicker(t *testing.T, sessionAgent string, loaded []string, supported bool, pools ...string) Model {
	t.Helper()
	return seedPoolPickerFor(t, &pb.Session{Id: "session-1", AgentName: sessionAgent}, loaded, supported, pools...)
}

// seedPoolPickerFor is seedPoolPicker for a session that may already be bound:
// vendorAccounts gives each pool a key whose account id is "key-<pool>".
func seedPoolPickerFor(t *testing.T, sess *pb.Session, loaded []string, supported bool, pools ...string) Model {
	t.Helper()
	stub := &chatPickerStub{accounts: vendorAccounts(pools...), poolSupport: supported}
	m := seedChatPicker(stub, ui.StatusWorking)
	m.session = sess
	agents := make([]rpc.AgentInfo, len(loaded))
	for i, name := range loaded {
		agents[i] = rpc.AgentInfo{Name: name}
	}
	updated, _ := m.Update(agentsMsg{agents: agents})
	updated, _ = updated.(Model).Update(fetchPools(stub, context.Background())())
	return updated.(Model)
}

func poolKey(t *testing.T, m Model, key tea.KeyPressMsg) (Model, tea.Cmd) {
	t.Helper()
	updated, cmd := m.Update(key)
	return updated.(Model), cmd
}

var (
	keyEnter = tea.KeyPressMsg{Code: tea.KeyEnter}
	keyDown  = tea.KeyPressMsg{Code: tea.KeyDown}
	keyEsc   = tea.KeyPressMsg{Code: tea.KeyEscape}
)

func switchMsg(t *testing.T, cmd tea.Cmd) ui.SwitchViewMsg {
	t.Helper()
	if cmd == nil {
		t.Fatal("expected a switch-view cmd")
	}
	sw, ok := cmd().(ui.SwitchViewMsg)
	if !ok {
		t.Fatalf("expected SwitchViewMsg, got %T", cmd())
	}
	return sw
}

func TestNewChatPools_OfferedForClaudeWithAVendorPool(t *testing.T) {
	m := seedPoolPicker(t, "claude", []string{"claude"}, true, "glm")
	m, cmd := poolKey(t, m, keyPress('n'))
	if cmd != nil {
		t.Fatalf("expected the pool step, not a switch (%T)", cmd())
	}
	if m.poolStage != poolStageMain {
		t.Fatalf("stage = %d, want the main pool step", m.poolStage)
	}
	view := m.View().Content
	for _, want := range []string{"Session default (Anthropic)", "glm", "pool this agent runs on"} {
		if !strings.Contains(view, want) {
			t.Errorf("view missing %q:\n%s", want, view)
		}
	}
}

func TestNewChatPools_HiddenWhereTheChoiceCannotTakeEffect(t *testing.T) {
	cases := map[string]Model{
		"no vendor pool":    seedPoolPicker(t, "claude", []string{"claude"}, true),
		"codex session":     seedPoolPicker(t, "codex", []string{"codex"}, true, "glm"),
		"daemon lacks pool": seedPoolPicker(t, "claude", []string{"claude"}, false, "glm"),
	}
	for name, m := range cases {
		t.Run(name, func(t *testing.T) {
			m, cmd := poolKey(t, m, keyPress('n'))
			if m.poolStage != poolStageNone {
				t.Fatalf("stage = %d, want no pool step", m.poolStage)
			}
			sw := switchMsg(t, cmd)
			if sw.View != ui.ViewAttach || sw.Pool != "" || sw.SubagentPool != nil {
				t.Fatalf("switch = %+v, want attach with neither pool", sw)
			}
		})
	}
}

func TestNewChatPools_HiddenAfterPickingANonClaudeAgent(t *testing.T) {
	m := seedPoolPicker(t, "claude", []string{"claude", "codex"}, true, "glm")
	m, _ = poolKey(t, m, keyPress('n'))
	m, _ = poolKey(t, m, keyDown) // codex
	_, cmd := poolKey(t, m, keyEnter)
	sw := switchMsg(t, cmd)
	if sw.AgentName != "codex" || sw.Pool != "" || sw.SubagentPool != nil {
		t.Fatalf("switch = %+v, want codex with neither pool", sw)
	}
}

func TestNewChatPools_DefaultsSendNeither(t *testing.T) {
	m := seedPoolPicker(t, "claude", []string{"claude"}, true, "glm")
	m, _ = poolKey(t, m, keyPress('n'))
	m, _ = poolKey(t, m, keyEnter) // Session default (Anthropic)
	if m.poolStage != poolStageSubagent {
		t.Fatalf("stage = %d, want the subagent step", m.poolStage)
	}
	if view := m.View().Content; !strings.Contains(view, "Same as main agent") {
		t.Fatalf("subagent step missing its default row:\n%s", view)
	}
	m, cmd := poolKey(t, m, keyEnter) // Same as main agent
	sw := switchMsg(t, cmd)
	if sw.Pool != "" || sw.SubagentPool != nil {
		t.Fatalf("switch = %+v, want neither pool", sw)
	}
	if m.poolStage != poolStageNone {
		t.Fatalf("stage = %d after choosing, want none", m.poolStage)
	}
}

func TestNewChatPools_ChoicesTravelOnTheSwitch(t *testing.T) {
	t.Run("vendor subagents on an Anthropic main", func(t *testing.T) {
		m := seedPoolPicker(t, "claude", []string{"claude"}, true, "glm")
		m, _ = poolKey(t, m, keyPress('n'))
		m, _ = poolKey(t, m, keyEnter)
		m, _ = poolKey(t, m, keyDown) // glm
		_, cmd := poolKey(t, m, keyEnter)
		if sw := switchMsg(t, cmd); sw.Pool != "" || derefPool(sw.SubagentPool) != "glm" {
			t.Fatalf("switch = %+v, want subagent pool glm alone", sw)
		}
	})
	t.Run("Anthropic subagents on a vendor main", func(t *testing.T) {
		m := seedPoolPicker(t, "claude", []string{"claude"}, true, "glm", "deepseek")
		m, _ = poolKey(t, m, keyPress('n'))
		m, _ = poolKey(t, m, keyDown) // deepseek (Session default, deepseek, glm)
		m, _ = poolKey(t, m, keyDown) // glm
		m, _ = poolKey(t, m, keyEnter)
		view := m.View().Content
		if strings.Contains(view, "glm") {
			t.Fatalf("the main pool is offered to subagents:\n%s", view)
		}
		for i, want := range []string{"Same as main agent", "Anthropic", "deepseek"} {
			if !strings.Contains(view, want) {
				t.Fatalf("row %d %q missing:\n%s", i, want, view)
			}
		}
		m, _ = poolKey(t, m, keyDown) // Anthropic
		_, cmd := poolKey(t, m, keyEnter)
		if sw := switchMsg(t, cmd); sw.Pool != "glm" || derefPool(sw.SubagentPool) != "anthropic" {
			t.Fatalf("switch = %+v, want pool glm and subagent pool anthropic", sw)
		}
	})
}

func TestNewChatPools_EscStepsBack(t *testing.T) {
	m := seedPoolPicker(t, "claude", []string{"claude", "codex"}, true, "glm")
	m, _ = poolKey(t, m, keyPress('n'))
	m, _ = poolKey(t, m, keyEnter) // claude -> main pool step
	m, _ = poolKey(t, m, keyEnter) // -> subagent step
	if m.poolStage != poolStageSubagent {
		t.Fatalf("stage = %d, want subagent", m.poolStage)
	}
	m, _ = poolKey(t, m, keyEsc)
	if m.poolStage != poolStageMain {
		t.Fatalf("stage after esc = %d, want main", m.poolStage)
	}
	m, _ = poolKey(t, m, keyEsc)
	if m.poolStage != poolStageNone || !m.pickingAgent {
		t.Fatalf("stage = %d pickingAgent = %v, want back on the agent picker", m.poolStage, m.pickingAgent)
	}
}

func derefPool(p *string) string {
	if p == nil {
		return "<unset>"
	}
	return *p
}

func poolRowLabels(m Model) []string {
	opts := m.poolOptions(m.poolStage)
	labels := make([]string, len(opts))
	for i, o := range opts {
		labels[i] = o.Label
	}
	return labels
}

func sameLabels(got, want []string) bool {
	if len(got) != len(want) {
		return false
	}
	for i := range got {
		if got[i] != want[i] {
			return false
		}
	}
	return true
}

// chatPoolSteps opens New chat on a picker and walks both pool steps, choosing
// the row labelled mainRow, then the row labelled subagentRow. It reports the
// rows each step offered, in order, and the switch the choice produced.
func chatPoolSteps(t *testing.T, m Model, mainRow, subagentRow string) (mainRows, subagentRows []string, sw ui.SwitchViewMsg) {
	t.Helper()
	m, _ = poolKey(t, m, keyPress('n'))
	if m.poolStage != poolStageMain {
		t.Fatalf("stage = %d, want the main pool step", m.poolStage)
	}
	mainRows = poolRowLabels(m)
	m = chooseRow(t, m, mainRow)
	if m.poolStage != poolStageSubagent {
		t.Fatalf("stage = %d, want the subagent pool step", m.poolStage)
	}
	subagentRows = poolRowLabels(m)
	m = chooseRowOnly(t, m, subagentRow)
	m, cmd := poolKey(t, m, keyEnter)
	return mainRows, subagentRows, switchMsg(t, cmd)
}

// chooseRow moves to the labelled row and presses enter.
func chooseRow(t *testing.T, m Model, label string) Model {
	t.Helper()
	m = chooseRowOnly(t, m, label)
	m, _ = poolKey(t, m, keyEnter)
	return m
}

// chooseRowOnly moves the cursor to the labelled row without selecting it.
func chooseRowOnly(t *testing.T, m Model, label string) Model {
	t.Helper()
	idx := slices.Index(poolRowLabels(m), label)
	if idx < 0 {
		t.Fatalf("row %q not offered; rows are %v", label, poolRowLabels(m))
	}
	for m.poolTable.Cursor() < idx {
		m, _ = poolKey(t, m, keyDown)
	}
	return m
}

func boundTo(pool, subagentPool string) *pb.Session {
	sess := &pb.Session{Id: "session-1", AgentName: "claude", SubagentPool: subagentPool}
	if pool != "" {
		sess.AccountId = proto.String("key-" + pool)
	}
	return sess
}

// In a session whose subagents run on zai, "Same as main agent" is an explicit
// empty subagent pool, and the default row follows the session. A request that
// left the field unset would keep the subagents on zai.
func TestNewChatPools_SubagentRowsInASessionWithASubagentPool(t *testing.T) {
	cases := []struct {
		row  string
		want string
	}{
		{"Session default (zai)", "<unset>"},
		{"Same as main agent", ""},
		{"glm", "glm"},
	}
	for _, tc := range cases {
		t.Run(tc.row, func(t *testing.T) {
			m := seedPoolPickerFor(t, boundTo("", "zai"), []string{"claude"}, true, "glm", "zai")
			mainRows, subRows, sw := chatPoolSteps(t, m, "Session default (Anthropic)", tc.row)
			if want := []string{"Session default (Anthropic)", "glm", "zai"}; !sameLabels(mainRows, want) {
				t.Fatalf("main rows = %v, want %v", mainRows, want)
			}
			if want := []string{"Session default (zai)", "glm", "Same as main agent"}; !sameLabels(subRows, want) {
				t.Fatalf("subagent rows = %v, want %v", subRows, want)
			}
			if sw.Pool != "" || derefPool(sw.SubagentPool) != tc.want {
				t.Fatalf("switch = pool %q subagent %s, want no pool and subagent %s", sw.Pool, derefPool(sw.SubagentPool), tc.want)
			}
		})
	}
}

// A session with no subagent pool has nothing to override, so the default row
// is "Same as main agent" and carries nothing.
func TestNewChatPools_SubagentDefaultIsSameAsMainWhenTheSessionHasNoSubagentPool(t *testing.T) {
	m := seedPoolPickerFor(t, boundTo("", ""), []string{"claude"}, true, "glm", "zai")
	_, subRows, sw := chatPoolSteps(t, m, "Session default (Anthropic)", "Same as main agent")
	if want := []string{"Same as main agent", "glm", "zai"}; !sameLabels(subRows, want) {
		t.Fatalf("subagent rows = %v, want %v", subRows, want)
	}
	if sw.Pool != "" || sw.SubagentPool != nil {
		t.Fatalf("switch = pool %q subagent %s, want both unset", sw.Pool, derefPool(sw.SubagentPool))
	}
}

// In a session whose main agent runs on zai, "Anthropic (rotating)" would be a
// label the request cannot honour (an unset pool keeps zai), so the main step
// offers the session's own pool as the default and no Anthropic row.
func TestNewChatPools_MainRowsInASessionBoundToAVendor(t *testing.T) {
	cases := []struct {
		row      string
		wantPool string
	}{
		{"Session default (zai)", ""},
		{"glm", "glm"},
	}
	for _, tc := range cases {
		t.Run(tc.row, func(t *testing.T) {
			m := seedPoolPickerFor(t, boundTo("zai", ""), []string{"claude"}, true, "glm", "zai")
			mainRows, subRows, sw := chatPoolSteps(t, m, tc.row, "Same as main agent")
			if want := []string{"Session default (zai)", "glm"}; !sameLabels(mainRows, want) {
				t.Fatalf("main rows = %v, want %v (no Anthropic row)", mainRows, want)
			}
			if slices.Contains(mainRows, "Anthropic (rotating)") {
				t.Fatalf("main rows = %v offer a row the request cannot honour", mainRows)
			}
			if sw.Pool != tc.wantPool || sw.SubagentPool != nil {
				t.Fatalf("switch = pool %q subagent %s, want pool %q and subagent unset", sw.Pool, derefPool(sw.SubagentPool), tc.wantPool)
			}
			// The main agent's own pool is never a subagent row.
			want := []string{"Same as main agent", "Anthropic", "glm"}
			if tc.wantPool == "glm" {
				want = []string{"Same as main agent", "Anthropic", "zai"}
			}
			if !sameLabels(subRows, want) {
				t.Fatalf("subagent rows = %v, want %v", subRows, want)
			}
		})
	}
}

// Picking a main pool equal to the session's subagent pool leaves nothing to
// inherit (the daemon refuses it), so the first subagent row becomes the
// explicit "Same as main agent" instead of a default that would fail.
func TestNewChatPools_ASubagentPoolEqualToThePickedMainPoolIsNotInherited(t *testing.T) {
	m := seedPoolPickerFor(t, boundTo("", "zai"), []string{"claude"}, true, "glm", "zai")
	_, subRows, sw := chatPoolSteps(t, m, "zai", "Same as main agent")
	if want := []string{"Same as main agent", "Anthropic", "glm"}; !sameLabels(subRows, want) {
		t.Fatalf("subagent rows = %v, want %v", subRows, want)
	}
	if sw.Pool != "zai" || derefPool(sw.SubagentPool) != "" {
		t.Fatalf("switch = pool %q subagent %s, want zai and an explicit empty subagent pool", sw.Pool, derefPool(sw.SubagentPool))
	}
}

// A Claude chat in a Codex session inherits neither binding, because the daemon
// applies the session's pools only to a chat on the session's own agent.
func TestNewChatPools_ADifferentAgentThanTheSessionInheritsNothing(t *testing.T) {
	sess := &pb.Session{Id: "session-1", AgentName: "codex", SubagentPool: "zai"}
	m := seedPoolPickerFor(t, sess, []string{"claude", "codex"}, true, "glm", "zai")
	m, _ = m.startNewChat("claude", true) // the agent picker's choice of Claude
	if m.poolStage != poolStageMain {
		t.Fatalf("stage = %d, want the main pool step", m.poolStage)
	}
	if want := []string{"Session default (Anthropic)", "glm", "zai"}; !sameLabels(poolRowLabels(m), want) {
		t.Fatalf("main rows = %v, want %v", poolRowLabels(m), want)
	}
	m, _ = poolKey(t, m, keyEnter)
	if want := []string{"Same as main agent", "glm", "zai"}; !sameLabels(poolRowLabels(m), want) {
		t.Fatalf("subagent rows = %v, want %v", poolRowLabels(m), want)
	}
}

func TestNewChatPools_RowsAreAlphabeticalAfterTheDefault(t *testing.T) {
	m := seedPoolPickerFor(t, boundTo("", "zai"), []string{"claude"}, true, "zai", "Beta", "alpha")
	m, _ = poolKey(t, m, keyPress('n'))
	if want := []string{"Session default (Anthropic)", "alpha", "Beta", "zai"}; !sameLabels(poolRowLabels(m), want) {
		t.Fatalf("main rows = %v, want %v", poolRowLabels(m), want)
	}
	m, _ = poolKey(t, m, keyEnter)
	if want := []string{"Session default (zai)", "alpha", "Beta", "Same as main agent"}; !sameLabels(poolRowLabels(m), want) {
		t.Fatalf("subagent rows = %v, want %v", poolRowLabels(m), want)
	}
}
