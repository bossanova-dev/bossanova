package github

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/recurser/bossalib/kit/vcs"
	"github.com/rs/zerolog"
)

func TestPRStatusGraphQL(t *testing.T) {
	t.Run("fixture parity", func(t *testing.T) {
		files, err := filepath.Glob("testdata/pr_status_*.json")
		if err != nil || len(files) == 0 {
			t.Fatal(files, err)
		}
		for _, file := range files {
			t.Run(file, func(t *testing.T) {
				body, err := os.ReadFile(file)
				if err != nil {
					t.Fatal(err)
				}
				var want prStatusFields
				if err := json.Unmarshal(body, &want); err != nil {
					t.Fatal(err)
				}
				if want.Reviews == nil {
					want.Reviews = []prReview{}
				}
				p := New(zerolog.Nop(), WithRunGH(func(_ context.Context, args ...string) (string, error) { return statusGraphQL(string(body)), nil }))
				raw, err := p.readPRStatus(t.Context(), "o/r", 7)
				if err != nil || !reflect.DeepEqual(raw, want) {
					t.Fatalf("got %+v, err %v; want %+v", raw, err, want)
				}
			})
		}
	})
	t.Run("reviews in order", func(t *testing.T) {
		p := New(zerolog.Nop(), WithRunGH(func(_ context.Context, args ...string) (string, error) {
			if slices.Contains(args, "cursor=next") {
				return prGraphQL(`{"state":"OPEN","reviews":{"nodes":[{"state":"APPROVED","authorAssociation":"MEMBER"}],"pageInfo":{}}}`), nil
			}
			return prGraphQL(`{"state":"OPEN","reviews":{"nodes":[{"state":"CHANGES_REQUESTED","authorAssociation":"MEMBER"}],"pageInfo":{"hasNextPage":true,"endCursor":"next"}}}`), nil
		}))
		raw, err := p.readPRStatus(t.Context(), "o/r", 7)
		if err != nil || len(raw.Reviews) != 2 || raw.Reviews[0].State != "CHANGES_REQUESTED" || raw.Reviews[1].State != "APPROVED" {
			t.Fatalf("%+v %v", raw, err)
		}
	})
	for name, body := range map[string]string{"missing cursor": prGraphQL(`{"reviews":{"pageInfo":{"hasNextPage":true}}}`), "null PR": prGraphQL("null"), "null repo": `{"data":{"repository":null}}`, "graphql errors": `{"errors":[{"message":"denied"}]}`, "parse": "{"} {
		t.Run(name, func(t *testing.T) {
			p := New(zerolog.Nop(), WithRunGH(func(context.Context, ...string) (string, error) { return body, nil }))
			if _, err := p.readPRStatus(t.Context(), "o/r", 7); err == nil {
				t.Fatal("accepted invalid page")
			}
		})
	}
	t.Run("page cap", func(t *testing.T) {
		calls := 0
		p := New(zerolog.Nop(), WithRunGH(func(context.Context, ...string) (string, error) {
			calls++
			return prGraphQL(`{"reviews":{"pageInfo":{"hasNextPage":true,"endCursor":"next"}}}`), nil
		}))
		if _, err := p.readPRStatus(t.Context(), "o/r", 7); err == nil || calls != openPRSnapshotMaxPages {
			t.Fatalf("calls=%d err=%v", calls, err)
		}
	})
}

