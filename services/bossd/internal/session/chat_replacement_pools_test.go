package session

import (
	"context"
	"testing"
	"time"

	"github.com/recurser/bossalib/models"
	"github.com/recurser/bossd/internal/db"
	"github.com/recurser/bossd/internal/domain"
)

// withSubagentProxy gives the harness what a subagent binding needs to launch:
// the failover proxy, and a bearer to put behind it.
func withSubagentProxy(h *startTmuxChatHarness) {
	enableFailoverProxy(h.lc)
	h.lc.SetProxyPort(switchProxyPort)
	h.lc.SetProxyRegistrar(&targetRecordingRegistrar{})
	h.lc.SetAgentAccountEnvResolver(accountKeyedEnvResolver{})
}

// replacementCreate returns the only agent_chats row a replacement launch wrote.
func replacementCreate(t *testing.T, h *startTmuxChatHarness) db.CreateAgentChatParams {
	t.Helper()
	h.chats.mu.Lock()
	defer h.chats.mu.Unlock()
	if len(h.chats.createCalls) != 1 {
		t.Fatalf("agent_chats Create calls = %d, want exactly 1 (the replacement)", len(h.chats.createCalls))
	}
	return h.chats.createCalls[0]
}

func requireOwnBinding(t *testing.T, got *models.SubagentBinding, want models.SubagentBinding) {
	t.Helper()
	if got == nil {
		t.Fatalf("replacement row has no own subagent binding, want %+v (it would inherit the session's)", want)
	}
	if *got != want {
		t.Fatalf("replacement row subagent binding = %+v, want %+v", *got, want)
	}
}

// TestSwitchAccount_FreshRespawnCarriesTheChatsOwnSubagentBinding: a switch that
// cannot resume starts a fresh row. That row must run on the pool the chat ran
// on: its settings and its proxy target both read the row, so a row that lost
// the pool would stamp the session's model while the proxy routed it elsewhere.
func TestSwitchAccount_FreshRespawnCarriesTheChatsOwnSubagentBinding(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping slow tmux test in -short; run make test-bossd for coverage")
	}
	sessionPool := models.SubagentBinding{Pool: "vendor-a", AccountID: "a-1", Model: "model-a"}
	cases := []struct {
		name string
		chat func(c *domain.AgentChat)
		// want is nil when the replacement must inherit the session's binding.
		want *models.SubagentBinding
	}{
		{
			name: "own pool",
			chat: func(c *domain.AgentChat) {
				c.SubagentPool, c.SubagentAccountID, c.SubagentModel = stringPtr("vendor-b"), stringPtr("b-1"), "model-b"
			},
			want: &models.SubagentBinding{Pool: "vendor-b", AccountID: "b-1", Model: "model-b"},
		},
		{
			name: "own and explicitly empty",
			chat: func(c *domain.AgentChat) { c.SubagentPool = stringPtr("") },
			want: &models.SubagentBinding{},
		},
		{name: "inherits the session's", chat: func(*domain.AgentChat) {}, want: nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h := newSwitchHarness(t)
			withSubagentProxy(h)
			h.sessions.sessions["sess-1"].SubagentPool = sessionPool.Pool
			h.sessions.sessions["sess-1"].SubagentAccountID = stringPtr(sessionPool.AccountID)
			h.sessions.sessions["sess-1"].SubagentModel = sessionPool.Model
			tc.chat(h.chats.chatsBySession["sess-1"][0])
			h.lc.accountSwitchTranscripts = stubTranscriptProbe{exists: false}

			res, err := h.lc.SwitchAgentAccount(context.Background(), SwitchAgentAccountParams{
				SessionID: "sess-1", AgentSessionID: "agent-1", TargetAccountID: "acct-2",
			})
			if err != nil {
				t.Fatalf("SwitchAgentAccount: %v", err)
			}
			if res.Resumed {
				t.Fatal("precondition: this switch must start fresh")
			}
			fresh := replacementCreate(t, h)
			if tc.want == nil {
				if fresh.Subagent != nil {
					t.Fatalf("a chat that inherits must be replaced by one that inherits, got own binding %+v", *fresh.Subagent)
				}
				return
			}
			requireOwnBinding(t, fresh.Subagent, *tc.want)
		})
	}
}

