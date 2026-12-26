package setupcheck

import "testing"

func TestTrackerInventoryRegistered_BossInit_AC276501(t *testing.T) {
	for _, id := range []string{"tracker-states", "tracker-labels"} {
		found := false
		for _, r := range Evaluate(Facts{}) {
			if r.ID == id {
				found = true
				if r.Status != StatusBlocked || r.Evidence == "" || r.Fix == nil {
					t.Fatalf("invalid check: %+v", r)
				}
			}
		}
		if !found {
			t.Errorf("missing check %s", id)
		}
	}
}

func TestTrackerInventoryBranches_BossInit_AC276502_AC276503_AC276504(t *testing.T) {
	for _, tracker := range []string{"linear", "github"} {
		for _, tc := range []struct {
			name           string
			change         func(*Facts)
			states, labels Status
		}{
			{"healthy", func(*Facts) {}, StatusOK, StatusOK},
			{"case", func(f *Facts) {
				f.Tracker.Inventory.StateListing.Names = []string{"todo"}
				f.Tracker.Inventory.LabelListing.Names = []string{"EPIC"}
			}, StatusMissing, StatusMissing},
			{"empty state", func(f *Facts) { f.Tracker.Inventory.States["inReview"] = "" }, StatusMissing, StatusOK},
			{"missing state", func(f *Facts) { f.Tracker.Inventory.StateListing.Names = nil }, StatusMissing, StatusOK},
			{"missing label", func(f *Facts) { f.Tracker.Inventory.LabelListing.Names = nil }, StatusOK, StatusMissing},
			{"unregistered", func(f *Facts) { f.RepoRegistered = false }, StatusBlocked, StatusBlocked},
			{"resolver", func(f *Facts) { f.Repo.ResolverError = "resolver failed" }, StatusBlocked, StatusBlocked},
			{"unconfigured", func(f *Facts) { f.Repo.TrackerReadiness = "unconfigured" }, StatusBlocked, StatusBlocked},
			{"team", func(f *Facts) { f.Repo.TrackerTeam = ""; f.Repo.TrackerReadiness = "needs-team" }, StatusBlocked, StatusBlocked},
			{"key", func(f *Facts) { f.Tracker.Inventory.HasKey = false }, StatusBlocked, StatusBlocked},
			{"unresolved", func(f *Facts) { f.Tracker.Inventory.TeamError = "team unavailable" }, StatusBlocked, StatusBlocked},
			{"withheld", func(f *Facts) { f.Tracker.Inventory.KeyWithheld = "key withheld" }, StatusBlocked, StatusBlocked},
			{"unauthorized", func(f *Facts) { f.Tracker.Inventory.StateListing.ErrorClass = "unauthorized" }, StatusBlocked, StatusOK},
			{"forbidden", func(f *Facts) { f.Tracker.Inventory.LabelListing.ErrorClass = "forbidden" }, StatusOK, StatusBlocked},
			{"states truncated", func(f *Facts) { f.Tracker.Inventory.StateListing.ErrorClass = "truncated" }, StatusBlocked, StatusOK},
			{"labels failed", func(f *Facts) { f.Tracker.Inventory.LabelListing.ErrorClass = "request failed" }, StatusOK, StatusBlocked},
			{"unread", func(f *Facts) {
				f.Tracker.Inventory.StateListing.Read = false
				f.Tracker.Inventory.LabelListing.Read = false
			}, StatusBlocked, StatusBlocked},
		} {
			t.Run(tracker+"/"+tc.name, func(t *testing.T) {
				f := Facts{RepoRegistered: true, Repo: RepoFacts{Tracker: tracker, TrackerTeam: "Team", TrackerReadiness: "ready"}, Tracker: TrackerFacts{BaseBranch: "main", Inventory: TrackerInventory{
					HasKey: true, States: map[string]string{"unplanned": "Todo", "planned": "Todo", "inProgress": "Todo", "inReview": "Todo"}, Labels: []TrackerLabel{{Kind: "pipeline", Role: "epic", Name: "epic"}},
					StateListing: TrackerListing{Read: true, Names: []string{"Todo"}, Op: "states"}, LabelListing: TrackerListing{Read: true, Names: []string{"epic"}, Op: "labels"},
				}}}
				tc.change(&f)
				states, labels := tc.states, tc.labels
				if tracker == "github" {
					switch tc.name {
					case "case":
						states = StatusOK
						labels = StatusOK
					case "team", "key", "withheld":
						states = StatusOK
						labels = StatusOK
					}
				}
				for _, want := range []struct {
					id     string
					status Status
				}{{"tracker-states", states}, {"tracker-labels", labels}} {
					for _, got := range Evaluate(f) {
						if got.ID != want.id {
							continue
						}
						if got.Status != want.status || got.Evidence == "" {
							t.Fatalf("%s got=%+v want=%v", want.id, got, want.status)
						}
						if got.Status != StatusOK && (got.Fix == nil || got.Recommendation == "") {
							t.Fatalf("missing fix: %+v", got)
						}
					}
				}
			})
		}
	}
}

func TestTrackerInventoryKeyWithheldFix_BossInit_AC309802(t *testing.T) {
	for _, tc := range []struct {
		trusted     bool
		wantKind    FixKind
		wantCommand string
	}{
		{false, FixKindCommand, "boss repo update repo-1 --trusted"},
		{true, FixKindAgentTask, ""},
	} {
		// A repo that lists several teams has neither a single team nor its key.
		f := Facts{RepoRegistered: true, RepoID: "repo-1", Repo: RepoFacts{IsTrusted: tc.trusted, Tracker: "linear", TrackerReadiness: "ready"}, Tracker: TrackerFacts{Inventory: TrackerInventory{KeyWithheld: "key withheld"}}}
		for _, got := range Evaluate(f) {
			if got.ID != "tracker-states" && got.ID != "tracker-labels" {
				continue
			}
			if got.Evidence != "key withheld" || got.Fix == nil || got.Fix.Kind != tc.wantKind || got.Fix.Command != tc.wantCommand {
				t.Errorf("trusted=%t %s = %+v fix %+v", tc.trusted, got.ID, got, got.Fix)
			}
		}
	}
}
