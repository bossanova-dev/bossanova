package session

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/machine"
	"github.com/recurser/bossalib/models"
	"github.com/rs/zerolog"

	gitpkg "github.com/recurser/bossd/internal/adapter/git"
	"github.com/recurser/bossd/internal/agent"
	"github.com/recurser/bossd/internal/db"
	"github.com/recurser/bossd/internal/dbtest"
	"github.com/recurser/bossd/internal/domain"
)

// handWritten is a file somebody wrote and never committed.
const handWritten = "notes/ideas.md"

// removalWorld is a real lifecycle over a real database and a real repository
// whose origin is not GitHub.
type removalWorld struct {
	database *sql.DB
	repos    db.RepoStore
	sessions db.SessionStore
	chats    db.AgentChatStore
	crons    db.CronJobStore
	manager  *gitpkg.Manager
	repo     *models.Repo
	l        *Lifecycle
	// setup is the script createOpts gives a new worktree.
	setup string
}

func newRemovalWorld(t *testing.T, runner agent.RoutingRunner) removalWorld {
	t.Helper()
	ctx := context.Background()
	// git reports worktree paths with symlinks resolved.
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	origin, repoPath := filepath.Join(root, "origin.git"), filepath.Join(root, "repo")
	gitIn(t, root, "init", "--bare", "-b", "main", origin)
	gitIn(t, root, "init", "-b", "main", repoPath)
	for _, kv := range [][2]string{{"user.email", "test@example.com"}, {"user.name", "Test"}, {"commit.gpgsign", "false"}} {
		gitIn(t, repoPath, "config", kv[0], kv[1])
	}
	writeFile(t, repoPath, ".gitignore", "*.log\n")
	gitIn(t, repoPath, "add", ".gitignore")
	gitIn(t, repoPath, "commit", "-m", "init")
	gitIn(t, repoPath, "remote", "add", "origin", origin)
	gitIn(t, repoPath, "push", "-u", "origin", "main")

	database := dbtest.New(t)
	w := removalWorld{
		database: database,
		repos:    db.NewRepoStore(database),
		sessions: db.NewSessionStore(database),
		chats:    db.NewAgentChatStore(database),
		crons:    db.NewCronJobStore(database),
		manager:  gitpkg.NewManager(zerolog.Nop()),
	}
	repo, err := w.repos.Create(ctx, db.CreateRepoParams{
		DisplayName: "demo", LocalPath: repoPath, OriginURL: origin, DefaultBaseBranch: "main",
		WorktreeBaseDir: filepath.Join(root, "worktrees"),
	})
	if err != nil {
		t.Fatalf("create repo: %v", err)
	}
	w.repo = repo
	w.l = NewLifecycle(w.sessions, w.repos, w.chats, w.crons, w.manager, runner, nil, nil, zerolog.Nop())
	w.l.SetRemovalHoldRecorder(db.NewAutoArchiveStore(database))
	return w
}

