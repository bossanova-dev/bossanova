package skillconfig

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/recurser/bossd/internal/domain"
)

func TestResolveTrackerInventory_BossInit_AC276503(t *testing.T) {
	node := requireNode(t)
	for _, tc := range []struct {
		name, config         string
		wantState, wantLabel string
		github               bool
	}{
		{"linear", `{"trackerConfig":{"linear":{"team":"Team"}}}`, "Todo", "agent-build", false},
		{"overrides", `{"trackerConfig":{"linear":{"team":"Team","states":{"planned":"Queued"},"labels":{"agentBuild":"build-me","bug":"not-required"}}}}`, "Queued", "build-me", false},
		{"github", `{"adapters":{"tracker":"github"},"trackerConfig":{"github":{"repository":"acme/app"}}}`, "boss:todo", "agent-build", true},
		{"github aliases", `{"adapters":{"tracker":"github"},"trackerConfig":{"github":{"repository":"acme/app","labels":{"agentBuild":"boss:todo","bug":"not-required"}}}}`, "boss:todo", "boss:todo", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := initGitRepo(t, "")
			if err := os.WriteFile(filepath.Join(dir, ".boss-skills.json"), []byte(tc.config), 0600); err != nil {
				t.Fatal(err)
			}
			fields := fieldMap(t, (&Runner{Node: node, Home: t.TempDir()}).ResolveRepoSetup(t.Context(), domain.RepoSetupRequest{Dir: dir}))
			var states map[string]string
			var labels []struct{ Kind, Role, Name string }
			if err := json.Unmarshal([]byte(fields[domain.RepoSetupKeyTrackerStates].Value), &states); err != nil {
				t.Fatal(err)
			}
			if states["planned"] != tc.wantState || len(states) != 4 {
				t.Fatalf("states=%v", states)
			}
			if err := json.Unmarshal([]byte(fields[domain.RepoSetupKeyTrackerLabels].Value), &labels); err != nil {
				t.Fatal(err)
			}
			found := false
			for _, label := range labels {
				if label.Role == "bug" || label.Kind == "state" {
					t.Fatalf("content/state required: %v", labels)
				}
				if label.Role == "agentBuild" {
					found = label.Name == tc.wantLabel
				}
			}
			if !found || len(labels) < 5 {
				t.Fatalf("labels=%v", labels)
			}
			if tc.github && fields[domain.RepoSetupKeyTrackerRepository].Value != "acme/app" {
				t.Fatal("missing repository")
			}
		})
	}
}
