package server

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"

	"connectrpc.com/connect"
	"github.com/rs/zerolog"

	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/models"
	"github.com/recurser/bossd/internal/plugin"
	"github.com/recurser/bossd/internal/session"
)

type workspaceSource struct {
	stubTaskSource
	issues map[string][]*pb.TrackerIssue

	mu        sync.Mutex
	calls     []string
	endpoints []string
}

func (s *workspaceSource) ListAvailableIssues(_ context.Context, _, query string, config map[string]string) ([]*pb.TrackerIssue, error) {
	key := config["linear_api_key"]
	s.mu.Lock()
	defer s.mu.Unlock()
	s.calls = append(s.calls, key+" "+query)
	s.endpoints = append(s.endpoints, config["linear_api_endpoint"])
	issues, ok := s.issues[key]
	if !ok {
		return nil, errors.New("workspace unavailable")
	}
	return issues, nil
}

func ticket(id, parent string) *pb.TrackerIssue {
	return &pb.TrackerIssue{ExternalId: id, Url: "https://linear.example/" + id, ParentExternalId: parent}
}

func severalTeamsRepo(t *testing.T) *models.Repo {
	t.Helper()
	dir := t.TempDir()
	config := `{"trackerConfig":{"linear":{"teams":[
		{"team":"Apples","teamKey":"A","apiKeyEnv":"LINEAR_API_KEY"},
		{"team":"Bananas","teamKey":"B","apiKeyEnv":"B_LINEAR_API_KEY"},
		{"team":"Cherries","teamKey":"C","apiKeyEnv":"C_LINEAR_API_KEY"}]}}}`
	if err := os.WriteFile(filepath.Join(dir, ".boss-skills.json"), []byte(config), 0o600); err != nil {
		t.Fatal(err)
	}
	return &models.Repo{ID: "r1", LocalPath: dir, LinearAPIKey: "fake-a", TrackerKeys: map[string]string{"B_LINEAR_API_KEY": "fake-b"}}
}

func TestTrackerResolver_UsesTheKeyOfTheTicketsTeam_Repos_AC309201(t *testing.T) {
	source := &workspaceSource{issues: map[string][]*pb.TrackerIssue{
		"fake-a": {ticket("A-1", "A-9")},
		"fake-b": {ticket("B-1", "B-9")},
	}}
	resolver := resolverOver(source)
	repo := severalTeamsRepo(t)
	for _, id := range []string{"A-1", "B-1"} {
		if got, url, err := resolver.ResolveTrackerIssue(t.Context(), repo, strings.ToLower(id)); err != nil || got != id || url != "https://linear.example/"+id {
			t.Errorf("resolve %s = %q, %q, %v", id, got, url, err)
		}
		if parent, err := resolver.ParentTicket(t.Context(), repo, id); err != nil || parent != id[:2]+"9" {
			t.Errorf("parent of %s = %q, %v", id, parent, err)
		}
	}
	if want := []string{"fake-a A-1", "fake-a A-1", "fake-b B-1", "fake-b B-1"}; !reflect.DeepEqual(source.calls, want) {
		t.Errorf("plugin calls = %v, want %v", source.calls, want)
	}
	if repo.LinearAPIKey != "fake-a" {
		t.Error("the lookup changed the repo")
	}
}

func TestTrackerResolver_RefusesATicketNoTeamCovers_Repos_AC309203(t *testing.T) {
	for _, tc := range []struct {
		id   string
		says []string
	}{
		{"ZED-1", []string{"ZED", "A, B, C"}},
		{"C-1", []string{"C (Cherries)", "C_LINEAR_API_KEY"}},
	} {
		source := &workspaceSource{}
		resolver := resolverOver(source)
		repo := severalTeamsRepo(t)
		_, _, resolveErr := resolver.ResolveTrackerIssue(t.Context(), repo, tc.id)
		_, parentErr := resolver.ParentTicket(t.Context(), repo, tc.id)
		_, listErr := listTeamIssues(t.Context(), zerolog.Nop(), resolver.sources, repo, linearTeams(repo), tc.id)
		for call, err := range map[string]error{"check": resolver.CheckCandidate(repo, tc.id), "resolve": resolveErr, "parent": parentErr, "list": listErr} {
			if err == nil {
				t.Fatalf("%s %s succeeded", call, tc.id)
			}
			if errors.Is(err, session.ErrTrackerNotConfigured) {
				t.Errorf("%s %s: %v reads as a repo without a tracker", call, tc.id, err)
			}
			for _, want := range tc.says {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("%s %s: %q does not name %q", call, tc.id, err, want)
				}
			}
			if strings.Contains(err.Error(), "fake-") {
				t.Errorf("%s %s: the error holds a key", call, tc.id)
			}
		}
		if len(source.calls) != 0 {
			t.Errorf("%s: plugin called with %v", tc.id, source.calls)
		}
	}
}

