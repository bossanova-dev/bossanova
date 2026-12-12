package repomove

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
)

// Move is a checkout that moved from one path to another.
type Move struct {
	// From is the path the repository was registered at.
	From string
	// To is the checkout's path now, as given.
	To string
	// CommonDir is the checkout's Checkout.CommonDir at To.
	CommonDir string
}

// Report lists what RepairWorktreeLinks changed and what it could not.
type Report struct {
	// Repaired holds the worktree paths whose links were rewritten.
	Repaired []string
	Failures []Failure
}

// Failure is one worktree whose link could not be checked or rewritten.
type Failure struct {
	// WorktreePath is the worktree, or its registration directory when the
	// worktree's path could not be read.
	WorktreePath string
	Reason       string
}

const gitdirPrefix = "gitdir:"

// registration is one linked worktree registered under a checkout's common
// directory.
type registration struct {
	adminDir string
	record   string
	// gitFile is the worktree's .git file. A worktree inside the checkout
	// moved with it, so a record naming it under From is translated to To.
	gitFile string
	// stale means the record still names gitFile under From.
	stale bool
}

func (r registration) worktree() string { return filepath.Dir(r.gitFile) }

// RepairWorktreeLinks points every linked worktree registered under
// m.CommonDir back at it. A linked worktree's .git file names its registration
// directory <CommonDir>/worktrees/<name>; after the main checkout moves, that
// name still goes through the old path. git worktree repair leaves such a link
// alone while the old path survives as a symlink to the new one, so any link
// that does not name the registration directory through CommonDir is
// rewritten. A worktree inside the checkout moved with it, and git's record of
// where it lives still names the old path; once that path is gone git worktree
// prune would delete the registration, so the record is rewritten too.
// Worktrees whose directory no longer exists are skipped; git worktree prune
// owns them.
func RepairWorktreeLinks(m Move) Report {
	var report Report
	regs, failures := m.registrations()
	report.Failures = failures
	for _, reg := range regs {
		repaired, err := repairLink(reg)
		switch {
		case err != nil:
			report.Failures = append(report.Failures, Failure{WorktreePath: reg.worktree(), Reason: err.Error()})
		case repaired:
			report.Repaired = append(report.Repaired, reg.worktree())
		}
	}
	return report
}

// UnregisteredWorktrees returns the worktrees, among those that exist, that
// the checkout at m.To does not register. A different clone of the same
// origin registers none of the original checkout's worktrees.
func UnregisteredWorktrees(m Move, worktrees []string) []string {
	regs, _ := m.registrations()
	registered := make(map[string]bool, len(regs))
	for _, reg := range regs {
		registered[realPath(reg.worktree())] = true
	}
	var missing []string
	for _, wt := range worktrees {
		if info, err := os.Stat(wt); err != nil || !info.IsDir() {
			continue
		}
		if !registered[realPath(wt)] {
			missing = append(missing, wt)
		}
	}
	return missing
}

// StrandedWorktrees returns the existing linked worktrees of a checkout still
// at m.From when it is not the checkout at m.To. Re-pointing the repo at a
// different clone of the same origin would leave them behind.
func StrandedWorktrees(ctx context.Context, m Move) ([]string, error) {
	old, err := Inspect(ctx, m.From)
	if err != nil {
		// No checkout at the old path strands nothing, unless git was cut short.
		return nil, ctx.Err()
	}
	if realPath(old.CommonDir) == realPath(m.CommonDir) {
		return nil, nil
	}
	regs, _ := Move{From: m.From, To: m.From, CommonDir: old.CommonDir}.registrations()
	var stranded []string
	for _, reg := range regs {
		if info, err := os.Stat(reg.worktree()); err == nil && info.IsDir() {
			stranded = append(stranded, reg.worktree())
		}
	}
	return stranded, nil
}

func (m Move) registrations() ([]registration, []Failure) {
	registry := filepath.Join(m.CommonDir, "worktrees")
	entries, err := os.ReadDir(registry)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, nil
		}
		return nil, []Failure{{WorktreePath: registry, Reason: err.Error()}}
	}
	from := m.fromPaths()
	var (
		regs     []registration
		failures []Failure
	)
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		adminDir := filepath.Join(registry, entry.Name())
		reg, err := m.readRegistration(adminDir, from)
		if err != nil {
			failures = append(failures, Failure{WorktreePath: adminDir, Reason: err.Error()})
			continue
		}
		regs = append(regs, reg)
	}
	return regs, failures
}

