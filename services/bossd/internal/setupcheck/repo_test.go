package setupcheck_test

import (
	"strings"
	"testing"

	"github.com/recurser/bossalib/kit/projectconfig"
	"github.com/recurser/bossd/internal/setupcheck"
)

func TestRepoCheckRegistration_BossInit_AC272304(t *testing.T) {
	ids := map[string]bool{}
	for _, id := range setupcheck.IDs() {
		ids[id] = true
	}
	for _, id := range []string{"repo-trusted", "setup-script", "serve-script", "command-build", "command-test", "command-lint", "tracker-chosen", "tracker-team", "merge-policy"} {
		if !ids[id] {
			t.Errorf("missing check %s", id)
		}
	}
	for _, stage := range projectconfig.DefaultFactoryStages() {
		if !ids["cron-"+stage.Stage] {
			t.Errorf("missing cron check %s", stage.Stage)
		}
	}
	for _, r := range setupcheck.Evaluate(setupcheck.Facts{WorkspacePath: "/unregistered"}) {
		if r.ID == "repo-trusted" || strings.HasPrefix(r.ID, "cron-") {
			if r.Status != setupcheck.StatusBlocked || r.Fix == nil || !strings.Contains(r.Fix.Command, "boss init --register") {
				t.Errorf("unregistered result %+v", r)
			}
		}
	}
}

func healthyRepoFacts() setupcheck.Facts {
	return setupcheck.Facts{RepoRegistered: true, RepoID: "repo-1", Tracker: setupcheck.TrackerFacts{
		Inventory: setupcheck.TrackerInventory{HasKey: true, States: map[string]string{"unplanned": "Todo", "planned": "Todo", "inProgress": "Todo", "inReview": "Todo"}, Labels: []setupcheck.TrackerLabel{{Role: "epic", Name: "epic"}}, StateListing: setupcheck.TrackerListing{Read: true, Names: []string{"Todo"}}, LabelListing: setupcheck.TrackerListing{Read: true, Names: []string{"epic"}}},
		MCPServer: "linear", BaseBranch: "main", Harnesses: map[string]setupcheck.HarnessFact{
			"claude-code": {BaseFound: true, BaseData: []byte(`{"mcpServers":{"linear":{}}}`)},
			"codex":       {BaseFound: true, BaseData: []byte("[mcp_servers.linear]\n")},
		},
	}, Repo: setupcheck.RepoFacts{
		IsTrusted: true, SetupScript: "pnpm install", ServeScript: "pnpm dev", Tracker: "linear", TrackerTeam: "Example", TrackerReadiness: "ready", MergePolicy: "rules",
		Commands: map[string]setupcheck.CommandFact{"build": {Value: "make build", Source: "detected"}, "test": {Value: "make test", Source: "skills_config"}, "lint": {Value: "make lint", Source: "default"}},
		Crons:    map[string]setupcheck.CronFact{"plan": {Enabled: []string{"plan"}}, "build": {Enabled: []string{"build"}}, "verify": {Enabled: []string{"verify"}}, "retro": {Enabled: []string{"retro"}}},
	}}
}

