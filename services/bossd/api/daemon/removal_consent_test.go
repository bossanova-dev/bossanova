package server

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"connectrpc.com/connect"

	"github.com/recurser/bossalib/archiverefusal"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/models"

	gitpkg "github.com/recurser/bossd/internal/adapter/git"
	"github.com/recurser/bossd/internal/agent"
	"github.com/recurser/bossd/internal/db"
	"github.com/recurser/bossd/internal/domain"
)

// A file git ignores that somebody wrote by hand: it exists nowhere else.
const handWritten = ".claude/scratch/notes.md"

func (w autoArchiveWorld) removeSession(shouldDiscardFiles bool) error {
	_, err := w.server.RemoveSession(context.Background(), connect.NewRequest(&pb.RemoveSessionRequest{
		Id: w.id, ShouldDiscardFiles: shouldDiscardFiles,
	}))
	return err
}

func (w autoArchiveWorld) repo(t *testing.T) *models.Repo {
	t.Helper()
	repo, err := w.repos.Get(context.Background(), w.session(t).RepoID)
	if err != nil {
		t.Fatalf("get repo: %v", err)
	}
	return repo
}

// addSession gives the world's repository another live session with its own
// worktree.
func (w autoArchiveWorld) addSession(t *testing.T, repo *models.Repo, name string) autoArchiveWorld {
	t.Helper()
	worktree := filepath.Join(filepath.Dir(w.worktree), name)
	runGitIn(t, repo.LocalPath, "worktree", "add", "-b", name, worktree)
	sess, err := w.sessions.Create(context.Background(), db.CreateSessionParams{
		RepoID: repo.ID, Title: name, WorktreePath: worktree, BranchName: name, BaseBranch: "main",
	})
	if err != nil {
		t.Fatalf("create session: %v", err)
	}
	w.id, w.worktree = sess.ID, worktree
	return w
}

