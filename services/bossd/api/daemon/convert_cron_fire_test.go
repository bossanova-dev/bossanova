package server

import (
	"context"
	"testing"
	"time"

	"github.com/recurser/bossd/internal/domain"
)

// TestCronJobToProtoCarriesFailedFires: the failed-fire streak reaches the
// wire, which is what `boss cron ls`, the TUI and the orchestrator snapshot
// read, since a failed fire leaves no session to look at.
func TestCronJobToProtoCarriesFailedFires(t *testing.T) {
	now := time.Date(2026, 12, 2, 1, 9, 40, 0, time.UTC)
	job := &domain.CronJob{
		ID: "ab4946269cef9e75", RepoID: "repo-1", Name: "bs-build", Schedule: "@hourly", CreatedAt: now, UpdatedAt: now,
		ConsecutiveFailedFireCount: 49,
		LastFireError:              "create session for cron job ab4946269cef9e75: … workspace routing discovery unauthorized (401)",
		LastFireFailedAt:           &now,
	}

	got := cronJobToProto(context.Background(), job, newFakeSessionStore(), nil, nil)
	if got.GetConsecutiveFailedFireCount() != 49 {
		t.Errorf("consecutive_failed_fire_count = %d, want 49", got.GetConsecutiveFailedFireCount())
	}
	if got.GetLastFireError() != job.LastFireError {
		t.Errorf("last_fire_error = %q, want %q", got.GetLastFireError(), job.LastFireError)
	}
	if !got.GetLastFireFailedAt().AsTime().Equal(now) {
		t.Errorf("last_fire_failed_at = %v, want %v", got.GetLastFireFailedAt().AsTime(), now)
	}
}
