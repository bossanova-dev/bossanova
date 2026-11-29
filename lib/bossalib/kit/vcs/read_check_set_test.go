package vcs

import (
	"bytes"
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/rs/zerolog"
)

type workflowRunsCheckProvider struct {
	*receiptCheckProvider
	runs     []WorkflowRun
	runsErr  error
	runCalls int
}

func (p *workflowRunsCheckProvider) ListWorkflowRuns(context.Context, string, string) ([]WorkflowRun, error) {
	p.runCalls++
	return p.runs, p.runsErr
}

func TestReadCheckSet_ReconcilesSupersededCancelled(t *testing.T) {
	cancelled := CheckConclusionCancelled
	success := CheckConclusionSuccess
	cancelledCheck := CheckResult{
		Name:       "Notify on nightly failure",
		Workflow:   "scripts",
		Status:     CheckStatusCompleted,
		Conclusion: &cancelled,
	}
	passedCheck := CheckResult{
		Name:       "go-test",
		Workflow:   "CI",
		Status:     CheckStatusCompleted,
		Conclusion: &success,
	}

	for _, tc := range []struct {
		name         string
		checks       []CheckResult
		runs         []WorkflowRun
		runsErr      error
		noLister     bool
		headSHA      string
		wantVerdict  CheckVerdictState
		wantRunCalls int
		wantRunsRead bool
		wantRunsErr  bool
	}{
		{
			name:   "in-flight replacement computes pending",
			checks: []CheckResult{cancelledCheck, passedCheck},
			runs: []WorkflowRun{
				{Name: "scripts", HeadSHA: "96967f58", Status: "completed", Conclusion: "cancelled"},
				{Name: "scripts", HeadSHA: "96967f58", Status: "in_progress"},
			},
			headSHA:      "96967f58",
			wantVerdict:  CheckVerdictPending,
			wantRunCalls: 1,
			wantRunsRead: true,
		},
		{
			name:   "passed replacement drops cancellation",
			checks: []CheckResult{cancelledCheck, passedCheck},
			runs: []WorkflowRun{
				{Name: "scripts", HeadSHA: "96967f58", Status: "completed", Conclusion: "cancelled"},
				{Name: "scripts", HeadSHA: "96967f58", Status: "completed", Conclusion: "success"},
			},
			headSHA:      "96967f58",
			wantVerdict:  CheckVerdictGreen,
			wantRunCalls: 1,
			wantRunsRead: true,
		},
		{
			name:   "genuine cancellation with no replacement counts as failed",
			checks: []CheckResult{cancelledCheck, passedCheck},
			runs: []WorkflowRun{
				{Name: "scripts", HeadSHA: "96967f58", Status: "completed", Conclusion: "cancelled"},
			},
			headSHA:      "96967f58",
			wantVerdict:  CheckVerdictFailing,
			wantRunCalls: 1,
			wantRunsRead: true,
		},
		{
			name:         "runs-listing error leaves cancellation in place",
			checks:       []CheckResult{cancelledCheck, passedCheck},
			runsErr:      errors.New("github unavailable"),
			headSHA:      "96967f58",
			wantVerdict:  CheckVerdictFailing,
			wantRunCalls: 1,
			wantRunsErr:  true,
		},
		{
			name:        "missing workflow run lister leaves cancellation in place",
			checks:      []CheckResult{cancelledCheck, passedCheck},
			noLister:    true,
			headSHA:     "96967f58",
			wantVerdict: CheckVerdictFailing,
		},
		{
			name:        "no cancelled check skips listing workflow runs",
			checks:      []CheckResult{passedCheck},
			headSHA:     "96967f58",
			wantVerdict: CheckVerdictGreen,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			base := &receiptCheckProvider{
				legacyCheckProvider: &legacyCheckProvider{checks: tc.checks},
				set:                 CheckSet{Checks: tc.checks, HasBuildReceipt: true},
			}
			withRuns := &workflowRunsCheckProvider{
				receiptCheckProvider: base,
				runs:                 tc.runs,
				runsErr:              tc.runsErr,
			}
			var reader CheckResultsReader = withRuns
			if tc.noLister {
				reader = base
			}
			got, err := ReadCheckSet(context.Background(), reader, "owner/repo", 4630, tc.headSHA)
			if err != nil {
				t.Fatalf("ReadCheckSet: %v", err)
			}
			verdict := EvaluateChecks(tc.headSHA, got.Checks, nil)
			if verdict.State != tc.wantVerdict {
				t.Fatalf("verdict=%v (%s) want %v; checks=%+v", verdict.State, verdict.Reason, tc.wantVerdict, got.Checks)
			}
			if withRuns.runCalls != tc.wantRunCalls {
				t.Fatalf("ListWorkflowRuns calls=%d want %d", withRuns.runCalls, tc.wantRunCalls)
			}
			if got.RunsRead != tc.wantRunsRead {
				t.Fatalf("RunsRead=%v want %v", got.RunsRead, tc.wantRunsRead)
			}
			if (got.RunsErr != nil) != tc.wantRunsErr {
				t.Fatalf("RunsErr=%v wantErr=%v", got.RunsErr, tc.wantRunsErr)
			}
		})
	}
}

