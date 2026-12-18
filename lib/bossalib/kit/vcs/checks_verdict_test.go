package vcs

import (
	"errors"
	"reflect"
	"testing"
)

func TestEvaluateChecks(t *testing.T) {
	success := CheckConclusionSuccess
	failure := CheckConclusionFailure
	cancelled := CheckConclusionCancelled
	timedOut := CheckConclusionTimedOut
	skipped := CheckConclusionSkipped
	neutral := CheckConclusionNeutral

	tests := []struct {
		name             string
		checks           []CheckResult
		readErr          error
		wantState        CheckVerdictState
		wantReason       string
		wantPassed       int
		wantFailed       int
		wantPending      int
		wantSkipped      int
		wantUnclassified int
	}{
		{
			name:       "no checks",
			wantState:  CheckVerdictUnknown,
			wantReason: CheckVerdictReasonNoChecks,
		},
		{
			name:       "read error is unreadable",
			readErr:    errors.New("gh failed"),
			wantState:  CheckVerdictUnknown,
			wantReason: CheckVerdictReasonUnreadable,
		},
		{
			name:        "in progress with nil conclusion is pending",
			checks:      []CheckResult{{Name: "build", Status: CheckStatusInProgress}},
			wantState:   CheckVerdictPending,
			wantReason:  CheckVerdictReasonPending,
			wantPending: 1,
		},
		{
			name:             "completed nil conclusion is unclassified",
			checks:           []CheckResult{{Name: "build", Status: CheckStatusCompleted}},
			wantState:        CheckVerdictUnknown,
			wantReason:       CheckVerdictReasonUnclassified,
			wantUnclassified: 1,
		},
		{
			name:        "failure wins over pending",
			checks:      []CheckResult{{Name: "build", Status: CheckStatusCompleted, Conclusion: &failure}, {Name: "lint", Status: CheckStatusQueued}},
			wantState:   CheckVerdictFailing,
			wantReason:  CheckVerdictReasonFailed,
			wantFailed:  1,
			wantPending: 1,
		},
		{
			name:       "cancelled is failing",
			checks:     []CheckResult{{Name: "build", Status: CheckStatusCompleted, Conclusion: &cancelled}},
			wantState:  CheckVerdictFailing,
			wantReason: CheckVerdictReasonFailed,
			wantFailed: 1,
		},
		{
			name:       "timed out is failing",
			checks:     []CheckResult{{Name: "build", Status: CheckStatusCompleted, Conclusion: &timedOut}},
			wantState:  CheckVerdictFailing,
			wantReason: CheckVerdictReasonFailed,
			wantFailed: 1,
		},
		{
			name:        "success with skipped decoy",
			checks:      []CheckResult{{Name: "go-test", Status: CheckStatusCompleted, Conclusion: &success}, {Name: "test-go", Status: CheckStatusCompleted, Conclusion: &skipped}},
			wantState:   CheckVerdictGreen,
			wantReason:  CheckVerdictReasonOK,
			wantPassed:  1,
			wantSkipped: 1,
		},
		{
			name:        "all skipped or neutral means no gate ran",
			checks:      []CheckResult{{Name: "docs", Status: CheckStatusCompleted, Conclusion: &skipped}, {Name: "noop", Status: CheckStatusCompleted, Conclusion: &neutral}},
			wantState:   CheckVerdictGreen,
			wantReason:  CheckVerdictReasonNoGateRan,
			wantSkipped: 2,
		},
		{
			name:             "unclassified flag is unknown",
			checks:           []CheckResult{{Name: "build", Status: CheckStatusCompleted, Unclassified: true}},
			wantState:        CheckVerdictUnknown,
			wantReason:       CheckVerdictReasonUnclassified,
			wantUnclassified: 1,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := EvaluateChecks("sha", tt.checks, tt.readErr)
			if viaEmpty := EvaluateChecksRequiring("sha", tt.checks, tt.readErr, []string{}); !reflect.DeepEqual(viaEmpty, got) {
				t.Errorf("EvaluateChecksRequiring(empty) = %+v, want %+v", viaEmpty, got)
			}
			if got.State != tt.wantState {
				t.Fatalf("State = %s, want %s", got.State, tt.wantState)
			}
			if got.Reason != tt.wantReason {
				t.Errorf("Reason = %q, want %q", got.Reason, tt.wantReason)
			}
			if got.HeadSHA != "sha" {
				t.Errorf("HeadSHA = %q, want sha", got.HeadSHA)
			}
			if got.Total != len(tt.checks) {
				t.Errorf("Total = %d, want %d", got.Total, len(tt.checks))
			}
			if got.Passed != tt.wantPassed {
				t.Errorf("Passed = %d, want %d", got.Passed, tt.wantPassed)
			}
			if got.Failed != tt.wantFailed {
				t.Errorf("Failed = %d, want %d", got.Failed, tt.wantFailed)
			}
			if got.Pending != tt.wantPending {
				t.Errorf("Pending = %d, want %d", got.Pending, tt.wantPending)
			}
			if got.Skipped != tt.wantSkipped {
				t.Errorf("Skipped = %d, want %d", got.Skipped, tt.wantSkipped)
			}
			if got.Unclassified != tt.wantUnclassified {
				t.Errorf("Unclassified = %d, want %d", got.Unclassified, tt.wantUnclassified)
			}
			if got.IsGreen() != (tt.wantState == CheckVerdictGreen) {
				t.Errorf("IsGreen() = %v, want %v", got.IsGreen(), tt.wantState == CheckVerdictGreen)
			}
			if got.DemonstratedPass() != (tt.wantState == CheckVerdictGreen && tt.wantPassed > 0) {
				t.Errorf("DemonstratedPass() = %v", got.DemonstratedPass())
			}
		})
	}
}

