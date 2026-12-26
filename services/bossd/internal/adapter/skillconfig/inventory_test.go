package skillconfig

import (
	"encoding/json"
	"maps"
	"os"
	"path/filepath"
	"slices"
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

func TestResolveTrackerTeams(t *testing.T) {
	node := requireNode(t)
	resolve := func(config string) map[string]domain.RepoSetupField {
		t.Helper()
		dir := initGitRepo(t, "")
		if err := os.WriteFile(filepath.Join(dir, ".boss-skills.json"), []byte(config), 0o600); err != nil {
			t.Fatal(err)
		}
		fields := map[string]domain.RepoSetupField{}
		for _, field := range (&Runner{Node: node, Home: t.TempDir()}).ResolveRepoSetup(t.Context(), domain.RepoSetupRequest{Dir: dir, HasLinearKey: true}) {
			if field.ErrorMessage != "" {
				t.Fatal(field.ErrorMessage)
			}
			fields[field.Key] = field
		}
		return fields
	}

	if _, ok := resolve(`{"trackerConfig":{"linear":{"team":"Team"}}}`)[domain.RepoSetupKeyTrackerTeams]; ok {
		t.Error("a one-team config resolved a team list")
	}

	fields := resolve(`{"trackerConfig":{"linear":{"labels":{"agentBuild":"shared"},"teams":[
		{"team":"Issues","teamKey":"ISS","apiKeyEnv":"ISSUES_LINEAR_API_KEY","states":{"planned":"Queued"}},
		{"team":"Grows","teamKey":"GRO","apiKeyEnv":"LINEAR_API_KEY","labels":{"agentBuild":"own"}}]}}}`)
	if got := fields[domain.RepoSetupKeyTrackerReadiness].Value; got != "ready" {
		t.Errorf("readiness = %q, want ready", got)
	}
	if got := fields[domain.RepoSetupKeyTrackerTeam].Value; got != "Issues (ISS), Grows (GRO)" {
		t.Errorf("team = %q, want both named", got)
	}
	var teams []struct {
		TeamKey, APIKeyEnv string
		States             map[string]string
		Labels             []struct{ Role, Name string }
	}
	if err := json.Unmarshal([]byte(fields[domain.RepoSetupKeyTrackerTeams].Value), &teams); err != nil || len(teams) != 2 {
		t.Fatalf("teams = %+v, %v", teams, err)
	}
	for i, want := range []struct{ key, env, planned, agentBuild string }{
		{"ISS", "ISSUES_LINEAR_API_KEY", "Queued", "shared"},
		{"GRO", "LINEAR_API_KEY", "Todo", "own"},
	} {
		got := teams[i]
		if got.TeamKey != want.key || got.APIKeyEnv != want.env || got.States["planned"] != want.planned {
			t.Errorf("team %d = %+v, want %+v", i, got, want)
		}
		if roles := slices.Sorted(maps.Keys(got.States)); !slices.Equal(roles, []string{"inProgress", "inReview", "planned", "unplanned"}) {
			t.Errorf("team %d state roles = %v", i, roles)
		}
		if !slices.Contains(got.Labels, struct{ Role, Name string }{"agentBuild", want.agentBuild}) {
			t.Errorf("team %d labels = %v, want agentBuild=%s", i, got.Labels, want.agentBuild)
		}
	}
}
