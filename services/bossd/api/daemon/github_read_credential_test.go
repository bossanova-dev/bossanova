package server

import (
	"bytes"
	"context"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossd/internal/domain"
	"github.com/recurser/bossd/internal/ghtoken"
	"github.com/rs/zerolog"
)

type readCredentialSource struct {
	credential ghtoken.Credential
	calls      []string
}

func (s *readCredentialSource) Credential(_ context.Context, origin string) ghtoken.Credential {
	s.calls = append(s.calls, origin)
	return s.credential
}

type readCredentialIssuer struct{}

func (readCredentialIssuer) IssueInstallationToken(context.Context, string, string) (ghtoken.MintedToken, error) {
	return ghtoken.MintedToken{
		Token:          "ghs_read-credential-test-secret",
		InstallationID: 42,
		Permissions: map[string]string{
			"metadata":      "read",
			"pull_requests": "read",
			"checks":        "read",
			"statuses":      "read",
			"actions":       "read",
		},
		ExpiresAt: time.Now().Add(time.Hour),
	}, nil
}
func TestGetGitHubReadCredential_GitHubUsage_AC232201(t *testing.T) {
	source := ghtoken.New(ghtoken.Config{Client: readCredentialIssuer{}, Tokens: fixedDaemonSessionToken("signed-in")})
	credential := source.Credential(context.Background(), "git@github.com:acme/app.git")
	if credential.Token() == "" {
		t.Fatal("test issuer did not mint a credential")
	}
	tests := []struct {
		name      string
		args      []string
		wd        string
		modify    func(*ghtoken.Credential)
		nilSource bool
		reason    string
		calls     int
	}{
		{name: "installation", args: []string{"pr", "view", "1", "-R", "ACME/app"}, reason: "installation", calls: 1},
		{name: "checkout", args: []string{"run", "list"}, wd: "/checkout/subdir", reason: "installation", calls: 1},
		{name: "session worktree", args: []string{"pr", "checks", "1"}, wd: "/worktrees/session/subdir", reason: "installation", calls: 1},
		{name: "write permission", args: []string{"pr", "list", "-R", "acme/app"}, modify: func(c *ghtoken.Credential) { c.Permissions = map[string]string{"statuses": "write"} }, reason: "write_permission", calls: 1},
		{name: "empty permissions", args: []string{"pr", "list", "-R", "acme/app"}, modify: func(c *ghtoken.Credential) { c.Permissions = nil }, reason: "write_permission", calls: 1},
		{name: "unknown permission", args: []string{"pr", "list", "-R", "acme/app"}, modify: func(c *ghtoken.Credential) { c.Permissions = map[string]string{"contents": "admin"} }, reason: "write_permission", calls: 1},
		{name: "user identity", args: []string{"pr", "list", "-R", "acme/app"}, modify: func(c *ghtoken.Credential) {
			c.Identity = ghtoken.IdentityUser
			c.Reason = ghtoken.ReasonNoInstallation
		}, reason: "no_installation", calls: 1},
		{name: "expiring", args: []string{"pr", "list", "-R", "acme/app"}, modify: func(c *ghtoken.Credential) { c.ExpiresAt = time.Now().Add(30 * time.Second) }, reason: "expiring", calls: 1},
		{name: "write", args: []string{"pr", "merge", "1"}, reason: "not_read"},
		{name: "non repository", args: []string{"api", "user"}, reason: "not_single_repo"},
		{name: "unknown repository", args: []string{"pr", "list", "-R", "acme/unknown"}, reason: "unregistered_repo"},
		{name: "outside workspace", args: []string{"run", "list"}, wd: "/elsewhere", reason: "unregistered_repo"},
		{name: "empty workspace", args: []string{"run", "list"}, reason: "unregistered_repo"},
		{name: "nil source", args: []string{"pr", "list", "-R", "acme/app"}, nilSource: true, reason: "not_signed_in"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			c := credential
			if tc.modify != nil {
				tc.modify(&c)
			}
			fake := &readCredentialSource{credential: c}
			var logs bytes.Buffer
			srv := New(Config{GitHubReadCredentials: fake, Logger: zerolog.New(&logs)})
			srv.repos = prStateRepos{repos: []*domain.Repo{{ID: "repo", OriginURL: "git@github.com:acme/app.git", LocalPath: "/checkout"}}}
			srv.sessions = evidenceSessionList{session: &domain.Session{RepoID: "repo", WorktreePath: "/worktrees/session"}}
			if tc.nilSource {
				srv.gitHubReadCredentials = nil
			}
			response, err := srv.GetGitHubReadCredential(context.Background(), connect.NewRequest(&pb.GetGitHubReadCredentialRequest{GhArgs: tc.args, WorkingDirectory: tc.wd}))
			if err != nil {
				t.Fatal(err)
			}
			if response.Msg.Reason != tc.reason {
				t.Errorf("reason=%q, want %q", response.Msg.Reason, tc.reason)
			}
			if tc.reason == "installation" {
				if response.Msg.Token != credential.Token() || response.Msg.InstallationId != 42 {
					t.Fatal("installation response lacks the issued credential")
				}
			} else if response.Msg.Token != "" || response.Msg.InstallationId != 0 {
				t.Fatal("fallback response carries an installation credential")
			}
			if len(fake.calls) != tc.calls {
				t.Errorf("source called %d times, want %d", len(fake.calls), tc.calls)
			}
			for _, origin := range fake.calls {
				if origin != "git@github.com:acme/app.git" {
					t.Errorf("source origin=%q", origin)
				}
			}
			if strings.Contains(logs.String(), credential.Token()) {
				t.Fatal("handler logged credential")
			}
		})
	}
}

