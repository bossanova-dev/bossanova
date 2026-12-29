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
func repairFault(p *pb.Session, d attentionDeps) attention.RepairFault {
	return attention.RepairFault{
		IsConflict:         p.DisplayStatus == pb.DisplayStatus_DISPLAY_STATUS_CONFLICT,
		IsChangesRequested: p.DisplayStatus == pb.DisplayStatus_DISPLAY_STATUS_REJECTED,
		IsFailing:          p.DisplayStatus == pb.DisplayStatus_DISPLAY_STATUS_FAILING,
		Base:               prBase(d.row),
		FailingChecks:      d.failingChecks,
	}
}

// pausedRepairSentence names what a session with paused repair is stuck on,
// then why no repair will start. It is "" when repair is not paused on a fault.
func pausedRepairSentence(p *pb.Session, d attentionDeps) string {
	row := d.row
	if row.IsAutomationEnabled || row.PRNumber == nil || row.IsVerifyOnly || !repairActsOn(row.State) {
		return ""
	}
	var problem string
	switch p.DisplayStatus {
	case pb.DisplayStatus_DISPLAY_STATUS_FAILING:
		problem = attention.FailingSentence(d.failingChecks)
	case pb.DisplayStatus_DISPLAY_STATUS_REJECTED:
		problem = attention.ChangesRequestedSentence
	case pb.DisplayStatus_DISPLAY_STATUS_CONFLICT:
		problem = attention.ConflictSentence(prBase(row))
	default:
		return ""
	}
	why := "auto-repair is paused"
	switch {
	case d.repo != nil && !d.repo.CanRepair(row):
		why = "auto-repair is off for this repo"
	case !d.repairLoaded:
		why = "no repair plugin is loaded"
	}
	return problem + " · " + why
}

// prBase is the branch the PR merges into: the one last observed, else the
// one the session was created from.
func prBase(row *models.Session) string {
	if row.PRTargetBranch != "" {
		return row.PRTargetBranch
	}
	return row.BaseBranch
}