func TestReadCheckSet_RateLimitLogsOncePerWindow(t *testing.T) {
	cancelled := CheckConclusionCancelled
	checks := []CheckResult{{Name: "notify", Workflow: "scripts", Status: CheckStatusCompleted, Conclusion: &cancelled}}
	p := &workflowRunsCheckProvider{
		receiptCheckProvider: &receiptCheckProvider{
			legacyCheckProvider: &legacyCheckProvider{checks: checks},
			set:                 CheckSet{Checks: checks},
		},
		runsErr: ErrRateLimited,
	}
	var buf bytes.Buffer
	logger := zerolog.New(&buf)
	now := time.Date(2026, 11, 23, 12, 0, 0, 0, time.UTC)
	rll := &RateLimitLog{Now: func() time.Time { return now }}
	cfg := CheckReadLog{Logger: &logger, RateLimitLog: rll, Site: "display poller"}

	if _, err := ReadCheckSet(context.Background(), p, "owner/repo", 4630, "96967f58", cfg); err != nil {
		t.Fatalf("first ReadCheckSet: %v", err)
	}
	if _, err := ReadCheckSet(context.Background(), p, "owner/repo", 4630, "96967f58", cfg); err != nil {
		t.Fatalf("second ReadCheckSet: %v", err)
	}
	lines := strings.Split(strings.TrimSpace(buf.String()), "\n")
	if len(lines) != 2 {
		t.Fatalf("log lines = %d, want 2:\n%s", len(lines), buf.String())
	}
	if !strings.Contains(lines[0], `"level":"warn"`) || !strings.Contains(lines[1], `"level":"debug"`) {
		t.Fatalf("expected warn then debug, got:\n%s", buf.String())
	}
}

type dispatchedChecksProvider struct {
	*workflowRunsCheckProvider
	dispatched      []CheckResult
	dispatchedErr   error
	dispatchedCalls int
	lastHeadSHA     string
}

func (p *dispatchedChecksProvider) ListDispatchedChecks(_ context.Context, _ string, headSHA string) ([]CheckResult, error) {
	p.dispatchedCalls++
	p.lastHeadSHA = headSHA
	return p.dispatched, p.dispatchedErr
}

