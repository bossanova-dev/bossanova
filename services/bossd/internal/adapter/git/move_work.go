package git

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/recurser/bossalib/models"
	"github.com/recurser/bossd/internal/domain"
)

const (
	// movedRefPrefix keeps, per session, the work as it was when it left this
	// computer, so nothing is lost if the other one never gives it back.
	movedRefPrefix = "refs/bossanova/moved/"
	// arrivedRefPrefix holds what came in until the branch and worktree exist.
	arrivedRefPrefix = "refs/bossanova/arrived/"
	// maxMovedBytes bounds the files that go along although git ignores them.
	maxMovedBytes = 200 << 20

	nestedRepository = "a folder in it is a git repository of its own"
)

// PackWork writes q's work to the file at bundle, for UnpackWork in another
// clone of the repository. It changes neither the worktree nor its index, and
// keeps the work under a ref named after session.
func (m *Manager) PackWork(ctx context.Context, q domain.UnsavedWorkQuery, session, bundle string) (domain.PackedWork, error) {
	if err := m.verifyCurrentBranch(ctx, q.WorktreePath, q.Branch); err != nil {
		return domain.PackedWork{}, fmt.Errorf("verify branch before a move: %w", err)
	}
	state, err := unsafeState(ctx, q.WorktreePath)
	if err != nil {
		return domain.PackedWork{}, err
	}
	if reason := cannotMove(state); reason != "" {
		return domain.PackedWork{}, &domain.CannotMoveError{Reason: reason}
	}
	head, err := runGit(ctx, q.WorktreePath, "rev-parse", "HEAD")
	if err != nil {
		return domain.PackedWork{}, fmt.Errorf("read the branch: %w", err)
	}
	work := domain.PackedWork{Head: head}
	if work.Uncommitted, err = m.commitUncommitted(ctx, q, head); err != nil {
		return domain.PackedWork{}, err
	}
	starts, err := m.StackStarts(ctx, q.WorktreePath)
	if err != nil {
		return domain.PackedWork{}, err
	}
	work.StackStart = starts[q.Branch]

	ref := movedRefPrefix + session
	if _, err := runGit(ctx, q.WorktreePath, "update-ref", ref, work.Tip()); err != nil {
		return domain.PackedWork{}, fmt.Errorf("keep a copy of the work: %w", err)
	}
	known := "refs/remotes/origin/" + q.DefaultBranch
	count, err := runGit(ctx, q.WorktreePath, "rev-list", "--count", ref, "--not", known)
	if err != nil {
		return domain.PackedWork{}, fmt.Errorf("compare with origin/%s: %w", q.DefaultBranch, err)
	}
	if count == "0" {
		return work, nil
	}
	if _, err := runGit(ctx, q.WorktreePath, "bundle", "create", "--quiet", bundle, ref, "--not", known); err != nil {
		return domain.PackedWork{}, fmt.Errorf("write the commits: %w", err)
	}
	work.HasBundle = true
	return work, nil
}

func cannotMove(state domain.UnsavedWork) string {
	switch {
	case state.Kind == domain.UnsavedNone:
		return ""
	case state.Path == "submodule":
		return "it uses git submodules, which can't be moved yet"
	case state.Path == "locked":
		return "its worktree is locked"
	case state.Kind == domain.UnsavedState:
		return "a rebase, merge or bisect is under way in it"
	default:
		return "git was told to ignore changes to a file in it"
	}
}

