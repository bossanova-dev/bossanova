package cron

import (
	"strings"
	"testing"

	"github.com/recurser/boss/api/tui/ui"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
)

// TestCronListShowsFailingFires: a job whose fires keep failing before a
// session exists reads as failing in red, even while an older run of an
// allow_concurrent job still shows as running. A healthy job is unaffected.
func TestCronListShowsFailingFires(t *testing.T) {
	jobs := []*pb.CronJob{
		{Id: "a", Name: "bs-build", Schedule: "@hourly", IsEnabled: true, LastRunStatus: pb.CronJobStatus_CRON_JOB_STATUS_RUNNING, ConsecutiveFailedFireCount: 49},
		{Id: "b", Name: "bs-plan", Schedule: "@hourly", IsEnabled: true, LastRunStatus: pb.CronJobStatus_CRON_JOB_STATUS_IDLE},
	}
	m := newCronListForUpdate(jobs)
	m.width = 140
	m.height = 40

	view := m.View().Content
	if !strings.Contains(view, ui.StyleStatusDanger.Render("failing (49)")) {
		t.Errorf("the failing job does not read as failing:\n%s", view)
	}
	if strings.Count(view, "failing (") != 1 {
		t.Errorf("only the failing job may read as failing:\n%s", view)
	}
}