// TestSwitchAccount_FreshRespawnAfterPoolChangeWritesTheNewBindingOnTheRunningRow:
// a subagent-pool switch records the new binding on the chat row before the pane
// is stopped. When the chat cannot resume, the row that actually runs is a new
// one, and it must carry that new binding, not the one the chat had when the
// switch began.
func TestSwitchAccount_FreshRespawnAfterPoolChangeWritesTheNewBindingOnTheRunningRow(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping slow tmux test in -short; run make test-bossd for coverage")
	}
	h := newSwitchHarness(t)
	withSubagentProxy(h)
	old := h.chats.chatsBySession["sess-1"][0]
	old.SubagentPool, old.SubagentAccountID, old.SubagentModel = stringPtr("vendor-a"), stringPtr("a-1"), "model-a"
	h.lc.accountSwitchTranscripts = stubTranscriptProbe{exists: false}

	_, err := h.lc.SwitchAgentAccount(context.Background(), SwitchAgentAccountParams{
		SessionID: "sess-1", AgentSessionID: "agent-1", TargetAccountID: "acct-2", RespawnSameAccount: true,
		BeforeRestart: func(context.Context) error {
			old.SubagentPool, old.SubagentAccountID, old.SubagentModel = stringPtr("vendor-b"), stringPtr("b-1"), "model-b"
			return nil
		},
	})
	if err != nil {
		t.Fatalf("SwitchAgentAccount: %v", err)
	}
	requireOwnBinding(t, replacementCreate(t, h).Subagent, models.SubagentBinding{Pool: "vendor-b", AccountID: "b-1", Model: "model-b"})
}

// TestRunResume_DroppedRunReplacementKeepsTheChatsOwnSubagentBinding: a dropped
// run is relaunched as a new row. The old chat's own binding, including an own
// but empty one, must follow it, in the env the relaunch is built with and in
// the row it is recorded as.
func TestRunResume_DroppedRunReplacementKeepsTheChatsOwnSubagentBinding(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping slow tmux test in -short; run make test-bossd for coverage")
	}
	cases := []struct {
		name string
		own  *string
		want *models.SubagentBinding
	}{
		{name: "own pool", own: stringPtr("vendor-b"), want: &models.SubagentBinding{Pool: "vendor-b", AccountID: "b-1", Model: "model-b"}},
		{name: "own and explicitly empty", own: stringPtr(""), want: &models.SubagentBinding{}},
		{name: "inherits the session's", own: nil, want: nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h := newStartTmuxChatHarness(t)
			withSubagentProxy(h)
			withAccountRows(h.lc, map[string]*domain.AgentAccount{activeAcct: claudeAccount(activeAcct, domain.AgentAccountStatusActive)}, activeAcct)
			ctx := context.Background()
			row := h.sessions.sessions["sess-1"]
			row.IsTmuxUnattended = true
			row.AccountID = stringPtr(activeAcct)
			prior, pane := "old-run", "old-pane"
			row.AgentSessionID = &prior
			row.SubagentPool, row.SubagentAccountID, row.SubagentModel = "vendor-a", stringPtr("a-1"), "model-a"
			death := time.Date(2026, 10, 15, 14, 0, 0, 0, time.UTC)
			row.UpdatedAt = death
			now := death.Add(time.Minute)
			h.lc.SetClockForTest(func() time.Time { return now })
			original := &domain.AgentChat{ID: "original", SessionID: row.ID, AgentSessionID: prior, AgentName: "claude", TmuxSessionName: &pane, CreatedAt: death}
			if tc.own != nil {
				original.SubagentPool = tc.own
				if *tc.own != "" {
					original.SubagentAccountID, original.SubagentModel = stringPtr("b-1"), "model-b"
				}
			}
			h.chats.chatsBySession = map[string][]*domain.AgentChat{row.ID: {original}}
			h.tmuxFake.failSubcommand["has-session"] = true
			h.tmuxFake.failStderr["has-session"] = "can't find session"
			h.lc.SetRunResumeStore(&runResumeLedger{})

			h.lc.ResumeDroppedRuns(ctx)

			fresh := replacementCreate(t, h)
			if tc.want == nil {
				if fresh.Subagent != nil {
					t.Fatalf("inheriting chat replaced by one with own binding %+v", *fresh.Subagent)
				}
				return
			}
			requireOwnBinding(t, fresh.Subagent, *tc.want)
		})
	}
}

