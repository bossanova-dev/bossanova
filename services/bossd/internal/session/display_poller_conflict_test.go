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

func TestDisplayPollerParkedConflictDeferred(t *testing.T) {
	success := vcs.CheckConclusionSuccess
	failure := vcs.CheckConclusionFailure
	greenCI := vcs.CheckResult{Name: "ci", Status: vcs.CheckStatusCompleted, Conclusion: &success}
	parkedVerify := vcs.CheckResult{
		Name:        vcs.VerifyStatusContext,
		Status:      vcs.CheckStatusQueued,
		Description: "needs human: always-human-path · Policy review",
	}
	failedVerify := vcs.CheckResult{
		Name:        vcs.VerifyStatusContext,
		Status:      vcs.CheckStatusCompleted,
		Conclusion:  &failure,
		Description: "blocked: conflict with base",
	}

	tests := []struct {
		name              string
		repoMergeStrategy models.MergeStrategy
		allowedStrategies []string
		prStatus          *vcs.PRStatus
		checks            []vcs.CheckResult
		wantStatus        vcs.DisplayStatus
		wantReason        string
		wantLabel         string
	}{
		{
			name: "plain merge conflict with verify park stays NeedsHuman",
			prStatus: &vcs.PRStatus{
				State:     vcs.PRStateOpen,
				Mergeable: boolPtr(false),
				HeadSHA:   "sha-parked",
			},
			checks:     []vcs.CheckResult{greenCI, parkedVerify},
			wantStatus: vcs.DisplayStatusNeedsHuman,
			wantReason: "always-human-path",
			wantLabel:  "Policy review",
		},
		{
			name:              "rebase-only conflict with verify park stays NeedsHuman",
			repoMergeStrategy: models.MergeStrategyRebase,
			allowedStrategies: []string{"rebase"},
			prStatus: &vcs.PRStatus{
				State:            vcs.PRStateOpen,
				Mergeable:        boolPtr(true),
				Rebaseable:       boolPtr(false),
				MergeStateStatus: vcs.MergeStateStatusClean,
				HeadSHA:          "sha-parked",
			},
			checks:     []vcs.CheckResult{greenCI, parkedVerify},
			wantStatus: vcs.DisplayStatusNeedsHuman,
			wantReason: "always-human-path",
			wantLabel:  "Policy review",
		},
		{
			name: "plain merge conflict without verify park forces Conflict",
			prStatus: &vcs.PRStatus{
				State:     vcs.PRStateOpen,
				Mergeable: boolPtr(false),
				HeadSHA:   "sha-unparked",
			},
			checks:     []vcs.CheckResult{greenCI},
			wantStatus: vcs.DisplayStatusConflict,
		},
		{
			name:              "rebase-only conflict without verify park forces Conflict",
			repoMergeStrategy: models.MergeStrategyRebase,
			allowedStrategies: []string{"rebase"},
			prStatus: &vcs.PRStatus{
				State:            vcs.PRStateOpen,
				Mergeable:        boolPtr(true),
				Rebaseable:       boolPtr(false),
				MergeStateStatus: vcs.MergeStateStatusClean,
				HeadSHA:          "sha-unparked",
			},
			checks:     []vcs.CheckResult{greenCI},
			wantStatus: vcs.DisplayStatusConflict,
		},
		{
			name: "plain merge conflict after park replaced by verify failure forces Conflict",
			prStatus: &vcs.PRStatus{
				State:     vcs.PRStateOpen,
				Mergeable: boolPtr(false),
				HeadSHA:   "sha-failed",
			},
			checks:     []vcs.CheckResult{greenCI, failedVerify},
			wantStatus: vcs.DisplayStatusConflict,
		},
		{
			name:              "rebase-only conflict after park replaced by verify failure forces Conflict",
			repoMergeStrategy: models.MergeStrategyRebase,
			allowedStrategies: []string{"rebase"},
			prStatus: &vcs.PRStatus{
				State:            vcs.PRStateOpen,
				Mergeable:        boolPtr(true),
				Rebaseable:       boolPtr(false),
				MergeStateStatus: vcs.MergeStateStatusClean,
				HeadSHA:          "sha-failed",
			},
			checks:     []vcs.CheckResult{greenCI, failedVerify},
			wantStatus: vcs.DisplayStatusConflict,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			sessions, repos, vp := newMockSessionStore(), newMockRepoStore(), newMockVCSProvider()
			tracker, snapshots := status.NewDisplayTracker(), newMockCheckSnapshotStore()
			repos.repos["repo-1"] = &models.Repo{
				ID:            "repo-1",
				OriginURL:     "owner/repo",
				MergeStrategy: tc.repoMergeStrategy,
			}
			sessions.sessions["sess-1"] = &models.Session{
				ID:       "sess-1",
				RepoID:   "repo-1",
				PRNumber: intPtr(42),
				State:    machine.ReadyForReview,
			}
			vp.nextPRStatus = tc.prStatus
			vp.nextCheckResults = tc.checks
			if tc.allowedStrategies != nil {
				vp.allowedStrategies = tc.allowedStrategies
			}

			poller := NewDisplayPoller(sessions, repos, vp, tracker, time.Second, zerolog.Nop())
			poller.SetSnapshotStore(snapshots)
			if err := poller.RefreshPR(context.Background(), "owner/repo", 42); err != nil {
				t.Fatal(err)
			}

			got := tracker.Get("sess-1")
			if got == nil {
				t.Fatal("tracker entry is nil")
			}
			if got.Status != tc.wantStatus {
				t.Fatalf("Status = %v, want %v (entry=%+v)", got.Status, tc.wantStatus, got)
			}
			if got.VerifyReason != tc.wantReason || got.VerifyLabel != tc.wantLabel {
				t.Fatalf("VerifyReason=%q VerifyLabel=%q, want %q / %q", got.VerifyReason, got.VerifyLabel, tc.wantReason, tc.wantLabel)
			}
			snaps := snapshots.all()
			if len(snaps) != 1 || snaps[0].ComputedStatus != int(tc.wantStatus) {
				t.Fatalf("snapshots = %+v, want ComputedStatus %d", snaps, int(tc.wantStatus))
			}
		})
	}
}
