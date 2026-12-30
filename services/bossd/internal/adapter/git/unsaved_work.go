package git

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/recurser/bossd/internal/domain"
)

// programHeaders are the first bytes of a compiled program: ELF, and Mach-O in
// both byte orders, thin or universal.
var programHeaders = []string{
	"\x7fELF",
	"\xfe\xed\xfa\xce", "\xfe\xed\xfa\xcf", "\xce\xfa\xed\xfe", "\xcf\xfa\xed\xfe",
	"\xca\xfe\xba\xbe", "\xca\xfe\xba\xbf",
}

// maxComparedFiles bounds how many files of one untracked or ignored directory
// are compared with the main checkout before the directory counts as work.
const maxComparedFiles = 200

// FindUnsavedWork reports what removing the worktree would lose. Removal is
// `git worktree remove --force`, which destroys untracked and ignored files.
// Untracked files can be work; ignored ones never hold a removal. A missing
// worktree has nothing to lose. An error means the answer is unknown, and the
// caller must treat the worktree as holding work; a directory that is not a
// worktree root is one.
func FindUnsavedWork(ctx context.Context, q domain.UnsavedWorkQuery) (domain.UnsavedWork, error) {
	if _, err := os.Lstat(q.WorktreePath); errors.Is(err, fs.ErrNotExist) {
		return domain.UnsavedWork{}, nil
	} else if err != nil {
		return domain.UnsavedWork{}, fmt.Errorf("stat worktree: %w", err)
	}
	// An unattended caller must not hang on a wedged repository.
	ctx, cancel := context.WithTimeout(ctx, GitCommandTimeout)
	defer cancel()
	if work, err := unsafeState(ctx, q.WorktreePath); err != nil || work.Kind != domain.UnsavedNone {
		return work, err
	}
	if work, err := unsavedFiles(ctx, q); err != nil || work.Kind != domain.UnsavedNone {
		return work, err
	}
	return unpushedCommits(ctx, q)
}

// requireWorktreeRoot fails unless path is the top of a git worktree. In a plain
// directory inside another repository git answers about that repository, and
// one of its ignored folders reads as clean whatever it holds.
func requireWorktreeRoot(ctx context.Context, path string) error {
	out, err := preparedGitOutput(ctx, path, "rev-parse", "--show-toplevel")
	if err != nil {
		return err
	}
	top, err := os.Stat(strings.TrimSuffix(string(out), "\n"))
	if err != nil {
		return fmt.Errorf("stat worktree root: %w", err)
	}
	// Compared as files, not names: git resolves symlinks and letter case.
	if here, err := os.Stat(path); err != nil {
		return fmt.Errorf("stat worktree: %w", err)
	} else if !os.SameFile(top, here) {
		return fmt.Errorf("%s is not the root of a git worktree", path)
	}
	return nil
}

func unsafeState(ctx context.Context, path string) (domain.UnsavedWork, error) {
	if err := requireWorktreeRoot(ctx, path); err != nil {
		return domain.UnsavedWork{}, err
	}
	out, err := preparedGitOutput(ctx, path, "rev-parse", "--absolute-git-dir")
	if err != nil {
		return domain.UnsavedWork{}, err
	}
	gitDir := strings.TrimSpace(string(out))
	for _, name := range []string{"locked", "rebase-merge", "rebase-apply", "MERGE_HEAD", "CHERRY_PICK_HEAD", "BISECT_LOG"} {
		if _, err := os.Lstat(filepath.Join(gitDir, name)); err == nil {
			return domain.UnsavedWork{Kind: domain.UnsavedState, Path: name}, nil
		} else if !errors.Is(err, fs.ErrNotExist) {
			return domain.UnsavedWork{}, fmt.Errorf("stat %s: %w", name, err)
		}
	}
	// A submodule of a linked worktree keeps its commits inside the private
	// git directory that removal deletes.
	subs, err := preparedGitOutput(ctx, path, "submodule", "status", "--recursive")
	if err != nil {
		return domain.UnsavedWork{}, err
	}
	for _, line := range strings.Split(string(subs), "\n") {
		if line != "" && !strings.HasPrefix(line, "-") {
			return domain.UnsavedWork{Kind: domain.UnsavedState, Path: "submodule"}, nil
		}
	}
	// `git status` says nothing about a change to a file marked assume-unchanged
	// (lower-case tag) or skip-worktree (S).
	tags, err := preparedGitOutput(ctx, path, "ls-files", "-v", "-z")
	if err != nil {
		return domain.UnsavedWork{}, err
	}
	for _, entry := range bytes.Split(tags, []byte{0}) {
		if len(entry) > 2 && (entry[0] == 'S' || (entry[0] >= 'a' && entry[0] <= 'z')) {
			return domain.UnsavedWork{Kind: domain.UnsavedChanges, Path: string(entry[2:])}, nil
		}
	}
	return domain.UnsavedWork{}, nil
}