// TestRunResume_HeadlessDroppedRunReplacementKeepsTheChatsOwnSubagentBinding: the
// headless relaunch records its row without StartTmuxChat, so it carries the
// binding itself.
func TestRunResume_HeadlessDroppedRunReplacementKeepsTheChatsOwnSubagentBinding(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping slow tmux test in -short; run make test-bossd for coverage")
	}
	h := newStartTmuxChatHarness(t)
	withSubagentProxy(h)
	withAccountRows(h.lc, map[string]*domain.AgentAccount{activeAcct: claudeAccount(activeAcct, domain.AgentAccountStatusActive)}, activeAcct)
	row := h.sessions.sessions["sess-1"]
	row.AccountID = stringPtr(activeAcct)
	prior := "old-run"
	row.AgentSessionID = &prior
	row.SubagentPool, row.SubagentAccountID, row.SubagentModel = "vendor-a", stringPtr("a-1"), "model-a"
	original := &domain.AgentChat{
		ID: "original", SessionID: row.ID, AgentSessionID: prior, AgentName: "claude",
		SubagentPool: stringPtr("vendor-b"), SubagentAccountID: stringPtr("b-1"), SubagentModel: "model-b",
	}
	h.chats.chatsBySession = map[string][]*domain.AgentChat{row.ID: {original}}

	if _, err := h.lc.relaunchDroppedRun(context.Background(), row, h.chats.chatsBySession[row.ID]); err != nil {
		t.Fatalf("relaunchDroppedRun: %v", err)
	}
	requireOwnBinding(t, replacementCreate(t, h).Subagent, models.SubagentBinding{Pool: "vendor-b", AccountID: "b-1", Model: "model-b"})
}

// TestSynthesizeSpawnChat_CarriesAnExplicitOwnBinding_Accounts_AC301511: a fresh
// respawn has no row to read, so the binding it is told to carry must reach the
// view its env is resolved from, including an own-but-empty one.
func TestSynthesizeSpawnChat_CarriesAnExplicitOwnBinding_Accounts_AC301511(t *testing.T) {
	own := &models.SubagentBinding{Pool: "vendor-b", AccountID: "b-1", Model: "model-b"}
	got := synthesizeSpawnChat("s", "a", "claude", nil, false, own)
	if b, ok := got.OwnSubagentBinding(); got == nil || !ok || b != *own {
		t.Fatalf("view = %+v, own binding %+v ok=%v, want %+v", got, b, ok, *own)
	}
	empty := synthesizeSpawnChat("s", "a", "claude", nil, false, &models.SubagentBinding{})
	if b, ok := empty.OwnSubagentBinding(); empty == nil || !ok || b.IsSet() {
		t.Fatalf("an own-but-empty binding must stay own and empty, got %+v ok=%v", b, ok)
	}
}

// TestSpawnSubagentBinding_TheRowOutranksTheCaller_Accounts_AC301511: a resumed
// row is the durable authority whenever it carries a binding; the caller's value
// only fills in for a row that carries none, as with the account.
func TestSpawnSubagentBinding_TheRowOutranksTheCaller_Accounts_AC301511(t *testing.T) {
	explicit := &models.SubagentBinding{Pool: "caller"}
	resumed := &domain.AgentChat{SubagentPool: stringPtr("row"), SubagentModel: "m"}
	if got := spawnSubagentBinding(resumed, explicit); got == nil || got.Pool != "row" {
		t.Fatalf("got %+v, want the row's binding", got)
	}
	if got := spawnSubagentBinding(&domain.AgentChat{}, explicit); got != explicit {
		t.Fatalf("got %+v, want the caller's binding for a row that owns none", got)
	}
	if got := spawnSubagentBinding(nil, nil); got != nil {
		t.Fatalf("got %+v, want none", got)
	}
}