func gitIn(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

func writeFile(t *testing.T, dir, name, content string) {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func (w removalWorld) worktree(t *testing.T, title string) *gitpkg.CreateResult {
	t.Helper()
	created, err := w.manager.Create(context.Background(), w.createOpts(title))
	if err != nil {
		t.Fatalf("create worktree: %v", err)
	}
	return created
}

func (w removalWorld) createOpts(title string) gitpkg.CreateOpts {
	return gitpkg.CreateOpts{
		RepoID: w.repo.ID, RepoPath: w.repo.LocalPath, RepoName: w.repo.DisplayName,
		WorktreeBaseDir: w.repo.WorktreeBaseDir, BaseBranch: "main", Title: title,
		SetupScript: &w.setup,
	}
}

func (w removalWorld) session(t *testing.T, title string, params db.UpdateSessionParams) string {
	t.Helper()
	ctx := context.Background()
	sess, err := w.sessions.Create(ctx, db.CreateSessionParams{
		RepoID: w.repo.ID, Title: title, BaseBranch: "main", AgentName: "codex",
	})
	if err != nil {
		t.Fatalf("create session: %v", err)
	}
	if _, err := w.sessions.Update(ctx, sess.ID, params); err != nil {
		t.Fatalf("update session: %v", err)
	}
	return sess.ID
}

// cronRun is a scheduled run that has just finished in its own worktree.
func (w removalWorld) cronRun(t *testing.T) (sessionID, jobID string, created *gitpkg.CreateResult) {
	t.Helper()
	ctx := context.Background()
	created = w.worktree(t, "nightly")
	job, err := w.crons.Create(ctx, db.CreateCronJobParams{
		RepoID: w.repo.ID, Name: "nightly", Prompt: "tidy", Schedule: "@daily", IsEnabled: true,
	})
	if err != nil {
		t.Fatalf("create cron job: %v", err)
	}
	state := int(machine.ImplementingPlan)
	agentID := "run-1"
	agentIDPtr := &agentID
	sessionID = w.session(t, "nightly", db.UpdateSessionParams{
		WorktreePath: &created.WorktreePath, BranchName: &created.BranchName, State: &state,
		AgentSessionID: &agentIDPtr,
	})
	if _, err := w.database.ExecContext(ctx, "UPDATE sessions SET cron_job_id = ? WHERE id = ?", job.ID, sessionID); err != nil {
		t.Fatalf("link cron job: %v", err)
	}
	if err := w.crons.MarkFireStarted(ctx, job.ID, sessionID, "codex", time.Now(), nil); err != nil {
		t.Fatalf("mark fire: %v", err)
	}
	return sessionID, job.ID, created
}

func (w removalWorld) finalize(t *testing.T, sessionID string) *FinalizeResult {
	t.Helper()
	result, err := w.l.FinalizeSession(context.Background(), sessionID)
	if err != nil {
		t.Fatalf("FinalizeSession: %v", err)
	}
	return result
}

func (w removalWorld) expectKept(t *testing.T, sessionID string, created *gitpkg.CreateResult, file string, hold models.AutoArchiveHold) {
	t.Helper()
	sess, err := w.sessions.Get(context.Background(), sessionID)
	if err != nil {
		t.Fatalf("session row is gone: %v", err)
	}
	if sess.AutoArchiveHold != hold || !sess.IsRemovalHeld || sess.ArchivedAt != nil {
		t.Fatalf("hold = %q, removal held = %v, archived = %v; want %q",
			sess.AutoArchiveHold, sess.IsRemovalHeld, sess.ArchivedAt, hold)
	}
	w.expectOnDisk(t, created, file)
}

func (w removalWorld) expectOnDisk(t *testing.T, created *gitpkg.CreateResult, file string) {
	t.Helper()
	if _, err := os.Stat(filepath.Join(created.WorktreePath, file)); err != nil {
		t.Fatalf("file is gone: %v", err)
	}
	if !w.branchExists(created.BranchName) {
		t.Fatalf("branch %s is gone", created.BranchName)
	}
}

func (w removalWorld) branchExists(branch string) bool {
	cmd := exec.Command("git", "rev-parse", "--verify", "--quiet", "refs/heads/"+branch)
	cmd.Dir = w.repo.LocalPath
	return cmd.Run() == nil
}

func (w removalWorld) expectRemoved(t *testing.T, path string) {
	t.Helper()
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("worktree still there: %v", err)
	}
}

func (w removalWorld) expectDeleted(t *testing.T, sessionID string, created *gitpkg.CreateResult) {
	t.Helper()
	if _, err := w.sessions.Get(context.Background(), sessionID); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("session row: %v, want not found", err)
	}
	w.expectRemoved(t, created.WorktreePath)
}

func (w removalWorld) expectOutcome(t *testing.T, jobID string, want domain.CronJobOutcome) {
	t.Helper()
	job, err := w.crons.Get(context.Background(), jobID)
	if err != nil {
		t.Fatalf("get cron job: %v", err)
	}
	if job.LastRunOutcome == nil || *job.LastRunOutcome != want {
		t.Fatalf("last run outcome = %v, want %s", job.LastRunOutcome, want)
	}
}

