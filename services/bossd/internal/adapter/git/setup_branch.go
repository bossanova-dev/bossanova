package git

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/recurser/bossd/internal/setuppr"
)

func (m *Manager) CommitSetupBranch(ctx context.Context, opts setuppr.CommitOptions) (result setuppr.CommitResult, retErr error) {
	if err := ValidateBranchName(ctx, opts.Branch); err != nil {
		return result, err
	}
	if err := fetchSetupBase(ctx, opts.RepoPath, opts.BaseBranch); err != nil {
		return result, err
	}
	dir, err := os.MkdirTemp("", "boss-setup-pr-")
	if err != nil {
		return result, err
	}
	defer func() {
		cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
		defer cancel()
		_, removeErr := runSetupGit(cleanup, opts.RepoPath, "worktree", "remove", "--force", dir)
		_, pruneErr := runSetupGit(cleanup, opts.RepoPath, "worktree", "prune")
		retErr = errors.Join(retErr, removeErr, pruneErr, os.RemoveAll(dir))
	}()
	if _, err = runSetupGit(ctx, opts.RepoPath, "worktree", "add", "--detach", dir, "refs/remotes/origin/"+opts.BaseBranch); err != nil {
		return result, err
	}
	paths, err := writeSetupFiles(ctx, dir, opts.Files, &result)
	if err != nil {
		return result, err
	}
	if len(paths) == 0 {
		return result, fmt.Errorf("%w: no setup files remain after git ignored %s", setuppr.ErrPrecondition, strings.Join(result.Skipped, ", "))
	}
	if _, err = runSetupGit(ctx, dir, append([]string{"add", "--"}, paths...)...); err != nil {
		return result, err
	}
	_, err = runSetupGit(ctx, dir, "diff", "--cached", "--quiet")
	if err == nil {
		return result, nil
	}
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != 1 {
		return result, err
	}
	result.IsChanged = true
	if _, err = runSetupGit(ctx, dir, "commit", "--no-verify", "-m", opts.Message); err != nil {
		return result, err
	}
	result.HeadSHA, err = runSetupGit(ctx, dir, "rev-parse", "HEAD")
	if err != nil {
		return result, err
	}
	ref := "refs/heads/" + opts.Branch
	remote, err := runSetupGitRemote(ctx, dir, "ls-remote", "--heads", "origin", ref)
	if err != nil {
		return result, err
	}
	expected := ""
	if fields := strings.Fields(remote); len(fields) > 0 {
		expected = fields[0]
	}
	if expected != "" {
		if _, err = runSetupGitRemote(ctx, dir, "fetch", "--no-tags", "origin", expected); err != nil {
			return result, err
		}
		ours, e := runSetupGit(ctx, dir, "rev-parse", "HEAD^{tree}")
		if e != nil {
			return result, e
		}
		theirs, e := runSetupGit(ctx, dir, "rev-parse", expected+"^{tree}")
		if e != nil {
			return result, e
		}
		if ours == theirs {
			return result, nil
		}
	}
	if m.beforeSetupPush != nil {
		m.beforeSetupPush()
	}
	_, err = runSetupGitRemote(ctx, dir, "push", "--force-with-lease="+ref+":"+expected, "origin", "HEAD:"+ref)
	result.IsPushed = err == nil
	return result, err
}

func (m *Manager) SetupBranchFiles(ctx context.Context, repoPath, baseBranch, branch string) ([]string, error) {
	if err := ValidateBranchName(ctx, branch); err != nil {
		return nil, err
	}
	remote, err := runSetupGitRemote(ctx, repoPath, "ls-remote", "--heads", "origin", "refs/heads/"+branch)
	if err != nil {
		return nil, err
	}
	fields := strings.Fields(remote)
	if len(fields) == 0 {
		return nil, nil
	}
	if err = fetchSetupBase(ctx, repoPath, baseBranch); err != nil {
		return nil, err
	}
	tip := fields[0]
	if _, err = runSetupGitRemote(ctx, repoPath, "fetch", "--no-tags", "--no-write-fetch-head", "origin", tip); err != nil {
		return nil, err
	}
	base := "refs/remotes/origin/" + baseBranch
	changed, err := rawChanges(ctx, repoPath, "diff", "--diff-filter=d", base+"..."+tip, "--")
	if err != nil {
		return nil, err
	}
	differs, err := diffNames(ctx, repoPath, base, tip)
	if err != nil {
		return nil, err
	}
	var names []string
	for _, name := range differs {
		if _, ok := changed[name]; ok {
			names = append(names, name)
		}
	}
	if len(names) == 0 {
		return nil, nil
	}
	// A squash or rebase merge lands the tip's version on base without making
	// the tip an ancestor, so a later base edit must not make it carried again.
	landed, err := rawChanges(ctx, repoPath, "log", append([]string{"--format=", tip + ".." + base, "--"}, names...)...)
	if err != nil {
		return nil, err
	}
	carried := names[:0]
	for _, name := range names {
		if !slices.Contains(landed[name], changed[name][0]) {
			carried = append(carried, name)
		}
	}
	return carried, nil
}