func TestCheckVerdictAt(t *testing.T) {
	success := CheckConclusionSuccess
	verdict := EvaluateChecks("old-sha", []CheckResult{{Status: CheckStatusCompleted, Conclusion: &success}}, nil)

	if got := verdict.At("old-sha"); got.State != CheckVerdictGreen || got.Reason != CheckVerdictReasonOK {
		t.Fatalf("At(old-sha) = %s/%s, want Green/ok", got.State, got.Reason)
	}
	if got := verdict.At("new-sha"); got.State != CheckVerdictUnknown || got.Reason != CheckVerdictReasonStaleSHA {
		t.Fatalf("At(new-sha) = %s/%s, want Unknown/stale-sha", got.State, got.Reason)
	}
	if got := verdict.At(""); got.State != CheckVerdictUnknown || got.Reason != CheckVerdictReasonStaleSHA {
		t.Fatalf("At(empty) = %s/%s, want Unknown/stale-sha", got.State, got.Reason)
	}
}

func TestEvaluateChecks_PendingVerifyExcluded(t *testing.T) {
	success := CheckConclusionSuccess
	failure := CheckConclusionFailure

	tests := []struct {
		name        string
		checks      []CheckResult
		wantState   CheckVerdictState
		wantReason  string
		wantTotal   int
		wantPassed  int
		wantFailed  int
		wantPending int
	}{
		{
			name: "pending verify claim on green CI is green",
			checks: []CheckResult{
				{Name: "build", Status: CheckStatusCompleted, Conclusion: &success},
				{Name: VerifyStatusContext, Status: CheckStatusQueued, Description: "verifying… tok"},
			},
			wantState:  CheckVerdictGreen,
			wantReason: CheckVerdictReasonOK,
			wantTotal:  1,
			wantPassed: 1,
		},
		{
			name: "pending verify park on green CI is green",
			checks: []CheckResult{
				{Name: "build", Status: CheckStatusCompleted, Conclusion: &success},
				{Name: VerifyStatusContext, Status: CheckStatusQueued, Description: "needs human: ledger-open"},
			},
			wantState:  CheckVerdictGreen,
			wantReason: CheckVerdictReasonOK,
			wantTotal:  1,
			wantPassed: 1,
		},
		{
			name: "ordinary pending still pending beside pending verify",
			checks: []CheckResult{
				{Name: "build", Status: CheckStatusInProgress},
				{Name: VerifyStatusContext, Status: CheckStatusQueued, Description: "waiting: checks-pending"},
			},
			wantState:   CheckVerdictPending,
			wantReason:  CheckVerdictReasonPending,
			wantTotal:   1,
			wantPending: 1,
		},
		{
			name: "lone pending verify judges nothing",
			checks: []CheckResult{
				{Name: VerifyStatusContext, Status: CheckStatusQueued, Description: "verifying… tok"},
			},
			wantState:  CheckVerdictUnknown,
			wantReason: CheckVerdictReasonNoChecks,
		},
		{
			name: "completed verify failure is still failing",
			checks: []CheckResult{
				{Name: "build", Status: CheckStatusCompleted, Conclusion: &success},
				{Name: VerifyStatusContext, Status: CheckStatusCompleted, Conclusion: &failure, Description: "defect: tests red"},
			},
			wantState:  CheckVerdictFailing,
			wantReason: CheckVerdictReasonFailed,
			wantTotal:  2,
			wantPassed: 1,
			wantFailed: 1,
		},
		{
			name: "completed verify success counts as a pass",
			checks: []CheckResult{
				{Name: VerifyStatusContext, Status: CheckStatusCompleted, Conclusion: &success, Description: "verified"},
			},
			wantState:  CheckVerdictGreen,
			wantReason: CheckVerdictReasonOK,
			wantTotal:  1,
			wantPassed: 1,
		},
		{
			name: "differently cased context is ordinary pending",
			checks: []CheckResult{
				{Name: "build", Status: CheckStatusCompleted, Conclusion: &success},
				{Name: "Boss/Verify", Status: CheckStatusQueued, Description: "verifying…"},
			},
			wantState:   CheckVerdictPending,
			wantReason:  CheckVerdictReasonPending,
			wantTotal:   2,
			wantPassed:  1,
			wantPending: 1,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := EvaluateChecks("sha", tt.checks, nil)
			if got.State != tt.wantState || got.Reason != tt.wantReason {
				t.Fatalf("verdict = %s/%s, want %s/%s", got.State, got.Reason, tt.wantState, tt.wantReason)
			}
			if got.Total != tt.wantTotal {
				t.Errorf("Total = %d, want %d", got.Total, tt.wantTotal)
			}
			if got.Passed != tt.wantPassed || got.Failed != tt.wantFailed || got.Pending != tt.wantPending {
				t.Errorf("passed/failed/pending = %d/%d/%d, want %d/%d/%d",
					got.Passed, got.Failed, got.Pending, tt.wantPassed, tt.wantFailed, tt.wantPending)
			}
		})
	}
}

