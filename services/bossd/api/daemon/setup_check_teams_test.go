package server

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"connectrpc.com/connect"

	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossd/internal/domain"
	"github.com/recurser/bossd/internal/setupcheck"
)

type workspaceReader struct {
	workspaces map[string]workspace
	endpoint   string // the only URL that answers
}

type workspace struct {
	team   setupcheck.TrackerTeam
	states []string
	labels []string
}

func (r workspaceReader) ListTeams(_ context.Context, endpoint, key string) ([]setupcheck.TrackerTeam, error) {
	w, ok := r.workspaces[key]
	if !ok || endpoint != r.endpoint {
		return nil, inventoryReadError("unauthorized")
	}
	return []setupcheck.TrackerTeam{w.team}, nil
}

func (r workspaceReader) ListStates(_ context.Context, endpoint, key, _ string) ([]string, error) {
	if endpoint != r.endpoint {
		return nil, inventoryReadError("unauthorized")
	}
	return r.workspaces[key].states, nil
}

func (r workspaceReader) FindLabels(_ context.Context, endpoint, key, _ string, _ []string) ([]string, error) {
	if endpoint != r.endpoint {
		return nil, inventoryReadError("unauthorized")
	}
	return r.workspaces[key].labels, nil
}

func (workspaceReader) GitHubLabels(context.Context, string) ([]string, error) {
	return nil, errors.New("not a GitHub tracker")
}

func teamsJSON(entries ...string) string {
	for i, entry := range entries {
		name, env, _ := strings.Cut(entry, "=")
		entries[i] = `{"team":"` + name + ` team","teamKey":"` + name + `","apiKeyEnv":"` + env + `","states":{"unplanned":"Todo","planned":"Todo","inProgress":"Todo","inReview":"Todo"},"labels":[{"kind":"pipeline","role":"epic","name":"epic"}]}`
	}
	return "[" + strings.Join(entries, ",") + "]"
}

func TestListSetupChecks_EveryLinearTeam(t *testing.T) {
	seen := func(key string, labels ...string) workspace {
		return workspace{team: setupcheck.TrackerTeam{ID: key, Name: key + " team", Key: key}, states: []string{"Todo"}, labels: labels}
	}
	ok, missing, blocked := pb.SetupCheckStatus_SETUP_CHECK_STATUS_OK, pb.SetupCheckStatus_SETUP_CHECK_STATUS_MISSING, pb.SetupCheckStatus_SETUP_CHECK_STATUS_BLOCKED
	for _, tc := range []struct {
		name           string
		workspaces     map[string]workspace
		linearKey      string
		states, labels pb.SetupCheckStatus
		evidence, fix  []string
	}{
		{
			name:       "only named keys, all healthy",
			workspaces: map[string]workspace{"fake-a": seen("A", "epic"), "fake-b": seen("B", "epic"), "fake-c": seen("C", "epic")},
			linearKey:  "fake-c", states: ok, labels: ok,
			evidence: []string{"A (A team): epic=epic", "B (B team): epic=epic", "C (C team): epic=epic"},
		},
		{
			name:       "one key missing, one label missing, one healthy",
			workspaces: map[string]workspace{"fake-a": seen("A", "epic"), "fake-b": seen("B")},
			states:     blocked, labels: missing,
			evidence: []string{"A (A team): epic=epic", "B (B team): missing: epic=epic", "C (C team): no key: LINEAR_API_KEY"},
			fix:      []string{"B (B team): Create the missing labels", "C (C team): run boss init --merge --linear-key-stdin"},
		},
		{
			name:       "one key sees another team, one is refused",
			workspaces: map[string]workspace{"fake-a": seen("Z", "epic"), "fake-c": seen("C", "epic")},
			linearKey:  "fake-c", states: blocked, labels: blocked,
			evidence: []string{`A (A team): configured team "A" is unavailable`, "B (B team): list Linear teams: unauthorized", "C (C team): epic=epic"},
			fix:      []string{"boss repo update repo-1 --tracker-key-stdin A_LINEAR_API_KEY", "boss repo update repo-1 --tracker-key-stdin B_LINEAR_API_KEY"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv, repos, _ := newSetupCheckTestServer(t, t.TempDir())
			repo := repos.repos[0]
			repo.DefaultBaseBranch = "main"
			repo.LinearAPIKey = tc.linearKey
			repo.TrackerKeys = map[string]string{"A_LINEAR_API_KEY": "fake-a", "B_LINEAR_API_KEY": "fake-b"}
			srv.repoSetup = &stubRepoSetupResolver{fields: append(repoCheckResolverFields(),
				domain.RepoSetupField{Key: domain.RepoSetupKeyTrackerStates, Value: `{}`},
				domain.RepoSetupField{Key: domain.RepoSetupKeyTrackerLabels, Value: `[]`},
				domain.RepoSetupField{Key: domain.RepoSetupKeyTrackerTeams, Value: teamsJSON("A=A_LINEAR_API_KEY", "B=B_LINEAR_API_KEY", "C=LINEAR_API_KEY")},
			)}
			srv.setupProbes.Tracker = workspaceReader{workspaces: tc.workspaces}
			resp, err := srv.ListSetupChecks(t.Context(), connect.NewRequest(&pb.ListSetupChecksRequest{RepoId: repo.ID}))
			if err != nil {
				t.Fatal(err)
			}
			states, labels := findProtoCheck(t, resp.Msg.Checks, "tracker-states"), findProtoCheck(t, resp.Msg.Checks, "tracker-labels")
			if states.Status != tc.states || labels.Status != tc.labels {
				t.Errorf("states = %v, labels = %v; want %v, %v", states, labels, tc.states, tc.labels)
			}
			for _, want := range tc.evidence {
				if !strings.Contains(labels.Evidence, want) {
					t.Errorf("evidence %q does not say %q", labels.Evidence, want)
				}
			}
			fix := labels.GetFix().GetCommand() + labels.GetFix().GetAgentTask()
			for _, want := range tc.fix {
				if !strings.Contains(fix, want) {
					t.Errorf("fix %q does not say %q", fix, want)
				}
			}
			if (fix == "") != (tc.labels == ok) {
				t.Errorf("fix = %q with status %v", fix, tc.labels)
			}
			if strings.Contains(resp.Msg.String(), "fake-") {
				t.Error("a check holds a key")
			}
		})
	}
}

