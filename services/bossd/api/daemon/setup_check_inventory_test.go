package server

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"

	"connectrpc.com/connect"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossd/internal/domain"
	"github.com/recurser/bossd/internal/setupcheck"
	"google.golang.org/protobuf/proto"
)

type inventoryReadError string

func (e inventoryReadError) Error() string { return "private transport detail" }
func (e inventoryReadError) Class() string { return string(e) }

type inventoryReaderStub struct {
	teams          []setupcheck.TrackerTeam
	states, labels []string
	failed         string
	err            error
	calls          []string
}

func (r *inventoryReaderStub) ListTeams(_ context.Context, key string) ([]setupcheck.TrackerTeam, error) {
	r.calls = append(r.calls, "teams")
	if r.failed == "teams" {
		return nil, r.err
	}
	return r.teams, nil
}
func (r *inventoryReaderStub) ListStates(_ context.Context, key, team string) ([]string, error) {
	r.calls = append(r.calls, "states")
	if r.failed == "states" {
		return nil, r.err
	}
	return r.states, nil
}
func (r *inventoryReaderStub) FindLabels(_ context.Context, key, team string, names []string) ([]string, error) {
	r.calls = append(r.calls, "labels")
	if r.failed == "labels" {
		return nil, r.err
	}
	return r.labels, nil
}
func (r *inventoryReaderStub) GitHubLabels(_ context.Context, repository string) ([]string, error) {
	r.calls = append(r.calls, "gh label list")
	if r.failed == "gh" {
		return nil, r.err
	}
	return append(append([]string{}, r.states...), r.labels...), nil
}