func TestGitHubReadCredentialMissingPermission_GitHubUsage_AC288201(t *testing.T) {
	source := ghtoken.New(ghtoken.Config{Client: readCredentialIssuer{}, Tokens: fixedDaemonSessionToken("signed-in")})
	credential := source.Credential(context.Background(), "git@github.com:acme/app.git")
	if credential.Token() == "" {
		t.Fatal("test issuer did not mint a credential")
	}

	tests := []struct {
		name   string
		args   []string
		modify func(*ghtoken.Credential)
		reason string
	}{
		{name: "REST contents refused", args: []string{"api", "repos/acme/app/contents/README.md"}, reason: "missing_permission"},
		{name: "REST readme refused", args: []string{"api", "repos/acme/app/readme"}, reason: "missing_permission"},
		{name: "REST commits refused", args: []string{"api", "repos/acme/app/commits"}, reason: "missing_permission"},
		{name: "REST compare refused", args: []string{"api", "repos/acme/app/compare/main...head"}, reason: "missing_permission"},
		{name: "REST git refused", args: []string{"api", "repos/acme/app/git/refs/heads/main"}, reason: "missing_permission"},
		{name: "pr diff refused", args: []string{"pr", "diff", "12", "-R", "acme/app"}, reason: "missing_permission"},
		{name: "REST issues refused", args: []string{"api", "repos/acme/app/issues/1"}, reason: "missing_permission"},
		{name: "REST labels refused", args: []string{"api", "repos/acme/app/labels"}, reason: "missing_permission"},
		{name: "GraphQL issues refused", args: []string{"api", "graphql", "-f", `query={repository(owner:"acme",name:"app"){issues(first:1){totalCount}}}`}, reason: "missing_permission"},
		{name: "GraphQL object with PR refused", args: []string{"api", "graphql", "-f", `query={repository(owner:"acme",name:"app"){object(oid:"deadbeef"){oid} pullRequest(number:12){title}}}`}, reason: "missing_permission"},
		{name: "GraphQL nested closingIssuesReferences refused", args: []string{"api", "graphql", "-f", `query={repository(owner:"acme",name:"app"){pullRequest(number:12){title closingIssuesReferences(first:10){nodes{title url}} commits(last:1){nodes{commit{oid status{contexts{context state}}}}}}}}`}, reason: "missing_permission"},
		{name: "GraphQL nested baseRef refused", args: []string{"api", "graphql", "-f", `query={repository(owner:"acme",name:"app"){pullRequests(states:OPEN,first:10){nodes{number baseRef{target{oid}} commits(last:1){nodes{commit{oid statusCheckRollup{contexts(first:10){nodes{__typename ... on CheckRun{name checkSuite{workflowRun{workflow{name}}}} ... on StatusContext{context state}}}}}}}}}}}`}, reason: "missing_permission"},
		{name: "GraphQL nested PR rollup without baseRef served", args: []string{"api", "graphql", "-f", `query={repository(owner:"acme",name:"app"){pullRequests(states:OPEN,first:10){nodes{number commits(last:1){nodes{commit{oid statusCheckRollup{contexts(first:10){nodes{__typename ... on CheckRun{name status checkSuite{workflowRun{workflow{name}}}} ... on StatusContext{context state}}}}}}}}}}}`}, reason: "installation"},
		{name: "GraphQL nested unknown field refused", args: []string{"api", "graphql", "-f", `query={repository(owner:"acme",name:"app"){pullRequest(number:12){deployments(first:1){nodes{id}}}}}`}, reason: "not_single_repo"},
		{name: "gh pr view served", args: []string{"pr", "view", "12", "-R", "acme/app"}, reason: "installation"},
		{name: "gh pr checks served", args: []string{"pr", "checks", "12", "-R", "acme/app"}, reason: "installation"},
		{name: "REST pulls served", args: []string{"api", "repos/acme/app/pulls/12"}, reason: "installation"},
		{name: "REST commit check-runs served", args: []string{"api", "repos/acme/app/commits/deadbeef/check-runs"}, reason: "installation"},
		{name: "REST actions served", args: []string{"api", "repos/acme/app/actions/runs"}, reason: "installation"},
		{name: "GraphQL pullRequest served", args: []string{"api", "graphql", "-f", `query={repository(owner:"acme",name:"app"){pullRequest(number:12){title}}}`}, reason: "installation"},
		{
			name: "write permission takes precedence over missing permission",
			args: []string{"api", "repos/acme/app/contents/README.md"},
			modify: func(c *ghtoken.Credential) {
				c.Permissions = map[string]string{"statuses": "write"}
			},
			reason: "write_permission",
		},
		{
			name: "contents route served when token grants contents read",
			args: []string{"api", "repos/acme/app/contents/README.md"},
			modify: func(c *ghtoken.Credential) {
				c.Permissions = map[string]string{"contents": "read"}
			},
			reason: "installation",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			c := credential
			if tc.modify != nil {
				tc.modify(&c)
			}
			fake := &readCredentialSource{credential: c}
			srv := New(Config{GitHubReadCredentials: fake})
			srv.repos = prStateRepos{repos: []*domain.Repo{{ID: "repo", OriginURL: "git@github.com:acme/app.git", LocalPath: "/checkout"}}}

			response, err := srv.GetGitHubReadCredential(context.Background(), connect.NewRequest(&pb.GetGitHubReadCredentialRequest{GhArgs: tc.args}))
			if err != nil {
				t.Fatal(err)
			}
			if response.Msg.Reason != tc.reason {
				t.Errorf("reason=%q, want %q", response.Msg.Reason, tc.reason)
			}
			if tc.reason == "installation" {
				if response.Msg.Token != credential.Token() || response.Msg.InstallationId != 42 {
					t.Fatalf("installation response lacks issued credential: %+v", response.Msg)
				}
			} else if response.Msg.Token != "" || response.Msg.InstallationId != 0 {
				t.Fatalf("refusal response carries installation credential: %+v", response.Msg)
			}
		})
	}
}