func TestListTeamIssues_SendsEveryTeamToTheReposURL(t *testing.T) {
	const url = "https://issues.example.test/graphql"
	for _, tc := range []struct {
		name          string
		trusted       bool
		wantEndpoints []string
	}{
		{"trusted", true, []string{url, url}},
		{"untrusted", false, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			repo := severalTeamsRepo(t)
			repo.IsTrusted = tc.trusted
			path := filepath.Join(repo.LocalPath, ".boss-skills.json")
			config, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, []byte(strings.Replace(string(config), `"teams"`, `"apiUrl":"`+url+`","teams"`, 1)), 0o600); err != nil {
				t.Fatal(err)
			}
			source := &workspaceSource{issues: map[string][]*pb.TrackerIssue{"fake-a": {ticket("A-1", "")}, "fake-b": {ticket("B-1", "")}}}
			_, err = listTeamIssues(t.Context(), zerolog.Nop(), func() []plugin.TaskSource { return []plugin.TaskSource{source} }, repo, linearTeams(repo), "")
			if !reflect.DeepEqual(source.endpoints, tc.wantEndpoints) {
				t.Errorf("calls %v went to %q, want %q", source.calls, source.endpoints, tc.wantEndpoints)
			}
			if tc.trusted != (err == nil) {
				t.Fatalf("err = %v", err)
			}
			if err != nil && (!errors.Is(err, errLinearRepoUntrusted) || strings.Contains(err.Error(), "fake-") || strings.Contains(err.Error(), url)) {
				t.Errorf("err = %v, want why the key is withheld, without the key or URL", err)
			}
		})
	}
}

func TestListTeamIssues(t *testing.T) {
	repo := severalTeamsRepo(t)
	teams := linearTeams(repo)
	list := func(source *workspaceSource, query string) ([]string, error) {
		issues, err := listTeamIssues(t.Context(), zerolog.Nop(), func() []plugin.TaskSource { return []plugin.TaskSource{source} }, repo, teams, query)
		var ids []string
		for _, issue := range issues {
			ids = append(ids, issue.GetExternalId())
		}
		return ids, err
	}
	workspaces := map[string][]*pb.TrackerIssue{
		"fake-a": {ticket("A-1", ""), ticket("OTHER-1", ""), ticket("A-2", ""), ticket("A-3", "")},
		"fake-b": {ticket("B-1", "")},
	}

	if ids, err := list(&workspaceSource{issues: workspaces}, "fix"); err != nil || !reflect.DeepEqual(ids, []string{"A-1", "B-1", "A-2", "A-3"}) {
		t.Errorf("without C's key: %v, %v; want A and B interleaved", ids, err)
	}
	byID := &workspaceSource{issues: workspaces}
	if ids, err := list(byID, "b-1"); err != nil || !reflect.DeepEqual(ids, []string{"B-1"}) || !reflect.DeepEqual(byID.calls, []string{"fake-b b-1"}) {
		t.Errorf("by ticket id: %v, %v with calls %v; want only B asked", ids, err, byID.calls)
	}
	if ids, err := list(&workspaceSource{issues: map[string][]*pb.TrackerIssue{"fake-b": workspaces["fake-b"]}}, ""); err != nil || !reflect.DeepEqual(ids, []string{"B-1"}) {
		t.Errorf("workspace A down: %v, %v; want B's issues", ids, err)
	}
	_, err := list(&workspaceSource{}, "")
	if connect.CodeOf(err) != connect.CodeInternal || !strings.Contains(err.Error(), "A (Apples)") || !strings.Contains(err.Error(), "B (Bananas)") || !strings.Contains(err.Error(), "C_LINEAR_API_KEY") {
		t.Errorf("every team failing: err = %v, want each team named", err)
	}

	repo.TrackerKeys["C_LINEAR_API_KEY"] = "fake-c"
	teams[2].KeyEnv = teams[1].KeyEnv
	shared := &workspaceSource{issues: map[string][]*pb.TrackerIssue{"fake-a": nil, "fake-b": {ticket("C-4", ""), ticket("B-1", "")}}}
	if ids, err := list(shared, ""); err != nil || !reflect.DeepEqual(ids, []string{"B-1", "C-4"}) || len(shared.calls) != 2 {
		t.Errorf("shared key: %v, %v with calls %v", ids, err, shared.calls)
	}
}