func TestCheckSetGraphQL(t *testing.T) {
	for name, node := range map[string]string{"no commits": `{"commits":{"nodes":[]}}`, "null rollup": `{"commits":{"nodes":[{"commit":{"statusCheckRollup":null}}]}}`, "zero contexts": `{"commits":{"nodes":[{"commit":{"statusCheckRollup":{"contexts":{"nodes":[]}}}}]}}`} {
		t.Run(name, func(t *testing.T) {
			p := New(zerolog.Nop(), WithRunGH(func(context.Context, ...string) (string, error) { return prGraphQL(node), nil }))
			set, err := p.fetchCheckSet(t.Context(), "o/r", 7)
			if err != nil || set.Checks == nil || len(set.Checks) != 0 {
				t.Fatalf("%+v %v", set, err)
			}
		})
	}
	t.Run("paging and combined states", func(t *testing.T) {
		p := New(zerolog.Nop(), WithRunGH(func(_ context.Context, args ...string) (string, error) {
			if slices.Contains(args, "cursor=next") {
				return checksPage(`[{"__typename":"CheckRun","name":"test","status":"COMPLETED","conclusion":"FAILURE","startedAt":"2026-01-01T00:00:00Z"},{"__typename":"StatusContext","context":"boss/build","state":"SUCCESS"},{"__typename":"StatusContext","context":"other","state":"NEW_STATE"}]`, false, ""), nil
			}
			return checksPage(`[{"__typename":"CheckRun","name":"test","status":"IN_PROGRESS","startedAt":"2026-01-02T00:00:00Z"}]`, true, "next"), nil
		}))
		set, err := p.fetchCheckSet(t.Context(), "o/r", 7)
		if err != nil || len(set.Checks) != 2 || set.Checks[0].Status != vcs.CheckStatusInProgress || !set.Checks[1].Unclassified || !set.HasBuildReceipt {
			t.Fatalf("%+v %v", set, err)
		}
	})
}

func TestPRMergeCommitGraphQL(t *testing.T) {
	for _, tc := range []struct{ node, sha string }{{`{"state":"MERGED","mergeCommit":{"oid":"sha"}}`, "sha"}, {`{"state":"OPEN"}`, ""}, {`{"state":"MERGED","mergeCommit":null}`, ""}} {
		p := New(zerolog.Nop(), WithRunGH(func(_ context.Context, args ...string) (string, error) {
			if kind, _, ok := perPRQuery(args); !ok || kind != "merge" {
				return "", fmt.Errorf("unexpected args %v", args)
			}
			return prGraphQL(tc.node), nil
		}))
		sha, err := p.GetPRMergeCommit(t.Context(), "o/r", 7)
		if sha != tc.sha || (tc.sha == "" && !errors.Is(err, vcs.ErrPRNotMerged)) || (tc.sha != "" && err != nil) {
			t.Fatalf("sha=%s err=%v", sha, err)
		}
	}
}

func TestPRStatusGraphQLLaterPageRefusal(t *testing.T) {
	for _, kind := range []string{"status", "checks"} {
		t.Run(kind, func(t *testing.T) {
			pages := 0
			p := New(zerolog.Nop(), WithRunGH(func(_ context.Context, args ...string) (string, error) {
				if k, _, ok := perPRQuery(args); ok && k == kind {
					pages++
					if pages == 2 {
						return "", &rateLimitedError{quota: quotaGraphQL}
					}
					if kind == "checks" {
						return checksPage(`[{"__typename":"StatusContext","context":"old","state":"FAILURE"}]`, true, "next"), nil
					}
					return prGraphQL(`{"state":"OPEN","reviews":{"pageInfo":{"hasNextPage":true,"endCursor":"next"},"nodes":[]}}`), nil
				}
				if len(args) > 1 && args[1] == "rate_limit" {
					return `{}`, nil
				}
				if len(args) > 1 && strings.Contains(args[1], "/pulls/7/reviews") {
					return `[]`, nil
				}
				if len(args) > 1 && args[1] == "repos/o/r/pulls/7" {
					return `{"state":"closed","merged":true,"head":{"sha":"sha"}}`, nil
				}
				if len(args) > 1 && strings.Contains(args[1], "check-runs") {
					return `{"check_runs":[]}`, nil
				}
				if len(args) > 1 && strings.Contains(args[1], "/status?") {
					return `{"statuses":[]}`, nil
				}
				if len(args) > 1 && strings.Contains(args[1], "/actions/runs?") {
					return `{"workflow_runs":[]}`, nil
				}
				return "", fmt.Errorf("unexpected args %v", args)
			}))
			if kind == "status" {
				status, err := p.fetchPRStatus(t.Context(), "o/r", 7)
				if err != nil || !status.Degraded || status.State != vcs.PRStateMerged {
					t.Fatalf("%+v %v", status, err)
				}
			} else {
				set, err := p.fetchCheckSet(t.Context(), "o/r", 7)
				if err != nil || !set.Degraded || len(set.Checks) != 0 {
					t.Fatalf("%+v %v", set, err)
				}
			}
			if pages != 2 {
				t.Fatalf("got %d pages", pages)
			}
		})
	}
}

