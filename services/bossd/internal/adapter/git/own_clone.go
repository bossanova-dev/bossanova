package git

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// Git lets only one worktree of a repository have a branch checked out. A pull
// request that another tool opened usually still has its branch checked out
// there, so a session for it works in a clone of its own, at the path a
// worktree would have. Its objects are hard links to those of the checkout.

// sharedCloneKey is where such a clone notes the checkout it was made from.
const sharedCloneKey = "bossd.sharedclone"

// identityKeys can come from a config file that git includes by directory
// (includeIf "gitdir:~/work/"), which does not cover the clone.
var identityKeys = []string{
	"user.name", "user.email", "user.signingkey", "commit.gpgsign", "gpg.format", "gpg.ssh.program", "core.sshcommand",
}

// isOwnClone reports whether path holds a repository of its own: a linked
// worktree has a file there.
func isOwnClone(path string) bool {
	info, err := os.Lstat(filepath.Join(path, ".git"))
	return err == nil && info.IsDir()
}

// isCheckedOut reports whether a worktree has the branch checked out.
func isCheckedOut(ctx context.Context, repoPath, branch string) (bool, error) {
	out, err := preparedGitOutput(ctx, repoPath, "worktree", "list", "--porcelain", "-z")
	if err != nil {
		return false, err
	}
	return slices.Contains(strings.Split(string(out), "\x00"), "branch refs/heads/"+branch), nil
}

// addOwnClone makes the clone at path, on branch at the first of starts that
// exists. Callers hold the clone gate, and nothing is at path. What it made is
// removed again when it fails.
func (m *Manager) addOwnClone(ctx context.Context, repoPath, path, branch string, starts []string) (retErr error) {
	repoPath, err := filepath.Abs(repoPath)
	if err != nil {
		return fmt.Errorf("resolve the checkout: %w", err)
	}
	defer func() {
		if retErr != nil {
			retErr = errors.Join(retErr, m.removeAll(path))
		}
	}()
	// Without --local, git copies the objects when it cannot link them, as
	// between two disks.
	if _, err := runGit(ctx, repoPath, "clone", "--quiet", "--no-checkout", "--no-tags", "--single-branch", repoPath, path); err != nil {
		return fmt.Errorf("clone the checkout: %w", err)
	}
	if err := copyCheckoutSetup(ctx, repoPath, path); err != nil {
		return err
	}
	if _, err := runGit(ctx, path, "-c", "gc.auto=0", "-c", "maintenance.auto=false",
		"fetch", "--quiet", "--no-tags", "--update-head-ok", repoPath,
		"+refs/remotes/origin/*:refs/remotes/origin/*", "^refs/remotes/origin/HEAD",
		"+refs/tags/*:refs/tags/*", "+"+keptRefs(branch)+"*:"+keptRefs(branch)+"*",
	); err != nil {
		return fmt.Errorf("copy the checkout's refs: %w", err)
	}
	if head, err := runGit(ctx, repoPath, "symbolic-ref", "refs/remotes/origin/HEAD"); err == nil {
		if _, err := runGit(ctx, path, "symbolic-ref", "refs/remotes/origin/HEAD", head); err != nil {
			return fmt.Errorf("copy the default branch: %w", err)
		}
	}
	start, ok := firstExistingRef(ctx, path, starts)
	if !ok {
		return fmt.Errorf("no commit to start %s from", branch)
	}
	initial, _, err := currentBranch(ctx, path)
	if err != nil {
		return fmt.Errorf("read the clone's branch: %w", err)
	}
	if _, err := runGit(ctx, path, "checkout", "--quiet", "--no-track", "-B", branch, start); err != nil {
		return fmt.Errorf("check out %s: %w", branch, err)
	}
	// The clone starts with the checkout's branch, which can lag behind or hold
	// commits of its own.
	if initial != "" && initial != branch {
		update := []string{"branch", "-f", initial, "refs/remotes/origin/" + initial}
		if !refExists(ctx, path, "refs/remotes/origin/"+initial) {
			update = []string{"branch", "-D", initial}
		}
		if _, err := runGit(ctx, path, update...); err != nil {
			return fmt.Errorf("update %s in the clone: %w", initial, err)
		}
	}
	if _, err := runGit(ctx, path, "fetch", "--quiet", "--update-head-ok", ".", "+"+keptRefs(branch)+"*:refs/heads/*"); err != nil {
		return fmt.Errorf("restore the clone's branches: %w", err)
	}
	return setSelfTracking(ctx, path, branch)
}