// commitUncommitted commits what the worktree has over head through an index
// of its own, and returns "" when that is nothing.
func (m *Manager) commitUncommitted(ctx context.Context, q domain.UnsavedWorkQuery, head string) (string, error) {
	kept, err := ignoredWork(ctx, q)
	if err != nil {
		return "", err
	}
	dir, err := os.MkdirTemp("", "bossd-move-")
	if err != nil {
		return "", fmt.Errorf("make a scratch index: %w", err)
	}
	defer func() { _ = os.RemoveAll(dir) }()
	index := filepath.Join(dir, "index")
	real, err := runGit(ctx, q.WorktreePath, "rev-parse", "--path-format=absolute", "--git-path", "index")
	if err != nil {
		return "", fmt.Errorf("find the index: %w", err)
	}
	// Starting from the real one saves git reading every unchanged file.
	if held, err := os.ReadFile(real); err == nil { // #nosec G304 -- git named this path itself
		if err := os.WriteFile(index, held, 0o600); err != nil {
			return "", fmt.Errorf("copy the index: %w", err)
		}
	} else if !errors.Is(err, fs.ErrNotExist) {
		return "", fmt.Errorf("read the index: %w", err)
	}
	run := func(stdin string, args ...string) (string, error) {
		return gitWithIndex(ctx, q.WorktreePath, index, stdin, args...)
	}
	if _, err := run("", "add", "--all"); err != nil {
		return "", fmt.Errorf("collect uncommitted files: %w", err)
	}
	if len(kept) > 0 {
		// Names go in by stdin: there can be more than an argument list holds.
		if _, err := run(strings.Join(kept, "\x00"), "--literal-pathspecs", "add", "--force", "--pathspec-from-file=-", "--pathspec-file-nul"); err != nil {
			return "", fmt.Errorf("collect files git ignores: %w", err)
		}
	}
	tree, err := run("", "write-tree")
	if err != nil {
		return "", fmt.Errorf("write uncommitted files: %w", err)
	}
	changed, err := runGit(ctx, q.WorktreePath, "diff-tree", "-r", "--no-renames", head, tree)
	if err != nil {
		return "", fmt.Errorf("compare uncommitted files: %w", err)
	}
	if changed == "" {
		return "", nil
	}
	for line := range strings.Lines(changed) {
		// ":<old mode> <new mode> …\t<path>"; git keeps only the name of a commit
		// for a repository inside the worktree.
		if fields := strings.Fields(line); len(fields) > 1 && fields[1] == "160000" {
			return "", &domain.CannotMoveError{Reason: nestedRepository}
		}
	}
	commit, err := run("", "commit-tree", tree, "-p", head, "-m", "Uncommitted changes")
	if err != nil {
		return "", fmt.Errorf("commit uncommitted files: %w", err)
	}
	return commit, nil
}

// ignoredWork lists the files git ignores that removing the worktree would lose.
func ignoredWork(ctx context.Context, q domain.UnsavedWorkQuery) ([]string, error) {
	entries, err := worktreeStatus(ctx, q.WorktreePath)
	if err != nil {
		return nil, err
	}
	removal := newRemoval(ctx, q)
	var files []string
	var total int64
	for _, entry := range entries {
		if entry.code != "!!" {
			continue
		}
		err := removal.eachLost(entry.path, true, func(file string, d fs.DirEntry) error {
			if d.IsDir() {
				return &domain.CannotMoveError{Reason: nestedRepository}
			}
			// git cannot hold a socket or a pipe, and neither is work.
			if d.Type()&^fs.ModeSymlink != 0 {
				return nil
			}
			info, err := d.Info()
			if err != nil {
				return err
			}
			if total += info.Size(); total > maxMovedBytes {
				return &domain.CannotMoveError{Reason: fmt.Sprintf("it holds more than %d MB of files git ignores", maxMovedBytes>>20)}
			}
			files = append(files, file)
			return nil
		})
		if err != nil {
			return nil, err
		}
	}
	return files, nil
}