func TestClassifyVerify(t *testing.T) {
	success := CheckConclusionSuccess
	failure := CheckConclusionFailure
	pending := func(desc string) CheckResult {
		return CheckResult{Name: VerifyStatusContext, Status: CheckStatusQueued, Description: desc}
	}

	tests := []struct {
		name       string
		checks     []CheckResult
		wantKind   VerifyPhaseKind
		wantReason string
		wantLabel  string
	}{
		{name: "no checks", wantKind: VerifyPhaseNone},
		{name: "compact sign-off codes", checks: []CheckResult{pending("needs human: +database,+security,+ui,+judge,+api-contract,+infra,+asks · low")}, wantKind: VerifyPhaseNeedsHuman, wantReason: "human-review:database,human-review:security,human-review:ui,human-review:judge,human-review:api-contract,human-review:infra,human-review:asks", wantLabel: "low"},
		{name: "verifying claim", checks: []CheckResult{pending("verifying… 3f2a")}, wantKind: VerifyPhaseVerifying},
		{name: "waiting unclaimed head", checks: []CheckResult{pending("waiting: checks-pending")}, wantKind: VerifyPhaseWaiting, wantReason: "checks-pending"},
		{name: "waiting reason is trimmed", checks: []CheckResult{pending("waiting:   merge-state-unknown  ")}, wantKind: VerifyPhaseWaiting, wantReason: "merge-state-unknown"},
		{name: "bare waiting stays verifying", checks: []CheckResult{pending("waiting:")}, wantKind: VerifyPhaseVerifying},
		{name: "blank waiting reason stays verifying", checks: []CheckResult{pending("waiting:   ")}, wantKind: VerifyPhaseVerifying},
		{name: "claim has no reason", checks: []CheckResult{pending("verifying… 3f2a")}, wantKind: VerifyPhaseVerifying, wantReason: ""},
		{name: "cannot assess stays verifying", checks: []CheckResult{pending("cannot assess: waiting: ci-not-settled")}, wantKind: VerifyPhaseVerifying},
		{name: "needs human wins over waiting", checks: []CheckResult{pending("waiting: merge-state-unknown"), pending("needs human: park")}, wantKind: VerifyPhaseNeedsHuman, wantReason: "park"},
		{name: "waiting wins over a claim", checks: []CheckResult{pending("verifying… 3f2a"), pending("waiting: ci-not-settled")}, wantKind: VerifyPhaseWaiting, wantReason: "ci-not-settled"},
		{name: "completed waiting is not a hold", checks: []CheckResult{{Name: VerifyStatusContext, Status: CheckStatusCompleted, Conclusion: &success, Description: "waiting: merge-state-unknown"}}, wantKind: VerifyPhaseNone},
		{name: "needs human with reason", checks: []CheckResult{pending("needs human: always-human-path")}, wantKind: VerifyPhaseNeedsHuman, wantReason: "always-human-path"},
		{name: "needs human set reason is opaque", checks: []CheckResult{pending("needs human: always-human-path,human-review:ui")}, wantKind: VerifyPhaseNeedsHuman, wantReason: "always-human-path,human-review:ui"},
		{name: "needs human colon no reason", checks: []CheckResult{pending("needs human:")}, wantKind: VerifyPhaseNeedsHuman},
		{name: "needs human no colon", checks: []CheckResult{pending("needs human")}, wantKind: VerifyPhaseNeedsHuman},
		{name: "needs human space then reason", checks: []CheckResult{pending("needs human ledger-open")}, wantKind: VerifyPhaseNeedsHuman, wantReason: "ledger-open"},
		{name: "upper case and leading whitespace", checks: []CheckResult{pending("  NEEDS HUMAN:  repair-exhausted  ")}, wantKind: VerifyPhaseNeedsHuman, wantReason: "repair-exhausted"},
		{name: "mixed case", checks: []CheckResult{pending("Needs Human: no-receipt")}, wantKind: VerifyPhaseNeedsHuman, wantReason: "no-receipt"},
		{name: "needs humans is not a park", checks: []CheckResult{pending("needs humans")}, wantKind: VerifyPhaseVerifying},
		{name: "empty description", checks: []CheckResult{pending("")}, wantKind: VerifyPhaseVerifying},
		{name: "unknown description", checks: []CheckResult{pending("something else")}, wantKind: VerifyPhaseVerifying},
		{name: "in-progress status counts as pending", checks: []CheckResult{{Name: VerifyStatusContext, Status: CheckStatusInProgress, Description: "needs human: x"}}, wantKind: VerifyPhaseNeedsHuman, wantReason: "x"},
		{name: "completed success ignored", checks: []CheckResult{{Name: VerifyStatusContext, Status: CheckStatusCompleted, Conclusion: &success, Description: "verified"}}, wantKind: VerifyPhaseNone},
		{name: "completed failure ignored", checks: []CheckResult{{Name: VerifyStatusContext, Status: CheckStatusCompleted, Conclusion: &failure, Description: "defect: x, needs human"}}, wantKind: VerifyPhaseNone},
		{name: "other context ignored", checks: []CheckResult{{Name: "boss/build", Status: CheckStatusQueued, Description: "needs human: x"}}, wantKind: VerifyPhaseNone},
		{name: "case-variant context ignored", checks: []CheckResult{{Name: "BOSS/VERIFY", Status: CheckStatusQueued, Description: "needs human: x"}}, wantKind: VerifyPhaseNone},
		{name: "labelled park splits codes from label", checks: []CheckResult{pending("needs human: human-review:security · verify gate rules")}, wantKind: VerifyPhaseNeedsHuman, wantReason: "human-review:security", wantLabel: "verify gate rules"},
		{name: "labelled set park keeps every code", checks: []CheckResult{pending("needs human: always-human-path,human-review:security · verify gate rules, CI workflows")}, wantKind: VerifyPhaseNeedsHuman, wantReason: "always-human-path,human-review:security", wantLabel: "verify gate rules, CI workflows"},
		{name: "label splits on the first separator only", checks: []CheckResult{pending("needs human: ledger-open · a · b")}, wantKind: VerifyPhaseNeedsHuman, wantReason: "ledger-open", wantLabel: "a · b"},
		{name: "truncated label is kept as written", checks: []CheckResult{pending("needs human: ledger-open · verify gate ru…")}, wantKind: VerifyPhaseNeedsHuman, wantReason: "ledger-open", wantLabel: "verify gate ru…"},
		{name: "middle dot without spaces is not a separator", checks: []CheckResult{pending("needs human: a·b")}, wantKind: VerifyPhaseNeedsHuman, wantReason: "a·b"},
		{name: "needs human wins over verifying", checks: []CheckResult{pending("verifying…"), pending("needs human: park")}, wantKind: VerifyPhaseNeedsHuman, wantReason: "park"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := ClassifyVerify(tt.checks)
			if got.Kind != tt.wantKind || got.Reason != tt.wantReason || got.Label != tt.wantLabel {
				t.Fatalf("ClassifyVerify = %+v, want {Kind:%d Reason:%q Label:%q}", got, tt.wantKind, tt.wantReason, tt.wantLabel)
			}
		})
	}
}