func TestFinishedRunKeepsAnUncommittedFile_Sessions_AC309101(t *testing.T) {
	t.Run("an uncommitted file keeps the worktree", func(t *testing.T) {
		w := newRemovalWorld(t, agent.NoopRunner{})
		sessionID, _, created := w.cronRun(t)
		writeFile(t, created.WorktreePath, handWritten, "days of work\n")

		result := w.finalize(t, sessionID)

		if result.Deleted {
			t.Fatalf("result = %+v, want the session kept", result)
		}
		w.expectOnDisk(t, created, handWritten)
	})

	t.Run("an ignored file goes with a run that made nothing", func(t *testing.T) {
		w := newRemovalWorld(t, agent.NoopRunner{})
		sessionID, jobID, created := w.cronRun(t)
		writeFile(t, created.WorktreePath, "run.log", "left lying around\n")

		result := w.finalize(t, sessionID)

		if result.Outcome != domain.CronJobOutcomeDeletedNoChanges || !result.Deleted {
			t.Fatalf("result = %+v, want deleted_no_changes", result)
		}
		w.expectDeleted(t, sessionID, created)
		w.expectOutcome(t, jobID, domain.CronJobOutcomeDeletedNoChanges)
	})

	t.Run("a run that made nothing is deleted", func(t *testing.T) {
		w := newRemovalWorld(t, agent.NoopRunner{})
		sessionID, jobID, created := w.cronRun(t)

		result := w.finalize(t, sessionID)

		if result.Outcome != domain.CronJobOutcomeDeletedNoChanges || !result.Deleted {
			t.Fatalf("result = %+v, want deleted_no_changes", result)
		}
		w.expectDeleted(t, sessionID, created)
		w.expectOutcome(t, jobID, domain.CronJobOutcomeDeletedNoChanges)
		if w.branchExists(created.BranchName) {
			t.Fatal("empty branch was kept")
		}
	})
}

// stoppingWriter is a headless run that writes a file as it is stopped.
type stoppingWriter struct {
	agent.NoopRunner
	write func()
}

func (r stoppingWriter) IsRunningByAgent(_, _ string) bool { return true }

func (r stoppingWriter) StopByAgent(context.Context, string, string) error {
	r.write()
	return nil
}

func TestFinishedRunKeepsAFileWrittenWhileItsAgentStops_Sessions_AC309101(t *testing.T) {
	var path string
	w := newRemovalWorld(t, stoppingWriter{write: func() { writeFile(t, path, handWritten, "last words\n") }})
	sessionID, _, created := w.cronRun(t)
	path = created.WorktreePath

	result := w.finalize(t, sessionID)

	if result.Outcome != domain.CronJobOutcomeKeptUnsavedWork {
		t.Fatalf("result = %+v, want kept_unsaved_work", result)
	}
	w.expectKept(t, sessionID, created, handWritten, models.AutoArchiveHoldLocalFiles)
}

func TestScheduledRunWithoutGitHubKeepsUncommittedWork_Sessions_AC309102(t *testing.T) {
	commit := func(t *testing.T, path string) {
		writeFile(t, path, "report.md", "done\n")
		gitIn(t, path, "add", "report.md")
		gitIn(t, path, "commit", "-m", "report")
	}
	for name, tc := range map[string]struct {
		prepare func(t *testing.T, path string)
		file    string
		hold    models.AutoArchiveHold
	}{
		"uncommitted file beside a commit": {
			prepare: func(t *testing.T, path string) {
				commit(t, path)
				writeFile(t, path, handWritten, "days of work\n")
			},
			file: handWritten, hold: models.AutoArchiveHoldLocalFiles,
		},
		"uncommitted change": {
			prepare: func(t *testing.T, path string) { writeFile(t, path, ".gitignore", "changed\n") },
			file:    ".gitignore", hold: models.AutoArchiveHoldUncommittedChanges,
		},
	} {
		t.Run(name, func(t *testing.T) {
			w := newRemovalWorld(t, agent.NoopRunner{})
			sessionID, jobID, created := w.cronRun(t)
			tc.prepare(t, created.WorktreePath)

			result := w.finalize(t, sessionID)

			if result.Outcome != domain.CronJobOutcomePRSkippedNoGitHub || result.Deleted {
				t.Fatalf("result = %+v, want a kept pr_skipped_no_github", result)
			}
			w.expectKept(t, sessionID, created, tc.file, tc.hold)
			w.expectOutcome(t, jobID, domain.CronJobOutcomePRSkippedNoGitHub)
		})
	}

	t.Run("committed work alone is cleaned up and stays on its branch", func(t *testing.T) {
		w := newRemovalWorld(t, agent.NoopRunner{})
		sessionID, _, created := w.cronRun(t)
		commit(t, created.WorktreePath)

		result := w.finalize(t, sessionID)

		if result.Outcome != domain.CronJobOutcomePRSkippedNoGitHub || !result.Deleted {
			t.Fatalf("result = %+v, want a deleted pr_skipped_no_github", result)
		}
		w.expectDeleted(t, sessionID, created)
		if !w.branchExists(created.BranchName) {
			t.Fatal("the branch holding the commit is gone")
		}
	})
}

