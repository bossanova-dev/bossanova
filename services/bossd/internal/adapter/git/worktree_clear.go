package git

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// ErrWorktreeHoldsWork refuses to clear a directory that holds work which
// exists nowhere else.
var ErrWorktreeHoldsWork = errors.New("the worktree path holds work that exists nowhere else; move or delete it first")

// mayClear is the question to ask before clearing for this create. Force asks
// nothing: the caller asked for the clobber.
func (o CreateOpts) mayClear() func(context.Context, string) error {
	if o.Force {
		return nil
	}
	return o.MayClear
}

// setAsideMark names a directory moved out of a create's way. git forbids `~`
// in a ref, so no branch can be given such a path.
const setAsideMark = "~leftover"

// IsSetAside reports whether name is that of a directory a create moved out of
// its way. Nothing removes one unasked.
func IsSetAside(name string) bool { return strings.Contains(name, setAsideMark) }

// clearForCreate clears a leftover directory at the path a create is about to
// use, unless mayClear refuses. An absent or empty directory, and one holding
// only the agent settings bossd writes, has nothing to ask about. A directory
// git has no worktree at cannot be asked about, and refusing it would fail
// every later create, so it is moved aside whole.
func (m *Manager) clearForCreate(
	ctx context.Context, repoPath, repoBase, wtPath string,
	mayClear func(context.Context, string) error,
) error {
	if err := ensureWithin(repoBase, wtPath); err != nil {
		return err
	}
	if mayClear != nil && holdsAnything(wtPath) {
		if unknownToGit(ctx, repoPath, wtPath) {
			if err := m.setAside(repoBase, wtPath); err != nil {
				return fmt.Errorf("clear %s: %w: move it aside: %w", wtPath, ErrWorktreeHoldsWork, err)
			}
		} else if err := mayClear(ctx, wtPath); err != nil {
			return fmt.Errorf("clear %s: %w", wtPath, err)
		}
	}
	return m.clearStaleWorktree(ctx, repoPath, repoBase, wtPath)
}

// freeWorktreePath is where a worktree for branch goes: the directory named
// after it, or one like it when another session works in that. A session that
// split its work into a second branch stays in the first one's directory, and
// clearing that would take it from under its agent.
func freeWorktreePath(repoBase, branch string, isTaken func(path string) bool) string {
	named := filepath.Join(repoBase, branch)
	path := named
	for n := 2; isTaken != nil && n < 100 && isTaken(path); n++ {
		path = fmt.Sprintf("%s-%d", named, n)
	}
	return path
}

// holdsAnything reports whether path is there with something in it that bossd
// did not write. A path that cannot be read counts.
func holdsAnything(path string) bool {
	entries, err := os.ReadDir(path)
	if errors.Is(err, os.ErrNotExist) {
		return false
	}
	return err != nil || len(entries) > 0 && !IsWorktreeResidue(path)
}

// unknownToGit reports whether git has no worktree at path: it has no .git
// entry, or a .git file naming a git directory that is gone, and no worktree of
// the repository lies inside it. Anything that cannot be read says false.
func unknownToGit(ctx context.Context, repoPath, path string) bool {
	if !hasNoGitDir(path) {
		return false
	}
	// A directory above live worktrees (a branch namespace) must not move.
	registered, err := ListWorktreePaths(ctx, repoPath)
	return err == nil && !slices.ContainsFunc(registered, func(worktree string) bool {
		return WorktreeWithin(path, worktree)
	})
}

func hasNoGitDir(path string) bool {
	link := filepath.Join(path, ".git")
	info, err := os.Lstat(link)
	if errors.Is(err, fs.ErrNotExist) {
		return true
	}
	if err != nil || !info.Mode().IsRegular() {
		return false
	}
	data, err := os.ReadFile(link) // #nosec G304 -- the .git file of a directory under bossd's worktree base
	if err != nil {
		return false
	}
	gitDir, ok := strings.CutPrefix(strings.TrimRight(string(data), "\r\n"), "gitdir: ")
	if !ok {
		return false
	}
	if !filepath.IsAbs(gitDir) {
		gitDir = filepath.Join(path, gitDir)
	}
	_, err = os.Stat(gitDir)
	return errors.Is(err, fs.ErrNotExist)
}