func TestVerifyPassed(t *testing.T) {
	success := CheckConclusionSuccess
	failure := CheckConclusionFailure
	ci := CheckResult{Name: "ci", Status: CheckStatusCompleted, Conclusion: &success}
	tests := []struct {
		name   string
		checks []CheckResult
		want   bool
	}{
		{name: "no checks"},
		{name: "green CI alone is not verified", checks: []CheckResult{ci}},
		{name: "verify passed", checks: []CheckResult{ci, {Name: VerifyStatusContext, Status: CheckStatusCompleted, Conclusion: &success, Description: "verified"}}, want: true},
		{name: "operator approved the park", checks: []CheckResult{{Name: VerifyStatusContext, Status: CheckStatusCompleted, Conclusion: &success, Description: "verified (approved)"}}, want: true},
		{name: "verify found a defect", checks: []CheckResult{{Name: VerifyStatusContext, Status: CheckStatusCompleted, Conclusion: &failure, Description: "defect: x"}}},
		{name: "verify still verifying", checks: []CheckResult{{Name: VerifyStatusContext, Status: CheckStatusQueued, Description: "verifying… 3f2a"}}},
		{name: "verify parked for a human", checks: []CheckResult{{Name: VerifyStatusContext, Status: CheckStatusQueued, Description: "needs human: human-review:ui"}}},
		{name: "completed without a conclusion", checks: []CheckResult{{Name: VerifyStatusContext, Status: CheckStatusCompleted}}},
		{name: "a build receipt is not a verdict", checks: []CheckResult{{Name: BuildReceiptContext, Status: CheckStatusCompleted, Conclusion: &success}}},
		{name: "case-variant context is not verify", checks: []CheckResult{{Name: "BOSS/VERIFY", Status: CheckStatusCompleted, Conclusion: &success}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := VerifyPassed(tt.checks); got != tt.want {
				t.Errorf("VerifyPassed = %v, want %v", got, tt.want)
			}
		})
	}
}

// Both wire representations must preserve the same hold across CI, display and pass readers.
func TestVerifyParkIndependentOfState_Sessions_AC147(t *testing.T) {
	success := CheckConclusionSuccess
	for _, status := range []CheckStatus{CheckStatusQueued, CheckStatusCompleted} {
		t.Run(map[bool]string{true: "success", false: "pending"}[status == CheckStatusCompleted], func(t *testing.T) {
			park := CheckResult{Name: VerifyStatusContext, Status: status, Conclusion: &success, Description: "needs human: human-review:security · verify rules"}
			checks := []CheckResult{{Name: "ci", Status: CheckStatusCompleted, Conclusion: &success}, park}
			phase := ClassifyVerify(checks)
			if phase.Kind != VerifyPhaseNeedsHuman || phase.Reason != "human-review:security" || phase.Label != "verify rules" {
				t.Fatalf("phase = %+v", phase)
			}
			if VerifyPassed(checks) {
				t.Fatal("park passed verify")
			}
			verdict := EvaluateChecks("head", checks, nil)
			if verdict.Total != 1 || verdict.Passed != 1 || !verdict.DemonstratedPass() {
				t.Fatalf("CI verdict = %+v", verdict)
			}
			lone := EvaluateChecks("head", []CheckResult{park}, nil)
			if lone.Total != 0 || lone.Passed != 0 || lone.DemonstratedPass() {
				t.Fatalf("lone park verdict = %+v", lone)
			}
			display := ComputeDisplayStatus(&PRStatus{State: PRStateOpen, Mergeable: boolPtr(true)}, checks, nil)
			if display.Status != DisplayStatusNeedsHuman || display.VerifyReason != phase.Reason || display.VerifyLabel != phase.Label {
				t.Fatalf("display = %+v", display)
			}
		})
	}
}

