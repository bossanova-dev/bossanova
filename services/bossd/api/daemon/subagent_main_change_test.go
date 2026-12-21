package server

import (
	"context"
	"strings"
	"testing"

	"connectrpc.com/connect"

	"github.com/recurser/bossalib/agentcred"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/models"
	"github.com/recurser/bossd/internal/account"
	"github.com/recurser/bossd/internal/domain"
)

// mainChangeFixture is a Claude session on an Anthropic account whose subagents
// run on the delta pool, with a live chat, and a gamma pool whose model map
// serves the id delta stamps. Switching the chat's main account to gamma or to
// delta itself would make its main requests look like subagent traffic.
type mainChangeFixture struct {
	srv       *Server
	switcher  *fakeAccountSwitcher
	anthropic *pb.AgentAccount
	gamma     *pb.AgentAccount
	delta     *pb.AgentAccount
	other     *pb.AgentAccount
	sess      *models.Session
	chat      *domain.AgentChat
	chats     *switchChatStoreFake
}

func newMainChangeFixture(t *testing.T) mainChangeFixture {
	t.Helper()
	srv := poolServerWithResolver(t)
	f := mainChangeFixture{srv: srv, switcher: &fakeAccountSwitcher{}}
	f.anthropic = mustAddClaude(t, srv, "anthropic", []byte("oauth-blob"))
	var err error
	if f.gamma, err = addClaude(srv, "gamma-1", profileBlobWithModels(t, "gamma", "https://c.example.com/anthropic", "sk-fake-c", agentcred.ModelMap{Default: "gamma-main", Haiku: "delta-id"})); err != nil {
		t.Fatal(err)
	}
	if f.delta, err = addClaude(srv, "delta-1", profileBlobWithModels(t, "delta", "https://d.example.com/anthropic", "sk-fake-d", agentcred.ModelMap{Default: "delta-id"})); err != nil {
		t.Fatal(err)
	}
	if f.other, err = addClaude(srv, "other-1", profileBlobWithModels(t, "other", "https://o.example.com/anthropic", "sk-fake-o", agentcred.ModelMap{Default: "other-id"})); err != nil {
		t.Fatal(err)
	}
	live := "tmux-live"
	f.sess = &models.Session{
		ID: "s1", AgentName: "claude", AccountID: &f.anthropic.Id,
		SubagentPool: "delta", SubagentAccountID: &f.delta.Id, SubagentModel: "delta-id",
	}
	f.chat = &domain.AgentChat{SessionID: "s1", AgentSessionID: "chat-1", AgentName: "claude", TmuxSessionName: &live}
	f.chats = &switchChatStoreFake{chats: []*domain.AgentChat{f.chat}}
	srv.sessions = &sessionStoreFake{sess: f.sess}
	srv.agentChats = f.chats
	srv.switchAccountFn = f.switcher.switchFn
	return f
}

func (f mainChangeFixture) switchTo(t *testing.T, accountID string) error {
	t.Helper()
	_, err := f.srv.SwitchSessionAgentAccount(context.Background(), connect.NewRequest(&pb.SwitchSessionAgentAccountRequest{
		SessionId: "s1", AgentSessionId: stringPtrDaemon("chat-1"), AccountId: accountID,
	}))
	return err
}

func requireCollisionRefusal(t *testing.T, f mainChangeFixture, err error) {
	t.Helper()
	if codeOf(err) != connect.CodeInvalidArgument {
		t.Fatalf("err = %v, want InvalidArgument", err)
	}
	for _, want := range []string{"could not be told apart", "--subagent-pool same", "anthropic"} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("err = %q, want it to contain %q so the way out is named", err, want)
		}
	}
	if f.switcher.calls != 0 {
		t.Fatalf("the switch ran %d times, want 0: a refusal must change nothing", f.switcher.calls)
	}
}

// TestSwitchMainAccount_RefusesAPoolThatServesTheSubagentModel_Accounts_AC301513:
// the session's subagent pool was validated against its Anthropic main account.
// Moving the main account onto a pool that serves the id the subagent pool
// stamps would route main requests as subagent traffic, signed and audited under
// the subagent target, so the switch is refused before anything changes.
func TestSwitchMainAccount_RefusesAPoolThatServesTheSubagentModel_Accounts_AC301513(t *testing.T) {
	f := newMainChangeFixture(t)
	requireCollisionRefusal(t, f, f.switchTo(t, f.gamma.Id))
}