// setAside renames the directory at wtPath to a free name beside it, inside
// repoBase. Nothing in it is deleted.
func (m *Manager) setAside(repoBase, wtPath string) error {
	for n := 1; n <= 100; n++ {
		to := wtPath + setAsideMark
		if n > 1 {
			to = fmt.Sprintf("%s-%d", to, n)
		}
		if _, err := os.Lstat(to); err == nil {
			continue
		} else if !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		if err := ensureWithin(repoBase, to); err != nil {
			return err
		}
		if err := os.Rename(wtPath, to); err != nil {
			return err
		}
		m.logger.Warn().Str("path", wtPath).Str("moved_to", to).
			Msg("moved a directory git has no worktree at out of the way; nothing in it was deleted")
		return nil
	}
	return errors.New("no free name beside it")
}

// clearStaleWorktree removes a leftover worktree at wtPath so a fresh
// `git worktree add` can succeed. A directory can be left behind when a prior
// session was orphaned (daemon crash/restart, or a duplicate daemon stealing
// the socket) — `git worktree prune` alone does not remove an on-disk
// directory, so every subsequent attempt would fail with
// "fatal: '<path>' already exists" and wedge the branch forever (the dependabot
// repair-session loop). This is a no-op when nothing is on disk.
//
// It removes whatever is at wtPath, so nothing there may be worth keeping:
//
//   - Create and CreateFromExistingBranch call it through clearForCreate, which
//     asks MayClear about a directory this create did not make (BOS-3091).
//     Create with Force skips the question, by request.
//   - PurgeWorktree callers supply the directory recorded at its creation, and
//     check it first when anything besides bossd may have written there.
//
// All steps are best-effort, with one exception: wtPath must lie strictly
// inside repoBase (<worktree base>/<repo>), checked by ensureWithin before
// anything is removed. A violation deletes nothing and is returned — it is the
// only non-nil result.
func (m *Manager) clearStaleWorktree(ctx context.Context, repoPath, repoBase, wtPath string) error {
	if err := ensureWithin(repoBase, wtPath); err != nil {
		m.logger.Error().Err(err).Str("path", wtPath).Str("base", repoBase).
			Msg("refusing to clear a worktree path outside the repo's worktree base")
		return err
	}

	// Capture the Bazel output base BEFORE the worktree dir (and its in-worktree
	// `bazel-out` symlink) is removed, then reap it AFTER. Typically a no-op here:
	// PurgeWorktree (which delegates to this) runs after a FAILED session start,
	// where the worktree was usually never built, so the symlink is absent.
	base := m.bazelOutputBaseForWorktree(wtPath)

	if _, err := os.Stat(wtPath); err == nil {
		m.logger.Warn().
			Str("path", wtPath).
			Msg("clearing stale worktree directory before create")
	} else if os.IsNotExist(err) {
		m.logger.Debug().
			Str("path", wtPath).
			Msg("pruning stale worktree registration before create")
	} else {
		m.logger.Debug().
			Err(err).
			Str("path", wtPath).
			Msg("stat stale worktree path before create")
	}

	// Drop any git registration for the path (handles a registered worktree),
	// then prune dangling refs, then remove whatever directory remains
	// (handles a directory left with no registration). Prune must run even
	// when the directory is already missing, because Git still treats a stale
	// registration as a branch checkout until $GIT_DIR/worktrees is pruned.
	if _, err := runGit(ctx, repoPath, "worktree", "remove", "--force", wtPath); err != nil {
		m.logger.Debug().Err(err).Msg("worktree remove (best effort)")
	}
	if _, err := runGit(ctx, repoPath, "worktree", "prune"); err != nil {
		m.logger.Debug().Err(err).Msg("worktree prune (best effort)")
	}
	if err := m.removeAll(wtPath); err != nil {
		m.logger.Warn().Err(err).Str("path", wtPath).Msg("remove stale worktree dir (best effort)")
		// Do not tear down this worktree's Bazel server/output base while its
		// directory remains usable. A later cleanup attempt can reap it after
		// successful removal.
		return nil
	}
	m.reapBazelOutputBase(base)
	return nil
}