// gitWithIndex runs git on the worktree with an index file of its own. The
// commit it may write is bossd's, so it needs no configured name.
func gitWithIndex(parent context.Context, dir, index, stdin string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(parent, GitCommandTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_INDEX_FILE="+index,
		"GIT_AUTHOR_NAME=Bossanova", "GIT_AUTHOR_EMAIL=noreply@bossanova.dev",
		"GIT_COMMITTER_NAME=Bossanova", "GIT_COMMITTER_EMAIL=noreply@bossanova.dev",
		// One date, so that packing the same files again gives the same commit.
		"GIT_AUTHOR_DATE=2000-01-01T00:00:00Z", "GIT_COMMITTER_DATE=2000-01-01T00:00:00Z")
	cmd.Stdin = strings.NewReader(stdin)
	cmd.WaitDelay = gitWaitDelay
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("git %s: %w: %s", args[0], err, strings.TrimSpace(stderr.String()))
	}
	return strings.TrimSpace(stdout.String()), nil
}

// UnpackWork puts packed work into the clone at repoPath: its commits, and
// branch at its tip. defaultBranch is origin's. It refuses a local branch that
// holds other work, or that a worktree has checked out. The worktree itself,
// with the uncommitted files, is Resurrect's.
func (m *Manager) UnpackWork(ctx context.Context, repoPath, defaultBranch, branch, session, bundle string, work domain.PackedWork) error {
	release, err := m.acquireCloneGate(ctx, repoPath, "unpack a moved session")
	if err != nil {
		return err
	}
	defer release()
	if err := m.FetchBase(ctx, repoPath, defaultBranch); err != nil {
		return err
	}
	// Asked before the ref below is written again.
	isOwn := isLeftBy(ctx, repoPath, branch, session)
	ref := arrivedRefPrefix + session
	if work.HasBundle {
		if _, err := runGit(ctx, repoPath, "fetch", "--quiet", "--no-write-fetch-head", bundle, "+"+movedRefPrefix+session+":"+ref); err != nil {
			return fmt.Errorf("read the commits: %w", err)
		}
	} else if _, err := runGit(ctx, repoPath, "update-ref", ref, work.Tip()); err != nil {
		return fmt.Errorf("find the commits: %w", err)
	}
	if got, err := runGit(ctx, repoPath, "rev-parse", ref); err != nil || got != work.Tip() {
		return fmt.Errorf("the commits that arrived end at %q, not %s", got, work.Tip())
	}
	if branchExists(ctx, repoPath, branch) {
		if onTop, err := m.IsAncestor(ctx, repoPath, "refs/heads/"+branch, work.Head); err != nil {
			return err
		} else if !onTop && !isOwn {
			return &domain.CannotMoveError{Reason: "the other computer already has a branch of this name with different commits"}
		}
	}
	// Refuses a branch that is checked out in a worktree.
	if _, err := runGit(ctx, repoPath, "branch", "--force", "--no-track", branch, work.Head); err != nil {
		return fmt.Errorf("set %s: %w", branch, err)
	}
	if err := setSelfTracking(ctx, repoPath, branch); err != nil {
		return err
	}
	if work.StackStart != "" {
		if _, err := runGit(ctx, repoPath, "update-ref", stackRefPrefix+branch, work.StackStart); err != nil {
			return fmt.Errorf("record stack start of %s: %w", branch, err)
		}
	}
	// So that origin/<branch> says what is pushed. It may not be there.
	if err := m.FetchBase(ctx, repoPath, branch); err != nil {
		m.logger.Debug().Err(err).Str("branch", branch).Msg("moved branch is not on origin")
	}
	return nil
}

// isLeftBy reports whether branch is as the session left it here, when it went
// to the other computer or did not get to stay.
func isLeftBy(ctx context.Context, repoPath, branch, session string) bool {
	tip, err := runGit(ctx, repoPath, "rev-parse", "--verify", "--quiet", "refs/heads/"+branch)
	if err != nil {
		return false
	}
	for _, prefix := range []string{movedRefPrefix, arrivedRefPrefix} {
		// The kept ref is the branch's tip, or the uncommitted files on top of it.
		left, err := runGit(ctx, repoPath, "rev-list", "--max-count=2", prefix+session)
		if err == nil && strings.Contains(left, tip) {
			return true
		}
	}
	return false
}