func TestListDispatchedChecks_FilteringAndMapping(t *testing.T) {
	const headSHA = "0123456789abcdef0123456789abcdef01234567"
	var gotArgs []string
	body := commitCheckSuitesGraphQL(4, `[
		{
			"commit": {"oid": "`+headSHA+`"},
			"workflowRun": {"event": "workflow_dispatch", "workflow": {"name": "Bazel"}},
			"checkRuns": {"totalCount": 2, "nodes": [
				{"name": "go-test", "status": "COMPLETED", "conclusion": "SUCCESS", "startedAt": "2026-11-01T10:05:00Z"},
				{"name": "go-lint", "status": "IN_PROGRESS", "conclusion": null, "startedAt": "2026-11-01T10:04:00Z"}
			]}
		},
		{
			"commit": {"oid": "`+headSHA+`"},
			"workflowRun": {"event": "pull_request", "workflow": {"name": "Bazel"}},
			"checkRuns": {"totalCount": 1, "nodes": [
				{"name": "go-test", "status": "COMPLETED", "conclusion": "SKIPPED", "startedAt": "2026-11-01T10:06:00Z"}
			]}
		},
		{
			"commit": {"oid": "`+headSHA+`"},
			"workflowRun": null,
			"checkRuns": {"totalCount": 1, "nodes": [
				{"name": "external", "status": "COMPLETED", "conclusion": "SUCCESS", "startedAt": "2026-11-01T10:07:00Z"}
			]}
		},
		{
			"commit": {"oid": "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"},
			"workflowRun": {"event": "workflow_dispatch", "workflow": {"name": "Bazel"}},
			"checkRuns": {"totalCount": 1, "nodes": [
				{"name": "stale-head", "status": "COMPLETED", "conclusion": "FAILURE", "startedAt": "2026-11-01T10:08:00Z"}
			]}
		}
	]`)
	p := New(zerolog.Nop(), WithRunGH(func(_ context.Context, args ...string) (string, error) {
		gotArgs = slices.Clone(args)
		if sha, ok := isCommitCheckSuitesQuery(args); !ok || sha != headSHA {
			return "", fmt.Errorf("unexpected args %v", args)
		}
		return body, nil
	}))

	var lister vcs.DispatchedCheckLister = p
	got, err := lister.ListDispatchedChecks(t.Context(), "o/r", headSHA)
	if err != nil {
		t.Fatalf("ListDispatchedChecks: %v", err)
	}
	if len(gotArgs) == 0 {
		t.Fatal("gh was not called")
	}
	success := vcs.CheckConclusionSuccess
	want := []vcs.CheckResult{
		{ID: "Bazel/go-test", Name: "go-test", Workflow: "Bazel", Status: vcs.CheckStatusCompleted, Conclusion: &success},
		{ID: "Bazel/go-lint", Name: "go-lint", Workflow: "Bazel", Status: vcs.CheckStatusInProgress},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v\nwant %+v", got, want)
	}
}

