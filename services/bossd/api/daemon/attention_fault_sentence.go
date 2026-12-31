package server

import (
	"github.com/recurser/bossalib/attention"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/kit/vcs"
	"github.com/recurser/bossalib/models"
)

// failedCheckNames names the failed checks, in the order the poll gave them.
func failedCheckNames(checks []vcs.CheckResult) []string {
	failed := vcs.FailedChecks(checks)
	names := make([]string, 0, len(failed))
	for _, check := range failed {
		names = append(names, check.Name)
	}
	return names
}

// repairFault is what the PR shows that repair answers.
func repairFault(p *pb.Session, d attentionDeps) attention.Fault {
	fault := attention.Fault{
		IsConflict:         p.DisplayStatus == pb.DisplayStatus_DISPLAY_STATUS_CONFLICT,
		IsChangesRequested: p.DisplayStatus == pb.DisplayStatus_DISPLAY_STATUS_REJECTED,
		IsFailing:          p.DisplayStatus == pb.DisplayStatus_DISPLAY_STATUS_FAILING,
		Base:               prBase(d.row),
		FailingChecks:      d.failingChecks,
	}
	fault.IsReview = len(d.failingChecks) == 1 && d.failingChecks[0] == vcs.VerifyStatusContext
	if fault.IsReview {
		fault.ReviewProblems = d.reviewProblems
	}
	return fault
}

// pausedRepairSentence names what a session with paused repair is stuck on,
// then why no repair will start. It is "" when repair is not paused on a fault.
func pausedRepairSentence(p *pb.Session, d attentionDeps) string {
	row := d.row
	if row.IsAutomationEnabled || row.PRNumber == nil || row.IsVerifyOnly || !repairActsOn(row.State) {
		return ""
	}
	fault := repairFault(p, d)
	if !fault.IsConflict && !fault.IsChangesRequested && !fault.IsFailing {
		return ""
	}
	why := attention.NoFixerPaused
	switch {
	case d.repo != nil && !d.repo.CanRepair(row):
		why = attention.NoFixerInRepo
	case !d.repairLoaded:
		why = attention.NoFixerRunning
	}
	return attention.FaultSentence(fault, why)
}

// prBase is the branch the PR merges into: the one last observed, else the
// one the session was created from.
func prBase(row *models.Session) string {
	if row.PRTargetBranch != "" {
		return row.PRTargetBranch
	}
	return row.BaseBranch
}
