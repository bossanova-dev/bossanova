package cron

import "testing"

func TestCronFormSavesRunLimits_ScheduledJobs_AC555501(t *testing.T) {
	c := &stubClient{}
	m := cronConcurrencyEditModel(c, cpAllow, cpAllow)
	m.fd.maxConcurrentRuns, m.fd.respectSystemLoad = "3", true
	_, cmd := m.handleSubmit()
	_ = cmd()
	if got := c.updatedCronReq; got.GetMaxConcurrentRunCount() != 3 || !got.GetShouldRespectSystemLoad() {
		t.Fatalf("saved limit %d, respects load %v; want 3, true", got.GetMaxConcurrentRunCount(), got.GetShouldRespectSystemLoad())
	}

	// The daemon refuses a limit under a policy that keeps one run.
	m = cronConcurrencyEditModel(c, cpAllow, cpSkip)
	m.fd.maxConcurrentRuns = "3"
	_, cmd = m.handleSubmit()
	_ = cmd()
	if got := c.updatedCronReq; got.MaxConcurrentRunCount != nil {
		t.Fatalf("sent a limit of %d with the skip policy", *got.MaxConcurrentRunCount)
	}
}
