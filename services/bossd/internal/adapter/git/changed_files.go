package git

import (
	"context"
	"fmt"
	"slices"
	"strings"
)

// ChangedFiles lists the files branch has changed since it left base, and which
// of them are not committed yet.
func (m *Manager) ChangedFiles(ctx context.Context, worktreePath, branch, base string) (changed, uncommitted []string, err error) {
	start, err := m.ownStart(ctx, worktreePath, branch, base, "HEAD")
	if err != nil {
		return nil, nil, err
	}
	read := func(args ...string) []string {
		if err != nil {
			return nil
		}
		// --no-optional-locks: an agent may be running git in here.
		out, runErr := m.runGitBytes(ctx, worktreePath, nil, append([]string{"--no-optional-locks"}, args...)...)
		if runErr != nil {
			err = fmt.Errorf("list changed files: %w", runErr)
			return nil
		}
		return strings.FieldsFunc(string(out), func(r rune) bool { return r == 0 })
	}
	untracked := read("ls-files", "--others", "--exclude-standard", "-z")
	uncommitted = append(read("diff", "--name-only", "--no-renames", "-z", "HEAD", "--"), untracked...)
	changed = append(read("diff", "--name-only", "--no-renames", "-z", start, "--"), untracked...)
	slices.Sort(changed)
	slices.Sort(uncommitted)
	return changed, uncommitted, err
}
