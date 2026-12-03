package cron

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/recurser/boss/internal/adapter/crontest"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
)

// TestCronLsReportsFailedFires: a cron whose fires fail before a session
// exists is visible in `boss cron ls` (a FAILED FIRES column and a line naming
// the job and its last error) and in `--json`, which the orchestrator reads.
func TestCronLsReportsFailedFires(t *testing.T) {
	d := crontest.New(t)
	lastErr := "create session for cron job ab4946269cef9e75: … workspace routing discovery unauthorized (401)"
	d.AddCronJob(&pb.CronJob{
		Id: "ab4946269cef9e75", RepoId: "repo-1", Name: "bs-build", Schedule: "@hourly", IsEnabled: true,
		ConsecutiveFailedFireCount: 49, LastFireError: lastErr,
	})
	d.AddCronJob(&pb.CronJob{Id: "healthy1", RepoId: "repo-1", Name: "bs-plan", Schedule: "@hourly", IsEnabled: true})

	out := runCronAgainst(t, d, "ls")
	if !strings.Contains(out, "FAILED FIRES") {
		t.Errorf("ls has no FAILED FIRES column:\n%s", out)
	}
	if !strings.Contains(out, "bs-build: 49 fires in a row failed") || !strings.Contains(out, "unauthorized (401)") {
		t.Errorf("ls does not name the failing cron and its cause:\n%s", out)
	}
	if strings.Contains(out, "bs-plan: ") {
		t.Errorf("ls flags a healthy cron:\n%s", out)
	}

	var got []map[string]any
	if err := json.Unmarshal([]byte(runCronAgainst(t, d, "ls", "--json")), &got); err != nil {
		t.Fatal(err)
	}
	for _, j := range got {
		if j["id"] != "ab4946269cef9e75" {
			continue
		}
		if j["consecutive_failed_fire_count"] != float64(49) || j["last_fire_error"] != lastErr {
			t.Errorf("ls --json failed-fire fields = %v %v", j["consecutive_failed_fire_count"], j["last_fire_error"])
		}
		return
	}
	t.Fatalf("ls --json is missing the failing job: %v", got)
}
