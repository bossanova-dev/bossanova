package main

import (
	"net/http"
	"sync"
	"testing"

	"github.com/recurser/bossalib/models"
	"github.com/recurser/bossd/internal/db"
	"github.com/recurser/bossd/internal/domain"
)

// A chat that owns a subagent pool but no account of its own is the shape the
// session-scoped proxy target cannot serve: that target reads the subagent
// binding off the session row only, so the chat's subagent requests would be
// signed with the main binding. These tests drive the production proxy and the
// real chat store with both upstreams stubbed.

func (d *e2eDaemon) chatWithSubagentPool(t *testing.T, sess *models.Session, poolAccountID string) *domain.AgentChat {
	t.Helper()
	sub := models.SubagentBinding{Pool: "deepseek", AccountID: poolAccountID, Model: "deepseek-chat"}
	if _, err := d.chats.Create(d.ctx, db.CreateAgentChatParams{
		SessionID: sess.ID, AgentSessionID: "chat-pool-1", AgentName: "claude", Subagent: &sub,
	}); err != nil {
		t.Fatalf("create chat: %v", err)
	}
	chat, err := d.chats.GetByAgentSessionID(d.ctx, "chat-pool-1")
	if err != nil {
		t.Fatalf("read chat: %v", err)
	}
	return chat
}

// chatSpawnEnv is the env the daemon gives the chat's pane: the proxy overlay for
// the chat, then its subagent model marker.
func (d *e2eDaemon) chatSpawnEnv(t *testing.T, sess *models.Session, chat *domain.AgentChat, accountID string) map[string]string {
	t.Helper()
	env := d.lc.ApplyChatFailoverProxyEnv(sess, chat, accountID, map[string]string{"CLAUDE_CODE_OAUTH_TOKEN": "bearer"})
	env, err := d.lc.ApplySubagentEnv(sess, chat, env)
	if err != nil {
		t.Fatalf("ApplySubagentEnv: %v", err)
	}
	if env["ANTHROPIC_BASE_URL"] == "" {
		t.Fatalf("env = %v, want the proxy overlay", env)
	}
	return env
}

func TestChatSubagentPoolE2E_chatWithoutAnAccountSendsItsPoolModelToTheVendor_Accounts_AC301511(t *testing.T) {
	d := newE2EDaemon(t)
	work := d.addAccount(t, "work", "", "", []byte("sk-ant-oat01-anthropic"))
	ds := d.addProfileAccount(t, "ds-1", "key-two")
	sessID := d.boundSession(t, work)
	sess, err := d.sessions.Get(d.ctx, sessID)
	if err != nil {
		t.Fatalf("get session: %v", err)
	}
	chat := d.chatWithSubagentPool(t, sess, ds)
	if chat.AccountID != nil {
		t.Fatalf("chat has an account of its own: %v", *chat.AccountID)
	}

	env := d.chatSpawnEnv(t, sess, chat, work)

	if env[domain.SubagentModelEnvKey] != "deepseek-chat" {
		t.Fatalf("subagent marker = %q, want the pool's model", env[domain.SubagentModelEnvKey])
	}
	if status := d.child(t, env, "deepseek-chat"); status != http.StatusOK {
		t.Fatalf("subagent request status = %d, want the vendor's 200", status)
	}
	vendor, anthropic := d.upstream.snapshot()
	t.Logf("vendor %v anthropic %v", authsOf(vendor), authsOf(anthropic))
	if len(vendor) != 1 || vendor[0].auth != "Bearer key-two" {
		t.Fatalf("vendor saw %v, want the one subagent request signed with the pool key", authsOf(vendor))
	}
	if len(anthropic) != 0 {
		t.Fatalf("Anthropic saw %d requests, want 0", len(anthropic))
	}
}

