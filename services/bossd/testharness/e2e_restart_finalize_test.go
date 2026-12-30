package testharness_test

import (
	"context"
	"testing"

	"github.com/recurser/bossd/internal/db"
	"github.com/recurser/bossd/internal/domain"
)

// An unattended run outlives a daemon restart in its tmux pane, and its Stop
// hook is what finalizes it. The restart must leave the session able to take
// that hook, or the run's work is never pushed and no pull request is opened.
func TestE2E_RestartRecovery_UnattendedRunStillFinalizes(t *testing.T) {
	h, _ := cronTestHarness(t)
	ctx := context.Background()
	repoID := registerTestRepo(t, h, ctx, withWorktreeBaseDir(t.TempDir()))
	useTempWorktrees(t, h)

	// The post-agent state: a clean branch carrying committed work.
	h.Agent.WithChanges("cron-output.txt", "hello from cron")
	h.Git.StatusFunc = func(_ context.Context, _ string) (string, error) { return "", nil }
	h.Git.LatestCommitSubjectFunc = func(_ context.Context, _ string) (string, error) {
		return "test: cron output", nil
	}
	h.Git.IsAncestorFn = func(_ context.Context, _, ref, target string) (bool, error) {
		return ref != "HEAD" || target != "refs/remotes/origin/main", nil
	}

	job, err := h.CronJobs.Create(ctx, db.CreateCronJobParams{
		RepoID: repoID, Name: "across-restart", Prompt: "do the thing",
		Schedule: "* * * * *", IsEnabled: true,
	})
	if err != nil {
		t.Fatalf("create cron job: %v", err)
	}
	sched := newCronScheduler(h)
	if err := sched.AddJob(job); err != nil {
		t.Fatalf("AddJob: %v", err)
	}
	sched.Tick(tickTime)
	sess := sessionFromCronJob(t, h, job.ID)
	if sess.HookToken == nil || *sess.HookToken == "" {
		t.Fatal("expected HookToken on the cron-spawned session")
	}

	// What the daemon does to session rows on its next start, before it serves.
	if _, err := h.Sessions.MarkOrphansArchived(ctx); err != nil {
		t.Fatalf("MarkOrphansArchived: %v", err)
	}

	resp, err := h.PostStopHook(sess.ID, *sess.HookToken)
	if err != nil {
		t.Fatalf("PostStopHook: %v", err)
	}
	resp.Body.Close() //nolint:errcheck // test helper: body drain error is not meaningful here
	waitForCronOutcome(t, h.CronJobs, job.ID, domain.CronJobOutcomePRCreated)
}