// RefreshMoved brings the worktree that OpenMoved made, and nobody has worked
// in, from one state of the session to a newer one. What the setup script made
// stays, so this is quick.
func (m *Manager) RefreshMoved(ctx context.Context, repo *models.Repo, path, branch, session, bundle string, from, to domain.PackedWork) error {
	if err := m.verifyCurrentBranch(ctx, path, branch); err != nil {
		return err
	}
	release, err := m.acquireCloneGate(ctx, repo.LocalPath, "refresh a moved session")
	if err != nil {
		return err
	}
	defer release()
	// The ref that says what the session left here changes last, with the branch.
	next := arrivedRefPrefix + session + "-next"
	if to.HasBundle {
		read := []string{"fetch", "--quiet", "--no-write-fetch-head", bundle, "+" + movedRefPrefix + session + ":" + next}
		if _, err := runGit(ctx, repo.LocalPath, read...); err != nil {
			// It may build on newer commits of the default branch.
			if err := m.FetchBase(ctx, repo.LocalPath, repo.DefaultBaseBranch); err != nil {
				return err
			}
			if _, err := runGit(ctx, repo.LocalPath, read...); err != nil {
				return fmt.Errorf("read the commits: %w", err)
			}
		}
	}
	steps := [][]string{
		// The index first holds what was unpacked before, so that a file which is
		// not in the session any more goes.
		{"read-tree", "--reset", from.Tip()},
		{"read-tree", "--reset", "-u", to.Tip()},
		{"update-ref", "refs/heads/" + branch, to.Head},
		{"reset", "--quiet"},
		{"update-ref", arrivedRefPrefix + session, to.Tip()},
		{"update-ref", "-d", next},
	}
	if to.StackStart != "" {
		steps = append(steps, []string{"update-ref", stackRefPrefix + branch, to.StackStart})
	}
	for _, step := range steps {
		if _, err := runGit(ctx, path, step...); err != nil {
			return fmt.Errorf("refresh the worktree: %w", err)
		}
	}
	return nil
}

// MovedWorktreePath is a free place for the worktree of a session that comes
// from another computer.
func (m *Manager) MovedWorktreePath(repo *models.Repo, branch string) (string, error) {
	repoBase := worktreeRepoBase(repo.WorktreeBaseDir, repo.DisplayName)
	path := freeWorktreePath(repoBase, branch, func(path string) bool {
		_, err := os.Lstat(path)
		return !errors.Is(err, fs.ErrNotExist)
	})
	return path, ensureWithin(repoBase, path)
}

// OpenMoved makes the worktree of a branch that UnpackWork brought here.
// setupErr is the setup script's, which does not stop a session.
func (m *Manager) OpenMoved(ctx context.Context, repo *models.Repo, path, branch, uncommitted string) (setupErr, err error) {
	made, err := m.Resurrect(ctx, ResurrectOpts{
		RepoPath: repo.LocalPath, WorktreePath: path, BranchName: branch, Uncommitted: uncommitted,
		SetupScript: repo.SetupScript, ShouldCopyEnvFiles: repo.ShouldCopyEnvFiles,
	})
	if err != nil {
		return nil, err
	}
	return made.SetupErr, nil
}

// restoreUncommitted puts the files of commit, which is on top of the
// worktree's HEAD, into the worktree as uncommitted changes.
func restoreUncommitted(ctx context.Context, worktreePath, commit string) error {
	if _, err := runGit(ctx, worktreePath, "read-tree", "-m", "-u", "HEAD", commit); err != nil {
		return fmt.Errorf("restore uncommitted files: %w", err)
	}
	if _, err := runGit(ctx, worktreePath, "reset", "--quiet"); err != nil {
		return fmt.Errorf("restore uncommitted files: %w", err)
	}
	return nil
}
