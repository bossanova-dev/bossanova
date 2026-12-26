package git

import (
	"context"
	"fmt"
	"io"
	"slices"
	"strings"
)

// saveUnpushedCommits puts the commits that only the local branch holds under a
// new branch name, because the caller is about to point branch at the remote
// one. It does nothing when every commit also lives elsewhere. A branch it
// cannot check is saved as well.
func (m *Manager) saveUnpushedCommits(ctx context.Context, repoPath, branch string, progress io.Writer) error {
	held, checkErr := m.BranchHoldsUnsharedCommits(ctx, repoPath, branch, onceOnRemote(ctx, repoPath, branch))
	if checkErr == nil && !held {
		return nil
	}
	ref := "refs/heads/" + branch
	sha, err := preparedGitOutput(ctx, repoPath, "rev-parse", "--verify", "--short=12", ref)
	if err != nil {
		return fmt.Errorf("read local branch %s: %w", branch, err)
	}
	// The commit names the branch, so opening the same pull request twice
	// cannot save the same work twice.
	saved := branch + "-local-" + strings.TrimSpace(string(sha))
	if _, err := preparedGitOutput(ctx, repoPath, "branch", "--no-track", saved, ref); err != nil {
		return fmt.Errorf("save unpushed commits of %s as %s: %w", branch, saved, err)
	}
	m.logger.Info().AnErr("check_error", checkErr).Str("repo", repoPath).Str("branch", branch).Str("saved_as", saved).
		Msg("kept the unpushed commits of a local branch under a new name")
	if progress != nil {
		_, _ = fmt.Fprintf(progress, "local commits on %s were never pushed; kept them on branch %s\n", branch, saved)
	}
	return nil
}

// maxRemoteReflog bounds how far back onceOnRemote reads.
const maxRemoteReflog = 200

// onceOnRemote are the commits this clone has seen the remote branch at, from
// the reflog of its remote-tracking ref: a commit that a force push replaced
// was pushed. A reflog it cannot read only excludes less, so it can save a
// branch needlessly but never lose one.
func onceOnRemote(ctx context.Context, repoPath, branch string) []string {
	out, err := preparedGitOutput(ctx, repoPath, "reflog", "show", "--format=%H",
		fmt.Sprintf("--max-count=%d", maxRemoteReflog), "refs/remotes/origin/"+branch)
	if err != nil {
		return nil
	}
	shas := strings.Fields(string(out))
	slices.Sort(shas)
	return slices.Compact(shas)
}
