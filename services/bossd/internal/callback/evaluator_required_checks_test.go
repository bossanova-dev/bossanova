package callback

import (
	"context"
	"errors"
	"testing"

	"github.com/rs/zerolog"

	"github.com/recurser/bossalib/kit/vcs"
	"github.com/recurser/bossalib/models"
	"github.com/recurser/bossd/internal/db"
)

// callbackPolicyByRepo answers RequiredChecks from a fixed map keyed by repo
// reference.
type callbackPolicyByRepo map[string]vcs.RequiredChecks

func (m callbackPolicyByRepo) RequiredChecks(_ context.Context, repoRef string) vcs.RequiredChecks {
	return m[repoRef]
}

func TestEvaluatePR_RequiredChecks_Callbacks_AC223101(t *testing.T) {
	policy := callbackPolicyByRepo{"acme/widgets": {Names: []string{"go-test"}}}
	light := completedCheck("lint", vcs.CheckConclusionSuccess)

	for _, trigger := range []models.GitHubCallbackTrigger{
		models.GitHubCallbackTriggerChecksPassed,
		models.GitHubCallbackTriggerChecksPassedReady,
	} {
		t.Run(string(trigger), func(t *testing.T) {
			store := newStore(t)
			cb := mustCreate(t, store, db.CreateGitHubCallbackParams{
				TargetChatID: "chat-1",
				RepoOwner:    "acme",
				RepoName:     "widgets",
				PRNumber:     7,
				Trigger:      trigger,
				Message:      "hello",
			})
			status := prStatusDraft(vcs.PRStateOpen, false)
			status.BaseBranch = "main"
			prov := &fakeProvider{status: status, checks: []vcs.CheckResult{light}}
			ev := NewEvaluator(store, prov, fixedNow(), zerolog.Nop())
			ev.SetRequiredChecks(policy)

			if _, ready, err := ev.ChecksPassedReady(context.Background(), "acme", "widgets", 7); err != nil || ready {
				t.Fatalf("ChecksPassedReady on light-only head = (%v, %v), want (false, nil)", ready, err)
			}
			if err := ev.EvaluatePR(context.Background(), "acme", "widgets", 7); err != nil {
				t.Fatalf("EvaluatePR: %v", err)
			}
			if got := getState(t, store, cb.ID); got != models.GitHubCallbackStateActive {
				t.Fatalf("light-only head: state = %q, want active", got)
			}

			prov.mu.Lock()
			prov.checks = []vcs.CheckResult{light, completedCheck("go-test", vcs.CheckConclusionSuccess)}
			prov.mu.Unlock()
			if _, ready, err := ev.ChecksPassedReady(context.Background(), "acme", "widgets", 7); err != nil || !ready {
				t.Fatalf("ChecksPassedReady once go-test passed = (%v, %v), want (true, nil)", ready, err)
			}
			if err := ev.EvaluatePR(context.Background(), "acme", "widgets", 7); err != nil {
				t.Fatalf("EvaluatePR: %v", err)
			}
			if got := getState(t, store, cb.ID); got != models.GitHubCallbackStateTriggered {
				t.Fatalf("after go-test succeeded: state = %q, want triggered", got)
			}
		})
	}
}

func TestSatisfiedTriggers_SkippedRequiredCheckHasNotRun(t *testing.T) {
	checks := []vcs.CheckResult{
		completedCheck("lint", vcs.CheckConclusionSuccess),
		completedCheck("go-test", vcs.CheckConclusionSkipped),
	}
	got := satisfiedTriggers(prStatus(vcs.PRStateOpen), checks, []string{"go-test"}, true)
	if got[models.GitHubCallbackTriggerChecksPassed] || got[models.GitHubCallbackTriggerChecksFailed] {
		t.Fatalf("skipped-only required check satisfied %v, want neither checks trigger", got)
	}
}