// copyCheckoutSetup gives the clone the checkout's settings, hooks and private
// ignore rules, all of which a linked worktree would share.
func copyCheckoutSetup(ctx context.Context, repoPath, path string) error {
	common, err := runGit(ctx, repoPath, "rev-parse", "--path-format=absolute", "--git-common-dir")
	if err != nil {
		return fmt.Errorf("find the checkout's git directory: %w", err)
	}
	// The file is copied, not set key by key: a remote's URL can hold a token,
	// and arguments are visible to other processes.
	config, err := os.ReadFile(filepath.Join(common, "config")) // #nosec G304 -- git's own config of a registered checkout
	if err != nil {
		return fmt.Errorf("read the checkout's git config: %w", err)
	}
	if err := writeFileAtomic(filepath.Join(path, ".git", "config"), withoutBranches(string(config))); err != nil {
		return fmt.Errorf("write the clone's git config: %w", err)
	}
	for _, key := range []string{"core.worktree", "extensions.worktreeconfig", "extensions.refstorage"} {
		// Exit 5: it was not set.
		_, _ = runGit(ctx, path, "config", "--local", "--unset-all", key)
	}
	settings := map[string]string{"core.bare": "false", sharedCloneKey: repoPath}
	for _, key := range identityKeys {
		want, err := runGit(ctx, repoPath, "config", "--get", key)
		if err != nil {
			continue
		}
		if have, err := runGit(ctx, path, "config", "--get", key); err != nil || have != want {
			settings[key] = want
		}
	}
	for key, value := range settings {
		if _, err := runGit(ctx, path, "config", "--local", key, value); err != nil {
			return fmt.Errorf("set %s in the clone: %w", key, err)
		}
	}
	if err := copyHooks(filepath.Join(common, "hooks"), filepath.Join(path, ".git", "hooks")); err != nil {
		return fmt.Errorf("copy the checkout's git hooks: %w", err)
	}
	exclude, err := os.ReadFile(filepath.Join(common, "info", "exclude")) // #nosec G304 -- git's own file of a registered checkout
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("read the checkout's ignore rules: %w", err)
	}
	if err := writeFileAtomic(filepath.Join(path, ".git", "info", "exclude"), string(exclude)); err != nil {
		return fmt.Errorf("write the clone's ignore rules: %w", err)
	}
	return nil
}

// withoutBranches drops the [branch "…"] sections of a git config file: they
// are about the checkout's own local branches.
func withoutBranches(config string) string {
	var kept strings.Builder
	isBranch := false
	for line := range strings.Lines(config) {
		if section := strings.TrimSpace(line); strings.HasPrefix(section, "[") {
			isBranch = strings.HasPrefix(strings.ToLower(section), "[branch ")
		}
		if !isBranch {
			kept.WriteString(line)
		}
	}
	return kept.String()
}

func copyHooks(from, to string) error {
	entries, err := os.ReadDir(from)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if err := os.MkdirAll(to, 0o750); err != nil {
		return err
	}
	for _, entry := range entries {
		// Stat follows a link: hook managers install those.
		info, err := os.Stat(filepath.Join(from, entry.Name()))
		if err != nil || !info.Mode().IsRegular() || strings.HasSuffix(entry.Name(), ".sample") {
			continue
		}
		data, err := os.ReadFile(filepath.Join(from, entry.Name())) // #nosec G304 -- the git hooks of a registered checkout
		if err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(to, entry.Name()), data, info.Mode().Perm()); err != nil { // #nosec G306 -- a hook keeps its own mode, or git does not run it
			return err
		}
	}
	return nil
}