// prepared keeps a new worktree as a failed agent start does, and returns the
// session that failed.
func (w removalWorld) prepared(t *testing.T, keptUntil time.Time) (string, *gitpkg.CreateResult) {
	t.Helper()
	ctx := context.Background()
	created := w.worktree(t, "retry")
	isBranchCreated := true
	createdAt := time.Now().UTC().Format(time.RFC3339)
	createdAtPtr := &createdAt
	sessionID := w.session(t, "retry", db.UpdateSessionParams{
		WorktreePath: &created.WorktreePath, BranchName: &created.BranchName,
		IsBranchCreated: &isBranchCreated, WorktreeCreatedAt: &createdAtPtr,
	})
	head, err := gitpkg.PreparedWorktreeHead(ctx, created.WorktreePath)
	if err != nil {
		t.Fatal(err)
	}
	if err := gitpkg.WritePreparedWorktreeMarker(ctx, created.WorktreePath, gitpkg.PreparedWorktreeMarker{
		Version: 1, SessionID: sessionID, RepoID: w.repo.ID, Branch: created.BranchName, BaseBranch: "main",
		IsBranchCreated: true, HeadSHA: head, KeptAt: keptUntil.Add(-keptWorktreeTTL), KeptUntil: keptUntil, Reason: "load",
	}); err != nil {
		t.Fatal(err)
	}
	return sessionID, created
}

// keptOrPurged runs one removal over a prepared worktree, once with a
// hand-written file in it and once without.
func keptOrPurged(t *testing.T, keptUntil time.Time, remove func(t *testing.T, w removalWorld, sessionID string)) {
	t.Helper()
	t.Run("an uncommitted file holds it", func(t *testing.T) {
		w := newRemovalWorld(t, agent.NoopRunner{})
		sessionID, created := w.prepared(t, keptUntil)
		writeFile(t, created.WorktreePath, handWritten, "days of work\n")
		remove(t, w, sessionID)
		w.expectOnDisk(t, created, handWritten)
	})
	t.Run("a clean one is purged", func(t *testing.T) {
		w := newRemovalWorld(t, agent.NoopRunner{})
		sessionID, created := w.prepared(t, keptUntil)
		remove(t, w, sessionID)
		w.expectRemoved(t, created.WorktreePath)
		if w.branchExists(created.BranchName) {
			t.Fatal("branch was kept")
		}
	})
}

func TestFailedCreateKeepsAReusedWorktreeWithWork_Sessions_AC309104(t *testing.T) {
	keptOrPurged(t, time.Now().Add(time.Hour), func(t *testing.T, w removalWorld, sessionID string) {
		CleanUpBootstrapArtifacts(context.Background(), zerolog.Nop(), w.sessions, w.repos, w.manager,
			sessionID, errors.New("agent refused"))
	})
}

func TestExpiredPreparedWorktreeWithWorkIsNotPurged_Sessions_AC309104(t *testing.T) {
	keptOrPurged(t, time.Now().Add(-time.Hour), func(t *testing.T, w removalWorld, sessionID string) {
		// The sweep takes only a worktree no session row names.
		if err := w.sessions.Delete(context.Background(), sessionID); err != nil {
			t.Fatal(err)
		}
		if _, err := w.l.ReapExpiredKeptWorktrees(context.Background()); err != nil {
			t.Fatal(err)
		}
	})
}

// preflightWriter is a run that writes a file as its preflight refuses.
type preflightWriter struct {
	*mockAgentRunner
	write func()
}

func (r preflightWriter) PreflightByAgentWithHeadlessCapabilityProfile(ctx context.Context, agentName, workDir, model, effort string, extraEnv map[string]string, profile pb.HeadlessCapabilityProfile, projectTrust pb.ProjectTrustDecision) error {
	r.write()
	return r.mockAgentRunner.PreflightByAgentWithHeadlessCapabilityProfile(ctx, agentName, workDir, model, effort, extraEnv, profile, projectTrust)
}