func TestIsVerifyRepairing(t *testing.T) {
	tests := []struct {
		name, context, description string
		status                     CheckStatus
		conclusion                 *CheckConclusion
		want                       bool
	}{
		{"defect", VerifyStatusContext, "defect: 2 finding(s)", CheckStatusCompleted, conclusionPtr(CheckConclusionFailure), true},
		{"blocked", VerifyStatusContext, "blocked: 1 P1, no review", CheckStatusCompleted, conclusionPtr(CheckConclusionFailure), true},
		{"parked defect", VerifyStatusContext, "defect: 2 finding(s), needs human", CheckStatusCompleted, conclusionPtr(CheckConclusionFailure), false},
		{"parked blocked", VerifyStatusContext, "blocked: 1 P1, needs human", CheckStatusCompleted, conclusionPtr(CheckConclusionFailure), false},
		{"human park", VerifyStatusContext, "needs human: review", CheckStatusCompleted, conclusionPtr(CheckConclusionFailure), false},
		{"verifying", VerifyStatusContext, "verifying…", CheckStatusInProgress, nil, false},
		{"verified", VerifyStatusContext, "verified", CheckStatusCompleted, conclusionPtr(CheckConclusionSuccess), false},
		{"other context", "build", "defect: 2 finding(s)", CheckStatusCompleted, conclusionPtr(CheckConclusionFailure), false},
		{"pending defect", VerifyStatusContext, "defect: 2 finding(s)", CheckStatusQueued, nil, false},
		{"error defect", VerifyStatusContext, "defect: 2 finding(s)", CheckStatusCompleted, nil, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := CheckResult{Name: tt.context, Description: tt.description, Status: tt.status, Conclusion: tt.conclusion}
			if got := IsVerifyRepairing(c); got != tt.want {
				t.Errorf("IsVerifyRepairing() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestVerifyCannotAssess_Sessions_AC214601(t *testing.T) {
	success, failure := CheckConclusionSuccess, CheckConclusionFailure
	for _, tc := range []struct {
		name       string
		status     CheckStatus
		conclusion *CheckConclusion
	}{
		{"error", CheckStatusCompleted, &failure},
		{"pending", CheckStatusQueued, nil},
		{"success", CheckStatusCompleted, &success},
	} {
		t.Run(tc.name, func(t *testing.T) {
			hold := CheckResult{Name: VerifyStatusContext, Status: tc.status, Conclusion: tc.conclusion, Description: "cannot assess: pr-unreadable"}
			checks := []CheckResult{{Name: "ci", Status: CheckStatusCompleted, Conclusion: &success}, hold}
			if !IsVerifyCannotAssess(hold) || !IsVerifyHold(hold) {
				t.Error("cannot-assess status is not a hold")
			}
			if IsVerifyPark(hold) || IsVerifyRepairing(hold) || VerifyPassed(checks) || VerifyJudged(checks) {
				t.Error("cannot-assess status is a park, repair request, pass or judgment")
			}
			verdict := EvaluateChecks("head", checks, nil)
			if verdict.Total != 1 || verdict.Passed != 1 || !verdict.DemonstratedPass() {
				t.Errorf("CI verdict = %+v", verdict)
			}
			if phase := ClassifyVerify(checks); phase.Kind != VerifyPhaseVerifying || phase.Reason != "" {
				t.Errorf("phase = %+v", phase)
			}
			display := ComputeDisplayStatus(&PRStatus{State: PRStateOpen, Mergeable: boolPtr(true)}, checks, nil)
			if display.Status != DisplayStatusVerifying {
				t.Errorf("display = %+v", display)
			}
			if block := DeriveMergeBlock(display.Status, false, nil, ""); block.Gate != MergeGatePending {
				t.Errorf("merge block = %+v", block)
			}
			park := CheckResult{Name: VerifyStatusContext, Status: CheckStatusCompleted, Conclusion: &success, Description: "needs human: human-review:security"}
			if phase := ClassifyVerify(append(checks, park)); phase.Kind != VerifyPhaseNeedsHuman {
				t.Errorf("park precedence = %+v", phase)
			}
		})
	}
	control := CheckResult{Name: VerifyStatusContext, Status: CheckStatusCompleted, Conclusion: &failure, Description: "other error"}
	if IsVerifyHold(control) {
		t.Error("ordinary error is held")
	}
	if display := ComputeDisplayStatus(&PRStatus{State: PRStateOpen, Mergeable: boolPtr(true)}, []CheckResult{control}, nil); display.Status != DisplayStatusFailing {
		t.Errorf("ordinary error display = %+v", display)
	}
}

func TestVerifyJudged(t *testing.T) {
	for _, tc := range []struct {
		name  string
		check CheckResult
		want  bool
	}{
		{"pending park", CheckResult{Name: VerifyStatusContext, Status: CheckStatusQueued, Description: "needs human: human-review:ui"}, true},
		{"completed park", CheckResult{Name: VerifyStatusContext, Status: CheckStatusCompleted, Conclusion: conclusionPtr(CheckConclusionSuccess), Description: "needs human: human-review:ui"}, true},
		{"pass", CheckResult{Name: VerifyStatusContext, Status: CheckStatusCompleted, Conclusion: conclusionPtr(CheckConclusionSuccess)}, true},
		{"defect", CheckResult{Name: VerifyStatusContext, Status: CheckStatusCompleted, Conclusion: conclusionPtr(CheckConclusionFailure), Description: "defect: tests red"}, true},
		{"blocked", CheckResult{Name: VerifyStatusContext, Status: CheckStatusCompleted, Conclusion: conclusionPtr(CheckConclusionFailure), Description: "blocked: no review"}, true},
		{"claim", CheckResult{Name: VerifyStatusContext, Status: CheckStatusQueued, Description: "verifying…"}, false},
		{"wait", CheckResult{Name: VerifyStatusContext, Status: CheckStatusQueued, Description: "waiting: base"}, false},
		{"other context", CheckResult{Name: "ci", Status: CheckStatusCompleted, Conclusion: conclusionPtr(CheckConclusionFailure)}, false},
		{"no conclusion", CheckResult{Name: VerifyStatusContext, Status: CheckStatusCompleted}, false},
		{"skipped", CheckResult{Name: VerifyStatusContext, Status: CheckStatusCompleted, Conclusion: conclusionPtr(CheckConclusionSkipped)}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := VerifyJudged([]CheckResult{tc.check}); got != tc.want {
				t.Fatalf("VerifyJudged = %v, want %v", got, tc.want)
			}
		})
	}
	if VerifyJudged(nil) {
		t.Fatal("no checks must not judge the head")
	}
}

func TestEvaluateChecksRequiring(t *testing.T) {
	success := CheckConclusionSuccess
	failure := CheckConclusionFailure
	skipped := CheckConclusionSkipped
	neutral := CheckConclusionNeutral
	light := CheckResult{Name: "lint", Status: CheckStatusCompleted, Conclusion: &success}
	required := []string{"go-test", "scripts"}

	tests := []struct {
		name             string
		checks           []CheckResult
		readErr          error
		wantState        CheckVerdictState
		wantReason       string
		wantNotRequested []string
	}{
		{
			name:             "required names absent is not-requested",
			checks:           []CheckResult{light},
			wantState:        CheckVerdictUnknown,
			wantReason:       CheckVerdictReasonNotRequested,
			wantNotRequested: []string{"go-test", "scripts"},
		},
		{
			name:             "no checks at all is not-requested",
			wantState:        CheckVerdictUnknown,
			wantReason:       CheckVerdictReasonNotRequested,
			wantNotRequested: []string{"go-test", "scripts"},
		},
		{
			name: "present only as skipped or neutral is not-requested",
			checks: []CheckResult{
				light,
				{Name: "go-test", Status: CheckStatusCompleted, Conclusion: &skipped},
				{Name: "scripts", Status: CheckStatusCompleted, Conclusion: &neutral},
			},
			wantState:        CheckVerdictUnknown,
			wantReason:       CheckVerdictReasonNotRequested,
			wantNotRequested: []string{"go-test", "scripts"},
		},
		{
			name: "skipped plus success instance is green",
			checks: []CheckResult{
				light,
				{Name: "go-test", Status: CheckStatusCompleted, Conclusion: &skipped},
				{Name: "go-test", Status: CheckStatusCompleted, Conclusion: &success},
				{Name: "scripts", Status: CheckStatusCompleted, Conclusion: &success},
			},
			wantState:  CheckVerdictGreen,
			wantReason: CheckVerdictReasonOK,
		},
		{
			name:             "pending light check with missing required name is pending",
			checks:           []CheckResult{{Name: "lint", Status: CheckStatusInProgress}},
			wantState:        CheckVerdictPending,
			wantReason:       CheckVerdictReasonPending,
			wantNotRequested: []string{"go-test", "scripts"},
		},
		{
			name:             "failing light check with missing required name is failing",
			checks:           []CheckResult{{Name: "lint", Status: CheckStatusCompleted, Conclusion: &failure}},
			wantState:        CheckVerdictFailing,
			wantReason:       CheckVerdictReasonFailed,
			wantNotRequested: []string{"go-test", "scripts"},
		},
		{
			name: "pending required check counts as run",
			checks: []CheckResult{
				light,
				{Name: "go-test", Status: CheckStatusQueued},
				{Name: "scripts", Status: CheckStatusCompleted, Conclusion: &success},
			},
			wantState:  CheckVerdictPending,
			wantReason: CheckVerdictReasonPending,
		},
		{
			name:             "one required name missing names only that one",
			checks:           []CheckResult{light, {Name: "go-test", Status: CheckStatusCompleted, Conclusion: &success}},
			wantState:        CheckVerdictUnknown,
			wantReason:       CheckVerdictReasonNotRequested,
			wantNotRequested: []string{"scripts"},
		},
		{
			name:             "unreadable still wins",
			readErr:          errors.New("gh failed"),
			wantState:        CheckVerdictUnknown,
			wantReason:       CheckVerdictReasonUnreadable,
			wantNotRequested: []string{"go-test", "scripts"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := EvaluateChecksRequiring("sha", tt.checks, tt.readErr, required)
			if got.State != tt.wantState || got.Reason != tt.wantReason {
				t.Fatalf("verdict = %s/%s, want %s/%s", got.State, got.Reason, tt.wantState, tt.wantReason)
			}
			if !reflect.DeepEqual(got.NotRequested, tt.wantNotRequested) {
				t.Errorf("NotRequested = %v, want %v", got.NotRequested, tt.wantNotRequested)
			}
			if got.IsGreen() != (tt.wantState == CheckVerdictGreen) {
				t.Errorf("IsGreen() = %v", got.IsGreen())
			}
		})
	}
}

func TestRequiredChecksFor(t *testing.T) {
	r := RequiredChecks{Names: []string{"go-test"}, ExemptBases: []string{"staging", "production"}}
	if got := r.For("main"); !reflect.DeepEqual(got, []string{"go-test"}) {
		t.Errorf("For(main) = %v, want [go-test]", got)
	}
	if got := r.For("staging"); got != nil {
		t.Errorf("For(staging) = %v, want nil", got)
	}
	if got := (RequiredChecks{ExemptBases: []string{"main"}}).For("feature"); got != nil {
		t.Errorf("empty Names For = %v, want nil", got)
	}
}

func TestHasCancelledWorkflowCheck(t *testing.T) {
	cancelled := CheckConclusionCancelled
	for _, tc := range []struct {
		name  string
		check CheckResult
		want  bool
	}{
		{"workflow cancellation", CheckResult{Workflow: "CI", Status: CheckStatusCompleted, Conclusion: &cancelled}, true},
		{"commit status", CheckResult{Status: CheckStatusCompleted, Conclusion: &cancelled}, false},
		{"pending", CheckResult{Workflow: "CI", Status: CheckStatusInProgress, Conclusion: &cancelled}, false},
		{"no conclusion", CheckResult{Workflow: "CI", Status: CheckStatusCompleted}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := HasCancelledWorkflowCheck([]CheckResult{tc.check}); got != tc.want {
				t.Fatalf("got %v, want %v", got, tc.want)
			}
		})
	}
}

func TestReconcileSupersededCancelled(t *testing.T) {
	cancelled, success := CheckConclusionCancelled, CheckConclusionSuccess
	base := CheckResult{Name: "notification", Workflow: "CI", Status: CheckStatusCompleted, Conclusion: &cancelled}
	for _, tc := range []struct {
		name     string
		runs     []WorkflowRun
		workflow string
		want     CheckVerdictState
	}{
		{"success", []WorkflowRun{{Name: "CI", HeadSHA: "head", Status: "completed", Conclusion: "success"}}, "CI", CheckVerdictGreen},
		{"neutral uppercase", []WorkflowRun{{Name: "CI", Status: "completed", Conclusion: "NEUTRAL"}}, "CI", CheckVerdictGreen},
		{"queued", []WorkflowRun{{Name: "CI", Status: "queued"}}, "CI", CheckVerdictPending},
		{"running", []WorkflowRun{{Name: "CI", Status: "in_progress"}}, "CI", CheckVerdictPending},
		{"waiting", []WorkflowRun{{Name: "CI", Status: "waiting"}}, "CI", CheckVerdictPending},
		{"pending beats green", []WorkflowRun{{Name: "CI", Status: "completed", Conclusion: "success"}, {Name: "CI", Status: "queued"}}, "CI", CheckVerdictPending},
		{"cancelled", []WorkflowRun{{Name: "CI", Status: "completed", Conclusion: "cancelled"}}, "CI", CheckVerdictFailing},
		{"failure", []WorkflowRun{{Name: "CI", Status: "completed", Conclusion: "failure"}}, "CI", CheckVerdictFailing},
		{"no runs", nil, "CI", CheckVerdictFailing},
		{"commit status", []WorkflowRun{{Name: "CI", Status: "completed", Conclusion: "success"}}, "", CheckVerdictFailing},
		{"other workflow", []WorkflowRun{{Name: "other", Status: "completed", Conclusion: "success"}}, "CI", CheckVerdictFailing},
		{"other head", []WorkflowRun{{Name: "CI", HeadSHA: "other", Status: "completed", Conclusion: "success"}}, "CI", CheckVerdictFailing},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := base
			c.Workflow = tc.workflow
			checks := []CheckResult{c, {Name: "build", Status: CheckStatusCompleted, Conclusion: &success}}
			before := append([]CheckResult(nil), checks...)
			got := ReconcileSupersededCancelled("head", checks, tc.runs)
			if verdict := EvaluateChecksRequiring("head", got, nil, []string{"build"}); verdict.State != tc.want {
				t.Fatalf("verdict = %+v, want %v", verdict, tc.want)
			}
			if !reflect.DeepEqual(checks, before) || cancelled != CheckConclusionCancelled {
				t.Fatal("mutated input")
			}
			if tc.want == CheckVerdictGreen && len(got) != 1 {
				t.Fatalf("superseded entry retained: %+v", got)
			}
			if tc.want == CheckVerdictPending && (got[0].Status != CheckStatusInProgress || got[0].Conclusion != nil) {
				t.Fatalf("not rewritten as pending: %+v", got[0])
			}
		})
	}
}