func writeFileAtomic(path, data string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		return err
	}
	tmp := path + ".bossd"
	if err := os.WriteFile(tmp, []byte(data), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// keptRefs is where the checkout keeps the branches of the clone that had
// branch checked out, once the clone is gone.
func keptRefs(branch string) string {
	return "refs/bossd/kept/" + url.PathEscape(branch) + "/heads/"
}

// keepOwnCloneCommits saves the commits that exist only in the clone at path
// into the checkout it was made from. Without it, archiving would lose them; a
// linked worktree leaves its branches behind by itself.
func keepOwnCloneCommits(ctx context.Context, path string) error {
	branch, isDetached, err := currentBranch(ctx, path)
	if err != nil {
		return fmt.Errorf("read the clone's branch: %w", err)
	}
	unshared, err := runGit(ctx, path, "rev-list", "--max-count=1", "HEAD", "--branches", "--not", "--remotes", "--tags")
	if err != nil {
		return fmt.Errorf("look for unpushed commits: %w", err)
	}
	if unshared == "" {
		return nil
	}
	shared, err := runGit(ctx, path, "config", "--local", "--get", sharedCloneKey)
	if err != nil {
		return fmt.Errorf("find the checkout to keep unpushed commits in: %w", err)
	}
	refs := []string{"+refs/heads/*:" + keptRefs(branch) + "*"}
	if isDetached {
		head, err := runGit(ctx, path, "rev-parse", "--short=12", "HEAD")
		if err != nil {
			return fmt.Errorf("read the clone's commit: %w", err)
		}
		refs = []string{"+refs/heads/*:" + keptRefs("detached-"+head) + "*", "+HEAD:" + keptRefs("detached-"+head) + "detached"}
	}
	if _, err := runGit(ctx, shared, append([]string{"fetch", "--quiet", "--no-tags", path}, refs...)...); err != nil {
		return fmt.Errorf("keep unpushed commits: %w", err)
	}
	return nil
}

// resurrectOwnClone makes the clone again, with the commits kept when it was
// archived. Callers hold the clone gate.
func (m *Manager) resurrectOwnClone(ctx context.Context, opts ResurrectOpts) error {
	if isOwnClone(opts.WorktreePath) {
		// An earlier attempt made it and failed after that.
		return m.verifyCurrentBranch(ctx, opts.WorktreePath, opts.BranchName)
	}
	// The other tool may have pushed since. Without a connection, what the
	// checkout last saw has to do.
	if _, err := fetchWithRefLockRetry(ctx, opts.RepoPath, runGit, "fetch", "origin",
		"+refs/heads/"+opts.BranchName+":refs/remotes/origin/"+opts.BranchName); err != nil {
		m.logger.Info().Err(err).Str("branch", opts.BranchName).Msg("could not fetch a branch before restoring its clone")
	}
	if err := m.addOwnClone(ctx, opts.RepoPath, opts.WorktreePath, opts.BranchName, []string{
		keptRefs(opts.BranchName) + opts.BranchName, "refs/remotes/origin/" + opts.BranchName, "refs/remotes/origin/" + opts.BaseBranch,
	}); err != nil {
		return err
	}
	return dropKeptCommits(ctx, opts.RepoPath, opts.BranchName)
}

// dropKeptCommits forgets what keepOwnCloneCommits saved, once the clone has it
// again: left there, it would win over newer commits the next time.
func dropKeptCommits(ctx context.Context, repoPath, branch string) error {
	refs, err := runGit(ctx, repoPath, "for-each-ref", "--format=%(refname)", keptRefs(branch))
	if err != nil {
		return fmt.Errorf("list kept commits: %w", err)
	}
	for ref := range strings.FieldsSeq(refs) {
		if _, err := runGit(ctx, repoPath, "update-ref", "-d", ref); err != nil {
			return fmt.Errorf("drop kept commits: %w", err)
		}
	}
	return nil
}