// The control that keeps the test above from passing by routing everything to
// the vendor: the same pane's main requests stay on the session's account and
// follow it when the session moves.
func TestChatSubagentPoolE2E_mainRequestsFollowTheSessionAccount_Accounts_AC301511(t *testing.T) {
	d := newE2EDaemon(t)
	work := d.addAccount(t, "work", "", "", []byte("sk-ant-oat01-first"))
	other := d.addAccount(t, "other", "", "", []byte("sk-ant-oat01-second"))
	ds := d.addProfileAccount(t, "ds-1", "key-two")
	sessID := d.boundSession(t, work)
	sess, err := d.sessions.Get(d.ctx, sessID)
	if err != nil {
		t.Fatalf("get session: %v", err)
	}
	chat := d.chatWithSubagentPool(t, sess, ds)
	env := d.chatSpawnEnv(t, sess, chat, work)

	if status := d.child(t, env, "claude-opus-4-1"); status != http.StatusOK {
		t.Fatalf("main request status = %d", status)
	}
	if err := d.lc.MoveSessionAgentAccount(d.ctx, sess, other); err != nil {
		t.Fatalf("move session account: %v", err)
	}
	if status := d.child(t, env, "claude-opus-4-1"); status != http.StatusOK {
		t.Fatalf("main request after the move status = %d", status)
	}
	if status := d.child(t, env, "deepseek-chat"); status != http.StatusOK {
		t.Fatalf("subagent request status = %d", status)
	}

	vendor, anthropic := d.upstream.snapshot()
	t.Logf("vendor %v anthropic %v", authsOf(vendor), authsOf(anthropic))
	if got := authsOf(anthropic); len(got) != 2 || anthropic[0].auth != "Bearer sk-ant-oat01-first" || anthropic[1].auth != "Bearer sk-ant-oat01-second" {
		t.Fatalf("Anthropic saw %v, want the session's account before and after its move", got)
	}
	if len(vendor) != 1 || vendor[0].auth != "Bearer key-two" {
		t.Fatalf("vendor saw %v, want only the subagent request", authsOf(vendor))
	}
}

// A subagent request that rotates inside its pool and finishes after the
// operator moved the subagent binding to another pool must not leave the old
// pool's key cached for the pool's next request: the commit is refused, so the
// swap is not made sticky and the next request resolves the new binding.
func TestSubagentPoolE2E_aReplayThatLosesTheRaceLeavesNoStickyKey_Accounts_AC301508(t *testing.T) {
	d := newE2EDaemon(t)
	work := d.addAccount(t, "work", "", "", []byte("sk-ant-oat01-anthropic"))
	ds1 := d.addProfileAccount(t, "ds-1", "key-one")
	d.addProfileAccount(t, "ds-2", "key-two")
	sess, err := d.sessions.Create(d.ctx, db.CreateSessionParams{
		RepoID: d.repoID, Title: "e2e", WorktreePath: t.TempDir(), BranchName: "feat/e2e", BaseBranch: "main",
		AgentName: "claude", AccountID: &work,
		Subagent: models.SubagentBinding{Pool: "deepseek", AccountID: ds1, Model: "deepseek-chat"},
	})
	if err != nil {
		t.Fatalf("create session: %v", err)
	}
	// While the replay is in flight the operator moves the subagents to Anthropic.
	var once sync.Once
	d.upstream.onHit = func(h e2eHit) {
		if h.auth != "Bearer key-two" {
			return
		}
		once.Do(func() {
			err := d.sessions.SetSubagentBinding(d.ctx, sess.ID, models.SubagentBinding{Pool: models.AnthropicPool, AccountID: work, Model: "deepseek-chat"})
			if err != nil {
				t.Errorf("rebind subagents: %v", err)
			}
		})
	}
	env := map[string]string{
		"ANTHROPIC_BASE_URL": d.base + "/s/" + d.proxy.TokenForSession(sess.ID),
		"ANTHROPIC_API_KEY":  domain.SentinelAPIKey,
	}

	if status := d.child(t, env, "deepseek-chat"); status != http.StatusOK {
		t.Fatalf("first subagent request status = %d, want the replay's 200", status)
	}
	if status := d.child(t, env, "deepseek-chat"); status != http.StatusOK {
		t.Fatalf("second subagent request status = %d", status)
	}

	vendor, anthropic := d.upstream.snapshot()
	t.Logf("vendor %v anthropic %v", authsOf(vendor), authsOf(anthropic))
	if got := authsOf(vendor); len(got) != 2 {
		t.Fatalf("vendor saw %v, want the first request and its replay only", got)
	}
	if got := authsOf(anthropic); len(got) != 1 || anthropic[0].auth != "Bearer sk-ant-oat01-anthropic" {
		t.Fatalf("Anthropic saw %v, want the second request on the new binding", got)
	}
}
