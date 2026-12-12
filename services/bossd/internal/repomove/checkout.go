// Package repomove re-points a registered repository at a checkout that was
// moved to a new local path: it checks the new path is the same repository's
// main checkout and repairs the links its linked worktrees hold to it.
package repomove

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/recurser/bossalib/kit/vcs"

	"github.com/recurser/bossd/internal/domain"
)

var (
	// ErrNotCheckout means the path is not inside a git working tree.
	ErrNotCheckout = errors.New("not a git checkout")
	// ErrNotTopLevel means the path is inside a checkout but is not its top level.
	ErrNotTopLevel = errors.New("not the top level of its git checkout")
	// ErrLinkedWorktree means the path is a linked worktree, not a main checkout.
	ErrLinkedWorktree = errors.New("a linked worktree, not a main checkout")
)

// Checkout is what a move needs to know about the checkout at the new path.
type Checkout struct {
	// CommonDir is the absolute git directory every worktree of the checkout
	// shares. When it is the checkout's own .git it is named through the path
	// as given, so repaired links name the new path rather than its real path.
	CommonDir string
	// OriginURL is the origin remote's URL as configured; "" when there is none.
	OriginURL string
}

// Inspect reads path's checkout. It fails with ErrNotCheckout, ErrNotTopLevel
// or ErrLinkedWorktree when path is not the top level of a main checkout.
func Inspect(ctx context.Context, path string) (Checkout, error) {
	out, err := git(ctx, path, "rev-parse", "--path-format=absolute", "--show-toplevel", "--git-common-dir", "--absolute-git-dir")
	if err != nil {
		return Checkout{}, fmt.Errorf("%w: %v", ErrNotCheckout, err)
	}
	lines := strings.Split(out, "\n")
	if len(lines) != 3 {
		return Checkout{}, fmt.Errorf("%w: unexpected git rev-parse output %q", ErrNotCheckout, out)
	}
	topLevel, commonDir, gitDir := lines[0], filepath.Clean(lines[1]), filepath.Clean(lines[2])
	if realPath(topLevel) != realPath(path) {
		return Checkout{}, fmt.Errorf("%w (its top level is %s)", ErrNotTopLevel, topLevel)
	}
	if gitDir != commonDir {
		return Checkout{}, fmt.Errorf("%w (its main checkout's git directory is %s)", ErrLinkedWorktree, commonDir)
	}
	if own := filepath.Join(path, ".git"); realPath(own) == realPath(commonDir) {
		commonDir = own
	}
	origin, err := git(ctx, path, "remote", "get-url", "origin")
	if err != nil {
		origin = ""
	}
	return Checkout{CommonDir: commonDir, OriginURL: origin}, nil
}

// SameOrigin reports whether a checkout's origin remote names the repository
// whose stored origin is stored. Hosted origins compare by their canonical
// form, so an SSH and an HTTPS remote for one repository match; anything else
// compares exactly once credentials are stripped. A repository stored without
// an origin matches only a checkout without one.
func SameOrigin(stored, remote string) bool {
	stored = domain.CloneURLWithoutCredentials(strings.TrimSpace(stored))
	remote = domain.CloneURLWithoutCredentials(strings.TrimSpace(remote))
	if stored == "" || remote == "" {
		return stored == remote
	}
	if a, b := vcs.NormalizeRepoURL(stored), vcs.NormalizeRepoURL(remote); a != "" && b != "" {
		return a == b
	}
	return stored == remote
}

func git(ctx context.Context, dir string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, "git", append([]string{"-C", dir}, args...)...)
	cmd.WaitDelay = time.Second
	out, err := cmd.Output()
	if err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) && len(exitErr.Stderr) > 0 {
			return "", fmt.Errorf("git %s: %s", args[0], strings.TrimSpace(string(exitErr.Stderr)))
		}
		return "", fmt.Errorf("git %s: %w", args[0], err)
	}
	return strings.TrimSpace(string(out)), nil
}

func realPath(path string) string {
	if resolved, err := filepath.EvalSymlinks(path); err == nil {
		return resolved
	}
	return filepath.Clean(path)
}
