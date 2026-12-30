package git

// What removing a worktree may delete (BOS-3063): every file git ignores, files
// bossd and its plugins write for themselves, and files that are kept somewhere
// else. Any other untracked file is someone's work.
//
// A move to another computer is choosier about ignored files (ignoredWork): it
// takes those along, except what a tool will make again and the paths the
// repository's default branch names.

import (
	"context"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"github.com/recurser/bossalib/contract/plugin/worktreefiles"
	"github.com/recurser/bossalib/kit/projectconfig"
	"github.com/recurser/bossd/internal/adapter/setupscript"
	"github.com/recurser/bossd/internal/domain"
)

// regenerableDirs are directory names that a toolchain gives its own output.
// They count only for a path git ignores, and only for a directory with no
// tracked file in it: an untracked path git does not ignore is someone's work
// whatever it is called. `bin`, `out`, `tmp`, `logs`, `scratch`, `pkg` and
// `vendor` are left out because people keep files of their own there.
var regenerableDirs = []string{
	// JavaScript.
	"node_modules", "dist", ".next", ".nuxt", ".output", ".svelte-kit", ".astro",
	".docusaurus", ".turbo", ".vite", ".parcel-cache", ".angular", ".cache",
	// Python.
	"__pycache__", ".pytest_cache", ".mypy_cache", ".ruff_cache", ".tox", ".nox",
	// Rust, the JVM, Swift and Xcode.
	"target", "build", ".gradle", ".build", "DerivedData",
	// Terraform.
	".terraform",
	// Test and coverage reports.
	"coverage", "htmlcov", ".nyc_output", "test-results", "playwright-report",
	"blob-report", "TestResults",
}

// regenerableFiles are the ends of the names of files a tool leaves beside the
// source and makes again. They count only for a path git ignores.
var regenerableFiles = []string{".tsbuildinfo", ".eslintcache", ".stylelintcache"}

// cacheDirSignature starts the CACHEDIR.TAG a tool puts in a directory it can
// fill again (https://bford.info/cachedir/).
const cacheDirSignature = "Signature: 8a477f597d28d172789f06886806bc55"

// bossdPrefixes are worktree-relative paths that bossd, its skills and husky
// write for themselves. A trailing slash matches a directory.
var bossdPrefixes = []string{
	".husky/_/",
	".boss/claude.log",
	setupResidueFile,
	".boss/" + setupscript.WrittenRecordFile,
	".boss/gate/",
	".boss/gates/",
}

// removal judges, for one check or move, the untracked and ignored files of a
// worktree.
type removal struct {
	q domain.UnsavedWorkQuery
	// tracked holds every directory with a tracked file in it.
	tracked func() (map[string]bool, error)
	// deletable is archive.deletablePaths on the default branch.
	deletable func() []string
	// setupLeft are the digests of the untracked and ignored files the setup
	// script left.
	setupLeft func() map[string]string
	// toolDirs remembers which directories a toolchain made.
	toolDirs map[string]bool
}

func newRemoval(ctx context.Context, q domain.UnsavedWorkQuery) *removal {
	return &removal{
		q:         q,
		tracked:   sync.OnceValues(func() (map[string]bool, error) { return trackedDirs(ctx, q.WorktreePath) }),
		deletable: sync.OnceValue(func() []string { return defaultBranchDeletable(ctx, q) }),
		setupLeft: sync.OnceValue(func() map[string]string { return readSetupRecord(q.WorktreePath).Untracked }),
		toolDirs:  map[string]bool{},
	}
}

// firstLost names the first thing that removing the untracked path would lose,
// or "" when it would lose nothing. A directory path ends in a slash.
func (r *removal) firstLost(path string) (string, error) {
	lost := ""
	err := r.eachLost(path, false, func(file string, _ fs.DirEntry) error {
		lost = file
		return fs.SkipAll
	})
	return lost, err
}

// eachLost calls found for every file under path that removing path would lose.
// A nested repository is reported once, by its .git.
func (r *removal) eachLost(path string, ignored bool, found func(file string, d fs.DirEntry) error) error {
	if ok, err := r.mayDelete(path, ignored); ok || err != nil {
		return err
	}
	compared := 0
	root := filepath.Join(r.q.WorktreePath, strings.TrimSuffix(path, "/"))
	err := filepath.WalkDir(root, func(file string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(r.q.WorktreePath, file)
		if err != nil {
			return err
		}
		slashed := filepath.ToSlash(rel)
		if d.IsDir() {
			// A repository nested in the worktree (another worktree, a clone)
			// has history this comparison cannot see.
			if d.Name() == ".git" {
				if err := found(slashed, d); err != nil {
					return err
				}
				return fs.SkipDir
			}
			return r.skipDeletable(slashed, ignored)
		}
		survives, err := r.survives(file, rel, d, ignored, &compared)
		if err != nil || survives {
			return err
		}
		return found(slashed, d)
	})
	if err != nil {
		return fmt.Errorf("inspect %s: %w", path, err)
	}
	return nil
}

// skipDeletable tells the walk to pass over the directory dir when everything
// in it may be deleted.
func (r *removal) skipDeletable(dir string, ignored bool) error {
	ok, err := r.mayDelete(dir+"/", ignored)
	if err == nil && ok {
		return fs.SkipDir
	}
	return err
}