func TestReadCheckSetRequiring_DispatchedChecks(t *testing.T) {
	success := CheckConclusionSuccess
	failure := CheckConclusionFailure
	skipped := CheckConclusionSkipped
	cancelled := CheckConclusionCancelled

	skippedGoTest := CheckResult{
		Name:       "go-test",
		Workflow:   "Bazel",
		Status:     CheckStatusCompleted,
		Conclusion: &skipped,
	}
	passedGoTest := CheckResult{
		Name:       "go-test",
		Workflow:   "Bazel",
		Status:     CheckStatusCompleted,
		Conclusion: &success,
	}
	failedGoTest := CheckResult{
		Name:       "go-test",
		Workflow:   "Bazel",
		Status:     CheckStatusCompleted,
		Conclusion: &failure,
	}
	pendingGoTest := CheckResult{
		Name:     "go-test",
		Workflow: "Bazel",
		Status:   CheckStatusInProgress,
	}
	passedLint := CheckResult{
		Name:       "lint",
		Workflow:   "CI",
		Status:     CheckStatusCompleted,
		Conclusion: &success,
	}
	failedLint := CheckResult{
		Name:       "lint",
		Workflow:   "CI",
		Status:     CheckStatusCompleted,
		Conclusion: &failure,
	}
	cancelledNotify := CheckResult{
		Name:       "Notify on nightly failure",
		Workflow:   "scripts",
		Status:     CheckStatusCompleted,
		Conclusion: &cancelled,
	}

	const sha = "0123456789abcdef0123456789abcdef01234567"

	for _, tc := range []struct {
		name                string
		checks              []CheckResult
		dispatched          []CheckResult
		dispatchedErr       error
		runs                []WorkflowRun
		noDispatchedLister  bool
		headSHA             string
		required            []string
		wantVerdict         CheckVerdictState
		wantReason          string
		wantDispatchedCalls int
		wantDispatchedRead  bool
		wantDispatchedErr   bool
		wantRunCalls        int
		wantRunsRead        bool
		wantCheckCount      int
		wantRawCheckCount   int
	}{
		{
			name:                "skipped required check replaced by green dispatched run",
			checks:              []CheckResult{skippedGoTest},
			dispatched:          []CheckResult{passedGoTest},
			headSHA:             sha,
			required:            []string{"go-test"},
			wantVerdict:         CheckVerdictGreen,
			wantReason:          CheckVerdictReasonOK,
			wantDispatchedCalls: 1,
			wantDispatchedRead:  true,
			wantCheckCount:      1,
		},
		{
			name:                "absent required check answered by pending dispatched run",
			checks:              []CheckResult{passedLint},
			dispatched:          []CheckResult{pendingGoTest},
			headSHA:             sha,
			required:            []string{"go-test"},
			wantVerdict:         CheckVerdictPending,
			wantReason:          CheckVerdictReasonPending,
			wantDispatchedCalls: 1,
			wantDispatchedRead:  true,
			wantCheckCount:      2,
		},
		{
			name:                "dispatched failure makes head failing",
			checks:              []CheckResult{skippedGoTest},
			dispatched:          []CheckResult{failedGoTest},
			headSHA:             sha,
			required:            []string{"go-test"},
			wantVerdict:         CheckVerdictFailing,
			wantReason:          CheckVerdictReasonFailed,
			wantDispatchedCalls: 1,
			wantDispatchedRead:  true,
			wantCheckCount:      1,
		},
		{
			name:                "PR-event failure skips dispatched read",
			checks:              []CheckResult{skippedGoTest, failedLint},
			dispatched:          []CheckResult{passedGoTest},
			headSHA:             sha,
			required:            []string{"go-test"},
			wantVerdict:         CheckVerdictFailing,
			wantReason:          CheckVerdictReasonFailed,
			wantDispatchedCalls: 0,
			wantCheckCount:      2,
		},
		{
			name:                "nothing required skips dispatched read",
			checks:              []CheckResult{skippedGoTest},
			dispatched:          []CheckResult{passedGoTest},
			headSHA:             sha,
			required:            nil,
			wantVerdict:         CheckVerdictGreen,
			wantReason:          CheckVerdictReasonNoGateRan,
			wantDispatchedCalls: 0,
			wantCheckCount:      1,
		},
		{
			name:                "all required checks already ran skips dispatched read",
			checks:              []CheckResult{passedGoTest},
			dispatched:          []CheckResult{passedGoTest},
			headSHA:             sha,
			required:            []string{"go-test"},
			wantVerdict:         CheckVerdictGreen,
			wantReason:          CheckVerdictReasonOK,
			wantDispatchedCalls: 0,
			wantCheckCount:      1,
		},
		{
			name:                "empty headSHA skips dispatched read",
			checks:              []CheckResult{skippedGoTest},
			dispatched:          []CheckResult{passedGoTest},
			headSHA:             "",
			required:            []string{"go-test"},
			wantVerdict:         CheckVerdictUnknown,
			wantReason:          CheckVerdictReasonNotRequested,
			wantDispatchedCalls: 0,
			wantCheckCount:      1,
		},
		{
			name:                "provider without capability stays not-requested",
			checks:              []CheckResult{skippedGoTest},
			dispatched:          []CheckResult{passedGoTest},
			noDispatchedLister:  true,
			headSHA:             sha,
			required:            []string{"go-test"},
			wantVerdict:         CheckVerdictUnknown,
			wantReason:          CheckVerdictReasonNotRequested,
			wantDispatchedCalls: 0,
			wantCheckCount:      1,
		},
		{
			name:                "dispatched read error keeps rollup checks and records DispatchedErr",
			checks:              []CheckResult{skippedGoTest},
			dispatchedErr:       errors.New("graphql unavailable"),
			headSHA:             sha,
			required:            []string{"go-test"},
			wantVerdict:         CheckVerdictUnknown,
			wantReason:          CheckVerdictReasonNotRequested,
			wantDispatchedCalls: 1,
			wantDispatchedErr:   true,
			wantCheckCount:      1,
		},
		{
			name:       "cancelled dispatched run reconciled against same-head success run",
			checks:     []CheckResult{skippedGoTest},
			dispatched: []CheckResult{passedGoTest, cancelledNotify},
			runs: []WorkflowRun{
				{Name: "scripts", HeadSHA: sha, Status: "completed", Conclusion: "cancelled"},
				{Name: "scripts", HeadSHA: sha, Status: "completed", Conclusion: "success"},
			},
			headSHA:             sha,
			required:            []string{"go-test"},
			wantVerdict:         CheckVerdictGreen,
			wantReason:          CheckVerdictReasonOK,
			wantDispatchedCalls: 1,
			wantDispatchedRead:  true,
			wantRunCalls:        1,
			wantRunsRead:        true,
			wantCheckCount:      1,
			wantRawCheckCount:   2,
		},
		{
			name:       "cancelled PR-event check discounted during trigger still reads dispatched and reconciles",
			checks:     []CheckResult{skippedGoTest, cancelledNotify},
			dispatched: []CheckResult{passedGoTest},
			runs: []WorkflowRun{
				{Name: "scripts", HeadSHA: sha, Status: "completed", Conclusion: "success"},
			},
			headSHA:             sha,
			required:            []string{"go-test"},
			wantVerdict:         CheckVerdictGreen,
			wantReason:          CheckVerdictReasonOK,
			wantDispatchedCalls: 1,
			wantDispatchedRead:  true,
			wantRunCalls:        1,
			wantRunsRead:        true,
			wantCheckCount:      1,
			wantRawCheckCount:   2,
		},
		{
			name: "cancelled required PR-event check superseded by workflow_dispatch reads dispatched",
			checks: []CheckResult{
				{Name: "go-test", Workflow: "Bazel", Status: CheckStatusCompleted, Conclusion: &cancelled},
			},
			dispatched: []CheckResult{passedGoTest},
			runs: []WorkflowRun{
				{Name: "Bazel", HeadSHA: sha, Status: "completed", Conclusion: "success"},
			},
			headSHA:             sha,
			required:            []string{"go-test"},
			wantVerdict:         CheckVerdictGreen,
			wantReason:          CheckVerdictReasonOK,
			wantDispatchedCalls: 1,
			wantDispatchedRead:  true,
			wantRunCalls:        1,
			wantRunsRead:        true,
			wantCheckCount:      1,
			wantRawCheckCount:   2,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			base := &receiptCheckProvider{
				legacyCheckProvider: &legacyCheckProvider{checks: tc.checks},
				set:                 CheckSet{Checks: tc.checks, HasBuildReceipt: true},
			}
			withRuns := &workflowRunsCheckProvider{
				receiptCheckProvider: base,
				runs:                 tc.runs,
			}
			withDispatched := &dispatchedChecksProvider{
				workflowRunsCheckProvider: withRuns,
				dispatched:                tc.dispatched,
				dispatchedErr:             tc.dispatchedErr,
			}
			var reader CheckResultsReader = withDispatched
			if tc.noDispatchedLister {
				reader = withRuns
			}
			got, err := ReadCheckSetRequiring(context.Background(), reader, "owner/repo", 4630, tc.headSHA, tc.required)
			if err != nil {
				t.Fatalf("ReadCheckSetRequiring: %v", err)
			}
			verdict := EvaluateChecksRequiring(tc.headSHA, got.Checks, nil, tc.required)
			if verdict.State != tc.wantVerdict || verdict.Reason != tc.wantReason {
				t.Fatalf("verdict=%v/%s want %v/%s; checks=%+v", verdict.State, verdict.Reason, tc.wantVerdict, tc.wantReason, got.Checks)
			}
			if withDispatched.dispatchedCalls != tc.wantDispatchedCalls {
				t.Fatalf("ListDispatchedChecks calls=%d want %d", withDispatched.dispatchedCalls, tc.wantDispatchedCalls)
			}
			if got.DispatchedRead != tc.wantDispatchedRead {
				t.Fatalf("DispatchedRead=%v want %v", got.DispatchedRead, tc.wantDispatchedRead)
			}
			if (got.DispatchedErr != nil) != tc.wantDispatchedErr {
				t.Fatalf("DispatchedErr=%v wantErr=%v", got.DispatchedErr, tc.wantDispatchedErr)
			}
			if tc.wantDispatchedErr && !reflect.DeepEqual(got.Checks, tc.checks) {
				t.Fatalf("Checks mutated on error: got %+v want %+v", got.Checks, tc.checks)
			}
			if withRuns.runCalls != tc.wantRunCalls {
				t.Fatalf("ListWorkflowRuns calls=%d want %d", withRuns.runCalls, tc.wantRunCalls)
			}
			if got.RunsRead != tc.wantRunsRead {
				t.Fatalf("RunsRead=%v want %v", got.RunsRead, tc.wantRunsRead)
			}
			if len(got.Checks) != tc.wantCheckCount {
				t.Fatalf("len(Checks)=%d want %d: %+v", len(got.Checks), tc.wantCheckCount, got.Checks)
			}
			if len(got.RawChecks) != tc.wantRawCheckCount {
				t.Fatalf("len(RawChecks)=%d want %d: %+v", len(got.RawChecks), tc.wantRawCheckCount, got.RawChecks)
			}
		})
	}
}

