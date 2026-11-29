package session

import (
	"context"
	"testing"
	"time"

	"github.com/rs/zerolog"

	"github.com/recurser/bossalib/kit/vcs"
	"github.com/recurser/bossalib/machine"
	"github.com/recurser/bossalib/models"
	"github.com/recurser/bossd/internal/status"
)

func TestDisplayPollerRequiredChecks_Sessions_AC223101(t *testing.T) {
	success := vcs.CheckConclusionSuccess
	light := vcs.CheckResult{Name: "lint", Status: vcs.CheckStatusCompleted, Conclusion: &success}
	goTest := vcs.CheckResult{Name: "go-test", Status: vcs.CheckStatusCompleted, Conclusion: &success}
	policy := pollerPolicyByPath{"/repos/widgets": {Names: []string{"go-test"}}}

	for _, tc := range []struct {
		name   string
		checks []vcs.CheckResult
		want   vcs.DisplayStatus
	}{
		{"light-only green", []vcs.CheckResult{light}, vcs.DisplayStatusIdle},
		{"required check succeeded", []vcs.CheckResult{light, goTest}, vcs.DisplayStatusPassing},
	} {
		t.Run(tc.name, func(t *testing.T) {
			sessions := newMockSessionStore()
			repos := newMockRepoStore()
			vp := newMockVCSProvider()
			tracker := status.NewDisplayTracker()
			prNum := 42
			repos.repos["repo-1"] = &models.Repo{ID: "repo-1", LocalPath: "/repos/widgets", OriginURL: "owner/widgets"}
			sessions.sessions["sess-1"] = &models.Session{ID: "sess-1", RepoID: "repo-1", PRNumber: &prNum}
			vp.nextPRStatus = &vcs.PRStatus{State: vcs.PRStateOpen, Mergeable: boolPtr(true), MergeStateStatus: vcs.MergeStateStatusClean, HeadSHA: "abc123", BaseBranch: "main"}
			vp.nextCheckResults = tc.checks

			poller := NewDisplayPoller(sessions, repos, vp, tracker, time.Minute, zerolog.Nop())
			poller.SetRequiredChecks(policy)
			poller.pollSession(context.Background(), repos.repos["repo-1"], sessions.sessions["sess-1"], prNum)
			if e := tracker.Get("sess-1"); e == nil || e.Status != tc.want {
				t.Fatalf("entry = %+v, want status %d", e, tc.want)
			}
		})
	}
}

func TestDisplayPollerDraftDispatchedChecks_Sessions_AC279201(t *testing.T) {
	success := vcs.CheckConclusionSuccess
	skipped := vcs.CheckConclusionSkipped
	failure := vcs.CheckConclusionFailure
	policy := pollerPolicyByPath{"/repos/widgets": {Names: []string{"go-test"}}}

	for _, tc := range []struct {
		name           string
		dispatched     vcs.CheckResult
		wantDisplay    vcs.DisplayStatus
		wantCheckState machine.CheckState
	}{
		{
			name:           "dispatched green latches passed",
			dispatched:     vcs.CheckResult{Name: "go-test", Workflow: "CI", Status: vcs.CheckStatusCompleted, Conclusion: &success},
			wantDisplay:    vcs.DisplayStatusDraft,
			wantCheckState: machine.CheckStatePassed,
		},
		{
			name:           "dispatched failure surfaces failing and latches failed",
			dispatched:     vcs.CheckResult{Name: "go-test", Workflow: "CI", Status: vcs.CheckStatusCompleted, Conclusion: &failure},
			wantDisplay:    vcs.DisplayStatusFailing,
			wantCheckState: machine.CheckStateFailed,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			sessions := newMockSessionStore()
			repos := newMockRepoStore()
			vp := newMockVCSProvider()
			tracker := status.NewDisplayTracker()
			prNum := 42
			repos.repos["repo-1"] = &models.Repo{ID: "repo-1", LocalPath: "/repos/widgets", OriginURL: "owner/widgets"}
			sessions.sessions["sess-1"] = &models.Session{ID: "sess-1", RepoID: "repo-1", State: machine.AwaitingChecks, PRNumber: &prNum}
			vp.nextPRStatus = &vcs.PRStatus{State: vcs.PRStateOpen, Draft: true, HeadSHA: "draft-sha", BaseBranch: "main"}
			vp.nextCheckResults = []vcs.CheckResult{
				{Name: "lint", Workflow: "CI", Status: vcs.CheckStatusCompleted, Conclusion: &success},
				{Name: "go-test", Workflow: "CI", Status: vcs.CheckStatusCompleted, Conclusion: &skipped},
			}
			prov := &pollerDispatchedProvider{mockVCSProvider: vp, dispatched: []vcs.CheckResult{tc.dispatched}}

			poller := NewDisplayPoller(sessions, repos, prov, tracker, time.Minute, zerolog.Nop())
			poller.SetRequiredChecks(policy)
			poller.pollSession(context.Background(), repos.repos["repo-1"], sessions.sessions["sess-1"], prNum)

			if prov.dispatchedCalls != 1 {
				t.Fatalf("dispatchedCalls = %d, want 1", prov.dispatchedCalls)
			}
			if e := tracker.Get("sess-1"); e == nil || e.Status != tc.wantDisplay {
				t.Fatalf("display entry = %+v, want status %d", e, tc.wantDisplay)
			}
			if got := sessions.sessions["sess-1"].LastCheckState; got != tc.wantCheckState {
				t.Fatalf("LastCheckState = %v, want %v", got, tc.wantCheckState)
			}
		})
	}
}
