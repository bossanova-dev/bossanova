package db

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/recurser/bossd/internal/domain"
)

// TestCronJobStore_RecordFireFailure counts failed fires durably, keeps the
// last cause, and lets the next successful spawn clear the streak while the
// last cause stays for diagnosis.
func TestCronJobStore_RecordFireFailure(t *testing.T) {
	db := setupTestDB(t)
	store := NewCronJobStore(db)
	ctx := context.Background()
	repo := createTestRepo(t, NewRepoStore(db))
	job := createTestCronJob(t, store, repo.ID, "bs-build")
	if job.ConsecutiveFailedFireCount != 0 || job.LastFireError != "" || job.LastFireFailedAt != nil {
		t.Fatalf("new job carries failure state: %+v", job)
	}

	failedAt := time.Date(2026, 12, 1, 3, 0, 0, 0, time.UTC)
	for i := 1; i <= 3; i++ {
		count, err := store.RecordFireFailure(ctx, job.ID, failedAt, "workspace routing discovery unauthorized (401)")
		if err != nil {
			t.Fatalf("RecordFireFailure %d: %v", i, err)
		}
		if count != i {
			t.Fatalf("RecordFireFailure %d returned %d", i, count)
		}
	}
	got, err := store.Get(ctx, job.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.ConsecutiveFailedFireCount != 3 || got.LastFireError != "workspace routing discovery unauthorized (401)" ||
		got.LastFireFailedAt == nil || !got.LastFireFailedAt.Equal(failedAt) {
		t.Fatalf("stored failure state = %d %q %v", got.ConsecutiveFailedFireCount, got.LastFireError, got.LastFireFailedAt)
	}

	sess, err := NewSessionStore(db).Create(ctx, CreateSessionParams{
		RepoID: repo.ID, Title: "recovered", WorktreePath: "/tmp/wt/recovered", BranchName: "feat/recovered", BaseBranch: "main",
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := store.MarkFireStarted(ctx, job.ID, sess.ID, "codex", failedAt.Add(time.Hour), nil); err != nil {
		t.Fatal(err)
	}
	got, err = store.Get(ctx, job.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.ConsecutiveFailedFireCount != 0 {
		t.Errorf("count after a successful spawn = %d, want 0", got.ConsecutiveFailedFireCount)
	}
	if got.LastFireError == "" {
		t.Error("a successful spawn erased the last failure's cause")
	}

	if _, err := store.RecordFireFailure(ctx, "missing", failedAt, "x"); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("RecordFireFailure on a missing job: err = %v, want ErrNotFound", err)
	}
}