func TestListDispatchedChecks_DedupeNewestAndQueuedRedispatch(t *testing.T) {
	const headSHA = "0123456789abcdef0123456789abcdef01234567"
	success := vcs.CheckConclusionSuccess

	t.Run("newest dated run wins across suites", func(t *testing.T) {
		body := commitCheckSuitesGraphQL(2, `[
			{
				"commit": {"oid": "`+headSHA+`"},
				"workflowRun": {"event": "workflow_dispatch", "workflow": {"name": "Bazel"}},
				"checkRuns": {"totalCount": 1, "nodes": [
					{"name": "go-test", "status": "COMPLETED", "conclusion": "FAILURE", "startedAt": "2026-11-01T10:00:00Z"}
				]}
			},
			{
				"commit": {"oid": "`+headSHA+`"},
				"workflowRun": {"event": "workflow_dispatch", "workflow": {"name": "Bazel"}},
				"checkRuns": {"totalCount": 1, "nodes": [
					{"name": "go-test", "status": "COMPLETED", "conclusion": "SUCCESS", "startedAt": "2026-11-01T10:05:00Z"}
				]}
			}
		]`)
		p := New(zerolog.Nop(), WithRunGH(func(context.Context, ...string) (string, error) { return body, nil }))
		got, err := p.ListDispatchedChecks(t.Context(), "o/r", headSHA)
		if err != nil {
			t.Fatalf("ListDispatchedChecks: %v", err)
		}
		want := []vcs.CheckResult{
			{ID: "Bazel/go-test", Name: "go-test", Workflow: "Bazel", Status: vcs.CheckStatusCompleted, Conclusion: &success},
		}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("got %+v\nwant %+v", got, want)
		}
	})

	for _, tc := range []struct {
		name      string
		startedAt string
		status    string
		want      vcs.CheckResult
	}{
		{
			name:      "null startedAt queued",
			startedAt: `,"startedAt":null`,
			status:    "QUEUED",
			want:      vcs.CheckResult{ID: "Bazel/go-test", Name: "go-test", Workflow: "Bazel", Status: vcs.CheckStatusQueued},
		},
		{
			name:      "empty startedAt queued",
			startedAt: `,"startedAt":""`,
			status:    "QUEUED",
			want:      vcs.CheckResult{ID: "Bazel/go-test", Name: "go-test", Workflow: "Bazel", Status: vcs.CheckStatusQueued},
		},
		{
			name:      "omitted startedAt queued",
			startedAt: ``,
			status:    "QUEUED",
			want:      vcs.CheckResult{ID: "Bazel/go-test", Name: "go-test", Workflow: "Bazel", Status: vcs.CheckStatusQueued},
		},
		{
			name:      "null startedAt waiting",
			startedAt: `,"startedAt":null`,
			status:    "WAITING",
			want:      vcs.CheckResult{ID: "Bazel/go-test", Name: "go-test", Workflow: "Bazel", Status: vcs.CheckStatusQueued},
		},
		{
			name:      "null startedAt pending",
			startedAt: `,"startedAt":null`,
			status:    "PENDING",
			want:      vcs.CheckResult{ID: "Bazel/go-test", Name: "go-test", Workflow: "Bazel", Status: vcs.CheckStatusQueued},
		},
		{
			name:      "null startedAt requested",
			startedAt: `,"startedAt":null`,
			status:    "REQUESTED",
			want:      vcs.CheckResult{ID: "Bazel/go-test", Name: "go-test", Workflow: "Bazel", Status: vcs.CheckStatusCompleted, Unclassified: true},
		},
	} {
		t.Run(tc.name+" newer wins over older failed run", func(t *testing.T) {
			body := commitCheckSuitesGraphQL(2, `[
				{
					"createdAt": "2026-11-01T09:59:00Z",
					"commit": {"oid": "`+headSHA+`"},
					"workflowRun": {"createdAt": "2026-11-01T09:59:00Z", "event": "workflow_dispatch", "workflow": {"name": "Bazel"}},
					"checkRuns": {"totalCount": 1, "nodes": [
						{"name": "go-test", "status": "COMPLETED", "conclusion": "FAILURE", "startedAt": "2026-11-01T10:00:00Z"}
					]}
				},
				{
					"createdAt": "2026-11-01T10:05:00Z",
					"commit": {"oid": "`+headSHA+`"},
					"workflowRun": {"createdAt": "2026-11-01T10:05:00Z", "event": "workflow_dispatch", "workflow": {"name": "Bazel"}},
					"checkRuns": {"totalCount": 1, "nodes": [
						{"name": "go-test", "status": "`+tc.status+`", "conclusion": null`+tc.startedAt+`}
					]}
				}
			]`)
			p := New(zerolog.Nop(), WithRunGH(func(context.Context, ...string) (string, error) { return body, nil }))
			got, err := p.ListDispatchedChecks(t.Context(), "o/r", headSHA)
			if err != nil {
				t.Fatalf("ListDispatchedChecks: %v", err)
			}
			want := []vcs.CheckResult{tc.want}
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("got %+v\nwant %+v", got, want)
			}
		})

		t.Run("older "+tc.name+" does not override newer completed run", func(t *testing.T) {
			body := commitCheckSuitesGraphQL(2, `[
				{
					"createdAt": "2026-11-01T09:50:00Z",
					"commit": {"oid": "`+headSHA+`"},
					"workflowRun": {"createdAt": "2026-11-01T09:50:00Z", "event": "workflow_dispatch", "workflow": {"name": "Bazel"}},
					"checkRuns": {"totalCount": 1, "nodes": [
						{"name": "go-test", "status": "`+tc.status+`", "conclusion": null`+tc.startedAt+`}
					]}
				},
				{
					"createdAt": "2026-11-01T10:04:00Z",
					"commit": {"oid": "`+headSHA+`"},
					"workflowRun": {"createdAt": "2026-11-01T10:04:00Z", "event": "workflow_dispatch", "workflow": {"name": "Bazel"}},
					"checkRuns": {"totalCount": 1, "nodes": [
						{"name": "go-test", "status": "COMPLETED", "conclusion": "SUCCESS", "startedAt": "2026-11-01T10:05:00Z"}
					]}
				}
			]`)
			p := New(zerolog.Nop(), WithRunGH(func(context.Context, ...string) (string, error) { return body, nil }))
			got, err := p.ListDispatchedChecks(t.Context(), "o/r", headSHA)
			if err != nil {
				t.Fatalf("ListDispatchedChecks: %v", err)
			}
			want := []vcs.CheckResult{
				{ID: "Bazel/go-test", Name: "go-test", Workflow: "Bazel", Status: vcs.CheckStatusCompleted, Conclusion: &success},
			}
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("got %+v\nwant %+v", got, want)
			}
		})

		t.Run("newer "+tc.name+" wins over older dispatch that started later", func(t *testing.T) {
			body := commitCheckSuitesGraphQL(2, `[
				{
					"createdAt": "2026-11-01T10:00:00Z",
					"commit": {"oid": "`+headSHA+`"},
					"workflowRun": {"createdAt": "2026-11-01T10:00:00Z", "event": "workflow_dispatch", "workflow": {"name": "Bazel"}},
					"checkRuns": {"totalCount": 1, "nodes": [
						{"name": "go-test", "status": "COMPLETED", "conclusion": "SUCCESS", "startedAt": "2026-11-01T10:10:00Z"}
					]}
				},
				{
					"createdAt": "2026-11-01T10:05:00Z",
					"commit": {"oid": "`+headSHA+`"},
					"workflowRun": {"createdAt": "2026-11-01T10:05:00Z", "event": "workflow_dispatch", "workflow": {"name": "Bazel"}},
					"checkRuns": {"totalCount": 1, "nodes": [
						{"name": "go-test", "status": "`+tc.status+`", "conclusion": null`+tc.startedAt+`}
					]}
				}
			]`)
			p := New(zerolog.Nop(), WithRunGH(func(context.Context, ...string) (string, error) { return body, nil }))
			got, err := p.ListDispatchedChecks(t.Context(), "o/r", headSHA)
			if err != nil {
				t.Fatalf("ListDispatchedChecks: %v", err)
			}
			want := []vcs.CheckResult{tc.want}
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("got %+v\nwant %+v", got, want)
			}
		})
	}

	t.Run("PR rollup orders unstarted runs by suite createdAt", func(t *testing.T) {
		failure := vcs.CheckConclusionFailure
		p := New(zerolog.Nop(), WithRunGH(func(context.Context, ...string) (string, error) {
			return checksPage(`[
				{"__typename":"CheckRun","name":"app-check","status":"WAITING","startedAt":null,"checkSuite":{"createdAt":"2026-11-01T09:50:00Z","workflowRun":null}},
				{"__typename":"CheckRun","name":"app-check","status":"COMPLETED","conclusion":"FAILURE","startedAt":"2026-11-01T10:05:00Z","checkSuite":{"createdAt":"2026-11-01T10:04:00Z","workflowRun":null}},
				{"__typename":"CheckRun","name":"ci-check","status":"COMPLETED","conclusion":"FAILURE","startedAt":"2026-11-01T10:00:00Z","checkSuite":{"createdAt":"2026-11-01T09:59:00Z","workflowRun":{"createdAt":"2026-11-01T09:59:00Z","event":"pull_request","workflow":{"name":"CI"}}}},
				{"__typename":"CheckRun","name":"ci-check","status":"QUEUED","startedAt":null,"checkSuite":{"createdAt":"2026-11-01T10:06:00Z","workflowRun":{"createdAt":"2026-11-01T10:06:00Z","event":"pull_request","workflow":{"name":"CI"}}}}
			]`, false, ""), nil
		}))
		set, err := p.fetchCheckSet(t.Context(), "o/r", 7)
		if err != nil {
			t.Fatalf("fetchCheckSet: %v", err)
		}
		want := []vcs.CheckResult{
			{ID: "CI/ci-check", Name: "ci-check", Workflow: "CI", Status: vcs.CheckStatusQueued},
			{ID: "/app-check", Name: "app-check", Status: vcs.CheckStatusCompleted, Conclusion: &failure},
		}
		if !reflect.DeepEqual(set.Checks, want) {
			t.Fatalf("got %+v\nwant %+v", set.Checks, want)
		}
	})
}