func TestReadCheckSetRequiring_ReadCheckSetNeverCallsDispatchedLister(t *testing.T) {
	skipped := CheckConclusionSkipped
	success := CheckConclusionSuccess
	checks := []CheckResult{{Name: "go-test", Workflow: "Bazel", Status: CheckStatusCompleted, Conclusion: &skipped}}
	p := &dispatchedChecksProvider{
		workflowRunsCheckProvider: &workflowRunsCheckProvider{
			receiptCheckProvider: &receiptCheckProvider{
				legacyCheckProvider: &legacyCheckProvider{checks: checks},
				set:                 CheckSet{Checks: checks},
			},
		},
		dispatched: []CheckResult{{Name: "go-test", Workflow: "Bazel", Status: CheckStatusCompleted, Conclusion: &success}},
	}
	got, err := ReadCheckSet(context.Background(), p, "owner/repo", 4630, "0123456789abcdef0123456789abcdef01234567")
	if err != nil {
		t.Fatalf("ReadCheckSet: %v", err)
	}
	if p.dispatchedCalls != 0 {
		t.Fatalf("ListDispatchedChecks calls=%d want 0", p.dispatchedCalls)
	}
	if got.DispatchedRead || got.DispatchedErr != nil {
		t.Fatalf("unexpected dispatched flags: read=%v err=%v", got.DispatchedRead, got.DispatchedErr)
	}
}