// rawChanges maps each path a raw diff or log names to the mode and blob each change gives it.
func rawChanges(ctx context.Context, repoPath, command string, args ...string) (map[string][]string, error) {
	out, err := runSetupGit(ctx, repoPath, append([]string{"--literal-pathspecs", command, "-z", "--raw", "--no-abbrev", "--no-renames"}, args...)...)
	if err != nil {
		return nil, err
	}
	changes := map[string][]string{}
	tokens := strings.Split(out, "\x00")
	for i := 0; i+1 < len(tokens); i++ {
		fields := strings.Fields(strings.TrimLeft(tokens[i], "\n"))
		if len(fields) < 5 || !strings.HasPrefix(fields[0], ":") {
			continue
		}
		i++
		changes[tokens[i]] = append(changes[tokens[i]], fields[1]+" "+fields[3])
	}
	return changes, nil
}

func diffNames(ctx context.Context, repoPath string, revs ...string) ([]string, error) {
	out, err := runSetupGit(ctx, repoPath, append([]string{"diff", "-z", "--name-only", "--no-renames", "--diff-filter=d"}, append(revs, "--")...)...)
	if err != nil {
		return nil, err
	}
	var names []string
	for _, name := range strings.Split(out, "\x00") {
		if name != "" {
			names = append(names, name)
		}
	}
	return names, nil
}

func writeSetupFiles(ctx context.Context, dir string, files setuppr.ChangeSet, result *setuppr.CommitResult) ([]string, error) {
	var paths []string
	for _, file := range files {
		target := filepath.Join(dir, file.Path)
		if !filepath.IsLocal(file.Path) || file.Path == ".git" || strings.HasPrefix(filepath.ToSlash(file.Path), ".git/") {
			return nil, fmt.Errorf("invalid setup file path %q", file.Path)
		}
		if err := ensureWithin(dir, target); err != nil {
			return nil, err
		}
		info, err := os.Lstat(target)
		if err == nil && info.Mode()&os.ModeSymlink != 0 {
			return nil, fmt.Errorf("%w: setup file %s is a symbolic link", setuppr.ErrPrecondition, file.Path)
		}
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return nil, err
		}
		_, err = runSetupGit(ctx, dir, "check-ignore", "-q", "--", file.Path)
		if err == nil {
			result.Skipped = append(result.Skipped, file.Path)
			continue
		}
		var exit *exec.ExitError
		if !errors.As(err, &exit) || exit.ExitCode() != 1 {
			return nil, err
		}
		if err = os.MkdirAll(filepath.Dir(target), 0755); err != nil {
			return nil, err
		}
		mode := os.FileMode(0644)
		if file.IsExecutable {
			mode = 0755
		}
		if err = os.WriteFile(target, file.Content, mode); err != nil {
			return nil, err
		}
		if err = os.Chmod(target, mode); err != nil {
			return nil, err
		}
		paths = append(paths, file.Path)
	}
	return paths, nil
}

func runSetupGit(ctx context.Context, dir string, args ...string) (string, error) {
	return runGit(ctx, dir, append([]string{"-c", "core.hooksPath=" + os.DevNull}, args...)...)
}

func runSetupGitRemote(ctx context.Context, dir string, args ...string) (string, error) {
	return runGitRemote(ctx, dir, append([]string{"-c", "core.hooksPath=" + os.DevNull}, args...)...)
}

func fetchSetupBase(ctx context.Context, localPath, base string) error {
	if localPath == "" || base == "" {
		return fmt.Errorf("%w: checkout path and base branch are required", setuppr.ErrPrecondition)
	}
	refspec := "+refs/heads/" + base + ":refs/remotes/origin/" + base
	_, err := fetchWithRefLockRetry(ctx, localPath, runSetupGitRemote, "fetch", "origin", refspec)
	return err
}