type statusEntry struct{ code, path string }

// worktreeStatus lists every change, and every untracked and ignored path, of
// the worktree.
func worktreeStatus(ctx context.Context, worktreePath string) ([]statusEntry, error) {
	// No optional index refresh: it takes index.lock from under an agent's git.
	out, err := preparedGitOutput(ctx, worktreePath, "--no-optional-locks", "status", "--porcelain=v1", "-z",
		"--untracked-files=all", "--ignored=matching", "--ignore-submodules=none")
	if err != nil {
		return nil, err
	}
	var entries []statusEntry
	fields := strings.Split(string(out), "\x00")
	for i := 0; i < len(fields); i++ {
		entry := fields[i]
		if entry == "" {
			continue
		}
		if len(entry) < 4 {
			return nil, fmt.Errorf("unreadable git status entry %q", entry)
		}
		entries = append(entries, statusEntry{code: entry[:2], path: entry[3:]})
		// A rename or copy is followed by the name it came from.
		if strings.ContainsAny(entry[:2], "RC") {
			i++
		}
	}
	return entries, nil
}

func unsavedFiles(ctx context.Context, q domain.UnsavedWorkQuery) (domain.UnsavedWork, error) {
	entries, err := worktreeStatus(ctx, q.WorktreePath)
	if err != nil {
		return domain.UnsavedWork{}, err
	}
	residue := SetupResidue(q.WorktreePath)
	removal := newRemoval(ctx, q)
	var files domain.UnsavedWork
	for _, entry := range entries {
		code, path := entry.code, entry.path
		if code == "!!" {
			continue
		}
		if code != "??" {
			// go.work.sum churns under any go command; setup residue is what
			// the setup script rewrote and nobody has touched since.
			if code == " M" && (path == "go.work.sum" || slices.Contains(residue, path)) {
				continue
			}
			return domain.UnsavedWork{Kind: domain.UnsavedChanges, Path: path}, nil
		}
		if files.Kind != domain.UnsavedNone {
			continue
		}
		lost, err := removal.firstLost(path)
		if err != nil {
			return domain.UnsavedWork{}, err
		}
		if lost != "" {
			// Keep scanning: a tracked change is the more useful thing to report.
			files = domain.UnsavedWork{Kind: domain.UnsavedFiles, Path: lost}
		}
	}
	return files, nil
}

// isBuiltProgram reports whether file, inside a `bin` directory, is a compiled
// program rather than something a person wrote: executable, with an ELF or
// Mach-O header. Only a path git ignores may be judged this way.
func isBuiltProgram(file, rel string, d fs.DirEntry) (bool, error) {
	if !strings.Contains("/"+filepath.ToSlash(rel), "/bin/") || !d.Type().IsRegular() {
		return false, nil
	}
	info, err := d.Info()
	if err != nil {
		return false, err
	}
	if info.Mode()&0o111 == 0 || info.Size() < 4 {
		return false, nil
	}
	f, err := os.Open(file) // #nosec G304 -- a path inside a bossd-owned worktree
	if err != nil {
		return false, err
	}
	defer func() { _ = f.Close() }()
	header := make([]byte, 4)
	if _, err := io.ReadFull(f, header); err != nil {
		return false, err
	}
	return slices.Contains(programHeaders, string(header)), nil
}

// sameElsewhere reports whether removing file loses nothing because its content
// survives: a symlink out of the worktree, an empty file, a copy of the file at
// the same path in the main checkout, or a dotenv file cut from that one.
func sameElsewhere(q domain.UnsavedWorkQuery, file, rel string, d fs.DirEntry) (bool, error) {
	if d.Type()&fs.ModeSymlink != 0 {
		target, err := os.Readlink(file)
		if err != nil {
			return false, err
		}
		if !filepath.IsAbs(target) {
			target = filepath.Join(filepath.Dir(file), target)
		}
		return !WorktreeWithin(q.WorktreePath, target), nil
	}
	if !d.Type().IsRegular() {
		return false, nil
	}
	info, err := d.Info()
	if err != nil {
		return false, err
	}
	if info.Size() == 0 {
		return true, nil
	}
	if q.RepoPath == "" {
		return false, nil
	}
	original := filepath.Join(q.RepoPath, rel)
	originalInfo, err := os.Stat(original)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	isEnv := isDotenv(d.Name())
	if !originalInfo.Mode().IsRegular() || originalInfo.Size() != info.Size() && !isEnv {
		return false, nil
	}
	mine, err := os.ReadFile(file) // #nosec G304 -- a path inside a bossd-owned worktree
	if err != nil {
		return false, err
	}
	theirs, err := os.ReadFile(original) // #nosec G304 -- the same path inside the repo's main checkout
	if err != nil {
		return false, err
	}
	return bytes.Equal(mine, theirs) || isEnv && linesWithin(mine, theirs), nil
}