func TestListDispatchedChecks_FailClosedErrors(t *testing.T) {
	const headSHA = "0123456789abcdef0123456789abcdef01234567"

	t.Run("empty headSHA and invalid repo fail before gh", func(t *testing.T) {
		calls := 0
		p := New(zerolog.Nop(), WithRunGH(func(context.Context, ...string) (string, error) {
			calls++
			return "", nil
		}))
		if _, err := p.ListDispatchedChecks(t.Context(), "o/r", ""); err == nil {
			t.Fatal("accepted empty headSHA")
		}
		if _, err := p.ListDispatchedChecks(t.Context(), "not-a-repo", headSHA); err == nil {
			t.Fatal("accepted invalid repo")
		}
		if calls != 0 {
			t.Fatalf("gh calls = %d, want 0", calls)
		}
	})

	cases := map[string]string{
		"invalid json":   `{`,
		"graphql errors": `{"errors":[{"message":"forbidden"}]}`,
		"null repo":      `{"data":{"repository":null}}`,
		"null object":    `{"data":{"repository":{"object":null}}}`,
		"non-commit":     `{"data":{"repository":{"object":{}}}}`,
		"null suites":    `{"data":{"repository":{"object":{"checkSuites":null}}}}`,
		"missing count":  `{"data":{"repository":{"object":{"checkSuites":{"nodes":[]}}}}}`,
		"null nodes":     `{"data":{"repository":{"object":{"checkSuites":{"totalCount":0,"nodes":null}}}}}`,
		"suite truncation": commitCheckSuitesGraphQL(2, `[
			{"commit":{"oid":"`+headSHA+`"},"workflowRun":{"event":"workflow_dispatch","workflow":{"name":"Bazel"}},"checkRuns":{"totalCount":0,"nodes":[]}}
		]`),
		"run truncation": commitCheckSuitesGraphQL(1, `[
			{"commit":{"oid":"`+headSHA+`"},"workflowRun":{"event":"workflow_dispatch","workflow":{"name":"Bazel"}},"checkRuns":{"totalCount":2,"nodes":[{"name":"go-test","status":"COMPLETED","conclusion":"SUCCESS","startedAt":"2026-11-01T10:00:00Z"}]}}
		]`),
		"null checkRuns on dispatched suite": commitCheckSuitesGraphQL(1, `[
			{"commit":{"oid":"`+headSHA+`"},"workflowRun":{"event":"workflow_dispatch","workflow":{"name":"Bazel"}},"checkRuns":null}
		]`),
	}
	for name, body := range cases {
		t.Run(name, func(t *testing.T) {
			p := New(zerolog.Nop(), WithRunGH(func(context.Context, ...string) (string, error) { return body, nil }))
			if _, err := p.ListDispatchedChecks(t.Context(), "o/r", headSHA); err == nil {
				t.Fatalf("accepted malformed/truncated response: %s", body)
			}
		})
	}
}

