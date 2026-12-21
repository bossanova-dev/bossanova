package newsession

import (
	"strings"
	"testing"

	pb "github.com/recurser/bossalib/gen/bossanova/v1"
)

// claudeClientWithRepoDefault is claudeClient whose one repo defaults its
// subagents to repoDefault.
func claudeClientWithRepoDefault(repoDefault string, pools ...string) *stubClient {
	sc := claudeClient(pools...)
	sc.repos = []*pb.Repo{{Id: "repo-1", DisplayName: "alpha", LocalPath: "/path/alpha", DefaultBaseBranch: "main", DefaultSubagentPool: repoDefault}}
	return sc
}

// toSubagentStep takes the main pool's first row and lands on the subagent picker.
func toSubagentStep(t *testing.T, sc *stubClient) Model {
	t.Helper()
	m := enter(t, driveToPoolStep(t, sc))
	if m.phase != newSessionPhaseSubagentPoolSelect {
		t.Fatalf("phase = %d, want the subagent picker", m.phase)
	}
	return m
}

func TestPoolStep_RepoDefaultLeadsAndSendsNothing(t *testing.T) {
	sc := claudeClientWithRepoDefault("glm", "glm", "deepseek")
	m := toSubagentStep(t, sc)

	view := m.View().Content
	rowOrder(t, view, "Repo default (glm)", "Same as main agent", "deepseek")
	if strings.Count(view, "glm") != 1 {
		t.Errorf("the default's own pool is offered twice:\n%s", view)
	}

	m = enter(t, m) // Repo default (glm)
	req := createdRequest(t, sc, m)
	if req.SubagentPool != nil {
		t.Fatalf("subagent_pool = %q, want unset so the daemon applies the repo default", req.GetSubagentPool())
	}
}

func TestPoolStep_SameAsMainAgentOverridesTheRepoDefault(t *testing.T) {
	sc := claudeClientWithRepoDefault("glm", "glm", "deepseek")
	m := down(t, toSubagentStep(t, sc)) // Same as main agent
	m = enter(t, m)

	req := createdRequest(t, sc, m)
	if req.SubagentPool == nil || req.GetSubagentPool() != "" {
		t.Fatalf("subagent_pool = %v, want an explicit empty value", req.SubagentPool)
	}
}

func TestPoolStep_ExplicitSubagentPoolBeatsTheRepoDefault(t *testing.T) {
	sc := claudeClientWithRepoDefault("glm", "glm", "deepseek")
	m := down(t, down(t, toSubagentStep(t, sc))) // deepseek
	m = enter(t, m)

	if got := createdRequest(t, sc, m).GetSubagentPool(); got != "deepseek" {
		t.Fatalf("subagent_pool = %q, want deepseek", got)
	}
}

func TestPoolStep_NoRepoDefaultKeepsTheRowsAndSendsNothing(t *testing.T) {
	sc := claudeClient("glm", "deepseek")
	m := toSubagentStep(t, sc)

	view := m.View().Content
	if strings.Contains(view, "Repo default") {
		t.Errorf("a repo without a default offers one:\n%s", view)
	}
	rowOrder(t, view, "Same as main agent", "deepseek", "glm")

	if req := createdRequest(t, sc, enter(t, m)); req.SubagentPool != nil {
		t.Fatalf("subagent_pool = %q, want unset", req.GetSubagentPool())
	}
}

// A default the daemon cannot apply (its pool is gone, or it is the main
// agent's own) is not offered as the first row.
func TestPoolStep_RepoDefaultThatCannotApplyIsNotOffered(t *testing.T) {
	t.Run("pool no longer listed", func(t *testing.T) {
		m := toSubagentStep(t, claudeClientWithRepoDefault("gone", "glm"))
		if view := m.View().Content; strings.Contains(view, "Repo default") {
			t.Errorf("offers a default pool the daemon does not have:\n%s", view)
		}
	})
	t.Run("same as the main agent's pool", func(t *testing.T) {
		sc := claudeClientWithRepoDefault("glm", "glm", "deepseek")
		m := down(t, down(t, driveToPoolStep(t, sc))) // main pool: glm
		m = enter(t, m)
		view := m.View().Content
		if strings.Contains(view, "Repo default") {
			t.Errorf("offers the main pool as the subagent default:\n%s", view)
		}
		if req := createdRequest(t, sc, enter(t, m)); req.SubagentPool != nil || req.GetPool() != "glm" {
			t.Fatalf("pool %q subagent_pool %v, want glm with no subagent pool", req.GetPool(), req.SubagentPool)
		}
	})
}

func TestPoolStep_CompanionAgentGetsTheRepoDefaultRow(t *testing.T) {
	sc := companionClient("codex", "glm", "deepseek")
	sc.repos = claudeClientWithRepoDefault("glm").repos
	m := driveToPoolStep(t, sc)
	if m.phase != newSessionPhaseSubagentPoolSelect {
		t.Fatalf("phase = %d, want the subagent picker", m.phase)
	}
	rowOrder(t, m.View().Content, "Repo default (glm)", "Anthropic", "deepseek")

	if req := createdRequest(t, sc, enter(t, m)); req.SubagentPool != nil {
		t.Fatalf("subagent_pool = %q, want unset", req.GetSubagentPool())
	}
	m = enter(t, down(t, driveToPoolStep(t, sc))) // Anthropic: the explicit empty value
	if req := createdRequest(t, sc, m); req.SubagentPool == nil || req.GetSubagentPool() != "" {
		t.Fatalf("subagent_pool = %v, want an explicit empty value", req.SubagentPool)
	}
}