func isDotenv(name string) bool {
	return name == ".env" || strings.HasPrefix(name, ".env.")
}

// linesWithin reports whether whole has every line of part, blank ones aside, in
// the same order. A setup script often gives a worktree a few keys of the main
// checkout's .env rather than all of them. Order counts because the last of two
// assignments wins, and a quoted value may span lines.
func linesWithin(part, whole []byte) bool {
	rest := bytes.Split(whole, []byte("\n"))
	for line := range bytes.SplitSeq(part, []byte("\n")) {
		if len(line) == 0 {
			continue
		}
		at := slices.IndexFunc(rest, func(held []byte) bool { return bytes.Equal(held, line) })
		if at < 0 {
			return false
		}
		rest = rest[at+1:]
	}
	return true
}

// unpushedCommits looks for a commit on HEAD or the session's branch that no
// remote-tracking ref, and no published commit, reaches. With KeepsBranches it
// looks only for a commit that HEAD alone holds, which removal would strand.
func unpushedCommits(ctx context.Context, q domain.UnsavedWorkQuery) (domain.UnsavedWork, error) {
	args := []string{"rev-list", "--max-count=1", "HEAD"}
	if q.Branch != "" && !q.KeepsBranches {
		ref := "refs/heads/" + q.Branch
		if _, err := preparedGitOutput(ctx, q.WorktreePath, "rev-parse", "--verify", "--quiet", ref); err == nil {
			args = append(args, ref)
		}
	}
	args = append(args, "--not", "--remotes")
	if q.KeepsBranches {
		args = append(args, "--branches", "--tags")
	}
	args = append(args, localCommits(ctx, q.WorktreePath, q.PublishedSHAs)...)
	out, err := preparedGitOutput(ctx, q.WorktreePath, args...)
	if err != nil {
		return domain.UnsavedWork{}, err
	}
	if len(bytes.TrimSpace(out)) > 0 {
		return domain.UnsavedWork{Kind: domain.UnsavedCommits}, nil
	}
	return domain.UnsavedWork{}, nil
}

// localCommits are the shas this clone has. A commit it does not have cannot
// exclude anything from a rev-list, and naming it would fail the command.
func localCommits(ctx context.Context, dir string, shas []string) []string {
	var have []string
	for _, sha := range shas {
		if _, err := preparedGitOutput(ctx, dir, "cat-file", "-e", sha+"^{commit}"); err == nil {
			have = append(have, sha)
		}
	}
	return have
}

// BranchHoldsUnsharedCommits reports whether the local branch has a commit that
// no remote-tracking ref, tag, other local branch or published commit reaches:
// one that deleting the branch would lose. A branch that does not exist holds
// none. An error means the answer is unknown, and the branch must be kept.
func (m *Manager) BranchHoldsUnsharedCommits(
	ctx context.Context, repoPath, branch string, publishedSHAs []string,
) (bool, error) {
	ctx, cancel := context.WithTimeout(ctx, GitCommandTimeout)
	defer cancel()
	ref := "refs/heads/" + branch
	refs, err := preparedGitOutput(ctx, repoPath, "for-each-ref", "--format=%(refname)", ref)
	if err != nil {
		return false, err
	}
	// The pattern also matches branches nested under this name.
	if !slices.Contains(strings.Split(strings.TrimSpace(string(refs)), "\n"), ref) {
		return false, nil
	}
	// --exclude takes the name without refs/heads/ and applies to --branches.
	args := []string{"rev-list", "--max-count=1", ref, "--not", "--remotes", "--tags", "--exclude=" + branch, "--branches"}
	out, err := preparedGitOutput(ctx, repoPath, append(args, localCommits(ctx, repoPath, publishedSHAs)...)...)
	if err != nil {
		return false, err
	}
	return len(bytes.TrimSpace(out)) > 0, nil
}