func TestEvaluatePR_DispatchedDraftChecks_Callbacks_AC279201(t *testing.T) {
	policy := callbackPolicyByRepo{"acme/widgets": {Names: []string{"go-test"}}}
	light := completedCheck("lint", vcs.CheckConclusionSuccess)
	skippedGoTest := vcs.CheckResult{ID: "CI/go-test", Name: "go-test", Workflow: "CI", Status: vcs.CheckStatusCompleted, Conclusion: conclusion(vcs.CheckConclusionSkipped)}
	dispatchedGreen := vcs.CheckResult{ID: "CI/go-test", Name: "go-test", Workflow: "CI", Status: vcs.CheckStatusCompleted, Conclusion: conclusion(vcs.CheckConclusionSuccess)}
	dispatchedFailed := vcs.CheckResult{ID: "CI/go-test", Name: "go-test", Workflow: "CI", Status: vcs.CheckStatusCompleted, Conclusion: conclusion(vcs.CheckConclusionFailure)}

	draftStatus := func() *vcs.PRStatus {
		st := prStatusDraft(vcs.PRStateOpen, true)
		st.BaseBranch = "main"
		st.HeadSHA = "draft-head-sha"
		return st
	}

	for _, tc := range []struct {
		name              string
		rollup            []vcs.CheckResult
		withCapability    bool
		dispatched        []vcs.CheckResult
		wantState         models.GitHubCallbackState
		wantDispatchCalls int
	}{
		{
			name:              "green dispatched draft fires checks_passed",
			rollup:            []vcs.CheckResult{light, skippedGoTest},
			withCapability:    true,
			dispatched:        []vcs.CheckResult{dispatchedGreen},
			wantState:         models.GitHubCallbackStateTriggered,
			wantDispatchCalls: 1,
		},
		{
			name:           "provider lacking capability does not fire",
			rollup:         []vcs.CheckResult{light, skippedGoTest},
			withCapability: false,
			wantState:      models.GitHubCallbackStateActive,
		},
		{
			name:              "dispatched failure does not fire",
			rollup:            []vcs.CheckResult{light, skippedGoTest},
			withCapability:    true,
			dispatched:        []vcs.CheckResult{dispatchedFailed},
			wantState:         models.GitHubCallbackStateActive,
			wantDispatchCalls: 1,
		},
		{
			name:              "pr-event failure skips dispatch and does not fire",
			rollup:            []vcs.CheckResult{completedCheck("lint", vcs.CheckConclusionFailure), skippedGoTest},
			withCapability:    true,
			dispatched:        []vcs.CheckResult{dispatchedGreen},
			wantState:         models.GitHubCallbackStateActive,
			wantDispatchCalls: 0,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store := newStore(t)
			cb := mustCreate(t, store, db.CreateGitHubCallbackParams{
				TargetChatID: "chat-1",
				RepoOwner:    "acme",
				RepoName:     "widgets",
				PRNumber:     7,
				Trigger:      models.GitHubCallbackTriggerChecksPassed,
				Message:      "draft checks passed",
			})
			base := &fakeProvider{status: draftStatus(), checks: tc.rollup}
			var prov prStatusProvider = base
			var disp *callbackDispatchedProvider
			if tc.withCapability {
				disp = &callbackDispatchedProvider{fakeProvider: base, dispatched: tc.dispatched}
				prov = disp
			}
			ev := NewEvaluator(store, prov, fixedNow(), zerolog.Nop())
			ev.SetRequiredChecks(policy)

			if err := ev.EvaluatePR(context.Background(), "acme", "widgets", 7); err != nil {
				t.Fatalf("EvaluatePR: %v", err)
			}
			if got := getState(t, store, cb.ID); got != tc.wantState {
				t.Fatalf("callback state = %q, want %q", got, tc.wantState)
			}
			if disp != nil && disp.dispatchedCalls != tc.wantDispatchCalls {
				t.Fatalf("dispatchedCalls = %d, want %d", disp.dispatchedCalls, tc.wantDispatchCalls)
			}
		})
	}
}

