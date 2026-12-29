package git

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strings"
)

// TrialConflicts merges each pair of heads that change a common file, in
// memory only, and returns the pairs that conflict. It touches no worktree, ref
// or index. A pair that cannot be tried counts as conflicting: the order it
// leads to is merely more careful than it had to be.
func (m *Manager) TrialConflicts(ctx context.Context, repoPath, base string, heads []string) ([][2]string, error) {
	m.fetchMissingCommits(ctx, repoPath, heads)
	changed := make(map[string]map[string]bool, len(heads))
	for _, head := range heads {
		out, err := m.runGitBytes(ctx, repoPath, nil, "diff", "--name-only", "--no-renames", "-z", "refs/remotes/origin/"+base+"..."+head, "--")
		if err != nil {
			return nil, fmt.Errorf("list files changed by %s: %w", head, err)
		}
		files := make(map[string]bool)
		for name := range strings.SplitSeq(string(out), "\x00") {
			if name != "" {
				files[name] = true
			}
		}
		changed[head] = files
	}
	var conflicts [][2]string
	for i, a := range heads {
		for _, b := range heads[i+1:] {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			if !overlaps(changed[a], changed[b]) {
				continue
			}
			_, err := m.runGitBytes(ctx, repoPath, nil, "merge-tree", "--write-tree", "--name-only", "--no-messages", a, b)
			if err == nil {
				continue
			}
			// 1 is a conflict; anything else is a merge git could not try.
			if exit, ok := errors.AsType[*exec.ExitError](err); !ok || exit.ExitCode() != 1 {
				m.logger.Warn().Err(err).Str("a", a).Str("b", b).Msg("trial merge failed; counted as a conflict")
			}
			conflicts = append(conflicts, [2]string{a, b})
		}
	}
	return conflicts, nil
}

func overlaps(a, b map[string]bool) bool {
	for name := range a {
		if b[name] {
			return true
		}
	}
	return false
}

// IsSameChange reports whether two versions of a branch make the same change to
// the branch it merges into, whatever they are based on.
func (m *Manager) IsSameChange(ctx context.Context, repoPath, base, headA, headB string) bool {
	if headA == headB {
		return true
	}
	m.fetchMissingCommits(ctx, repoPath, []string{headA, headB})
	start := func(head string) string {
		out, err := runGit(ctx, repoPath, "merge-base", "refs/remotes/origin/"+base, head)
		if err != nil {
			return ""
		}
		return strings.TrimSpace(out)
	}
	a, b := start(headA), start(headB)
	return a != "" && b != "" && m.sameChange(ctx, repoPath, a, headA, b, headB)
}
