package db

import (
	"context"
	"testing"

	"github.com/recurser/bossalib/machine"
)

// A cron, tmux_unattended or detached run survives a restart in its own pane
// and finalizes from ImplementingPlan only, so the startup advance leaves it.
func TestSessionStore_AdvanceOrphanedSessionsLeavesUnattendedRuns(t *testing.T) {
	db := setupTestDB(t)
	repo := createTestRepo(t, NewRepoStore(db))
	sessionStore := NewSessionStore(db)
	ctx := context.Background()

	job, err := NewCronJobStore(db).Create(ctx, CreateCronJobParams{
		RepoID: repo.ID, Name: "nightly", Prompt: "p", Schedule: "0 0 * * *",
	})
	if err != nil {
		t.Fatalf("create cron job: %v", err)
	}
	cronID, yes, implState := &job.ID, true, int(machine.ImplementingPlan)
	runs := map[string]UpdateSessionParams{
		"cron":            {CronJobID: &cronID},
		"tmux_unattended": {IsTmuxUnattended: &yes},
		"detached":        {Detach: &yes},
	}
	ids := map[string]string{}
	for name, params := range runs {
		sess, err := sessionStore.Create(ctx, CreateSessionParams{
			RepoID: repo.ID, Title: name,
			WorktreePath: "/tmp/wt/" + name, BranchName: "feat/" + name, BaseBranch: "main",
		})
		if err != nil {
			t.Fatalf("create %s: %v", name, err)
		}
		params.State = &implState
		if _, err := sessionStore.Update(ctx, sess.ID, params); err != nil {
			t.Fatalf("update %s: %v", name, err)
		}
		ids[name] = sess.ID
	}

	if _, err := sessionStore.MarkOrphansArchived(ctx); err != nil {
		t.Fatalf("MarkOrphansArchived: %v", err)
	}
	for name, id := range ids {
		got, err := sessionStore.Get(ctx, id)
		if err != nil {
			t.Fatalf("get %s: %v", name, err)
		}
		if got.State != machine.ImplementingPlan {
			t.Errorf("%s run state = %v, want ImplementingPlan", name, got.State)
		}
	}
}