func TestListTrackerInventory_BossInit_AC276501_AC276502_AC276503_AC276504_AC276505(t *testing.T) {
	for _, tc := range []struct {
		name, tracker, failed, class                    string
		missingKey, missingTeam, caseOnly, missingLabel bool
		stateWant, labelWant                            pb.SetupCheckStatus
	}{
		{name: "linear", tracker: "linear"}, {name: "github", tracker: "github", caseOnly: true},
		{name: "case and missing", tracker: "linear", caseOnly: true, missingLabel: true, stateWant: pb.SetupCheckStatus_SETUP_CHECK_STATUS_MISSING, labelWant: pb.SetupCheckStatus_SETUP_CHECK_STATUS_MISSING},
		{name: "missing key", tracker: "linear", missingKey: true, stateWant: pb.SetupCheckStatus_SETUP_CHECK_STATUS_BLOCKED, labelWant: pb.SetupCheckStatus_SETUP_CHECK_STATUS_BLOCKED},
		{name: "team unavailable", tracker: "linear", missingTeam: true, stateWant: pb.SetupCheckStatus_SETUP_CHECK_STATUS_BLOCKED, labelWant: pb.SetupCheckStatus_SETUP_CHECK_STATUS_BLOCKED},
		{name: "unauthorized", tracker: "linear", failed: "teams", class: "unauthorized", stateWant: pb.SetupCheckStatus_SETUP_CHECK_STATUS_BLOCKED, labelWant: pb.SetupCheckStatus_SETUP_CHECK_STATUS_BLOCKED},
		{name: "states truncated", tracker: "linear", failed: "states", class: "truncated", stateWant: pb.SetupCheckStatus_SETUP_CHECK_STATUS_BLOCKED},
		{name: "labels failed", tracker: "linear", failed: "labels", class: "forbidden", labelWant: pb.SetupCheckStatus_SETUP_CHECK_STATUS_BLOCKED},
		{name: "github failed", tracker: "github", failed: "gh", class: "gh failed", stateWant: pb.SetupCheckStatus_SETUP_CHECK_STATUS_BLOCKED, labelWant: pb.SetupCheckStatus_SETUP_CHECK_STATUS_BLOCKED},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv, repos, _ := newSetupCheckTestServer(t, t.TempDir())
			repo := repos.repos[0]
			repo.LinearAPIKey = "sentinel-never-in-checks"
			repo.DefaultBaseBranch = "main"
			if tc.missingKey {
				repo.LinearAPIKey = ""
			}
			fields := repoCheckResolverFields()
			for i := range fields {
				switch fields[i].Key {
				case domain.RepoSetupKeyTracker:
					fields[i].Value = tc.tracker
				case domain.RepoSetupKeyTrackerTeam:
					fields[i].Value = "Example"
				}
			}
			fields = append(fields, domain.RepoSetupField{Key: domain.RepoSetupKeyTrackerStates, Value: `{"unplanned":"Todo","planned":"Todo","inProgress":"Todo","inReview":"In Review"}`}, domain.RepoSetupField{Key: domain.RepoSetupKeyTrackerLabels, Value: `[{"kind":"pipeline","role":"epic","name":"epic"}]`}, domain.RepoSetupField{Key: domain.RepoSetupKeyTrackerRepository, Value: "acme/app"})
			srv.repoSetup = &stubRepoSetupResolver{fields: fields}
			reader := &inventoryReaderStub{teams: []setupcheck.TrackerTeam{{ID: "team", Name: "Example", Key: "EX"}}, states: []string{"Todo", "In Review"}, labels: []string{"epic"}, failed: tc.failed, err: inventoryReadError(tc.class)}
			if tc.caseOnly {
				reader.states = []string{"todo", "In review"}
				reader.labels = []string{"EPIC"}
			}
			if tc.missingLabel {
				reader.labels = nil
			}
			if tc.missingTeam {
				reader.teams = nil
			}
			srv.setupProbes.Tracker = reader
			read := func() []*pb.SetupCheck {
				t.Helper()
				resp, err := srv.ListSetupChecks(t.Context(), connect.NewRequest(&pb.ListSetupChecksRequest{RepoId: repo.ID}))
				if err != nil {
					t.Fatal(err)
				}
				return resp.Msg.Checks
			}
			first, second := read(), read()
			for _, wanted := range []struct {
				id     string
				status pb.SetupCheckStatus
			}{{"tracker-states", tc.stateWant}, {"tracker-labels", tc.labelWant}} {
				got := findProtoCheck(t, first, wanted.id)
				want := wanted.status
				if want == 0 {
					want = pb.SetupCheckStatus_SETUP_CHECK_STATUS_OK
				}
				if got.Status != want {
					t.Fatalf("%s=%v want %v", wanted.id, got, want)
				}
				if !proto.Equal(got, findProtoCheck(t, second, wanted.id)) {
					t.Fatal("nondeterministic check")
				}
				if got.Evidence == "" || (want != pb.SetupCheckStatus_SETUP_CHECK_STATUS_OK && got.Fix == nil) {
					t.Fatalf("incomplete check %v", got)
				}
			}
			for _, check := range first {
				if strings.Contains(check.String(), "sentinel-never-in-checks") || strings.Contains(check.String(), "private transport detail") {
					t.Fatal("secret leaked")
				}
			}
			if tc.failed == "gh" {
				for _, id := range []string{"tracker-states", "tracker-labels"} {
					if !strings.Contains(findProtoCheck(t, first, id).Evidence, "gh label list") {
						t.Fatal("missing operation")
					}
				}
			}
			if tc.caseOnly && tc.tracker == "linear" {
				if !strings.Contains(findProtoCheck(t, first, "tracker-states").Evidence, "case match") {
					t.Fatal("case match omitted")
				}
				fix := findProtoCheck(t, first, "tracker-labels").Fix.GetAgentTask()
				if !strings.Contains(fix, "--tracker linear") || !strings.Contains(fix, "LINEAR_API_KEY") {
					t.Fatal("wrong label fix")
				}
			}
			if tc.missingKey {
				if len(reader.calls) != 0 {
					t.Fatal("read without key")
				}
			} else if tc.tracker == "github" {
				if !reflect.DeepEqual(reader.calls, []string{"gh label list", "gh label list"}) {
					t.Fatalf("calls=%v", reader.calls)
				}
			} else if !tc.missingTeam && tc.failed != "teams" {
				if !reflect.DeepEqual(reader.calls, []string{"teams", "states", "labels", "teams", "states", "labels"}) {
					t.Fatalf("calls=%v", reader.calls)
				}
			}
		})
	}
}

func TestInventoryErrorSanitization(t *testing.T) {
	for _, err := range []error{errors.New("secret"), inventoryReadError("secret")} {
		if got := inventoryListing("read", nil, err); got.ErrorClass != "request failed" {
			t.Fatalf("unsanitized error: %+v", got)
		}
	}
	for _, tc := range []struct {
		name, key string
		teams     []setupcheck.TrackerTeam
		want      string
		ok        bool
	}{
		{"Name", "key", []setupcheck.TrackerTeam{{ID: "1", Name: "Other", Key: "KEY"}, {ID: "2", Name: "Name"}}, "1", true},
		{"Name", "", []setupcheck.TrackerTeam{{ID: "1", Name: "Name"}, {ID: "2", Name: "NAME"}}, "2", false},
	} {
		id, ok := inventoryTeamID(tc.teams, tc.name, tc.key)
		if id != tc.want || ok != tc.ok {
			t.Fatalf("team=%s,%t want %s,%t", id, ok, tc.want, tc.ok)
		}
	}
}