func TestPreflightRollbackKeepsAReusedWorktreeWithWork_Sessions_AC309104(t *testing.T) {
	for name, hasWork := range map[string]bool{"an uncommitted file holds it": true, "a clean one is removed": false} {
		t.Run(name, func(t *testing.T) {
			runner := newMockAgentRunner()
			runner.preflightErr = status.Error(codes.FailedPrecondition, "capability unavailable")
			// Only a clean worktree is reused, so the work appears during the
			// preflight, after the reuse.
			var path string
			w := newRemovalWorld(t, preflightWriter{mockAgentRunner: runner, write: func() {
				if hasWork {
					writeFile(t, path, handWritten, "days of work\n")
				}
			}})
			failedID, created := w.prepared(t, time.Now().Add(time.Hour))
			if err := w.sessions.Delete(context.Background(), failedID); err != nil {
				t.Fatal(err)
			}
			path = created.WorktreePath
			state := int(machine.CreatingWorktree)
			sessionID := w.session(t, "retry", db.UpdateSessionParams{State: &state})

			err := w.l.StartSession(context.Background(), sessionID, StartSessionOpts{
				Detach:                    true,
				HeadlessCapabilityProfile: pb.HeadlessCapabilityProfile_HEADLESS_CAPABILITY_PROFILE_TRACKER_PLAN_ATTACHMENT_V1,
			})

			if err == nil || runner.preflightCalls != 1 {
				t.Fatalf("StartSession = %v after %d preflights, want one refusal", err, runner.preflightCalls)
			}
			if !hasWork {
				w.expectRemoved(t, created.WorktreePath)
				return
			}
			if !errors.Is(err, gitpkg.ErrWorktreeHoldsWork) {
				t.Fatalf("error = %v, want it to say the worktree was kept", err)
			}
			w.expectKept(t, sessionID, created, handWritten, models.AutoArchiveHoldLocalFiles)
		})
	}
}

func TestStrandedBootstrapKeepsAWorktreeAnAgentWorkedIn_Sessions_AC309104(t *testing.T) {
	for name, tc := range map[string]struct{ hasChat, hasFile, kept bool }{
		"an agent's uncommitted file holds it":      {hasChat: true, hasFile: true, kept: true},
		"a clean one is purged":                     {hasChat: true},
		"with no chat it holds only setup's output": {hasFile: true},
	} {
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			w := newRemovalWorld(t, agent.NoopRunner{})
			created := w.worktree(t, "stranded")
			state, isBranchCreated := int(machine.StartingAgent), true
			createdAt := time.Now().UTC().Format(time.RFC3339)
			createdAtPtr := &createdAt
			sessionID := w.session(t, "stranded", db.UpdateSessionParams{
				WorktreePath: &created.WorktreePath, BranchName: &created.BranchName, State: &state,
				IsBranchCreated: &isBranchCreated, WorktreeCreatedAt: &createdAtPtr,
			})
			if tc.hasChat {
				if _, err := w.chats.Create(ctx, db.CreateAgentChatParams{SessionID: sessionID, AgentSessionID: "chat-1", AgentName: "codex"}); err != nil {
					t.Fatalf("create chat: %v", err)
				}
			}
			if tc.hasFile {
				writeFile(t, created.WorktreePath, handWritten, "days of work\n")
			}
			w.l.startedAt = time.Now().Add(time.Hour)

			if n, err := w.l.ReapStrandedBootstrapSessionsAtStartup(ctx); err != nil || n != 1 {
				t.Fatalf("reap = %d, %v", n, err)
			}

			if !tc.kept {
				w.expectRemoved(t, created.WorktreePath)
				return
			}
			w.expectKept(t, sessionID, created, handWritten, models.AutoArchiveHoldLocalFiles)
		})
	}
}

// orphan leaves a worktree whose branch was renamed away, so the next session
// with the same title is given the same directory.
func (w removalWorld) orphan(t *testing.T) *gitpkg.CreateResult {
	t.Helper()
	created := w.worktree(t, "topic")
	gitIn(t, created.WorktreePath, "checkout", "-b", "renamed")
	gitIn(t, created.WorktreePath, "branch", "-D", created.BranchName)
	return created
}

