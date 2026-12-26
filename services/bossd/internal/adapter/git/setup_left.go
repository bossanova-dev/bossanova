package git

// The untracked and ignored files a setup script leaves behind (BOS-3091). A
// generated .env or a copied config is nobody's work until somebody edits it,
// so the setup record keeps a digest of each.

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/recurser/bossd/internal/domain"
)

// Bounds on what one setup run records, so a large tree does not make setup
// slow. A file beyond them is left out and counts as work.
const (
	maxSetupLeftFiles = 5000
	maxSetupLeftBytes = 256 << 20
	maxSetupLeftTime  = 5 * time.Second
)

// linkDigestPrefix marks a recorded symlink, whose digest is its target.
const linkDigestPrefix = "link:"

// presentFiles is what a worktree holds beyond its checkout.
type presentFiles struct {
	// changed are the tracked paths with a change.
	changed []string
	// left are the untracked and ignored files that removal would destroy and
	// no rule recreates.
	left []string
	// isPartial means left stopped at its bound.
	isPartial bool
}

// listPresent reads the worktree. It lists at most limit files in left, and
// errs when ctx ends first.
func listPresent(ctx context.Context, worktreePath string, limit int) (presentFiles, error) {
	var present presentFiles
	entries, err := worktreeStatus(ctx, worktreePath)
	if err != nil {
		return present, err
	}
	removal := newRemoval(ctx, domain.UnsavedWorkQuery{WorktreePath: worktreePath})
	for _, entry := range entries {
		if entry.code != "??" && entry.code != "!!" {
			present.changed = append(present.changed, entry.path)
		} else if !present.isPartial {
			if err := removal.collectLeft(ctx, entry, limit, &present); err != nil {
				return present, err
			}
		}
	}
	return present, nil
}

// collectLeft adds to present the files of one untracked or ignored entry that
// removal would destroy and no rule recreates.
func (r *removal) collectLeft(ctx context.Context, entry statusEntry, limit int, present *presentFiles) error {
	ignored := entry.code == "!!"
	if ok, err := r.mayDelete(entry.path, ignored); ok || err != nil {
		return err
	}
	root := filepath.Join(r.q.WorktreePath, strings.TrimSuffix(entry.path, "/"))
	return filepath.WalkDir(root, func(file string, d fs.DirEntry, err error) error {
		if err = errors.Join(err, ctx.Err()); err != nil {
			return err
		}
		// A nested repository has history no digest covers, so it stays work.
		if d.Name() == ".git" {
			if d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		rel, err := filepath.Rel(r.q.WorktreePath, file)
		if err != nil {
			return err
		}
		slashed := filepath.ToSlash(rel)
		if d.IsDir() {
			return r.skipDeletable(slashed, ignored)
		}
		if ok, err := r.mayDelete(slashed, ignored); ok || err != nil {
			return err
		}
		if len(present.left) >= limit {
			present.isPartial = true
			return fs.SkipAll
		}
		present.left = append(present.left, slashed)
		return nil
	})
}

// leftDigest identifies what is at file, and how many bytes reading it took: a
// link's target, or a regular file's content. Nothing else can be recorded.
func leftDigest(file string) (digest string, size int64, ok bool) {
	info, err := os.Lstat(file)
	if err != nil {
		return "", 0, false
	}
	if info.Mode()&fs.ModeSymlink != 0 {
		target, err := os.Readlink(file)
		return linkDigestPrefix + target, 0, err == nil
	}
	if !info.Mode().IsRegular() {
		return "", 0, false
	}
	digest, ok = contentDigest(file)
	return digest, info.Size(), ok
}

// digestLeft digests the files among paths that may be claimed for setup,
// within the byte bound and until ctx ends. missed counts those it left out.
func digestLeft(
	ctx context.Context, worktreePath string, paths []string, claim func(string) bool,
) (digests map[string]string, missed int) {
	digests = map[string]string{}
	budget := int64(maxSetupLeftBytes)
	for _, path := range paths {
		if !claim(path) {
			continue
		}
		file := filepath.Join(worktreePath, path)
		info, err := os.Lstat(file)
		if ctx.Err() != nil || err != nil || info.Mode().IsRegular() && info.Size() > budget {
			missed++
			continue
		}
		digest, size, ok := leftDigest(file)
		if !ok {
			missed++
			continue
		}
		budget -= size
		digests[path] = digest
	}
	return digests, missed
}

// untouchedSetupFiles are the recorded paths, tracked or not, that still hold
// what an earlier setup run left.
func untouchedSetupFiles(worktreePath string) map[string]bool {
	untouched := map[string]bool{}
	for _, path := range SetupResidue(worktreePath) {
		untouched[path] = true
	}
	for path, recorded := range readSetupRecord(worktreePath).Untracked {
		if digest, _, ok := leftDigest(filepath.Join(worktreePath, path)); ok && digest == recorded {
			untouched[path] = true
		}
	}
	return untouched
}

// claimAfterRerun is asked before setup runs on a worktree again, and says
// which paths the new record may claim for it: one that was not there, or one
// that still held what an earlier run left. Anything else is earlier work. When
// the worktree cannot be listed in full, only the second kind is claimed.
func claimAfterRerun(ctx context.Context, worktreePath string) func(string) bool {
	untouched := untouchedSetupFiles(worktreePath)
	ctx, cancel := context.WithTimeout(ctx, maxSetupLeftTime)
	defer cancel()
	present, err := listPresent(ctx, worktreePath, maxSetupLeftFiles)
	there := map[string]bool{}
	for _, path := range append(present.changed, present.left...) {
		there[path] = true
	}
	isListed := err == nil && !present.isPartial
	return func(path string) bool {
		return untouched[path] || isListed && !there[path]
	}
}

// claimAll is the claim of a setup run on a worktree made for it.
func claimAll(string) bool { return true }