func TestRepoCheckBranches_BossInit_AC272301_BossInit_AC272302_BossInit_AC272303_BossInit_AC272304_BossInit_AC272305(t *testing.T) {
	cases := []struct {
		id            string
		change        func(*setupcheck.Facts)
		want          setupcheck.Status
		evidence, fix string
	}{
		{"repo-trusted", func(f *setupcheck.Facts) { f.Repo.IsTrusted = false }, setupcheck.StatusRecommended, "not trusted", "repo-1 --trusted"},
		{"setup-script", func(f *setupcheck.Facts) { f.Repo.SetupScript = "" }, setupcheck.StatusRecommended, "no setup-script", "repo-1 --setup-script"},
		{"serve-script", func(f *setupcheck.Facts) { f.Repo.ServeScript = " " }, setupcheck.StatusRecommended, "no serve-script", "repo-1 --serve-script"},
		{"command-build", func(f *setupcheck.Facts) { delete(f.Repo.Commands, "build") }, setupcheck.StatusMissing, "no effective", "commands.build"},
		{"command-test", func(f *setupcheck.Facts) { delete(f.Repo.Commands, "test") }, setupcheck.StatusMissing, "no effective", "commands.test"},
		{"command-lint", func(f *setupcheck.Facts) { delete(f.Repo.Commands, "lint") }, setupcheck.StatusRecommended, "no effective", "commands.lint"},
		{"tracker-chosen", func(f *setupcheck.Facts) { f.Repo.TrackerReadiness = "unconfigured" }, setupcheck.StatusMissing, "unconfigured", "boss init"},
		{"tracker-team", func(f *setupcheck.Facts) { f.Repo.TrackerReadiness = "unconfigured" }, setupcheck.StatusBlocked, "choose a tracker", "boss init"},
		{"tracker-team", func(f *setupcheck.Facts) { f.Repo.TrackerReadiness = "needs-team" }, setupcheck.StatusMissing, "no team", "boss init --merge --team <name>"},
		{"merge-policy", func(f *setupcheck.Facts) { f.Repo.MergePolicy = "default" }, setupcheck.StatusRecommended, "default", "verifyDefaults.merge.auto"},
		{"merge-policy", func(f *setupcheck.Facts) { f.Repo.MergePolicy = "brake" }, setupcheck.StatusRecommended, "brake", "** verifyDefaults.alwaysHumanPaths"},
		{"cron-retro", func(f *setupcheck.Facts) {
			f.Repo.Crons["retro"] = setupcheck.CronFact{Disabled: []string{"weekly-retro"}}
		}, setupcheck.StatusRecommended, "disabled: weekly-retro", "boss init --cron retro"},
		{"cron-plan", func(f *setupcheck.Facts) { delete(f.Repo.Crons, "plan") }, setupcheck.StatusRecommended, "no enabled", "boss init --cron plan"},
	}
	for _, tc := range cases {
		t.Run(tc.id+tc.evidence, func(t *testing.T) {
			f := healthyRepoFacts()
			healthy := resultByID(t, setupcheck.Evaluate(f), tc.id)
			if healthy.Status != setupcheck.StatusOK {
				t.Errorf("healthy %s=%+v", tc.id, healthy)
			}
			tc.change(&f)
			r := resultByID(t, setupcheck.Evaluate(f), tc.id)
			assertValidNonOKFix(t, r)
			if r.Status != tc.want || !strings.Contains(r.Evidence, tc.evidence) || !strings.Contains(r.Fix.Command+r.Fix.AgentTask, tc.fix) {
				t.Errorf("result=%+v fix=%+v", r, r.Fix)
			}
		})
	}
	for _, id := range []string{"command-build", "command-test", "command-lint"} {
		r := resultByID(t, setupcheck.Evaluate(healthyRepoFacts()), id)
		if !strings.Contains(r.Evidence, "make ") || !strings.Contains(r.Evidence, "source:") {
			t.Errorf("command evidence=%q", r.Evidence)
		}
	}
	for _, source := range []string{"resolver", "crons", "registration"} {
		t.Run(source, func(t *testing.T) {
			f := healthyRepoFacts()
			switch source {
			case "resolver":
				f.Repo.ResolverError = "node failed"
			case "crons":
				f.Repo.CronError = "store failed"
			case "registration":
				f.RepoUnreadable = "repo store failed"
			}
			for _, r := range setupcheck.Evaluate(f) {
				if r.ID == "repo-registered" || r.Area == setupcheck.AreaMachine {
					continue
				}
				blocked := source == "registration" || (source == "crons" && strings.HasPrefix(r.ID, "cron-")) || (source == "resolver" && (strings.HasPrefix(r.ID, "command-") || strings.HasPrefix(r.ID, "tracker-") || r.ID == "merge-policy"))
				want := setupcheck.StatusOK
				if blocked {
					want = setupcheck.StatusBlocked
				}
				if r.Status != want {
					t.Errorf("%s %s=%v want %v", source, r.ID, r.Status, want)
				}
				assertValidNonOKFix(t, r)
			}
		})
	}
}
