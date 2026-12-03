package skillconfig

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/recurser/bossd/internal/domain"
)

func TestResolveRepoSetupCheckPolicies_BossInit_AC272303(t *testing.T) {
	node := requireNode(t)
	home := t.TempDir()
	cases := []struct{ name, config, readiness, policy string }{
		{"unconfigured", `{"adapters":{"tracker":"github"}}`, "unconfigured", "default"},
		{"linear without team", `{"trackerConfig":{"linear":{"mcpServer":"linear"}}}`, "needs-team", "default"},
		{"linear with team", `{"trackerConfig":{"linear":{"mcpServer":"linear","team":"Example"}}}`, "ready", "default"},
		{"github without team", `{"adapters":{"tracker":"github"},"trackerConfig":{"github":{"repository":"acme/app"}}}`, "ready", "default"},
		{"merge rules", `{"verifyDefaults":{"merge":{"auto":[{"level":"high"}]}}}`, "", "rules"},
		{"brake overrides rules", `{"verifyDefaults":{"alwaysHumanPaths":[{"glob":"**","label":"manual"}],"merge":{"auto":[{"level":"high"}]}}}`, "", "brake"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := initGitRepo(t, "")
			if err := os.WriteFile(filepath.Join(dir, ".boss-skills.json"), []byte(tc.config), 0600); err != nil {
				t.Fatal(err)
			}
			fields := (&Runner{Node: node, Home: home}).ResolveRepoSetup(context.Background(), domain.RepoSetupRequest{Dir: dir})
			got := map[string]domain.RepoSetupField{}
			for _, f := range fields {
				if f.ErrorMessage != "" {
					t.Fatalf("resolve: %s", f.ErrorMessage)
				}
				got[f.Key] = f
			}
			if tc.readiness != "" && got["tracker_readiness"].Value != tc.readiness {
				t.Errorf("readiness=%q want %q", got["tracker_readiness"].Value, tc.readiness)
			}
			if got["merge_policy"].Value != tc.policy {
				t.Errorf("policy=%q want %q", got["merge_policy"].Value, tc.policy)
			}
		})
	}
}

func TestResolveRepoSetupReadinessDefaults(t *testing.T) {
	node := requireNode(t)
	dir := initGitRepo(t, "")
	home := t.TempDir()
	want := runDirectLoadSkillConfig(t, node, dir, home)["tracker_readiness"]
	fields := (&Runner{Node: node, Home: home}).ResolveRepoSetup(t.Context(), domain.RepoSetupRequest{Dir: dir})
	got := fieldMap(t, fields)[domain.RepoSetupKeyTrackerReadiness]
	if want == "" || got.Value != want {
		t.Fatalf("readiness=%+v want module default %q", got, want)
	}
}