func TestCreateDoesNotClearADirectoryWithWork_Sessions_AC309105(t *testing.T) {
	for name, existingBranch := range map[string]string{"new branch": "", "existing branch": "topic"} {
		t.Run(name, func(t *testing.T) {
			w := newRemovalWorld(t, agent.NoopRunner{})
			created := w.orphan(t)
			writeFile(t, created.WorktreePath, handWritten, "days of work\n")
			if existingBranch != "" {
				gitIn(t, w.repo.LocalPath, "push", "origin", "main:"+existingBranch)
			}
			state := int(machine.CreatingWorktree)
			sessionID := w.session(t, "topic", db.UpdateSessionParams{State: &state})

			err := w.l.StartSession(context.Background(), sessionID, StartSessionOpts{ExistingBranch: existingBranch})

			if !errors.Is(err, gitpkg.ErrWorktreeHoldsWork) {
				t.Fatalf("StartSession = %v, want a refusal to clear the directory", err)
			}
			if _, statErr := os.Stat(filepath.Join(created.WorktreePath, handWritten)); statErr != nil {
				t.Fatalf("file is gone: %v", statErr)
			}
		})
	}

	// git answers for the enclosing repository about a plain directory in one
	// of its ignored folders, and says only that the folder is ignored.
	t.Run("one above live worktrees, in an ignored folder of a checkout", func(t *testing.T) {
		w := newRemovalWorld(t, agent.NoopRunner{})
		writeFile(t, w.repo.LocalPath, ".gitignore", "*.log\n.worktrees/\n")
		gitIn(t, w.repo.LocalPath, "commit", "-am", "ignore worktrees")
		base := filepath.Join(w.repo.LocalPath, ".worktrees")
		if _, err := w.repos.Update(context.Background(), w.repo.ID, db.UpdateRepoParams{WorktreeBaseDir: &base}); err != nil {
			t.Fatalf("move worktree base: %v", err)
		}
		live := filepath.Join(base, w.repo.DisplayName, "feature", "x")
		gitIn(t, w.repo.LocalPath, "worktree", "add", "-b", "feature/x", live)
		writeFile(t, live, handWritten, "days of work\n")
		state := int(machine.CreatingWorktree)
		sessionID := w.session(t, "feature", db.UpdateSessionParams{State: &state})

		err := w.l.StartSession(context.Background(), sessionID, StartSessionOpts{})

		if _, statErr := os.Stat(filepath.Join(live, handWritten)); statErr != nil {
			t.Fatalf("file is gone: %v (StartSession = %v)", statErr, err)
		}
		if !errors.Is(err, gitpkg.ErrWorktreeHoldsWork) {
			t.Fatalf("StartSession = %v, want a refusal to clear the directory", err)
		}
	})

	for name, prepare := range map[string]func(t *testing.T, path string){
		"a clean one": func(*testing.T, string) {},
		"one holding only agent settings": func(t *testing.T, path string) {
			if err := os.RemoveAll(path); err != nil {
				t.Fatal(err)
			}
			writeFile(t, path, ".claude/settings.local.json", "{}\n")
		},
	} {
		t.Run(name+" is cleared", func(t *testing.T) {
			w := newRemovalWorld(t, agent.NoopRunner{})
			created := w.orphan(t)
			prepare(t, created.WorktreePath)
			opts := w.createOpts("topic")
			opts.MayClear = w.l.mayClearForCreate(w.repo, "", true)

			again, err := w.manager.Create(context.Background(), opts)

			if err != nil || again.WorktreePath != created.WorktreePath {
				t.Fatalf("create = %+v, %v; want the same path cleared", again, err)
			}
		})
	}
}

