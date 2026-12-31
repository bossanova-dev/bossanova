package github

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/rs/zerolog"

	"github.com/recurser/bossalib/kit/vcs"
)

const (
	testOrigin     = "https://github.com/o/r"
	testNWO        = "o/r"
	testInstallTok = "ghs_test-installation-token-do-not-print"
	testSHA        = "0123456789abcdef0123456789abcdef01234567"
)

// fakeTokenSource answers Token from its fields and records Invalidate calls.
type fakeTokenSource struct {
	mu          sync.Mutex
	token       InstallationToken
	ok          bool
	invalidated []string
}

func (s *fakeTokenSource) Token(context.Context, string) (InstallationToken, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.token, s.ok
}

func (s *fakeTokenSource) Invalidate(nwo, token string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.invalidated = append(s.invalidated, nwo+" "+token)
}

func (s *fakeTokenSource) invalidations() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.invalidated)
}

func installationSource(perms map[string]string) *fakeTokenSource {
	return &fakeTokenSource{ok: true, token: InstallationToken{Value: testInstallTok, InstallationID: 42, Permissions: perms}}
}

// tokenCall is one gh invocation and the token it ran with ("" = user login).
type tokenCall struct {
	args  []string
	token string
}

// tokenGH records the token every gh invocation runs with and answers through
// reply.
type tokenGH struct {
	mu    sync.Mutex
	calls []tokenCall
	reply func(args []string, token string) (string, error)
}

func (g *tokenGH) run(ctx context.Context, args ...string) (string, error) {
	token := ghTokenFrom(ctx)
	g.mu.Lock()
	g.calls = append(g.calls, tokenCall{args: slices.Clone(args), token: token})
	g.mu.Unlock()
	if g.reply == nil {
		return "{}", nil
	}
	return g.reply(args, token)
}

func (g *tokenGH) snapshot() []tokenCall {
	g.mu.Lock()
	defer g.mu.Unlock()
	return slices.Clone(g.calls)
}

func (g *tokenGH) reset() {
	g.mu.Lock()
	g.calls = nil
	g.mu.Unlock()
}