// TestSwitchMainAccount_RefusesTheSubagentPoolItself_Accounts_AC301513: the
// subagent pool's own account as the main account is the same collision.
func TestSwitchMainAccount_RefusesTheSubagentPoolItself_Accounts_AC301513(t *testing.T) {
	f := newMainChangeFixture(t)
	err := f.switchTo(t, f.delta.Id)
	if codeOf(err) != connect.CodeInvalidArgument || !strings.Contains(err.Error(), "already the main agent's pool") {
		t.Fatalf("err = %v, want InvalidArgument", err)
	}
	if f.switcher.calls != 0 {
		t.Fatalf("the switch ran %d times, want 0", f.switcher.calls)
	}
}

// TestSwitchMainAccount_AllowsAPoolThatDoesNotCollide_Accounts_AC301513 keeps the
// check from refusing switches that cannot collide.
func TestSwitchMainAccount_AllowsAPoolThatDoesNotCollide_Accounts_AC301513(t *testing.T) {
	f := newMainChangeFixture(t)
	if err := f.switchTo(t, f.other.Id); err != nil {
		t.Fatalf("switch to a pool with other ids: %v", err)
	}
	if f.switcher.calls != 1 {
		t.Fatalf("switch calls = %d, want 1", f.switcher.calls)
	}
}

// TestSwitchMainAccount_ChecksTheChatsOwnBindingNotTheSessions_Accounts_AC301513:
// a chat that runs its subagents on its own pool, or explicitly on its main pool,
// is checked against what it runs, not what the session would have given it.
func TestSwitchMainAccount_ChecksTheChatsOwnBindingNotTheSessions_Accounts_AC301513(t *testing.T) {
	t.Run("own colliding pool", func(t *testing.T) {
		f := newMainChangeFixture(t)
		f.sess.SubagentPool, f.sess.SubagentAccountID, f.sess.SubagentModel = "", nil, ""
		f.chat.SubagentPool, f.chat.SubagentAccountID, f.chat.SubagentModel = stringPtrDaemon("delta"), &f.delta.Id, "delta-id"
		requireCollisionRefusal(t, f, f.switchTo(t, f.gamma.Id))
	})
	t.Run("own and explicitly empty beats the session's", func(t *testing.T) {
		f := newMainChangeFixture(t)
		f.chat.SubagentPool = stringPtrDaemon("")
		// The session seed moves with the chat and its binding collides; the next
		// chat the session starts would inherit it, so the switch still refuses.
		requireCollisionRefusal(t, f, f.switchTo(t, f.gamma.Id))
	})
}

// TestSwitchMainAccount_ChecksTheSessionSeedAndSiblingsThatFollowIt_Accounts_AC301513:
// a same-agent switch moves the session's account too, and chats with no account
// of their own follow it, so their subagent bindings meet the new main pool.
func TestSwitchMainAccount_ChecksTheSessionSeedAndSiblingsThatFollowIt_Accounts_AC301513(t *testing.T) {
	f := newMainChangeFixture(t)
	// The switched chat is clear of the collision; a sibling that follows the
	// session's account and runs on delta is not.
	f.sess.SubagentPool, f.sess.SubagentAccountID, f.sess.SubagentModel = "", nil, ""
	f.chat.SubagentPool = stringPtrDaemon("")
	sibling := &domain.AgentChat{
		SessionID: "s1", AgentSessionID: "chat-2", AgentName: "claude",
		SubagentPool: stringPtrDaemon("delta"), SubagentAccountID: &f.delta.Id, SubagentModel: "delta-id",
	}
	f.chats.chats = append(f.chats.chats, sibling)
	requireCollisionRefusal(t, f, f.switchTo(t, f.gamma.Id))

	// A sibling with an account of its own stays where it is, so it is not checked.
	sibling.AccountID = &f.anthropic.Id
	if err := f.switchTo(t, f.gamma.Id); err != nil {
		t.Fatalf("a sibling on its own account must not block the switch: %v", err)
	}
}

// TestSwitchMainAccount_BossSwitchCommandIsCheckedToo_Accounts_AC301513: the
// "/boss switch" command shares the primitive, so it shares the check.
func TestSwitchMainAccount_BossSwitchCommandIsCheckedToo_Accounts_AC301513(t *testing.T) {
	f := newMainChangeFixture(t)
	_, err := f.srv.executeAccountSwitch(context.Background(), "s1", "chat-1", f.gamma.Id, false)
	requireCollisionRefusal(t, f, err)
}