// A session that split its work stays in the directory named after its first
// branch, and the session that takes that branch over gets one beside it.
func TestCreateGoesBesideASessionThatMovedOn(t *testing.T) {
	w := newRemovalWorld(t, agent.NoopRunner{})
	created := w.worktree(t, "topic")
	gitIn(t, created.WorktreePath, "push", "origin", created.BranchName)
	gitIn(t, created.WorktreePath, "switch", "-c", "topic-2")
	next := "topic-2"
	w.session(t, "moved on", db.UpdateSessionParams{WorktreePath: &created.WorktreePath, BranchName: &next})
	state := int(machine.CreatingWorktree)
	part := w.session(t, "topic", db.UpdateSessionParams{State: &state})

	if err := w.l.StartSession(context.Background(), part, StartSessionOpts{ExistingBranch: created.BranchName}); err != nil {
		t.Fatal(err)
	}
	got, err := w.l.sessions.Get(context.Background(), part)
	if err != nil || got.WorktreePath != created.WorktreePath+"-2" {
		t.Errorf("the part's worktree = %q, %v; want one beside %s", got.WorktreePath, err, created.WorktreePath)
	}
	if _, err := os.Stat(filepath.Join(created.WorktreePath, ".git")); err != nil {
		t.Errorf("the directory in use is gone: %v", err)
	}
}

func TestFinishedRunIgnoresWhatSetupLeft_Sessions_AC309107(t *testing.T) {
	for name, tc := range map[string]struct {
		edit string
		kept bool
	}{
		"the file setup wrote":   {},
		"the file, edited since": {edit: "A=2\n", kept: true},
	} {
		t.Run(name, func(t *testing.T) {
			w := newRemovalWorld(t, agent.NoopRunner{})
			w.setup = "mkdir -p notes && echo A=1 > notes/.env"
			sessionID, _, created := w.cronRun(t)
			if tc.edit != "" {
				writeFile(t, created.WorktreePath, "notes/.env", tc.edit)
			}

			w.finalize(t, sessionID)

			if tc.kept {
				w.expectKept(t, sessionID, created, "notes/.env", models.AutoArchiveHoldLocalFiles)
				return
			}
			w.expectDeleted(t, sessionID, created)
		})
	}
}

func TestReconcileLeavesADirectoryMovedAside_Sessions_AC309106(t *testing.T) {
	w := newRemovalWorld(t, agent.NoopRunner{})
	base := gitpkg.WorktreeRepoBase(w.repo.WorktreeBaseDir, w.repo.DisplayName)
	// The shape the residue sweep removes, inside a moved directory and beside it.
	moved := filepath.Join(base, "topic~leftover", "services")
	control := filepath.Join(base, "old")
	for _, dir := range []string{moved, control} {
		writeFile(t, dir, ".claude/settings.local.json", "{}\n")
	}
	w.l.SetUnrecordedWorktreePaths(reconcilePaths{}, reconcilePaths{})

	report, err := w.l.ReconcileUnrecordedWorktrees(context.Background())

	if err != nil || report.ResidueRemoved != 1 {
		t.Fatalf("report = %+v, %v", report, err)
	}
	w.expectRemoved(t, control)
	if _, err := os.Stat(filepath.Join(moved, ".claude", "settings.local.json")); err != nil {
		t.Fatalf("file in the moved directory is gone: %v", err)
	}
}

// The person's own checkout has the branch out, so the session gets a clone of
// its own, and no agent starts until there is something to do.
func TestStartOnAPullRequestOpenedOutside_Sessions_AC561904(t *testing.T) {
	w := newRemovalWorld(t, agent.NoopRunner{})
	ctx := context.Background()
	gitIn(t, w.repo.LocalPath, "switch", "-c", "cart-total")
	gitIn(t, w.repo.LocalPath, "push", "-u", "origin", "cart-total")
	number := 9
	sess, err := w.sessions.Create(ctx, db.CreateSessionParams{
		RepoID: w.repo.ID, Title: "Round the cart total", BaseBranch: "main", AgentName: "claude",
		PRNumber: &number, IsOpenedOutside: true,
	})
	if err != nil {
		t.Fatal(err)
	}

	if err := w.l.StartSession(ctx, sess.ID, StartSessionOpts{ExistingBranch: "cart-total"}); err != nil {
		t.Fatal(err)
	}

	got, err := w.sessions.Get(ctx, sess.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !got.HasOwnClone || got.State != machine.AwaitingChecks || got.AgentSessionID != nil {
		t.Errorf("session has own clone %v, state %v, agent %v; want a clone waiting for checks without an agent",
			got.HasOwnClone, got.State, got.AgentSessionID)
	}
	if info, err := os.Stat(filepath.Join(got.WorktreePath, ".git")); err != nil || !info.IsDir() {
		t.Errorf("the session's directory is no clone: %v, %v", info, err)
	}
}