func TestListSetupChecks_EveryLinearTeamAtTheReposURL(t *testing.T) {
	const url = "https://issues.example.test/graphql"
	for _, tc := range []struct {
		name           string
		trusted        bool
		status         pb.SetupCheckStatus
		evidence, want string
	}{
		{"trusted", true, pb.SetupCheckStatus_SETUP_CHECK_STATUS_OK, "B (B team): epic=epic", ""},
		{"untrusted", false, pb.SetupCheckStatus_SETUP_CHECK_STATUS_BLOCKED, errLinearRepoUntrusted.Error(), "boss repo update repo-1 --trusted"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			config := `{"trackerConfig":{"linear":{"apiUrl":"` + url + `","teams":[{"team":"A team","teamKey":"A","apiKeyEnv":"A_LINEAR_API_KEY"},{"team":"B team","teamKey":"B","apiKeyEnv":"B_LINEAR_API_KEY"}]}}}`
			if err := os.WriteFile(filepath.Join(dir, ".boss-skills.json"), []byte(config), 0o600); err != nil {
				t.Fatal(err)
			}
			srv, repos, _ := newSetupCheckTestServer(t, dir)
			repo := repos.repos[0]
			repo.IsTrusted = tc.trusted
			repo.TrackerKeys = map[string]string{"A_LINEAR_API_KEY": "fake-a", "B_LINEAR_API_KEY": "fake-b"}
			srv.repoSetup = &stubRepoSetupResolver{fields: append(repoCheckResolverFields(),
				domain.RepoSetupField{Key: domain.RepoSetupKeyTrackerStates, Value: `{}`},
				domain.RepoSetupField{Key: domain.RepoSetupKeyTrackerLabels, Value: `[]`},
				domain.RepoSetupField{Key: domain.RepoSetupKeyTrackerTeams, Value: teamsJSON("A=A_LINEAR_API_KEY", "B=B_LINEAR_API_KEY")},
			)}
			reader := workspaceReader{endpoint: url, workspaces: map[string]workspace{}}
			for _, key := range []string{"A", "B"} {
				reader.workspaces["fake-"+strings.ToLower(key)] = workspace{team: setupcheck.TrackerTeam{ID: key, Name: key + " team", Key: key}, states: []string{"Todo"}, labels: []string{"epic"}}
			}
			srv.setupProbes.Tracker = reader
			resp, err := srv.ListSetupChecks(t.Context(), connect.NewRequest(&pb.ListSetupChecksRequest{RepoId: repo.ID}))
			if err != nil {
				t.Fatal(err)
			}
			for _, id := range []string{"tracker-states", "tracker-labels"} {
				got := findProtoCheck(t, resp.Msg.Checks, id)
				if got.Status != tc.status || got.GetFix().GetCommand() != tc.want {
					t.Errorf("%s = %v, want %v with fix %q", id, got, tc.status, tc.want)
				}
				if id == "tracker-labels" && !strings.Contains(got.Evidence, tc.evidence) {
					t.Errorf("evidence %q does not say %q", got.Evidence, tc.evidence)
				}
			}
			if text := resp.Msg.String(); strings.Contains(text, "fake-") || strings.Contains(text, "issues.example.test") {
				t.Error("a check holds a key or the URL")
			}
		})
	}
}

func TestRepoTrackerRequest_CountsATeamsNamedKey(t *testing.T) {
	repo := severalTeamsRepo(t)
	repo.LinearAPIKey = ""
	srv := &Server{}
	if !srv.repoTrackerRequest(repo).HasLinearKey {
		t.Error("stored named key: no Linear key")
	}
	srv.environmentOverlay = func(map[string]string, string, *domain.Repo) map[string]string {
		return map[string]string{"LINEAR_API_KEY": "", "C_LINEAR_API_KEY": "fake-c"}
	}
	if !srv.repoTrackerRequest(repo).HasLinearKey {
		t.Error("named key from the .env: no Linear key")
	}
	repo.LocalPath = t.TempDir()
	if srv.repoTrackerRequest(repo).HasLinearKey {
		t.Error("a one-team checkout counts another variable as its Linear key")
	}
}
