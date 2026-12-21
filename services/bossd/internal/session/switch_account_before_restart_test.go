package session

import (
	"context"
	"errors"
	"testing"
)

// TestSwitchAccount_BeforeRestartRunsOnlyAfterTheRefusals_Accounts_AC301511: the
// hook that records a chat's new subagent pool must not run when the switch is
// refused (mid-turn without force), so a refused restart leaves the row on the
// pool the running pane still uses.
func TestSwitchAccount_BeforeRestartRunsOnlyAfterTheRefusals_Accounts_AC301511(t *testing.T) {
	h := newSwitchHarness(t)
	h.lc.accountSwitchWorking = stubChatWorking{working: true}
	calls := 0
	_, err := h.lc.SwitchAgentAccount(context.Background(), SwitchAgentAccountParams{
		SessionID: "sess-1", AgentSessionID: "agent-1", TargetAccountID: "acct-2",
		BeforeRestart: func(context.Context) error { calls++; return nil },
	})
	if !errors.Is(err, ErrChatMidTurn) {
		t.Fatalf("err = %v, want ErrChatMidTurn", err)
	}
	if calls != 0 {
		t.Fatalf("BeforeRestart ran %d times for a refused switch, want 0", calls)
	}
}

// TestSwitchAccount_BeforeRestartFailureLeavesThePaneAlone_Accounts_AC301511: a
// hook that cannot record the pool aborts the switch before the pane is killed,
// and the error reads as "nothing attempted".
func TestSwitchAccount_BeforeRestartFailureLeavesThePaneAlone_Accounts_AC301511(t *testing.T) {
	h := newSwitchHarness(t)
	boom := errors.New("store down")
	_, err := h.lc.SwitchAgentAccount(context.Background(), SwitchAgentAccountParams{
		SessionID: "sess-1", AgentSessionID: "agent-1", TargetAccountID: "acct-2",
		BeforeRestart: func(context.Context) error { return boom },
	})
	if !errors.Is(err, boom) {
		t.Fatalf("err = %v, want the hook's error", err)
	}
	if !errors.Is(err, ErrSwitchNotAttempted) {
		t.Errorf("a failed hook must read as not attempted, got %v", err)
	}
	if h.findCall("kill-session") != nil {
		t.Error("a failed hook must not kill the pane")
	}
	if got := h.chats.chatsBySession["sess-1"][0].AccountID; got != nil {
		t.Errorf("chat AccountID = %v, want nil (no rebind)", got)
	}
}