func TestListDispatchedChecks_CachingAndInvalidation(t *testing.T) {
	const (
		headA = "0123456789abcdef0123456789abcdef01234567"
		headB = "fedcba9876543210fedcba9876543210fedcba98"
	)
	calls := 0
	p := New(zerolog.Nop(), WithNowFunc(newFakeClock().Now), WithRunGH(func(_ context.Context, args ...string) (string, error) {
		calls++
		sha, ok := isCommitCheckSuitesQuery(args)
		if !ok {
			return "", fmt.Errorf("unexpected args %v", args)
		}
		return commitCheckSuitesGraphQL(1, `[
			{"commit":{"oid":"`+sha+`"},"workflowRun":{"event":"workflow_dispatch","workflow":{"name":"Bazel"}},"checkRuns":{"totalCount":1,"nodes":[
				{"name":"go-test","status":"COMPLETED","conclusion":"SUCCESS","startedAt":"2026-11-01T10:00:00Z"}
			]}}
		]`), nil
	}))

	bg := vcs.WithCachedReads(t.Context())
	first, err := p.ListDispatchedChecks(bg, "https://github.com/O/R", headA)
	if err != nil || len(first) != 1 {
		t.Fatalf("first cached read: %+v, %v", first, err)
	}
	first[0].Name = "mutated"

	second, err := p.ListDispatchedChecks(bg, "o/r", headA)
	if err != nil || len(second) != 1 || second[0].Name != "go-test" {
		t.Fatalf("second cached read: %+v, %v", second, err)
	}
	if calls != 1 {
		t.Fatalf("gh calls after two background reads = %d, want 1", calls)
	}

	if _, err := p.ListDispatchedChecks(bg, "o/r", headB); err != nil {
		t.Fatalf("headB cached read: %v", err)
	}
	if calls != 2 {
		t.Fatalf("gh calls after headB read = %d, want 2", calls)
	}

	p.InvalidateRepo("https://github.com/O/R")
	if _, err := p.ListDispatchedChecks(bg, "o/r", headA); err != nil {
		t.Fatalf("after InvalidateRepo read: %v", err)
	}
	if calls != 3 {
		t.Fatalf("gh calls after InvalidateRepo = %d, want 3", calls)
	}

	if _, err := p.ListDispatchedChecks(t.Context(), "o/r", headA); err != nil {
		t.Fatalf("fresh read: %v", err)
	}
	if calls != 4 {
		t.Fatalf("gh calls after fresh read = %d, want 4", calls)
	}
}