func TestReadCheckSetRequiring_RateLimitLogsOncePerWindow(t *testing.T) {
	skipped := CheckConclusionSkipped
	checks := []CheckResult{{Name: "go-test", Workflow: "Bazel", Status: CheckStatusCompleted, Conclusion: &skipped}}
	p := &dispatchedChecksProvider{
		workflowRunsCheckProvider: &workflowRunsCheckProvider{
			receiptCheckProvider: &receiptCheckProvider{
				legacyCheckProvider: &legacyCheckProvider{checks: checks},
				set:                 CheckSet{Checks: checks},
			},
		},
		dispatchedErr: ErrRateLimited,
	}
	var buf bytes.Buffer
	logger := zerolog.New(&buf)
	now := time.Date(2026, 11, 23, 12, 0, 0, 0, time.UTC)
	rll := &RateLimitLog{Now: func() time.Time { return now }}
	cfg := CheckReadLog{Logger: &logger, RateLimitLog: rll, Site: "display poller"}

	if _, err := ReadCheckSetRequiring(context.Background(), p, "owner/repo", 4630, "96967f58", []string{"go-test"}, cfg); err != nil {
		t.Fatalf("first ReadCheckSetRequiring: %v", err)
	}
	if _, err := ReadCheckSetRequiring(context.Background(), p, "owner/repo", 4630, "96967f58", []string{"go-test"}, cfg); err != nil {
		t.Fatalf("second ReadCheckSetRequiring: %v", err)
	}
	lines := strings.Split(strings.TrimSpace(buf.String()), "\n")
	if len(lines) != 2 {
		t.Fatalf("log lines = %d, want 2:\n%s", len(lines), buf.String())
	}
	if !strings.Contains(lines[0], `"level":"warn"`) || !strings.Contains(lines[1], `"level":"debug"`) {
		t.Fatalf("expected warn then debug, got:\n%s", buf.String())
	}
}
