package server

import (
	"slices"
	"testing"

	"github.com/recurser/bossalib/attention"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/kit/vcs"
	"github.com/recurser/bossalib/machine"
	"github.com/recurser/bossalib/models"
)

func TestFailedCheckNamesAreTheFailedOnes(t *testing.T) {
	t.Parallel()
	failure, success := vcs.CheckConclusionFailure, vcs.CheckConclusionSuccess
	got := failedCheckNames([]vcs.CheckResult{
		{Name: "lint", Status: vcs.CheckStatusCompleted, Conclusion: &failure},
		{Name: "build", Status: vcs.CheckStatusCompleted, Conclusion: &success},
		{Name: "unit-tests", Status: vcs.CheckStatusCompleted, Conclusion: &failure},
		{Name: "e2e", Status: vcs.CheckStatusInProgress},
	})
	if want := []string{"lint", "unit-tests"}; !slices.Equal(got, want) {
		t.Fatalf("failed checks = %v, want %v", got, want)
	}
}

// Each fault a session with paused repair can be stuck on names the check or
// the branch, then why repair will not start.
func TestPausedRepairSentence_Sessions_AC306102_PerCause(t *testing.T) {
	t.Parallel()
	number := 7
	row := &models.Session{PRNumber: &number, BaseBranch: "develop", PRTargetBranch: "main", State: machine.FixingChecks}
	for _, tc := range []struct {
		status pb.DisplayStatus
		repo   *models.Repo
		loaded bool
		want   string
	}{
		{pb.DisplayStatus_DISPLAY_STATUS_FAILING, &models.Repo{CanAutoRepair: true}, true, "lint failing · auto-repair is paused"},
		{pb.DisplayStatus_DISPLAY_STATUS_REJECTED, &models.Repo{}, true, "Review requested changes · auto-repair is off for this repo"},
		{pb.DisplayStatus_DISPLAY_STATUS_CONFLICT, &models.Repo{CanAutoRepair: true}, false, "Conflicts with main · no repair plugin is loaded"},
		{pb.DisplayStatus_DISPLAY_STATUS_PASSING, &models.Repo{CanAutoRepair: true}, true, ""},
	} {
		d := attentionDeps{row: row, repo: tc.repo, repairLoaded: tc.loaded, failingChecks: []string{"lint"}}
		if got := pausedRepairSentence(&pb.Session{DisplayStatus: tc.status}, d); got != tc.want {
			t.Errorf("%v: %q, want %q", tc.status, got, tc.want)
		}
	}
}

func TestExhaustedRepairSentence_Sessions_AC306102_NamesWhatStillFails(t *testing.T) {
	t.Parallel()
	d := attentionDeps{row: &models.Session{BaseBranch: "main"}, failingChecks: []string{"lint"}}
	for status, want := range map[pb.DisplayStatus]string{
		pb.DisplayStatus_DISPLAY_STATUS_FAILING:  "lint still failing after 5 repair attempts",
		pb.DisplayStatus_DISPLAY_STATUS_CONFLICT: "Still conflicts with main after 5 repair attempts",
	} {
		got := attention.RepairExhaustedSentence(repairFault(&pb.Session{DisplayStatus: status}, d), repairExhaustedAttempts)
		if got != want {
			t.Errorf("%v: %q, want %q", status, got, want)
		}
	}
}
