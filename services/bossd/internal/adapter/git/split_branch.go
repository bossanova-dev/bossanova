package git

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/recurser/bossd/internal/domain"
)

// SplitBranch ends branch's work at its latest commit and checks out a new
// branch there for what comes next, recorded as stacked on it. The new branch
// is named after next, or a free name like it, and returned. Uncommitted files
// go along. branch must be pushed: its pull request is finished without this
// worktree.
func (m *Manager) SplitBranch(ctx context.Context, worktreePath, branch, base, next string) (string, error) {
	if err := m.verifyCurrentBranch(ctx, worktreePath, branch); err != nil {
		return "", fmt.Errorf("verify branch before split: %w", err)
	}
	if err := m.FetchBase(ctx, worktreePath, branch); err != nil {
		return "", fmt.Errorf("%w: %w", ErrBranchNotPushed, err)
	}
	tips, err := runGit(ctx, worktreePath, "rev-parse", "HEAD", "refs/remotes/origin/"+branch)
	if err != nil {
		return "", fmt.Errorf("compare %s with origin: %w", branch, err)
	}
	tip := strings.Fields(tips)
	if len(tip) != 2 || tip[0] != tip[1] {
		return "", fmt.Errorf("%w: push %s first", ErrBranchNotPushed, branch)
	}
	own, err := runGit(ctx, worktreePath, "diff", "--name-only", "refs/remotes/origin/"+base+"...HEAD")
	if err != nil {
		return "", fmt.Errorf("read the change of %s: %w", branch, err)
	}
	if strings.TrimSpace(own) == "" {
		return "", domain.ErrNothingToSplit
	}
	name, err := m.availableNewBranchName(ctx, worktreePath, next, true)
	if err != nil {
		return "", err
	}
	if _, err := runGit(ctx, worktreePath, "switch", "--no-track", "-c", name); err != nil {
		return "", fmt.Errorf("start %s: %w", name, err)
	}
	if _, err := runGit(ctx, worktreePath, "update-ref", stackRefPrefix+name, tip[0]); err != nil {
		return "", errors.Join(fmt.Errorf("record stack start of %s: %w", name, err), m.UndoSplit(ctx, worktreePath, branch, name))
	}
	return name, nil
}

// UndoSplit takes back a SplitBranch nothing was committed after.
func (m *Manager) UndoSplit(ctx context.Context, worktreePath, branch, next string) error {
	if _, err := runGit(ctx, worktreePath, "switch", branch); err != nil {
		return fmt.Errorf("go back to %s: %w", branch, err)
	}
	return m.dropBranch(ctx, worktreePath, next)
}

// FoldBranch moves the commits of branch, checked out in worktreePath and on
// top of below, to below itself and pushes it. GitHub then counts branch's pull
// request as merged into below. No other worktree may have below checked out.
func (m *Manager) FoldBranch(ctx context.Context, worktreePath, branch, below string) error {
	if err := m.verifyCurrentBranch(ctx, worktreePath, branch); err != nil {
		return fmt.Errorf("verify branch before fold: %w", err)
	}
	isOnTop, err := m.IsAncestor(ctx, worktreePath, "refs/remotes/origin/"+below, "HEAD")
	if err != nil {
		return err
	}
	if !isOnTop {
		return fmt.Errorf("%s is not on top of origin/%s", branch, below)
	}
	if _, err := runGit(ctx, worktreePath, "switch", "--no-track", "-C", below); err != nil {
		return fmt.Errorf("go back to %s: %w", below, err)
	}
	if err := m.Push(ctx, worktreePath, below); err != nil {
		return err
	}
	return m.dropBranch(ctx, worktreePath, branch)
}

// dropBranch deletes a local branch and the record that it was stacked.
func (m *Manager) dropBranch(ctx context.Context, dir, branch string) error {
	if _, err := runGit(ctx, dir, "branch", "-D", branch); err != nil {
		return fmt.Errorf("delete %s: %w", branch, err)
	}
	return m.ClearStackStart(ctx, dir, branch)
}
