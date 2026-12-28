package git

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/recurser/bossd/internal/adapter/setupscript"
)

// setupResidueFile records what a setup script left, keyed by path, with a
// digest of each: the tracked files it modified, and the untracked and ignored
// files present when it ended. It sits under .boss/, which ensureGitInfoExclude
// hides from git status before any setup script runs.
const setupResidueFile = ".boss/setup-residue.json"

// absentDigest stands for a tracked file the setup script deleted.
const absentDigest = "absent"

type setupResidue struct {
	// Files are tracked. Finalize treats them as bossd's own (SetupResidue).
	Files map[string]string `json:"files,omitempty"`
	// Untracked are untracked or ignored; only the removal check reads them.
	Untracked map[string]string `json:"untracked,omitempty"`
}

// setupRunOpts names the per-call-site inputs of runAndLogSetup.
type setupRunOpts struct {
	Op       string  // "create" | "resurrect" | "create_from_existing_branch"; tags the log event
	RepoPath string  // main repo path
	Worktree string  // worktree the script runs in
	Branch   string  // branch checked out there; log context only
	Script   *string // the stored setup_script value; nil or blank means "no setup step"
	// ShouldCopyEnvFiles copies the checkout's private .env files in first.
	ShouldCopyEnvFiles bool
	Output             io.Writer // caller's live stream; nil falls back to os.Stderr inside setupscript
	// IsExistingWorktree means the worktree was there before this call, so it
	// may hold work that is not this run's output.
	IsExistingWorktree bool
}

// runAndLogSetup runs the repo's configured setup script (when there is one)
// and records the run in the daemon log. All three setup call sites go through
// it, so the "is there a script" guard, the log sink, the timing and the log
// event cannot drift apart between create, resurrect, and
// create-from-existing-branch.
//
// The returned duration is the caller's wall-clock (parse + exec) — what
// CreateResult.SetupScriptDuration reports — and is zero when no script ran.
// The error is the setup failure, which every call site treats as non-fatal;
// it is already logged here.
func (m *Manager) runAndLogSetup(ctx context.Context, opts setupRunOpts) (time.Duration, error) {
	if opts.ShouldCopyEnvFiles {
		m.copyEnvFiles(ctx, opts.RepoPath, opts.Worktree)
	}
	if opts.Script == nil || strings.TrimSpace(*opts.Script) == "" {
		return 0, nil
	}
	claim := claimAll
	if opts.IsExistingWorktree {
		claim = claimAfterRerun(ctx, opts.Worktree)
	}
	started := time.Now()
	runDuration, err := runSetupScript(ctx, opts.RepoPath, opts.Worktree, *opts.Script, m.LoginShell,
		opts.Output, setupTailLogWriter{logger: m.logger, worktree: opts.Worktree})
	m.logSetupScriptRun(opts.Op, opts.Worktree, opts.Branch, runDuration, err)
	m.recordSetupResidue(ctx, opts, claim)
	return time.Since(started), err
}

// recordSetupResidue snapshots what the setup script left, so finalize and the
// removal check can tell it apart from the agent's own work. A setup script
// that rewrites a lockfile or writes a .env otherwise makes every unattended
// run look like it left work. claim says which paths are the script's.
// Best-effort: a failure is logged and what it would have recorded counts as
// work.
func (m *Manager) recordSetupResidue(ctx context.Context, opts setupRunOpts, claim func(string) bool) {
	status, err := m.Status(ctx, opts.Worktree)
	if err != nil {
		m.logger.Warn().Err(err).Str("worktree", opts.Worktree).Msg("setup residue: git status failed")
		return
	}
	var paths []string
	for line := range strings.SplitSeq(status, "\n") {
		if path, ok := trackedPorcelainPath(line); ok && claim(path) {
			paths = append(paths, path)
		}
	}
	left := m.digestSetupLeft(ctx, opts, claim)
	recorded, err := writeSetupRecord(opts.Worktree, paths, left)
	if err != nil {
		m.logger.Warn().Err(err).Str("worktree", opts.Worktree).Msg("setup residue: write record failed")
		return
	}
	if len(recorded) > 0 {
		m.logger.Warn().
			Str("op", opts.Op).
			Str("worktree", opts.Worktree).
			Strs("paths", recorded).
			Msg("setup script left tracked files modified; finalize will not count them as session output")
	}
}