func TestEvaluatePR_DispatchedErrorDoesNotPoisonTransitionBaseline(t *testing.T) {
	policy := callbackPolicyByRepo{"acme/widgets": {Names: []string{"go-test"}}}
	light := completedCheck("lint", vcs.CheckConclusionSuccess)
	skippedGoTest := vcs.CheckResult{ID: "CI/go-test", Name: "go-test", Workflow: "CI", Status: vcs.CheckStatusCompleted, Conclusion: conclusion(vcs.CheckConclusionSkipped)}
	dispatchedGreen := vcs.CheckResult{ID: "CI/go-test", Name: "go-test", Workflow: "CI", Status: vcs.CheckStatusCompleted, Conclusion: conclusion(vcs.CheckConclusionSuccess)}
	dispatchedFailed := vcs.CheckResult{ID: "CI/go-test", Name: "go-test", Workflow: "CI", Status: vcs.CheckStatusCompleted, Conclusion: conclusion(vcs.CheckConclusionFailure)}
	dispatchedPending := vcs.CheckResult{ID: "CI/go-test", Name: "go-test", Workflow: "CI", Status: vcs.CheckStatusInProgress}

	for _, tc := range []struct {
		name       string
		draft      bool
		trigger    models.GitHubCallbackTrigger
		dispatched []vcs.CheckResult
		readErr    error
	}{
		{
			name:       "checks_passed on draft with green dispatch",
			draft:      true,
			trigger:    models.GitHubCallbackTriggerChecksPassed,
			dispatched: []vcs.CheckResult{dispatchedGreen},
			readErr:    vcs.ErrRateLimited,
		},
		{
			name:       "checks_passed_ready on ready PR with green dispatch",
			draft:      false,
			trigger:    models.GitHubCallbackTriggerChecksPassedReady,
			dispatched: []vcs.CheckResult{dispatchedGreen},
			readErr:    errors.New("graphql unavailable"),
		},
		{
			name:       "checks_failed on draft with failing dispatch",
			draft:      true,
			trigger:    models.GitHubCallbackTriggerChecksFailed,
			dispatched: []vcs.CheckResult{dispatchedFailed},
			readErr:    vcs.ErrRateLimited,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store := newStore(t)
			cb := mustCreate(t, store, db.CreateGitHubCallbackParams{
				TargetChatID:            "chat-1",
				RepoOwner:               "acme",
				RepoName:                "widgets",
				PRNumber:                7,
				Trigger:                 tc.trigger,
				Message:                 "on transition",
				ShouldRequireTransition: true,
			})
			status := prStatusDraft(vcs.PRStateOpen, tc.draft)
			status.BaseBranch = "main"
			status.HeadSHA = "head-sha"
			base := &fakeProvider{status: status, checks: []vcs.CheckResult{light, skippedGoTest}}
			prov := &callbackDispatchedProvider{fakeProvider: base, dispatched: tc.dispatched, dispatchedErr: tc.readErr}
			ev := NewEvaluator(store, prov, fixedNow(), zerolog.Nop())
			ev.SetRequiredChecks(policy)

			if err := ev.EvaluatePR(context.Background(), "acme", "widgets", 7); err != nil {
				t.Fatalf("first EvaluatePR (dispatched error): %v", err)
			}
			afterErr, err := store.Get(context.Background(), cb.ID)
			if err != nil {
				t.Fatalf("get callback: %v", err)
			}
			if afterErr.State != models.GitHubCallbackStateActive || afterErr.HasObservedBaseline {
				t.Fatalf("after dispatched error: state=%q baseline=%v, want active with unobserved baseline", afterErr.State, afterErr.HasObservedBaseline)
			}

			prov.mu.Lock()
			prov.dispatchedErr = nil
			prov.mu.Unlock()
			if err := ev.EvaluatePR(context.Background(), "acme", "widgets", 7); err != nil {
				t.Fatalf("second EvaluatePR (recovered): %v", err)
			}
			afterRecovery, err := store.Get(context.Background(), cb.ID)
			if err != nil {
				t.Fatalf("get callback: %v", err)
			}
			if afterRecovery.State != models.GitHubCallbackStateActive || afterRecovery.HasObservedBaseline {
				t.Fatalf("after recovery without transition: state=%q baseline=%v, want active with unobserved baseline", afterRecovery.State, afterRecovery.HasObservedBaseline)
			}

			prov.mu.Lock()
			prov.dispatched = []vcs.CheckResult{dispatchedPending}
			prov.mu.Unlock()
			if err := ev.EvaluatePR(context.Background(), "acme", "widgets", 7); err != nil {
				t.Fatalf("third EvaluatePR (genuinely pending): %v", err)
			}
			afterPending, err := store.Get(context.Background(), cb.ID)
			if err != nil {
				t.Fatalf("get callback: %v", err)
			}
			if afterPending.State != models.GitHubCallbackStateActive || !afterPending.HasObservedBaseline {
				t.Fatalf("after genuinely pending check: state=%q baseline=%v, want active with observed baseline", afterPending.State, afterPending.HasObservedBaseline)
			}

			prov.mu.Lock()
			prov.dispatched = tc.dispatched
			prov.mu.Unlock()
			if err := ev.EvaluatePR(context.Background(), "acme", "widgets", 7); err != nil {
				t.Fatalf("fourth EvaluatePR (real transition): %v", err)
			}
			if got := getState(t, store, cb.ID); got != models.GitHubCallbackStateTriggered {
				t.Fatalf("after real transition: state=%q, want triggered", got)
			}
		})
	}

	t.Run("non-check trigger still fires on dispatched error", func(t *testing.T) {
		store := newStore(t)
		cb := mustCreate(t, store, db.CreateGitHubCallbackParams{
			TargetChatID: "chat-1",
			RepoOwner:    "acme",
			RepoName:     "widgets",
			PRNumber:     7,
			Trigger:      models.GitHubCallbackTriggerReadyForReview,
			Message:      "ready",
		})
		status := prStatusDraft(vcs.PRStateOpen, false)
		status.BaseBranch = "main"
		status.HeadSHA = "head-sha"
		base := &fakeProvider{status: status, checks: []vcs.CheckResult{light, skippedGoTest}}
		prov := &callbackDispatchedProvider{fakeProvider: base, dispatchedErr: vcs.ErrRateLimited}
		ev := NewEvaluator(store, prov, fixedNow(), zerolog.Nop())
		ev.SetRequiredChecks(policy)

		if err := ev.EvaluatePR(context.Background(), "acme", "widgets", 7); err != nil {
			t.Fatalf("EvaluatePR: %v", err)
		}
		if got := getState(t, store, cb.ID); got != models.GitHubCallbackStateTriggered {
			t.Fatalf("ready_for_review state = %q, want triggered", got)
		}
	})
}
