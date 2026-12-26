package server

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"

	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/models"
	"github.com/recurser/bossd/internal/plugin"
	"github.com/recurser/bossd/internal/session"
)

type recordingGitHubIssueReader struct {
	calls  []string
	found  bool
	err    error
	parent int
}

func (f *recordingGitHubIssueReader) ParentIssueNumber(context.Context, string, string, string, int) (int, bool, error) {
	return f.parent, f.parent != 0, f.err
}

func (f *recordingGitHubIssueReader) OpenIssueURL(_ context.Context, host, owner, repo string, number int) (string, bool, error) {
	f.calls = append(f.calls, fmt.Sprintf("%s/%s/%s/%d", host, owner, repo, number))
	return "https://github.com/o/r/issues/2", f.found, f.err
}
func trackerConfiguredRepo(t *testing.T, adapter, repository string) *models.Repo {
	t.Helper()
	dir := t.TempDir()
	body := fmt.Sprintf(`{"adapters":{"tracker":%q},"trackerConfig":{"github":{"repository":%q}}}`, adapter, repository)
	if err := os.WriteFile(filepath.Join(dir, ".boss-skills.json"), []byte(body), 0600); err != nil {
		t.Fatal(err)
	}
	return &models.Repo{LocalPath: dir}
}
func TestTrackerResolver_GitHub_Sessions_AC116(t *testing.T) {
	for _, input := range []string{"GH-2", "#2", "2", "https://GitHub.com/O/R/issues/2"} {
		t.Run(input, func(t *testing.T) {
			reader := &recordingGitHubIssueReader{found: true}
			r := NewTrackerResolver(nil, reader)
			repo := trackerConfiguredRepo(t, "github", "o/r")
			if err := r.CheckCandidate(repo, input); err != nil {
				t.Fatal(err)
			}
			id, url, err := r.ResolveTrackerIssue(context.Background(), repo, input)
			if err != nil || id != "GH-2" || url != "https://github.com/o/r/issues/2" {
				t.Fatalf("resolved=(%q,%q,%v)", id, url, err)
			}
			if len(reader.calls) != 1 || reader.calls[0] != "github.com/o/r/2" {
				t.Fatalf("lookup=%v", reader.calls)
			}
		})
	}
}
func TestTrackerResolver_CheckCandidate(t *testing.T) {
	for _, tt := range []struct {
		name, adapter, repository, input string
		want                             error
	}{
		{"wrong repository", "github", "o/r", "https://github.com/other/r/issues/2", session.ErrTrackerIssueNotFound},
		{"linear candidate", "github", "o/r", "BOS-12", session.ErrTrackerIssueNotFound},
		{"missing repository", "github", "", "GH-2", session.ErrTrackerNotConfigured},
		{"invalid repository", "github", "https://github.com/o/r", "GH-2", session.ErrTrackerNotConfigured},
		{"unsupported adapter", "custom", "o/r", "GH-2", session.ErrTrackerNotConfigured},
		{"linear without key", "linear", "", "BOS-12", session.ErrTrackerNotConfigured},
	} {
		t.Run(tt.name, func(t *testing.T) {
			repo := trackerConfiguredRepo(t, tt.adapter, tt.repository)
			reader := &recordingGitHubIssueReader{found: true}
			r := NewTrackerResolver(nil, reader)
			check := r.CheckCandidate(repo, tt.input)
			_, _, err := r.ResolveTrackerIssue(context.Background(), repo, tt.input)
			if !errors.Is(check, tt.want) || !errors.Is(err, tt.want) {
				t.Fatalf("check=%v resolve=%v want %v", check, err, tt.want)
			}
			if len(reader.calls) != 0 {
				t.Fatalf("unexpected calls %v", reader.calls)
			}
			if errors.Is(err, session.ErrTrackerNotConfigured) && (!strings.Contains(err.Error(), tt.adapter) || strings.Contains(err.Error(), "Linear")) {
				t.Fatalf("adapter missing: %v", err)
			}
		})
	}
}
func TestTrackerResolver_GitHubLookupOutcomes(t *testing.T) {
	lookupErr := errors.New("gh failed")
	for _, tt := range []struct {
		name   string
		reader *recordingGitHubIssueReader
		want   error
	}{
		{"not found", &recordingGitHubIssueReader{}, session.ErrTrackerIssueNotFound},
		{"provider error", &recordingGitHubIssueReader{err: lookupErr}, lookupErr},
		{"missing provider", nil, session.ErrTrackerNotConfigured},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var reader GitHubIssueReader
			if tt.reader != nil {
				reader = tt.reader
			}
			_, _, err := NewTrackerResolver(nil, reader).ResolveTrackerIssue(context.Background(), trackerConfiguredRepo(t, "github", "ghe.example/o/r"), "GH-2")
			if !errors.Is(err, tt.want) {
				t.Fatalf("err=%v want %v", err, tt.want)
			}
		})
	}
}