func TestVerifyPassedAtHeadReadsOnlyNamedCommit(t *testing.T) {
	for _, tc := range []struct {
		name  string
		pages string
		pass  bool
	}{
		{name: "pass after another context", pages: `{"statuses":[{"context":"CI","state":"success"}]}{"statuses":[{"context":"boss/verify","state":"success","description":"verified (approved)"}]}`, pass: true},
		{name: "human hold", pages: `{"statuses":[{"context":"boss/verify","state":"success","description":"needs human: human-review:ui"}]}`},
		{name: "missing", pages: `{"statuses":[{"context":"CI","state":"success"}]}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			endpoint := "repos/o/r/commits/" + testSHA + "/status?per_page=100"
			p := New(zerolog.Nop(), WithRunGH(func(_ context.Context, args ...string) (string, error) {
				want := []string{"api", endpoint, "--paginate"}
				if !slices.Equal(args, want) {
					t.Errorf("gh arguments = %v, want %v", args, want)
				}
				return tc.pages, nil
			}))
			got, err := p.VerifyPassedAtHead(context.Background(), "o/r", testSHA)
			if err != nil || got != tc.pass {
				t.Fatalf("VerifyPassedAtHead = %t, %v; want %t, nil", got, err, tc.pass)
			}
		})
	}
}

// routedInvocations calls every exported Provider method that may run gh.
var routedInvocations = map[string]func(context.Context, *Provider){
	"GetRepositoryIdentity": func(ctx context.Context, p *Provider) { _, _, _ = p.GetRepositoryIdentity(ctx, testOrigin) },
	"GetPRStatus":           func(ctx context.Context, p *Provider) { _, _ = p.GetPRStatus(ctx, testOrigin, 7) },
	"GetCheckResults":       func(ctx context.Context, p *Provider) { _, _ = p.GetCheckResults(ctx, testOrigin, 7) },
	"GetCheckSet":           func(ctx context.Context, p *Provider) { _, _ = p.GetCheckSet(ctx, testOrigin, 7) },
	"PRChanged":             func(ctx context.Context, p *Provider) { _, _ = p.PRChanged(ctx, testOrigin, 7, testSHA) },
	"ListDispatchedChecks":  func(ctx context.Context, p *Provider) { _, _ = p.ListDispatchedChecks(ctx, testOrigin, testSHA) },
	"VerifyPassedAtHead":    func(ctx context.Context, p *Provider) { _, _ = p.VerifyPassedAtHead(ctx, testOrigin, testSHA) },
	"GetReviewComments": func(ctx context.Context, p *Provider) {
		_, _ = p.GetReviewComments(ctx, testOrigin, 7)
	},
	"GetReviewObservation": func(ctx context.Context, p *Provider) {
		_, _ = p.GetReviewObservation(ctx, testOrigin, 7)
	},
	"GetReviewInlineComments": func(ctx context.Context, p *Provider) {
		_, _ = p.GetReviewInlineComments(ctx, testOrigin, 7, 99)
	},
	"FindPRCommentsWithMarker": func(ctx context.Context, p *Provider) {
		_, _ = p.FindPRCommentsWithMarker(ctx, testOrigin, 7, "<!-- m -->")
	},
	"IsReviewed":          func(ctx context.Context, p *Provider) { _, _ = p.IsReviewed(ctx, testOrigin, 7) },
	"ListOpenPRs":         func(ctx context.Context, p *Provider) { _, _ = p.ListOpenPRs(ctx, testOrigin) },
	"ListClosedPRs":       func(ctx context.Context, p *Provider) { _, _ = p.ListClosedPRs(ctx, testOrigin) },
	"SearchPRsByTitleTag": func(ctx context.Context, p *Provider) { _, _ = p.SearchPRsByTitleTag(ctx, testOrigin, "BOS-1") },
	"GetBranchHeadSHA":    func(ctx context.Context, p *Provider) { _, _ = p.GetBranchHeadSHA(ctx, testOrigin, "main") },
	"ListWorkflowRuns":    func(ctx context.Context, p *Provider) { _, _ = p.ListWorkflowRuns(ctx, testOrigin, testSHA) },
	"GetFailedCheckLogs":  func(ctx context.Context, p *Provider) { _, _ = p.GetFailedCheckLogs(ctx, testOrigin, "1") },
	"GetPRMergeCommit":    func(ctx context.Context, p *Provider) { _, _ = p.GetPRMergeCommit(ctx, testOrigin, 7) },
	"GetAllowedMergeStrategies": func(ctx context.Context, p *Provider) {
		_, _ = p.GetAllowedMergeStrategies(ctx, testOrigin)
	},
	"OpenIssueURL": func(ctx context.Context, p *Provider) { _, _, _ = p.OpenIssueURL(ctx, "github.com", "o", "r", 3) },
	"ParentIssueNumber": func(ctx context.Context, p *Provider) {
		_, _, _ = p.ParentIssueNumber(ctx, "github.com", "o", "r", 3)
	},
	"PostCommitStatus": func(ctx context.Context, p *Provider) {
		_ = p.PostCommitStatus(ctx, testOrigin, testSHA, vcs.CommitStatus{State: "success", Context: "boss/verify"})
	},
	"CreateDraftPR": func(ctx context.Context, p *Provider) {
		_, _ = p.CreateDraftPR(ctx, vcs.CreatePROpts{RepoPath: testOrigin, HeadBranch: "h", BaseBranch: "main", Title: "t", Draft: true})
	},
	"MarkReadyForReview": func(ctx context.Context, p *Provider) { _ = p.MarkReadyForReview(ctx, testOrigin, 7) },
	"MergePR":            func(ctx context.Context, p *Provider) { _ = p.MergePR(ctx, testOrigin, 7, vcs.MergePROpts{}) },
	"UpdatePRTitle":      func(ctx context.Context, p *Provider) { _ = p.UpdatePRTitle(ctx, testOrigin, 7, "t") },
	"PostPRComment":      func(ctx context.Context, p *Provider) { _ = p.PostPRComment(ctx, testOrigin, 7, "body") },
	"SetPRBase":          func(ctx context.Context, p *Provider) { _ = p.SetPRBase(ctx, testOrigin, 7, "main") },
	"JoinStack":          func(ctx context.Context, p *Provider) { _ = p.JoinStack(ctx, testOrigin, 6, 7) },
	"UpdatePRBody":       func(ctx context.Context, p *Provider) { _ = p.UpdatePRBody(ctx, testOrigin, 7, "b") },
	"MyLogin":            func(ctx context.Context, p *Provider) { _, _ = p.MyLogin(ctx, testOrigin) },
	"QuotaStatus":        func(ctx context.Context, p *Provider) { _, _ = p.QuotaStatus(ctx) },
}

func newRoutedProvider(gh *tokenGH, src InstallationTokenSource, opts ...ProviderOption) *Provider {
	opts = append([]ProviderOption{WithRunGH(gh.run), WithSleepFunc(func(time.Duration) {})}, opts...)
	p := New(zerolog.Nop(), opts...)
	if src != nil {
		p.SetInstallationTokens(src)
	}
	return p
}

func TestEveryProviderMethodHasARoute(t *testing.T) {
	t.Parallel()
	typ := reflect.TypeOf(&Provider{})
	methods := map[string]bool{}
	for i := range typ.NumMethod() {
		name := typ.Method(i).Name
		methods[name] = true
		r, ok := methodRoutes[name]
		if !ok {
			t.Errorf("exported method %s has no route in methodRoutes", name)
			continue
		}
		if r.kind == routeRead && len(r.perms) == 0 {
			t.Errorf("routeRead method %s declares no required permissions", name)
		}
		for _, perm := range r.perms {
			if perm == "" {
				t.Errorf("method %s declares an empty permission name", name)
			}
		}
		if r.kind != routeRead && len(r.perms) != 0 {
			t.Errorf("non-routeRead method %s declares unused read permissions %v", name, r.perms)
		}
		if _, invoked := routedInvocations[name]; r.kind != routeNone && !invoked {
			t.Errorf("routed method %s is missing from routedInvocations, so no test proves its identity", name)
		}
	}
	for name := range methodRoutes {
		if !methods[name] {
			t.Errorf("methodRoutes names %s, which is not an exported *Provider method", name)
		}
	}
}

func allReadPermissions(statusAccess string) map[string]string {
	return map[string]string{
		"metadata":      "read",
		"contents":      "read",
		"pull_requests": "read",
		"checks":        "read",
		"statuses":      statusAccess,
		"actions":       "read",
		"issues":        "read",
	}
}

// identityWant is the token each of a method's gh calls must carry.
func identityWant(r methodRoute, statusWrite bool) string {
	switch {
	case r.kind == routeRead, r.kind == routeStatusWrite && statusWrite:
		return testInstallTok
	}
	return ""
}

func TestRoutedMethodsRunAsTheirIdentity(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name        string
		src         func() InstallationTokenSource
		statusWrite bool
		noToken     bool
	}{
		{name: "token with statuses write", src: func() InstallationTokenSource {
			return installationSource(allReadPermissions("write"))
		}, statusWrite: true},
		{name: "token without statuses write", src: func() InstallationTokenSource {
			return installationSource(allReadPermissions("read"))
		}},
		{name: "no source attached", src: func() InstallationTokenSource { return nil }, noToken: true},
		{name: "source answers user login", src: func() InstallationTokenSource { return &fakeTokenSource{} }, noToken: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			for _, name := range slices.Sorted(maps.Keys(routedInvocations)) {
				gh := &tokenGH{}
				p := newRoutedProvider(gh, tc.src())
				routedInvocations[name](context.Background(), p)
				want := identityWant(methodRoutes[name], tc.statusWrite)
				if tc.noToken {
					want = ""
				}
				calls := gh.snapshot()
				if len(calls) == 0 {
					t.Errorf("%s made no gh call; the test proves nothing for it", name)
				}
				for _, c := range calls {
					if c.token != want {
						t.Errorf("%s: gh %v ran with token %q, want %q", name, c.args, c.token, want)
					}
				}
			}
		})
	}
}

func TestReadRoutesByPermission(t *testing.T) {
	t.Parallel()
	narrowedDaemonPerms := map[string]string{
		"metadata":      "read",
		"pull_requests": "read",
		"checks":        "read",
		"statuses":      "read",
		"actions":       "read",
	}

	t.Run("narrowed daemon token routes contents and issues reads to user login up front", func(t *testing.T) {
		t.Parallel()
		userUpFront := []string{"GetBranchHeadSHA", "ListDispatchedChecks", "OpenIssueURL", "ParentIssueNumber"}
		for _, name := range userUpFront {
			t.Run(name, func(t *testing.T) {
				t.Parallel()
				var logs bytes.Buffer
				gh := &tokenGH{reply: func(args []string, token string) (string, error) {
					if token != "" {
						return "", &ghError{args: args, stderr: refusalStderr["not accessible"], err: errors.New("exit status 1")}
					}
					return "{}", nil
				}}
				p := New(zerolog.New(&logs), WithRunGH(gh.run), WithSleepFunc(func(time.Duration) {}))
				p.SetInstallationTokens(installationSource(narrowedDaemonPerms))

				routedInvocations[name](context.Background(), p)

				calls := gh.snapshot()
				if len(calls) != 1 || calls[0].token != "" {
					t.Fatalf("%s made calls %+v, want exactly 1 user-login call with no refused installation call", name, calls)
				}
				if strings.Contains(logs.String(), "retrying once on the user login") {
					t.Fatalf("%s triggered a refusal retry log:\n%s", name, logs.String())
				}
			})
		}

		installReads := []string{
			"GetRepositoryIdentity",
			"GetPRStatus",
			"GetCheckResults",
			"GetCheckSet",
			"VerifyPassedAtHead",
			"GetReviewComments",
			"GetReviewObservation",
			"GetReviewInlineComments",
			"ListOpenPRs",
			"ListClosedPRs",
			"SearchPRsByTitleTag",
			"ListWorkflowRuns",
			"GetFailedCheckLogs",
			"GetPRMergeCommit",
		}
		for _, name := range installReads {
			t.Run(name, func(t *testing.T) {
				t.Parallel()
				gh := &tokenGH{}
				p := newRoutedProvider(gh, installationSource(narrowedDaemonPerms))

				routedInvocations[name](context.Background(), p)

				calls := gh.snapshot()
				if len(calls) == 0 {
					t.Fatalf("%s made no gh call", name)
				}
				for _, c := range calls {
					if c.token != testInstallTok {
						t.Errorf("%s: gh %v ran with token %q, want installation token", name, c.args, c.token)
					}
				}
			})
		}
	})

	t.Run("missing or insufficient permissions fall back to user login; write and admin satisfy read", func(t *testing.T) {
		t.Parallel()
		for _, tc := range []struct {
			name      string
			method    string
			perms     map[string]string
			wantToken string
		}{
			{
				name:      "empty permissions fall back to user login",
				method:    "GetPRStatus",
				perms:     nil,
				wantToken: "",
			},
			{
				name:      "missing checks falls back for GetCheckSet",
				method:    "GetCheckSet",
				perms:     map[string]string{"pull_requests": "read", "statuses": "read", "actions": "read"},
				wantToken: "",
			},
			{
				name:      "missing actions falls back for GetCheckSet",
				method:    "GetCheckSet",
				perms:     map[string]string{"pull_requests": "read", "checks": "read", "statuses": "read"},
				wantToken: "",
			},
			{
				name:      "missing actions falls back for ListWorkflowRuns",
				method:    "ListWorkflowRuns",
				perms:     map[string]string{"pull_requests": "read"},
				wantToken: "",
			},
			{
				name:      "unrecognized access level fails closed",
				method:    "GetPRStatus",
				perms:     map[string]string{"pull_requests": "none"},
				wantToken: "",
			},
			{
				name:      "write satisfies read for pull_requests",
				method:    "GetPRStatus",
				perms:     map[string]string{"pull_requests": "write"},
				wantToken: testInstallTok,
			},
			{
				name:      "admin satisfies read for contents",
				method:    "GetBranchHeadSHA",
				perms:     map[string]string{"contents": "admin"},
				wantToken: testInstallTok,
			},
			{
				name:      "write satisfies read for issues",
				method:    "OpenIssueURL",
				perms:     map[string]string{"issues": "write"},
				wantToken: testInstallTok,
			},
		} {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				gh := &tokenGH{}
				p := newRoutedProvider(gh, installationSource(tc.perms))
				routedInvocations[tc.method](context.Background(), p)
				calls := gh.snapshot()
				if len(calls) == 0 {
					t.Fatalf("%s made no gh call", tc.method)
				}
				for _, c := range calls {
					if c.token != tc.wantToken {
						t.Errorf("%s: gh %v ran with token %q, want %q", tc.method, c.args, c.token, tc.wantToken)
					}
				}
			})
		}
	})
}

func TestOperatorActionsKeepTheUserLoginForTheirReads(t *testing.T) {
	t.Parallel()
	gh := &tokenGH{}
	p := newRoutedProvider(gh, installationSource(allReadPermissions("write")))
	ctx := withRoute(context.Background(), "MergePR", testNWO)
	_, _ = p.GetPRStatus(ctx, testOrigin, 7)
	_, _ = p.GetAllowedMergeStrategies(ctx, testOrigin)
	for _, c := range gh.snapshot() {
		if c.token != "" {
			t.Fatalf("read inside an operator action ran gh %v with the installation token", c.args)
		}
	}
}

// GitHub omits a repo's merge settings for a token without contents: write,
// which the read-only installation token lacks, so they are read as the user.
func TestMergeStrategiesAreReadOnTheUserLogin(t *testing.T) {
	t.Parallel()
	gh := &tokenGH{reply: func(_ []string, token string) (string, error) {
		if token != "" {
			return `{"allow_merge_commit":null,"allow_squash_merge":null,"allow_rebase_merge":null}`, nil
		}
		return `{"allow_merge_commit":false,"allow_squash_merge":true,"allow_rebase_merge":false}`, nil
	}}
	p := newRoutedProvider(gh, installationSource(map[string]string{"contents": "read", "statuses": "write"}))
	got, err := p.GetAllowedMergeStrategies(context.Background(), testOrigin)
	if err != nil {
		t.Fatalf("GetAllowedMergeStrategies: %v", err)
	}
	if !slices.Equal(got, []string{"squash"}) {
		t.Fatalf("allowed strategies = %v, want [squash] from the user login", got)
	}
	for _, c := range gh.snapshot() {
		if c.token != "" {
			t.Fatalf("gh %v ran with the installation token", c.args)
		}
	}
}

// GitHub hides private organization membership in author_association for a
// repo-scoped installation token without org members: read, returning
// CONTRIBUTOR or NONE instead of MEMBER and causing evidence.Reader to drop
// proof comments posted by private org members. Reading comments on the
// operator's login preserves MEMBER while conditional ETags keep unchanged
// polls free of user core quota.
func TestFindPRCommentsWithMarkerReadsOnTheUserLogin(t *testing.T) {
	t.Parallel()
	const head = "1ee2bf6574ab67092b0305bb5e5a6fea7151f263"
	const page = "https://proof.example.test/org/repo/7441/" + head + "/index.html"
	proofBody := `<details>\n<summary>Not verified</summary>\n\n[Full page](` + page + `)\n\n</details>\n\n<!-- boss-proof: {\"schema\":\"boss-proof/1\",\"head\":\"` + head + `\",\"page\":\"` + page + `\",\"level\":\"low\",\"asks\":[\"housekeeping\",\"other\"],\"loweredBy\":[\"It changes areas a person reviews.\"],\"digest\":\"sha256:9df2fc31fff011b6a08b31d5e282cdb4414954b9bf3d918eb570d83e90403388\"} -->\n\n<!-- boss-proof-note head=` + head + ` digest=0373eef95d5a38ab -->`
	gh := &tokenGH{reply: func(_ []string, token string) (string, error) {
		assoc := "MEMBER"
		if token != "" {
			// Repo-scoped installation token without org members: read hides
			// private org membership.
			assoc = "CONTRIBUTOR"
		}
		return `[{"id":7128617606,"user":{"login":"octocat"},"author_association":"` + assoc + `","created_at":"2026-11-24T10:19:20Z","updated_at":"2026-11-24T10:19:20Z","body":"` + proofBody + `"}]`, nil
	}}
	p := newRoutedProvider(gh, installationSource(map[string]string{"issues": "read", "pull_requests": "read"}))
	got, err := p.FindPRCommentsWithMarker(context.Background(), testOrigin, 7441, "<!-- boss-")
	if err != nil {
		t.Fatalf("FindPRCommentsWithMarker: %v", err)
	}
	if len(got) != 1 || got[0].AuthorAssociation != "MEMBER" {
		t.Fatalf("comments = %+v, want 1 comment with AuthorAssociation=MEMBER from the user login", got)
	}
	for _, c := range gh.snapshot() {
		if c.token != "" {
			t.Fatalf("gh %v ran with the installation token", c.args)
		}
	}
}

func TestNonGitHubReposUseTheUserLogin(t *testing.T) {
	t.Parallel()
	gh := &tokenGH{}
	p := newRoutedProvider(gh, installationSource(allReadPermissions("read")))
	_, _ = p.GetPRStatus(context.Background(), "https://gitlab.com/o/r", 7)
	_, _, _ = p.OpenIssueURL(context.Background(), "github.example.com", "o", "r", 3)
	calls := gh.snapshot()
	if len(calls) < 2 {
		t.Fatalf("gh calls = %d, want both methods to run gh", len(calls))
	}
	for _, c := range calls {
		if c.token != "" {
			t.Fatalf("gh %v ran with the installation token for a repo off github.com", c.args)
		}
	}
}

// refusalStderr is the stderr gh prints for each installation token refusal.
var refusalStderr = map[string]string{
	"bad credentials": "gh: HTTP 401: Bad credentials (https://api.github.com/repos/o/r/actions/jobs/1/logs)",
	"not accessible":  "gh: Resource not accessible by integration (HTTP 403)",
}

func TestInstallationRefusalFallsBackToTheUserOnce(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		refusal        string
		userFails      bool
		wantInvalidate bool
	}{
		{refusal: "bad credentials", wantInvalidate: true},
		{refusal: "not accessible"},
		{refusal: "bad credentials", userFails: true, wantInvalidate: true},
		{refusal: "not accessible", userFails: true},
	} {
		t.Run(tc.refusal+map[bool]string{true: ", user fails too", false: ""}[tc.userFails], func(t *testing.T) {
			t.Parallel()
			var logs bytes.Buffer
			gh := &tokenGH{reply: func(args []string, token string) (string, error) {
				switch {
				case token != "":
					return "", &ghError{args: args, stderr: refusalStderr[tc.refusal], err: errors.New("exit status 1")}
				case tc.userFails:
					return "", &ghError{args: args, stderr: "gh: HTTP 500: boom", err: errors.New("exit status 1")}
				}
				return "user logs", nil
			}}
			src := installationSource(map[string]string{"actions": "read"})
			p := New(zerolog.New(&logs), WithRunGH(gh.run))
			p.SetInstallationTokens(src)

			out, err := p.GetFailedCheckLogs(context.Background(), testOrigin, "1")
			calls := gh.snapshot()
			if len(calls) != 2 || calls[0].token != testInstallTok || calls[1].token != "" {
				t.Fatalf("gh calls = %+v, want one installation call then one user retry", calls)
			}
			if tc.userFails {
				if err == nil || !strings.Contains(err.Error(), "boom") {
					t.Fatalf("err = %v, want the user retry's failure as-is", err)
				}
			} else if err != nil || out != "user logs" {
				t.Fatalf("GetFailedCheckLogs = %q, %v; want the user retry's result", out, err)
			}
			wantInvalidations := []string(nil)
			if tc.wantInvalidate {
				wantInvalidations = []string{testNWO + " " + testInstallTok}
			}
			if got := src.invalidations(); !slices.Equal(got, wantInvalidations) {
				t.Fatalf("Invalidate calls = %q, want %q", got, wantInvalidations)
			}
			if !strings.Contains(logs.String(), "retrying once on the user login") {
				t.Fatalf("no refusal warning logged:\n%s", logs.String())
			}
			for _, rendered := range []string{logs.String(), errText(err)} {
				if strings.Contains(rendered, testInstallTok) {
					t.Fatalf("the installation token leaked:\n%s", rendered)
				}
			}
		})
	}
}

func TestNotAccessibleRefusalSendsLaterCallsStraightToTheUserUntilTheTokenChanges(t *testing.T) {
	t.Parallel()
	var logs bytes.Buffer
	refused := map[string]bool{testInstallTok: true}
	gh := &tokenGH{reply: func(args []string, token string) (string, error) {
		if refused[token] {
			return "", &ghError{args: args, stderr: refusalStderr["not accessible"], err: errors.New("exit status 1")}
		}
		return "logs", nil
	}}
	src := installationSource(map[string]string{"actions": "read"})
	p := New(zerolog.New(&logs), WithRunGH(gh.run))
	p.SetInstallationTokens(src)
	ctx := context.Background()
	tokens := func() []string {
		var got []string
		for _, c := range gh.snapshot() {
			got = append(got, c.token)
		}
		gh.reset()
		return got
	}

	for range 3 {
		if _, err := p.GetFailedCheckLogs(ctx, testOrigin, "1"); err != nil {
			t.Fatalf("GetFailedCheckLogs: %v", err)
		}
	}
	if got, want := tokens(), []string{testInstallTok, "", "", ""}; !slices.Equal(got, want) {
		t.Fatalf("tokens = %q, want one refused installation call, then the user for every call", got)
	}
	if n := strings.Count(logs.String(), "installation token refused"); n != 1 {
		t.Fatalf("refusal warnings = %d, want 1:\n%s", n, logs.String())
	}

	_, _ = p.ListWorkflowRuns(ctx, testOrigin, testSHA)
	if got := tokens(); len(got) == 0 || got[0] != testInstallTok {
		t.Fatalf("tokens = %q, want another method still to try the installation token", got)
	}

	const reminted = "ghs_reminted-installation-token-do-not-print"
	src.mu.Lock()
	src.token.Value = reminted
	src.mu.Unlock()
	if _, err := p.GetFailedCheckLogs(ctx, testOrigin, "1"); err != nil {
		t.Fatalf("GetFailedCheckLogs: %v", err)
	}
	if got, want := tokens(), []string{reminted}; !slices.Equal(got, want) {
		t.Fatalf("tokens = %q, want a new token tried again", got)
	}
}

func errText(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

func TestInstallationAndUserPoolsPauseIndependently(t *testing.T) {
	t.Parallel()
	for _, exhausted := range []string{"user", "installation"} {
		t.Run(exhausted+" exhausted", func(t *testing.T) {
			t.Parallel()
			clock := newFakeClock()
			exhaustedToken := map[string]string{"user": "", "installation": testInstallTok}[exhausted]
			gh := &tokenGH{reply: func(args []string, token string) (string, error) {
				switch {
				case isRateLimitProbe(args) && token == exhaustedToken:
					return rateLimitBody(clock, 0, 20*time.Minute), nil
				case isRateLimitProbe(args):
					return rateLimitBody(clock, 4000, 20*time.Minute), nil
				case isPRView(args) && token == exhaustedToken:
					return "", errors.New(graphQLExhausted)
				case isPRView(args):
					return draftPRView, nil
				}
				return "{}", nil
			}}
			p := newRoutedProvider(gh, installationSource(map[string]string{"pull_requests": "read"}), WithNowFunc(clock.Now))
			ctx := context.Background()
			read := func() error { _, err := primaryPRRead(p, ctx, testOrigin, 7); return err }
			userRead := func() error {
				_, err := primaryPRRead(p, withRoute(ctx, "MergePR", testNWO), testOrigin, 7)
				return err
			}
			exhaustedRead, otherRead := read, userRead
			if exhausted == "user" {
				exhaustedRead, otherRead = userRead, read
			}

			err := exhaustedRead()
			if !errors.Is(err, vcs.ErrRateLimited) {
				t.Fatalf("exhausted pool read err = %v, want vcs.ErrRateLimited", err)
			}
			wantPool := map[string]string{"user": "for user", "installation": "for installation:42"}[exhausted]
			if !strings.Contains(err.Error(), wantPool) {
				t.Fatalf("err = %q, want it to name the pool (%q)", err, wantPool)
			}
			for _, c := range gh.snapshot() {
				if isRateLimitProbe(c.args) && c.token != exhaustedToken {
					t.Fatalf("rate_limit probe ran with token %q, want the refused identity's %q", c.token, exhaustedToken)
				}
			}
			gh.reset()
			if err := exhaustedRead(); !errors.Is(err, vcs.ErrRateLimited) || len(gh.snapshot()) != 0 {
				t.Fatalf("paused pool read err = %v after %d gh calls, want a breaker refusal with none", err, len(gh.snapshot()))
			}
			if err := otherRead(); err != nil {
				t.Fatalf("other pool read err = %v, want it to keep running", err)
			}
			if n := len(gh.snapshot()); n != 1 {
				t.Fatalf("other pool gh calls = %d, want 1", n)
			}
		})
	}
}

// writeStubGH puts a gh on a fresh PATH that prints the tokens it sees, or
// fails with fail on stderr when fail is set.
func writeStubGH(t *testing.T, fail string) {
	t.Helper()
	dir := t.TempDir()
	script := "#!/bin/sh\necho \"GH_TOKEN=${GH_TOKEN-unset} GITHUB_TOKEN=${GITHUB_TOKEN-unset}\"\n"
	if fail != "" {
		script = "#!/bin/sh\necho '" + fail + "' >&2\nexit 1\n"
	}
	if err := os.WriteFile(filepath.Join(dir, "gh"), []byte(script), 0o700); err != nil { // #nosec G306 -- test fixture must be executable
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+"/usr/bin:/bin")
}

// The stub-gh tests mutate the process env, so they cannot run in parallel.
func TestDefaultRunGHSetsTheTokenOnlyOnTheGHProcess(t *testing.T) {
	writeStubGH(t, "")
	t.Setenv("GH_TOKEN", "parent-gh-token")
	t.Setenv("GITHUB_TOKEN", "parent-github-token")
	ctx := context.Background()

	out, err := defaultRunGH(ctx, "api", "logs")
	if err != nil {
		t.Fatal(err)
	}
	if want := "GH_TOKEN=parent-gh-token GITHUB_TOKEN=parent-github-token\n"; out != want {
		t.Fatalf("user login gh saw %q, want the inherited env %q", out, want)
	}

	out, err = defaultRunGH(withIdentity(ctx, ghIdentity{token: testInstallTok}), "api", "logs")
	if err != nil {
		t.Fatal(err)
	}
	if want := "GH_TOKEN=" + testInstallTok + " GITHUB_TOKEN=unset\n"; out != want {
		t.Fatalf("installation gh saw %q, want %q", out, want)
	}
	if got := os.Getenv("GH_TOKEN"); got != "parent-gh-token" {
		t.Fatalf("daemon GH_TOKEN = %q after the call, want it unchanged", got)
	}
}

func TestDefaultRunGHWithoutATokenKeepsTheInheritedEnv(t *testing.T) {
	ctx := withIdentity(context.Background(), userIdentity)
	if env := ghEnv(ctx); env != nil {
		t.Fatalf("user login cmd.Env = %v, want nil (inherit)", env)
	}
	if env := ghEnv(context.Background()); env != nil {
		t.Fatalf("unrouted cmd.Env = %v, want nil (inherit)", env)
	}
}

func TestFailedInstallationCallErrorOmitsTheToken(t *testing.T) {
	e, _ := testAPIExecutor(t, func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = fmt.Fprint(w, `{"message":"server error"}`)
	})
	var logs bytes.Buffer
	p := New(zerolog.New(&logs), WithRunGH(e.run))
	p.SetInstallationTokens(installationSource(map[string]string{"actions": "read"}))
	_, err := p.GetFailedCheckLogs(context.Background(), testOrigin, "1")
	if err == nil || !strings.Contains(err.Error(), "server error") {
		t.Fatalf("err = %v, want the stub's failure", err)
	}
	if strings.Contains(err.Error(), testInstallTok) || strings.Contains(logs.String(), testInstallTok) {
		t.Fatalf("the installation token leaked into the error or logs:\n%v\n%s", err, logs.String())
	}
}

// recordedUsage is one UsageRecorder.Record call.
type recordedUsage struct{ label, quota, identity string }

type recordedSkip struct{ label, quota, identity, outcome string }

type fakeUsageRecorder struct {
	mu      sync.Mutex
	records []recordedUsage
	skips   []recordedSkip
}

func (r *fakeUsageRecorder) Record(label, quota, identity string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.records = append(r.records, recordedUsage{label, quota, identity})
}

func (r *fakeUsageRecorder) RecordSkip(label, quota, identity, outcome string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.skips = append(r.skips, recordedSkip{label, quota, identity, outcome})
}

func TestLedgerRecordsTheCallIdentity_GitHubUsage_AC226501(t *testing.T) {
	t.Parallel()
	usage := &fakeUsageRecorder{}
	gh := &tokenGH{reply: func(args []string, token string) (string, error) {
		if token != "" && len(args) > 3 && args[0] == "api" && strings.HasSuffix(args[3], "/merge") {
			t.Errorf("merge ran with the installation token")
		}
		return "{}", nil
	}}
	p := newRoutedProvider(gh, installationSource(map[string]string{"actions": "read"}), WithUsageRecorder(usage))
	ctx := context.Background()
	_, _ = p.GetFailedCheckLogs(ctx, testOrigin, "1")
	_ = p.MergePR(ctx, testOrigin, 7, vcs.MergePROpts{})

	want := []recordedUsage{
		{label: "daemon:unattributed", quota: "core", identity: "installation:42"},
		{label: "daemon:unattributed", quota: "core", identity: "user"},
		{label: "daemon:unattributed", quota: "core", identity: "user"},
	}
	usage.mu.Lock()
	defer usage.mu.Unlock()
	if !slices.Equal(usage.records, want) {
		t.Fatalf("ledger records = %+v, want %+v", usage.records, want)
	}
	for _, r := range usage.records {
		if strings.Contains(r.identity, testInstallTok) {
			t.Fatalf("a ledger record carries the token: %+v", r)
		}
	}
}

// TestBreakerSkipIsMeteredUnderTheRefusedIdentity: a read refused because its
// installation's pool is paused is metered as a breaker skip against that
// installation, never the user, and is not sent.
func TestBreakerSkipIsMeteredUnderTheRefusedIdentity_GitHubUsage_AC226501(t *testing.T) {
	t.Parallel()
	usage := &fakeUsageRecorder{}
	gh := &tokenGH{}
	p := newRoutedProvider(gh, installationSource(map[string]string{"actions": "read"}), WithUsageRecorder(usage))
	p.limits.pause(quotaPool{identity: "installation:42", quota: quotaCore}, time.Now().Add(time.Hour))

	if _, err := p.GetFailedCheckLogs(context.Background(), testOrigin, "1"); !errors.Is(err, vcs.ErrRateLimited) {
		t.Fatalf("GetFailedCheckLogs err = %v, want vcs.ErrRateLimited from the paused installation pool", err)
	}
	want := []recordedSkip{{label: "daemon:unattributed", quota: "core", identity: "installation:42", outcome: "breaker"}}
	usage.mu.Lock()
	defer usage.mu.Unlock()
	if !slices.Equal(usage.skips, want) || len(usage.records) != 0 {
		t.Fatalf("skips = %+v, sent = %+v; want skips %+v and nothing sent", usage.skips, usage.records, want)
	}
	if calls := gh.snapshot(); len(calls) != 0 {
		t.Fatalf("gh ran %d call(s) while the installation pool was paused", len(calls))
	}
}

func (r *fakeUsageRecorder) RecordNotModified(string, string, string) {}
