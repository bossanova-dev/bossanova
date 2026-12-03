package setupcheck

import "testing"

func TestApplyPlan_BossInit_AC272603(t *testing.T) {
	cases := []struct {
		id      string
		status  Status
		fix     *Fix
		class   ApplyClass
		outcome ApplyOutcome
	}{
		{"repo-registered", StatusMissing, commandFix("boss init --register"), ApplyDaemon, ApplyOutcomeUnspecified},
		{"repo-registered", StatusOK, nil, ApplyDaemon, ApplyAlreadyOK},
		{"repo-registered", StatusBlocked, commandFix("boss init"), ApplyDaemon, ApplyRefusedBlocked},
		{"setup-script", StatusRecommended, agentTaskFix("write setup script"), ApplyAgentTask, ApplyRefusedAgentTask},
		{"skills-current", StatusOutdated, commandFix("boss skills sync"), ApplyRunCommand, ApplyRefusedRunCommand},
		{"gh-auth", StatusMissing, commandFix("gh auth login"), ApplyNeedsHuman, ApplyRefusedNeedsHuman},
		{"repo-trusted", StatusRecommended, commandFix("boss repo update r --trusted"), ApplyNeedsHuman, ApplyRefusedNeedsHuman},
		{"tracker-team", StatusMissing, agentTaskFix("choose team"), ApplyNeedsHuman, ApplyRefusedNeedsHuman},
		{"tmux-on-daemon-path", StatusMissing, commandFix("brew install tmux"), ApplyRunCommand, ApplyRefusedRunCommand},
		{"tmux-on-daemon-path", StatusMissing, agentTaskFix("install tmux"), ApplyAgentTask, ApplyRefusedAgentTask},
	}
	for _, tc := range cases {
		t.Run(tc.id, func(t *testing.T) {
			class, outcome, fix := Plan(Result{ID: tc.id, Status: tc.status, Fix: tc.fix})
			if class != tc.class || outcome != tc.outcome || fix != tc.fix {
				t.Fatalf("Plan = %v %v %v, want %v %v %v", class, outcome, fix, tc.class, tc.outcome, tc.fix)
			}
		})
	}
}

func TestApplyRegistry_BossInit_AC272603(t *testing.T) {
	for _, check := range Definitions() {
		class, ok := ClassOf(check.ID)
		if !ok || class == "" {
			t.Errorf("check %s has no apply class", check.ID)
		}
		if (check.ApplierID != "") != (class == ApplyDaemon || class == ApplyRepo) {
			t.Errorf("check %s has invalid applier %q", check.ID, check.ApplierID)
		}
	}
	if _, ok := ClassOf("unknown"); ok {
		t.Fatal("unknown check has a class")
	}
	ids := ApplierIDs()
	if len(ids) != 1 || ids[0] != "repo-registered" {
		t.Fatalf("appliers = %v", ids)
	}
}