func TestTrackerResolver_ParentTicket(t *testing.T) {
	ctx := context.Background()
	github := trackerConfiguredRepo(t, "github", "o/r")
	for _, tc := range []struct {
		parent int
		want   string
	}{{7, "GH-7"}, {0, ""}} {
		got, err := NewTrackerResolver(nil, &recordingGitHubIssueReader{parent: tc.parent}).ParentTicket(ctx, github, "GH-9")
		if err != nil || got != tc.want {
			t.Errorf("GitHub ParentTicket = %q, %v; want %q", got, err, tc.want)
		}
	}

	linear := trackerConfiguredRepo(t, "linear", "")
	linear.LinearAPIKey = "lin_key"
	source := &stubTaskSource{issuesToReturn: []*pb.TrackerIssue{
		{ExternalId: "ABC-20", ParentExternalId: "ABC-99"},
		{ExternalId: "ABC-2", ParentExternalId: "ABC-1"},
	}}
	resolver := &TrackerResolver{sources: func() []plugin.TaskSource { return []plugin.TaskSource{source} }}
	if got, err := resolver.ParentTicket(ctx, linear, "abc-2"); err != nil || got != "ABC-1" {
		t.Errorf("Linear ParentTicket = %q, %v; want ABC-1", got, err)
	}
	if _, err := resolver.ParentTicket(ctx, linear, "ABC-3"); !errors.Is(err, session.ErrTrackerIssueNotFound) {
		t.Errorf("unlisted ticket error = %v, want ErrTrackerIssueNotFound", err)
	}
}

func TestTrackerSourceLinearEndpoint_Sessions_AC309801_AC309802(t *testing.T) {
	const usable = "https://issues.example.test/graphql"
	keyOnly := map[string]string{"linear_api_key": "lin_key"}
	for _, tc := range []struct {
		name, apiURL string
		trusted      bool
		want         map[string]string
	}{
		{name: "undeclared and untrusted", want: keyOnly},
		{name: "trusted usable", apiURL: usable, trusted: true, want: map[string]string{"linear_api_key": "lin_key", "linear_api_endpoint": usable}},
		{name: "untrusted", apiURL: usable},
		{name: "trusted unusable", apiURL: "http://issues.example.test/graphql", trusted: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			if tc.apiURL != "" {
				config := `{"trackerConfig":{"linear":{"apiUrl":"` + tc.apiURL + `"}}}`
				if err := os.WriteFile(filepath.Join(dir, ".boss-skills.json"), []byte(config), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			repo := &models.Repo{LocalPath: dir, LinearAPIKey: "lin_key", IsTrusted: tc.trusted}
			stub := &stubTaskSource{}
			sources := func() []plugin.TaskSource { return []plugin.TaskSource{stub} }

			source, got, err := trackerSource(t.Context(), sources, repo, "linear")
			if !maps.Equal(got, tc.want) {
				t.Errorf("config = %v, want %v", got, tc.want)
			}
			if tc.want != nil {
				if err != nil || source == nil {
					t.Fatalf("source = %v, err = %v", source, err)
				}
				return
			}
			if source != nil || err == nil || !strings.Contains(err.Error(), "trackerConfig.linear.apiUrl") {
				t.Fatalf("source = %v, err = %v, want a refusal naming the setting", source, err)
			}
			if strings.Contains(err.Error(), "lin_key") || strings.Contains(err.Error(), "issues.example.test") {
				t.Errorf("refusal leaks the key or URL: %v", err)
			}
			if _, _, err := resolverOver(stub).ResolveTrackerIssue(t.Context(), repo, "BOS-1"); !errors.Is(err, session.ErrTrackerNotConfigured) {
				t.Errorf("resolve err = %v, want ErrTrackerNotConfigured", err)
			}
			if stub.receivedConfig != nil {
				t.Errorf("plugin was called with %v", stub.receivedConfig)
			}
		})
	}
}