func TestMergeDispatchedChecks(t *testing.T) {
	success := CheckConclusionSuccess
	failure := CheckConclusionFailure
	skipped := CheckConclusionSkipped
	neutral := CheckConclusionNeutral

	dispatchedSuccess := CheckResult{Name: "go-test", Workflow: "Bazel", Status: CheckStatusCompleted, Conclusion: &success}
	dispatchedScripts := CheckResult{Name: "scripts", Workflow: "Scripts", Status: CheckStatusCompleted, Conclusion: &success}

	t.Run("empty dispatched returns input unchanged", func(t *testing.T) {
		checks := []CheckResult{{Name: "go-test", Workflow: "Bazel", Status: CheckStatusCompleted, Conclusion: &skipped}}
		got := MergeDispatchedChecks(checks, nil)
		if !reflect.DeepEqual(got, checks) {
			t.Fatalf("got %+v, want %+v", got, checks)
		}
		got = MergeDispatchedChecks(checks, []CheckResult{})
		if !reflect.DeepEqual(got, checks) {
			t.Fatalf("got %+v, want %+v", got, checks)
		}
	})

	t.Run("drops matching skipped and neutral workflow copies only", func(t *testing.T) {
		unmatchedSkipped := CheckResult{Name: "docs-only", Workflow: "Docs", Status: CheckStatusCompleted, Conclusion: &skipped}
		checks := []CheckResult{
			{Name: "go-test", Workflow: "Bazel", Status: CheckStatusCompleted, Conclusion: &skipped},
			{Name: "scripts", Workflow: "Scripts", Status: CheckStatusCompleted, Conclusion: &neutral},
			unmatchedSkipped,
		}
		before := append([]CheckResult(nil), checks...)
		got := MergeDispatchedChecks(checks, []CheckResult{dispatchedSuccess, dispatchedScripts})
		want := []CheckResult{unmatchedSkipped, dispatchedSuccess, dispatchedScripts}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("got %+v, want %+v", got, want)
		}
		if !reflect.DeepEqual(checks, before) {
			t.Fatal("mutated checks input")
		}
	})

	t.Run("keeps failing, pending, and successful PR-event runs", func(t *testing.T) {
		failingPR := CheckResult{Name: "go-test", Workflow: "Bazel", Status: CheckStatusCompleted, Conclusion: &failure}
		pendingPR := CheckResult{Name: "scripts", Workflow: "Scripts", Status: CheckStatusInProgress}
		successPR := CheckResult{Name: "go-test", Workflow: "Other", Status: CheckStatusCompleted, Conclusion: &success}
		checks := []CheckResult{failingPR, pendingPR, successPR}
		got := MergeDispatchedChecks(checks, []CheckResult{dispatchedSuccess, dispatchedScripts})
		want := []CheckResult{failingPR, pendingPR, successPR, dispatchedSuccess, dispatchedScripts}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("got %+v, want %+v", got, want)
		}
		if verdict := EvaluateChecksRequiring("head", got, nil, []string{"go-test", "scripts"}); verdict.State != CheckVerdictFailing {
			t.Fatalf("verdict = %+v, want Failing so PR-event failure still wins", verdict)
		}
	})

	t.Run("keeps commit status with same name", func(t *testing.T) {
		commitStatus := CheckResult{Name: "go-test", Workflow: "", Status: CheckStatusCompleted, Conclusion: &skipped}
		checks := []CheckResult{commitStatus}
		got := MergeDispatchedChecks(checks, []CheckResult{dispatchedSuccess})
		want := []CheckResult{commitStatus, dispatchedSuccess}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("got %+v, want %+v", got, want)
		}
	})
}

