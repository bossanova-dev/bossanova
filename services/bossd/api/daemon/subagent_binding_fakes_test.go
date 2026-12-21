package server

import (
	"context"
	"testing"

	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/models"
	"github.com/recurser/bossd/internal/db"
	"github.com/recurser/bossd/internal/domain"
)

// The daemon's chat-store port requires SetSubagentBinding, so every chat fake
// carries it. None of these tests binds a pool.

func (f *chatStoreFake) SetSubagentBinding(context.Context, string, *models.SubagentBinding) error {
	return nil
}

func (f *accountEnvChatStoreFake) SetSubagentBinding(context.Context, string, *models.SubagentBinding) error {
	return nil
}

func (s *deferralChatStore) SetSubagentBinding(context.Context, string, *models.SubagentBinding) error {
	return nil
}

func (f *listSessionsAgentChatStoreFake) SetSubagentBinding(context.Context, string, *models.SubagentBinding) error {
	return nil
}

func (f *switchChatStoreFake) SetSubagentBinding(context.Context, string, *models.SubagentBinding) error {
	return nil
}

func (f *callbackChatLookupFake) SetSubagentBinding(context.Context, string, *models.SubagentBinding) error {
	return nil
}

func (f *deleteChatStoreFake) SetSubagentBinding(context.Context, string, *models.SubagentBinding) error {
	return nil
}

func (s *keepCurrentChatStore) SetSubagentBinding(context.Context, string, *models.SubagentBinding) error {
	return nil
}

func (f *recordChatStoreFake) SetSubagentBinding(context.Context, string, *models.SubagentBinding) error {
	return nil
}

func (s *backgroundDiscoveryChatStore) SetSubagentBinding(context.Context, string, *models.SubagentBinding) error {
	return nil
}

func (f *primaryChatIdentityStoreFake) SetSubagentBinding(context.Context, string, *models.SubagentBinding) error {
	return nil
}

func (f *repairChatStoreFake) SetSubagentBinding(context.Context, string, *models.SubagentBinding) error {
	return nil
}

func (f *waitingChatListFake) SetSubagentBinding(context.Context, string, *models.SubagentBinding) error {
	return nil
}

func (f *updateChatTitleStoreFake) SetSubagentBinding(context.Context, string, *models.SubagentBinding) error {
	return nil
}

// dbChatStore lifts a db.AgentChatStore fake (whose interface has no subagent
// binding) onto the daemon's chat port.
type dbChatStore struct{ db.AgentChatStore }

func (dbChatStore) SetSubagentBinding(context.Context, string, *models.SubagentBinding) error {
	return nil
}

// TestSubagentPoolReadBack_Accounts_AC301520: the daemon's session and chat
// messages carry the subagent pool and model id a UI shows, and a chat's own
// pool keeps "inherits the session's" (absent) apart from "the main pool"
// (present, empty).
func TestSubagentPoolReadBack_Accounts_AC301520(t *testing.T) {
	sess := SessionToProto(&models.Session{ID: "s", SubagentPool: "deepseek", SubagentModel: "deepseek-chat"})
	if sess.GetSubagentPool() != "deepseek" || sess.GetSubagentModel() != "deepseek-chat" {
		t.Fatalf("session = %q / %q", sess.GetSubagentPool(), sess.GetSubagentModel())
	}
	if plain := SessionToProto(&models.Session{ID: "p"}); plain.GetSubagentPool() != "" || plain.GetSubagentModel() != "" {
		t.Fatalf("a session without a pool reads %q / %q", plain.GetSubagentPool(), plain.GetSubagentModel())
	}

	own := "zai"
	explicitMain := ""
	mk := func(pool *string, model string) *pb.AgentChat {
		return agentChatToProto(&domain.AgentChat{ID: "c", SessionID: "s", AgentSessionID: "a", SubagentPool: pool, SubagentModel: model})
	}
	if c := mk(&own, "glm-5.1"); c.SubagentPool == nil || c.GetSubagentPool() != "zai" || c.GetSubagentModel() != "glm-5.1" {
		t.Fatalf("own pool chat = %v / %q", c.SubagentPool, c.GetSubagentModel())
	}
	if c := mk(&explicitMain, ""); c.SubagentPool == nil || c.GetSubagentPool() != "" {
		t.Fatalf("an explicit main pool must stay present and empty, got %v", c.SubagentPool)
	}
	if c := mk(nil, ""); c.SubagentPool != nil {
		t.Fatalf("a chat that inherits must leave the pool absent, got %q", c.GetSubagentPool())
	}
}