// survives reports whether removing one file loses nothing. compared counts the
// files looked for in the main checkout, which maxComparedFiles bounds.
func (r *removal) survives(file, rel string, d fs.DirEntry, ignored bool, compared *int) (bool, error) {
	if ok, err := r.mayDelete(filepath.ToSlash(rel), ignored); ok || err != nil {
		return ok, err
	}
	if ignored {
		built, err := isBuiltProgram(file, rel, d)
		if err != nil || built {
			return built, err
		}
	}
	// Still exactly as the setup script left it.
	if recorded, ok := r.setupLeft()[filepath.ToSlash(rel)]; ok {
		if digest, _, ok := leftDigest(file); ok && digest == recorded {
			return true, nil
		}
	}
	*compared++
	same, err := sameElsewhere(r.q, file, rel, d)
	return same && *compared <= maxComparedFiles, err
}

// mayDelete reports whether path, or a directory it is in, is one that
// something makes again. A directory path ends in a slash.
func (r *removal) mayDelete(path string, ignored bool) (bool, error) {
	if r.isBossFile(path) {
		return true, nil
	}
	if !ignored {
		return false, nil
	}
	rel, isDir := strings.CutSuffix(path, "/")
	if projectconfig.MatchesDeletablePath(r.deletable(), rel, isDir) {
		return true, nil
	}
	if !isDir && slices.ContainsFunc(regenerableFiles, func(end string) bool { return strings.HasSuffix(rel, end) }) {
		return true, nil
	}
	names := strings.Split(rel, "/")
	if !isDir {
		names = names[:len(names)-1]
	}
	for n := range names {
		made, err := r.isToolDir(strings.Join(names[:n+1], "/"))
		if made || err != nil {
			return made, err
		}
	}
	return false, nil
}

// isBossFile reports whether path is one bossd or a plugin writes for itself. A
// script bossd wrote counts only while it still holds what bossd wrote.
func (r *removal) isBossFile(path string) bool {
	if filepath.Base(path) == ".DS_Store" || worktreefiles.IsAgentFile(path) ||
		strings.HasPrefix(path, ".boss/"+setupscript.TempPrefix) {
		return true
	}
	for _, prefix := range bossdPrefixes {
		if path == prefix || (strings.HasSuffix(prefix, "/") && strings.HasPrefix(path, prefix)) {
			return true
		}
	}
	name, ok := strings.CutPrefix(path, ".boss/")
	if !ok || name == "" || strings.Contains(name, "/") {
		return false
	}
	var stored string
	switch name {
	case setupscript.SetupScriptName:
		stored = r.q.SetupScript
	case setupscript.ServeScriptName:
		stored = r.q.ServeScript
	}
	return setupscript.Unchanged(r.q.WorktreePath, name, stored)
}

// isToolDir reports whether a toolchain made the directory rel, by its name or
// by the file the tool leaves in it. One holding a tracked file is source.
func (r *removal) isToolDir(rel string) (bool, error) {
	if made, seen := r.toolDirs[rel]; seen {
		return made, nil
	}
	dir := filepath.Join(r.q.WorktreePath, rel)
	name := path.Base(rel)
	exists := func(marker string) bool {
		info, err := os.Lstat(filepath.Join(dir, marker))
		return err == nil && info.Mode().IsRegular()
	}
	made := slices.Contains(regenerableDirs, name) ||
		strings.HasSuffix(name, ".egg-info") ||
		strings.HasSuffix(name, "-dist") || // a second bundle beside dist
		(name == "bundle" && path.Base(path.Dir(rel)) == "vendor") || // Bundler
		(name == "vendor" && exists("composer/installed.json")) || // Composer
		(name == "obj" && exists("project.assets.json")) || // NuGet
		exists("pyvenv.cfg") ||
		(exists("modules/modules.json") && isRealDir(filepath.Join(dir, "providers"))) || // Terraform, under a TF_DATA_DIR
		hasCacheDirTag(dir)
	if made {
		tracked, err := r.tracked()
		if err != nil {
			return false, err
		}
		made = !tracked[rel]
	}
	r.toolDirs[rel] = made
	return made, nil
}

func isRealDir(dir string) bool {
	info, err := os.Lstat(dir)
	return err == nil && info.IsDir()
}

func hasCacheDirTag(dir string) bool {
	tag := filepath.Join(dir, "CACHEDIR.TAG")
	if info, err := os.Lstat(tag); err != nil || !info.Mode().IsRegular() {
		return false
	}
	f, err := os.Open(tag) // #nosec G304 -- a path inside a bossd-owned worktree
	if err != nil {
		return false
	}
	defer func() { _ = f.Close() }()
	header := make([]byte, len(cacheDirSignature))
	_, err = io.ReadFull(f, header)
	return err == nil && string(header) == cacheDirSignature
}

func trackedDirs(ctx context.Context, worktreePath string) (map[string]bool, error) {
	out, err := preparedGitOutput(ctx, worktreePath, "ls-files", "-z")
	if err != nil {
		return nil, err
	}
	dirs := map[string]bool{}
	for _, file := range strings.Split(string(out), "\x00") {
		for dir := path.Dir(file); dir != "." && !dirs[dir]; dir = path.Dir(dir) {
			dirs[dir] = true
		}
	}
	return dirs, nil
}

// defaultBranchDeletable reads the patterns from the remote's default branch, so
// a session's own branch cannot widen what may be deleted. No ref, no file or a
// bad pattern allows nothing.
func defaultBranchDeletable(ctx context.Context, q domain.UnsavedWorkQuery) []string {
	if q.DefaultBranch == "" {
		return nil
	}
	data, err := preparedGitOutput(ctx, q.WorktreePath, "--no-replace-objects", "cat-file", "blob",
		"refs/remotes/origin/"+q.DefaultBranch+":"+projectconfig.FileName)
	if err != nil {
		return nil
	}
	return projectconfig.DeletablePathsIn(data)
}