// FailedChecks names exactly the checks the verdict counts as failed: a
// completed boss/verify defect is a failure, a verify park is not.
func TestFailedChecksMatchesVerdictFailures(t *testing.T) {
	conclusion := func(c CheckConclusion) *CheckConclusion { return &c }
	checks := []CheckResult{
		{Name: "build", Status: CheckStatusCompleted, Conclusion: conclusion(CheckConclusionSuccess)},
		{Name: "lint", Status: CheckStatusCompleted, Conclusion: conclusion(CheckConclusionFailure)},
		{Name: VerifyStatusContext, Status: CheckStatusCompleted, Conclusion: conclusion(CheckConclusionFailure), Description: "defect: 2 finding(s), needs human"},
		{Name: "e2e", Status: CheckStatusCompleted, Conclusion: conclusion(CheckConclusionTimedOut)},
		{Name: "flaky", Status: CheckStatusCompleted, Conclusion: conclusion(CheckConclusionFailure), Unclassified: true},
		{Name: "docs", Status: CheckStatusInProgress},
		{Name: "skipped", Status: CheckStatusCompleted, Conclusion: conclusion(CheckConclusionSkipped)},
	}
	parked := CheckResult{Name: VerifyStatusContext, Status: CheckStatusCompleted, Conclusion: conclusion(CheckConclusionFailure), Description: "needs human: human-review"}

	var names []string
	for _, c := range FailedChecks(checks) {
		names = append(names, c.Name)
	}
	if want := []string{"lint", VerifyStatusContext, "e2e"}; !reflect.DeepEqual(names, want) {
		t.Fatalf("FailedChecks = %v, want %v", names, want)
	}
	if got, want := len(FailedChecks(checks)), EvaluateChecks("", checks, nil).Failed; got != want {
		t.Fatalf("FailedChecks has %d checks, verdict counts %d failed", got, want)
	}
	if got := FailedChecks([]CheckResult{parked}); len(got) != 0 {
		t.Fatalf("FailedChecks(verify park) = %v, want none", got)
	}
}
