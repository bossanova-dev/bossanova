package session

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/recurser/bossalib/kit/config"
	"github.com/recurser/bossalib/machine"
	"github.com/recurser/bossalib/models"
	"github.com/recurser/bossd/internal/domain"
	"github.com/rs/zerolog"
)

func TestStageModelByPrompt(t *testing.T) {
	settingsPath := filepath.Join(t.TempDir(), "settings.json")
	t.Setenv("BOSS_SETTINGS_PATH", settingsPath)

	for _, tc := range []struct{ agent, prompt, want string }{
		{"claude", "/boss-plan", "sonnet"},
		{"claude", "/boss-verify 12 --claim abc", "sonnet"},
		{"claude", "/boss-repair", "sonnet"},
		{"claude", "/boss-build headless", ""},
		{"claude", "/boss-epic BOS-1", ""},
		{"claude", "fix the boss-plan bug", ""},
		{"codex", "/boss-plan", ""},
	} {
		if got := defaultStageModel(tc.agent, promptStage(tc.prompt)); got != tc.want {
			t.Errorf("%s %q: model = %q, want %q", tc.agent, tc.prompt, got, tc.want)
		}
	}

	if err := config.SaveTo(settingsPath, config.Settings{Plugins: []config.PluginConfig{{
		Name: "claude", Enabled: true, Config: map[string]string{"model": "opus"},
	}}}); err != nil {
		t.Fatalf("seed settings: %v", err)
	}
	if got := defaultStageModel("claude", "plan"); got != "" {
		t.Errorf("model with a pinned plugin model = %q, want \"\"", got)
	}
}

// The session's model belongs to its main chat, not to a repair chat in it.
func TestStartTmuxChat_RepairChatDefaultsToSonnet(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping slow tmux test in -short; run make test-bossd for coverage")
	}
	t.Setenv("BOSS_SETTINGS_PATH", filepath.Join(t.TempDir(), "settings.json"))
	h := newStartTmuxChatHarness(t)
	h.sessions.sessions["sess-1"].Model = "opus[1m]"

	input := ChatInput{Prompt: "/boss-repair", Delivery: DeliverySubmit, Role: domain.AgentChatRoleRepair}
	if _, err := h.lc.StartTmuxChat(context.Background(), "sess-1", input, "title", HookOpts{}); err != nil {
		t.Fatalf("StartTmuxChat: %v", err)
	}
	if got := h.agentFake.LastBuildInteractiveCommand.GetModel(); got != "sonnet" {
		t.Fatalf("BuildInteractiveCommand model = %q, want sonnet", got)
	}
}

// A detached run has two launch routes: a tmux pane, or headless without tmux.
// Both put the stage default on the chat and leave the session unnamed.
func TestDetachedPlanRunDefaultsToSonnet(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping slow tmux test in -short; run make test-bossd for coverage")
	}
	t.Setenv("BOSS_SETTINGS_PATH", filepath.Join(t.TempDir(), "settings.json"))
	ctx := context.Background()

	h := newStartTmuxChatHarness(t)
	sess := h.sessions.sessions["sess-1"]
	sess.Plan = "/boss-plan"
	if _, err := h.lc.startTmuxChat(ctx, "sess-1", StartSessionOpts{Detach: true}, sess, nil); err != nil {
		t.Fatalf("startTmuxChat: %v", err)
	}
	if got := h.agentFake.LastBuildInteractiveCommand.GetModel(); got != "sonnet" {
		t.Errorf("tmux: BuildInteractiveCommand model = %q, want sonnet", got)
	}
	if got := h.chats.createCalls[0].Model; got != "sonnet" || sess.Model != "" {
		t.Errorf("tmux: chat model = %q, session model = %q, want sonnet and unnamed", got, sess.Model)
	}

	sessions, repos, chats, runner := newMockSessionStore(), newMockRepoStore(), &mockAgentChatStore{}, newMockAgentRunner()
	repos.repos["repo-1"] = &models.Repo{ID: "repo-1", LocalPath: "/tmp/repo", DefaultBaseBranch: "main", WorktreeBaseDir: "/tmp/worktrees"}
	sessions.sessions["sess-1"] = &models.Session{
		ID: "sess-1", RepoID: "repo-1", Title: "plan", Plan: "/boss-plan", BaseBranch: "main",
		AgentName: "claude", State: machine.CreatingWorktree,
	}
	lc := newTestLifecycle(sessions, repos, chats, nil, &mockWorktreeManager{}, runner, nil, newMockVCSProvider(), zerolog.Nop())
	if err := lc.StartSession(ctx, "sess-1", StartSessionOpts{Detach: true}); err != nil {
		t.Fatalf("StartSession: %v", err)
	}
	awaitDraftPR(t, lc, "sess-1")
	if got := runner.started[0].model; got != "sonnet" {
		t.Errorf("headless: launch model = %q, want sonnet", got)
	}
	if got := chats.createCalls[0].Model; got != "sonnet" {
		t.Errorf("headless: chat model = %q, want sonnet", got)
	}
}