// TestSwitchMainAccount_RefusesAnExplicitModelTheSubagentPoolStamps_Accounts_AC301513:
// a vendor main run with the raw id Anthropic subagents carry sends that id on
// every main request, whatever pool it moves to.
func TestSwitchMainAccount_RefusesAnExplicitModelTheSubagentPoolStamps_Accounts_AC301513(t *testing.T) {
	f := newMainChangeFixture(t)
	f.sess.AccountID = &f.other.Id
	f.sess.SubagentPool, f.sess.SubagentAccountID, f.sess.SubagentModel = models.AnthropicPool, &f.anthropic.Id, account.AnthropicSubagentModel
	f.chat.Model = account.AnthropicSubagentModel
	err := f.switchTo(t, f.gamma.Id)
	if codeOf(err) != connect.CodeInvalidArgument || !strings.Contains(err.Error(), "could not be told apart") {
		t.Fatalf("err = %v, want a collision refusal", err)
	}
	if f.switcher.calls != 0 {
		t.Fatalf("switch calls = %d, want 0", f.switcher.calls)
	}
}

// TestResolveSubagentBinding_RefusesTheMainModelAsGiven_Accounts_AC301513: the
// model the operator asked the main agent to run is part of what subagent
// requests must differ from. A vendor main with the Anthropic subagent id as its
// raw model would send every main request to the Anthropic subagent account.
func TestResolveSubagentBinding_RefusesTheMainModelAsGiven_Accounts_AC301513(t *testing.T) {
	f := newPoolFixture(t)
	ctx := context.Background()
	_, err := f.srv.resolveSubagentBinding(ctx, "claude", f.zai.Id, models.AnthropicPool, account.AnthropicSubagentModel)
	if codeOf(err) != connect.CodeInvalidArgument || !strings.Contains(err.Error(), "could not be told apart") {
		t.Fatalf("err = %v, want InvalidArgument naming the collision", err)
	}
	// A model that is not the subagent id leaves the choice valid.
	if _, err := f.srv.resolveSubagentBinding(ctx, "claude", f.zai.Id, models.AnthropicPool, "glm-5.1"); err != nil {
		t.Fatalf("an unrelated main model: %v", err)
	}
}

// TestBindNewChatPools_RefusesAChatModelTheSubagentPoolStamps_Accounts_AC301513:
// a new chat's explicit model counts, both against the subagent pool it chooses
// and against the one it inherits, and a chat that names no model runs the
// session's.
func TestBindNewChatPools_RefusesAChatModelTheSubagentPoolStamps_Accounts_AC301513(t *testing.T) {
	f := newMainChangeFixture(t)
	str := func(s string) *string { return &s }
	ctx := context.Background()
	bad := account.AnthropicSubagentModel

	t.Run("chosen subagent pool", func(t *testing.T) {
		var p domain.CreateAgentChatParams
		err := f.srv.bindNewChatPools(ctx, &pb.RecordChatRequest{SessionId: "s1", Pool: str("other"), SubagentPool: str(models.AnthropicPool)}, "claude", bad, &p)
		if codeOf(err) != connect.CodeInvalidArgument || !strings.Contains(err.Error(), "could not be told apart") {
			t.Fatalf("err = %v, want a collision refusal", err)
		}
		if p.AccountID != nil || p.Subagent != nil {
			t.Fatalf("a refusal must leave the params untouched, got %+v", p)
		}
	})
	t.Run("inherited subagent pool", func(t *testing.T) {
		f.sess.AccountID = &f.other.Id
		f.sess.SubagentPool, f.sess.SubagentAccountID, f.sess.SubagentModel = models.AnthropicPool, &f.anthropic.Id, account.AnthropicSubagentModel
		var p domain.CreateAgentChatParams
		err := f.srv.bindNewChatPools(ctx, &pb.RecordChatRequest{SessionId: "s1"}, "claude", bad, &p)
		if codeOf(err) != connect.CodeInvalidArgument || !strings.Contains(err.Error(), "could not be told apart") {
			t.Fatalf("a chat that only names a model and inherits the rest: %v, want a collision refusal", err)
		}
	})
	t.Run("model inherited from the session", func(t *testing.T) {
		f.sess.Model = bad
		var p domain.CreateAgentChatParams
		err := f.srv.bindNewChatPools(ctx, &pb.RecordChatRequest{SessionId: "s1", Pool: str("gamma"), SubagentPool: str(models.AnthropicPool)}, "claude", "", &p)
		if codeOf(err) != connect.CodeInvalidArgument {
			t.Fatalf("a chat with no model of its own runs the session's: %v, want a refusal", err)
		}
	})
}

func stringPtrDaemon(s string) *string { return &s }