// fromPaths spells m.From the ways git may have recorded it: as registered,
// and with the symlinks in each leading run of its components resolved. git
// records a worktree under its real path at creation (macOS /tmp is
// /private/tmp), so a symlink added since, such as one left at a parent of the
// old path after the move, is unresolved in the record. A spelling that now
// resolves into the new path still maps the record under m.To.
func (m Move) fromPaths() []string {
	from := filepath.Clean(m.From)
	paths := []string{from}
	for prefix := from; filepath.Dir(prefix) != prefix; prefix = filepath.Dir(prefix) {
		resolved := filepath.Join(realPath(prefix), strings.TrimPrefix(from, prefix))
		if !slices.Contains(paths, resolved) {
			paths = append(paths, resolved)
		}
	}
	return paths
}

func (m Move) readRegistration(adminDir string, from []string) (registration, error) {
	record := filepath.Join(adminDir, "gitdir")
	raw, err := os.ReadFile(record) // #nosec G304 -- registration file inside the repo's own git directory
	if err != nil {
		return registration{}, fmt.Errorf("read worktree registration: %w", err)
	}
	recorded := strings.TrimSpace(string(raw))
	reg := registration{adminDir: adminDir, record: record}
	if !filepath.IsAbs(recorded) {
		reg.gitFile = filepath.Clean(filepath.Join(adminDir, recorded))
		return reg, nil
	}
	reg.gitFile = filepath.Clean(recorded)
	for _, base := range from {
		rel, ok := strings.CutPrefix(reg.gitFile, base+string(filepath.Separator))
		if !ok {
			continue
		}
		moved := filepath.Join(m.To, rel)
		if moved == reg.gitFile {
			break
		}
		if _, err := os.Lstat(moved); err == nil {
			reg.gitFile, reg.stale = moved, true
		}
		break
	}
	return reg, nil
}

// repairLink rewrites reg's stale record, then the worktree's .git file when
// it does not name reg's registration directory.
func repairLink(reg registration) (bool, error) {
	gitFile := reg.gitFile
	info, err := os.Lstat(gitFile)
	if errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ENOTDIR) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if !info.Mode().IsRegular() {
		return false, fmt.Errorf("%s is not a gitdir file", gitFile)
	}
	if reg.stale {
		recordInfo, err := os.Stat(reg.record)
		if err != nil {
			return false, err
		}
		if err := replaceFile(reg.record, gitFile+"\n", recordInfo.Mode().Perm()); err != nil {
			return false, err
		}
	}
	content, err := os.ReadFile(gitFile) // #nosec G304 -- worktree .git file named by the repo's own registration
	if err != nil {
		return reg.stale, err
	}
	firstLine, _, _ := strings.Cut(string(content), "\n")
	current, ok := strings.CutPrefix(firstLine, gitdirPrefix)
	if !ok {
		return reg.stale, fmt.Errorf("%s is not a gitdir file", gitFile)
	}
	current = strings.TrimSpace(current)
	if !filepath.IsAbs(current) {
		current = filepath.Join(filepath.Dir(gitFile), current)
	}
	if filepath.Clean(current) == reg.adminDir {
		return reg.stale, nil
	}
	if err := replaceFile(gitFile, gitdirPrefix+" "+reg.adminDir+"\n", info.Mode().Perm()); err != nil {
		return reg.stale, err
	}
	return true, nil
}

// replaceFile swaps path's content in one rename, so a failure never leaves a
// worktree with a truncated .git file or registration record.
func replaceFile(path, content string, perm fs.FileMode) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), ".git.repomove-*")
	if err != nil {
		return fmt.Errorf("rewrite %s: %w", path, err)
	}
	defer func() { _ = os.Remove(tmp.Name()) }()
	if _, err := tmp.WriteString(content); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("rewrite %s: %w", path, err)
	}
	if err := tmp.Chmod(perm); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("rewrite %s: %w", path, err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("rewrite %s: %w", path, err)
	}
	if err := os.Rename(tmp.Name(), path); err != nil {
		return fmt.Errorf("rewrite %s: %w", path, err)
	}
	return nil
}
