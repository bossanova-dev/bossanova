package session

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/recurser/bossalib/kit/config"
	"github.com/recurser/bossalib/models"
	"github.com/recurser/bossd/internal/domain"
)

// A repair resumes its chat; the chat's own effort must reach the launch rather
// than the session's.
func TestStartTmuxChat_ResumedChatKeepsItsOwnEffort(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping slow tmux test in -short; run make test-bossd for coverage")
	}
	ctx := context.Background()
	h := newStartTmuxChatHarness(t)
	h.sessions.sessions["sess-1"].EffectiveEffort = "high"
	h.chats.chatsBySession = map[string][]*domain.AgentChat{
		"sess-1": {{SessionID: "sess-1", AgentSessionID: "agent-1", AgentName: "claude", Effort: "low"}},
	}

	if _, err := h.lc.StartTmuxChat(ctx, "sess-1", ChatInput{Prompt: "/boss-repair", Delivery: DeliverySubmit, ResumeAgentSessionID: "agent-1"}, "title", HookOpts{}); err != nil {
		t.Fatalf("StartTmuxChat: %v", err)
	}
	if got := h.agentFake.LastBuildInteractiveCommand.GetEffort(); got != "low" {
		t.Fatalf("BuildInteractiveCommand effort = %q, want the chat's low", got)
	}
}

// Rotation restarts, account moves and stop paths spawn from the session's
// primary chat; a chat started at its own effort must keep it there too.
func TestEffectiveSpawnSession_KeepsThePrimaryChatsOwnEffort(t *testing.T) {
	settingsPath := filepath.Join(t.TempDir(), "settings.json")
	t.Setenv("BOSS_SETTINGS_PATH", settingsPath)
	if err := config.SaveTo(settingsPath, config.Settings{}); err != nil {
		t.Fatalf("seed settings: %v", err)
	}
	h := newStartTmuxChatHarness(t)
	agentSessionID := "agent-1"
	sess := &models.Session{ID: "sess-1", AgentName: "claude", EffectiveEffort: "high", AgentSessionID: &agentSessionID}

	for _, chat := range []*domain.AgentChat{
		{SessionID: "sess-1", AgentSessionID: agentSessionID, AgentName: "claude", Effort: "low"},
		{SessionID: "sess-1", AgentSessionID: agentSessionID, AgentName: "codex", Effort: "low"},
	} {
		h.chats.chatsBySession = map[string][]*domain.AgentChat{"sess-1": {chat}}
		if got := h.lc.effectiveSpawnSession(context.Background(), sess).EffectiveEffort; got != "low" {
			t.Errorf("%s chat: EffectiveEffort = %q, want the chat's low", chat.AgentName, got)
		}
	}
}