// digestSetupLeft digests the untracked and ignored files present now that are
// the script's, within the setup bounds.
func (m *Manager) digestSetupLeft(ctx context.Context, opts setupRunOpts, claim func(string) bool) map[string]string {
	ctx, cancel := context.WithTimeout(ctx, maxSetupLeftTime)
	defer cancel()
	present, err := listPresent(ctx, opts.Worktree, maxSetupLeftFiles)
	if err != nil {
		m.logger.Warn().Err(err).Str("worktree", opts.Worktree).
			Msg("setup residue: could not list what setup left; those files count as work")
		return nil
	}
	left, missed := digestLeft(ctx, opts.Worktree, present.left, claim)
	if present.isPartial || missed > 0 {
		m.logger.Warn().
			Str("worktree", opts.Worktree).
			Int("recorded", len(left)).
			Int("missed", missed).
			Bool("is_partial", present.isPartial).
			Int("max_files", maxSetupLeftFiles).
			Int64("max_bytes", maxSetupLeftBytes).
			Dur("max_time", maxSetupLeftTime).
			Msg("setup left more than can be recorded; the rest counts as work")
	}
	return left
}

// WriteSetupResidue records paths (relative to worktreePath, as git status
// prints them) with a digest of their current content, replacing any earlier
// record. Unreadable paths are left out. With nothing to record it removes the
// record. It returns the recorded paths, sorted.
func WriteSetupResidue(worktreePath string, paths []string) ([]string, error) {
	return writeSetupRecord(worktreePath, paths, nil)
}

// writeSetupRecord is WriteSetupResidue with the digests of the untracked and
// ignored files. It returns the tracked paths recorded.
func writeSetupRecord(worktreePath string, paths []string, left map[string]string) ([]string, error) {
	files := map[string]string{}
	for _, path := range paths {
		if digest, ok := contentDigest(filepath.Join(worktreePath, path)); ok {
			files[path] = digest
		}
	}
	isEmpty := len(files) == 0 && len(left) == 0
	dir, err := setupscript.OpenManagedDir(worktreePath, !isEmpty)
	if err != nil {
		if isEmpty && errors.Is(err, fs.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	defer func() { _ = dir.Close() }()
	name := filepath.Base(setupResidueFile)
	if isEmpty {
		return nil, setupscript.RemoveManagedFile(dir, name)
	}
	body, err := json.Marshal(setupResidue{Files: files, Untracked: left})
	if err != nil {
		return nil, err
	}
	if err := setupscript.WriteManagedFile(dir, name, body); err != nil {
		return nil, err
	}
	return slices.Sorted(maps.Keys(files)), nil
}

// SetupResidue returns the tracked paths the setup script left modified that
// still hold exactly what the script left. Nobody has edited them since, so
// they are setup output rather than session work. A missing or unreadable
// record yields nil, so every file counts as session output.
func SetupResidue(worktreePath string) []string {
	var unchanged []string
	for path, recorded := range readSetupRecord(worktreePath).Files {
		if digest, ok := contentDigest(filepath.Join(worktreePath, path)); ok && digest == recorded {
			unchanged = append(unchanged, path)
		}
	}
	slices.Sort(unchanged)
	return unchanged
}

// readSetupRecord reads the worktree's record. A missing or unreadable one is
// empty, so every file counts as session output.
func readSetupRecord(worktreePath string) setupResidue {
	if worktreePath == "" {
		return setupResidue{}
	}
	dir, err := setupscript.OpenManagedDir(worktreePath, false)
	if err != nil {
		return setupResidue{}
	}
	defer func() { _ = dir.Close() }()
	body, err := setupscript.ReadManagedFile(dir, filepath.Base(setupResidueFile))
	if err != nil {
		return setupResidue{}
	}
	var record setupResidue
	if json.Unmarshal(body, &record) != nil {
		return setupResidue{}
	}
	return record
}

// trackedPorcelainPath returns the path of a `git status --porcelain` line
// that changes a tracked file, sliced the way finalize's managed-path filter
// slices it. Renames and quoted paths are skipped: neither round-trips through
// that filter.
func trackedPorcelainPath(line string) (string, bool) {
	if len(line) < 4 || strings.HasPrefix(line, "??") || strings.HasPrefix(line, "!!") {
		return "", false
	}
	path := strings.TrimSpace(line[3:])
	if path == "" || strings.Contains(path, " -> ") || strings.HasPrefix(path, `"`) {
		return "", false
	}
	return path, true
}

func contentDigest(path string) (string, bool) {
	f, err := os.Open(path)
	if errors.Is(err, fs.ErrNotExist) {
		return absentDigest, true
	}
	if err != nil {
		return "", false
	}
	defer func() { _ = f.Close() }()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", false
	}
	return "sha256:" + hex.EncodeToString(h.Sum(nil)), true
}