func runGitIn(t *testing.T, dir string, args ...string) string {
	t.Helper()
	out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

// hasWorkBranch reports whether the session's own branch is still there.
func hasWorkBranch(repoPath string) bool {
	return exec.Command("git", "-C", repoPath, "rev-parse", "--verify", "--quiet", "refs/heads/work").Run() == nil
}

// expectRemovalRefusal checks the error a client acts on: the typed detail and
// the sentence.
func expectRemovalRefusal(t *testing.T, err error, removal pb.RefusedRemoval, held int32, sentence string) {
	t.Helper()
	expectRefusal(t, err, pb.AutoArchiveHold_AUTO_ARCHIVE_HOLD_LOCAL_FILES, sentence)
	detail, _, _ := archiverefusal.Detail(err)
	if detail.GetRemoval() != removal || detail.GetHeldSessionCount() != held {
		t.Fatalf("detail = %v, want removal %v of %d sessions", detail, removal, held)
	}
}

func expectUntouched(t *testing.T, w autoArchiveWorld) {
	t.Helper()
	w.expectKept(t, models.AutoArchiveHoldNone)
}

func expectGone(t *testing.T, w autoArchiveWorld) {
	t.Helper()
	if _, err := os.Stat(w.worktree); !os.IsNotExist(err) {
		t.Fatalf("worktree %s still there: %v", w.worktree, err)
	}
	if _, err := w.sessions.Get(context.Background(), w.id); err == nil {
		t.Fatal("session row still there")
	}
}

func TestRemovingASessionAsksBeforeDeletingFiles_Sessions_AC309109(t *testing.T) {
	w := newAutoArchiveWorld(t)
	writeAutoArchiveFile(t, w.worktree, handWritten, "days of work\n")

	expectRemovalRefusal(t, w.removeSession(false), pb.RefusedRemoval_REFUSED_REMOVAL_SESSION, 0,
		"Removing the session would permanently delete files that are not in git, including .claude/scratch/notes.md.")
	expectUntouched(t, w)

	if err := w.removeSession(true); err != nil {
		t.Fatalf("consented removal: %v", err)
	}
	expectGone(t, w)
}

func TestRemovingACleanSessionDoesNotAsk_Sessions_AC309109(t *testing.T) {
	w := newAutoArchiveWorld(t)
	repoPath := w.repo(t).LocalPath

	if err := w.removeSession(false); err != nil {
		t.Fatalf("RemoveSession: %v", err)
	}
	expectGone(t, w)
	if hasWorkBranch(repoPath) {
		t.Fatal("a branch holding nothing of its own was kept")
	}
}

func TestRemovingARepositoryChecksEverySessionBeforeArchivingAny_Sessions_AC309111(t *testing.T) {
	first := newAutoArchiveWorld(t)
	repo := first.repo(t)
	second := first.addSession(t, repo, "second")
	third := first.addSession(t, repo, "third")
	writeAutoArchiveFile(t, third.worktree, handWritten, "days of work\n")
	remove := func(shouldDiscardFiles bool) error {
		_, err := first.server.RemoveRepo(context.Background(), connect.NewRequest(&pb.RemoveRepoRequest{
			Id: repo.ID, ShouldDiscardFiles: shouldDiscardFiles,
		}))
		return err
	}

	expectRemovalRefusal(t, remove(false), pb.RefusedRemoval_REFUSED_REMOVAL_REPOSITORY, 1,
		"1 session in this repository has work that could be lost. It is “third”. "+
			"Removing the repository would permanently delete files that are not in git, including .claude/scratch/notes.md.")
	for _, w := range []autoArchiveWorld{first, second, third} {
		expectUntouched(t, w)
	}
	first.repo(t)

	writeAutoArchiveFile(t, second.worktree, handWritten, "more work\n")
	err := remove(false)
	detail, sentence, ok := archiverefusal.Detail(err)
	if !ok || detail.GetHeldSessionCount() != 2 ||
		!strings.HasPrefix(sentence, "2 sessions in this repository have work that could be lost. The first is “") {
		t.Fatalf("refusal = %v %q (%v), want two held sessions", detail, sentence, err)
	}

	if err := remove(true); err != nil {
		t.Fatalf("consented removal: %v", err)
	}
	if _, err := first.repos.Get(context.Background(), repo.ID); err == nil {
		t.Fatal("repository row still there")
	}
	for _, w := range []autoArchiveWorld{first, second, third} {
		if _, err := os.Stat(w.worktree); !os.IsNotExist(err) {
			t.Fatalf("worktree %s still there: %v", w.worktree, err)
		}
	}
}

// Work that appears after the first check stops the removal before the session
// holding it is archived.
func TestRemovingARepositoryChecksASessionAgainBeforeArchivingIt_Sessions_AC309111(t *testing.T) {
	checks, rechecks, late := map[string]int{}, 0, ""
	first := newArchiveWorld(t, agent.NoopRunner{}, func(c *Config) {
		c.FindUnsavedWork = func(ctx context.Context, q domain.UnsavedWorkQuery) (domain.UnsavedWork, error) {
			checks[q.WorktreePath]++
			if checks[q.WorktreePath] == 2 {
				rechecks++
				if rechecks == 2 {
					late = q.WorktreePath
					writeAutoArchiveFile(t, late, handWritten, "written during the removal\n")
				}
			}
			return gitpkg.FindUnsavedWork(ctx, q)
		}
	})
	repo := first.repo(t)
	worlds := []autoArchiveWorld{first, first.addSession(t, repo, "second"), first.addSession(t, repo, "third")}

	_, err := first.server.RemoveRepo(context.Background(), connect.NewRequest(&pb.RemoveRepoRequest{Id: repo.ID}))
	if _, _, ok := archiverefusal.Detail(err); !ok {
		t.Fatalf("RemoveRepo = %v, want a refusal", err)
	}
	if _, err := os.Stat(filepath.Join(late, handWritten)); err != nil {
		t.Fatalf("the late file was deleted: %v", err)
	}
	archived := 0
	for _, w := range worlds {
		if w.session(t).ArchivedAt != nil {
			archived++
		}
	}
	if archived != 1 {
		t.Fatalf("archived sessions = %d, want only the one checked before the work appeared", archived)
	}
	first.repo(t)
}

// trash deletes the world's archived session, from the trash screen's delete or
// by emptying the trash.
var trashDeletes = map[string]func(t *testing.T, w autoArchiveWorld){
	"delete one": func(t *testing.T, w autoArchiveWorld) {
		if err := w.removeSession(false); err != nil {
			t.Fatalf("RemoveSession: %v", err)
		}
	},
	"empty the trash": func(t *testing.T, w autoArchiveWorld) {
		resp, err := w.server.EmptyTrash(context.Background(), connect.NewRequest(&pb.EmptyTrashRequest{}))
		if err != nil || resp.Msg.GetDeletedCount() != 1 {
			t.Fatalf("EmptyTrash = %v, %v", resp, err)
		}
	},
}

// archiveWithCommit commits in the session's worktree and archives it, which
// keeps the branch.
func archiveWithCommit(t *testing.T, w autoArchiveWorld) {
	t.Helper()
	writeAutoArchiveFile(t, w.worktree, "work.txt", "only here\n")
	w.git(t, "add", "work.txt")
	w.git(t, "commit", "-m", "work")
	if _, err := w.requestArchive(false, false); err != nil {
		t.Fatalf("archive: %v", err)
	}
}

func TestDeletingFromTheTrashKeepsABranchHoldingCommitsFoundNowhereElse_Sessions_AC309113(t *testing.T) {
	for name, remove := range trashDeletes {
		t.Run(name, func(t *testing.T) {
			w := newAutoArchiveWorld(t)
			repoPath := w.repo(t).LocalPath
			archiveWithCommit(t, w)
			tip := runGitIn(t, repoPath, "rev-parse", "refs/heads/work")

			remove(t, w)

			if _, err := w.sessions.Get(context.Background(), w.id); err == nil {
				t.Fatal("session row still there")
			}
			if !hasWorkBranch(repoPath) || runGitIn(t, repoPath, "rev-parse", "refs/heads/work") != tip {
				t.Fatal("the only copy of the commit was deleted")
			}
		})
	}
}

// A squash merge that deletes the branch leaves the commits on no remote ref;
// the pull request's head is what says they are published.
func TestDeletingFromTheTrashDeletesASquashMergedBranch_Sessions_AC309113(t *testing.T) {
	for name, remove := range trashDeletes {
		t.Run(name, func(t *testing.T) {
			w := newAutoArchiveWorld(t)
			repoPath := w.repo(t).LocalPath
			archiveWithCommit(t, w)
			runGitIn(t, repoPath, "push", "origin", "work")
			runGitIn(t, repoPath, "push", "origin", "--delete", "work")
			runGitIn(t, repoPath, "fetch", "--prune", "origin")
			number := 7
			prNumber := &number
			if _, err := w.sessions.Update(context.Background(), w.id, db.UpdateSessionParams{PRNumber: &prNumber}); err != nil {
				t.Fatalf("set PR: %v", err)
			}
			w.server.provider = &headProvider{head: runGitIn(t, repoPath, "rev-parse", "refs/heads/work")}

			remove(t, w)

			if hasWorkBranch(repoPath) {
				t.Fatal("a squash-merged branch was kept")
			}
		})
	}
}

func TestRemovingASessionKeepsABranchHoldingCommitsFoundNowhereElse_Sessions_AC309113(t *testing.T) {
	w := newAutoArchiveWorld(t)
	repoPath := w.repo(t).LocalPath
	w.git(t, "commit", "--allow-empty", "-m", "only the branch has this")

	// The branch stays, so nothing is lost and nothing is asked.
	if err := w.removeSession(false); err != nil {
		t.Fatalf("RemoveSession: %v", err)
	}
	expectGone(t, w)
	if !hasWorkBranch(repoPath) {
		t.Fatal("the only copy of the commit was deleted")
	}
}
