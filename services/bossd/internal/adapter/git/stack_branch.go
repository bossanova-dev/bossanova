package git

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
)

// stackRefPrefix holds, for each branch bossd stacked, the commit its own work
// starts after: the tip of the branch below when it was last moved. A ref
// survives restarts, is shared by every worktree of the clone, and keeps that
// commit from being collected once the branch below is rewritten.
const stackRefPrefix = "refs/bossanova/stack/"

// StackStarts returns, for every branch bossd stacked in repoPath, the commit
// the branch's own work starts after.
func (m *Manager) StackStarts(ctx context.Context, repoPath string) (map[string]string, error) {
	return stackStarts(ctx, repoPath)
}

func stackStarts(ctx context.Context, repoPath string) (map[string]string, error) {
	out, err := runGit(ctx, repoPath, "for-each-ref", "--format=%(objectname) %(refname)", stackRefPrefix)
	if err != nil {
		return nil, fmt.Errorf("read stacked branches: %w", err)
	}
	starts := make(map[string]string)
	for line := range strings.Lines(out) {
		if sha, ref, ok := strings.Cut(strings.TrimSpace(line), " "+stackRefPrefix); ok {
			starts[ref] = sha
		}
	}
	return starts, nil
}

// ClearStackStart forgets that branch was stacked.
func (m *Manager) ClearStackStart(ctx context.Context, repoPath, branch string) error {
	if _, err := runGit(ctx, repoPath, "update-ref", "-d", stackRefPrefix+branch); err != nil {
		return fmt.Errorf("clear stack start of %s: %w", branch, err)
	}
	return nil
}

// MoveBranch replays branch's own commits onto origin/<onto>, pushes the
// result with a lease if origin has the branch, and records where they now
// start. Its own commits are
// those after its recorded start, so commits of a branch below that has since
// been amended, squashed or merged under new SHAs are left behind instead of
// conflicting; a branch with no record starts where it left origin/<from>.
//
// It first follows a remote that rewrote the branch, as GitHub does to every
// branch above a merged one, when all local commits had been pushed. It
// refuses a dirty worktree or unpushed commits it would have to guess about,
// and leaves the branch exactly as it was on any failure. PriorHead is the
// branch as it was found, before a rewrite it followed.
func (m *Manager) MoveBranch(ctx context.Context, worktreePath, branch, from, onto string) (*RebaseResult, error) {
	if branch == "" || from == "" || onto == "" {
		return nil, errors.New("branch, from and onto are required")
	}
	if err := m.verifyCurrentBranch(ctx, worktreePath, branch); err != nil {
		return nil, fmt.Errorf("verify branch before move: %w", err)
	}
	if err := requireClean(ctx, worktreePath); err != nil {
		return nil, err
	}
	for _, b := range slices.Compact([]string{onto, from}) {
		if err := m.FetchBase(ctx, worktreePath, b); err != nil && b == onto {
			return nil, err
		}
	}
	target := "refs/remotes/origin/" + onto
	tip, err := runGit(ctx, worktreePath, "rev-parse", "--verify", target+"^{commit}")
	if err != nil {
		return nil, fmt.Errorf("resolve %s: %w", target, err)
	}
	tip = strings.TrimSpace(tip)
	foundHead, err := runGit(ctx, worktreePath, "rev-parse", "HEAD")
	if err != nil {
		return nil, fmt.Errorf("resolve HEAD: %w", err)
	}
	foundHead = strings.TrimSpace(foundHead)
	foundStart, err := m.ownStart(ctx, worktreePath, branch, from, tip)
	if err != nil {
		return nil, err
	}
	prior, isPushed, err := m.followRemote(ctx, worktreePath, branch)
	if err != nil {
		return nil, err
	}

	res := &RebaseResult{PriorHead: prior, NewHead: prior}
	start, err := m.ownStart(ctx, worktreePath, branch, from, tip)
	if err != nil {
		return nil, err
	}
	// In place means on top of the target and carrying nothing between it and
	// its own work: a branch taken off another contains main all along.
	inPlace, err := m.IsAncestor(ctx, worktreePath, tip, branch)
	if err == nil && inPlace {
		inPlace, err = m.IsAncestor(ctx, worktreePath, start, tip)
	}
	if err != nil {
		return nil, err
	}
	if !inPlace {
		if res, err = m.replay(ctx, worktreePath, branch, prior, target, "--onto", target, start); err != nil {
			return nil, err
		}
		if isPushed {
			if _, err := m.PushWithLease(ctx, worktreePath, branch, prior); err != nil {
				m.forceRestoreTip(ctx, worktreePath, branch, prior, "push of moved branch failed")
				return nil, fmt.Errorf("push moved branch %s: %w", branch, err)
			}
		}
	}
	if _, err := runGit(ctx, worktreePath, "update-ref", stackRefPrefix+branch, tip); err != nil {
		return nil, fmt.Errorf("record stack start of %s: %w", branch, err)
	}
	res.PriorHead = foundHead
	res.IsSameChange = m.sameChange(ctx, worktreePath, foundStart, foundHead, tip, res.NewHead)
	return res, nil
}

// sameChange reports whether two branches change the same text in the same
// surroundings over where each starts. Anything unreadable, or no change at
// all, is not the same.
func (m *Manager) sameChange(ctx context.Context, dir, startA, headA, startB, headB string) bool {
	id := func(start, head string) string {
		diff, err := m.runGitBytes(ctx, dir, nil, "diff", "--binary", "--no-color", "--no-ext-diff", "--no-textconv", start, head, "--")
		if err != nil {
			return ""
		}
		out, err := m.runGitBytes(ctx, dir, bytes.NewReader(diff), "patch-id", "--verbatim")
		if err != nil {
			return ""
		}
		got, _, _ := strings.Cut(string(out), " ")
		return got
	}
	a := id(startA, headA)
	return a != "" && a == id(startB, headB)
}

// ownStart returns the commit branch's own work starts after: its record while
// branch still contains it, else where branch left origin/<from>, or tip once
// that branch is gone.
func (m *Manager) ownStart(ctx context.Context, worktreePath, branch, from, tip string) (string, error) {
	starts, err := m.StackStarts(ctx, worktreePath)
	if err != nil {
		return "", err
	}
	if start := starts[branch]; start != "" {
		if ok, err := m.IsAncestor(ctx, worktreePath, start, branch); err != nil || ok {
			return start, err
		}
	}
	below := "refs/remotes/origin/" + from
	if _, err := runGit(ctx, worktreePath, "rev-parse", "--verify", "--quiet", below); err != nil {
		below = tip
	}
	out, err := runGit(ctx, worktreePath, "merge-base", below, branch)
	if err != nil {
		return "", fmt.Errorf("find where %s left %s: %w", branch, from, err)
	}
	return strings.TrimSpace(out), nil
}

// followRemote returns branch's tip once it equals origin/<branch>, and
// whether origin has the branch at all. When the two differ it takes the
// remote's, but only if the local tip is one the remote-tracking ref has held,
// so nothing unpushed can be dropped.
func (m *Manager) followRemote(ctx context.Context, worktreePath, branch string) (tip string, isPushed bool, err error) {
	local, err := runGit(ctx, worktreePath, "rev-parse", "HEAD")
	if err != nil {
		return "", false, fmt.Errorf("resolve HEAD: %w", err)
	}
	local = strings.TrimSpace(local)
	listed, err := runGit(ctx, worktreePath, "ls-remote", "origin", "refs/heads/"+branch)
	if err != nil {
		return "", false, fmt.Errorf("look for %s on origin: %w", branch, err)
	}
	if strings.TrimSpace(listed) == "" {
		return local, false, nil
	}
	if err := m.FetchBase(ctx, worktreePath, branch); err != nil {
		return "", false, err
	}
	tracking := "refs/remotes/origin/" + branch
	remote, err := runGit(ctx, worktreePath, "rev-parse", "--verify", tracking+"^{commit}")
	if err != nil {
		return "", false, fmt.Errorf("resolve %s: %w", tracking, err)
	}
	if remote = strings.TrimSpace(remote); remote == local {
		return local, true, nil
	}
	held, err := runGit(ctx, worktreePath, "reflog", "show", "--format=%H", tracking)
	if err != nil {
		return "", false, fmt.Errorf("read history of %s: %w", tracking, err)
	}
	if !slices.Contains(strings.Fields(held), local) {
		return "", false, fmt.Errorf("%w: %s has commits origin does not", ErrBranchNotPushed, branch)
	}
	if _, err := runGit(ctx, worktreePath, "reset", "--keep", remote); err != nil {
		return "", false, fmt.Errorf("follow %s: %w", tracking, err)
	}
	m.logger.Info().Str("branch", branch).Str("prior_head", local).Str("new_head", remote).Msg("followed a branch rewritten on the remote")
	return remote, true, nil
}

func requireClean(ctx context.Context, worktreePath string) error {
	dirty, err := runGit(ctx, worktreePath, "status", "--porcelain")
	if err != nil {
		return fmt.Errorf("git status before rebase: %w", err)
	}
	if strings.TrimSpace(dirty) != "" {
		return fmt.Errorf("worktree %s has uncommitted changes; refusing to rebase", worktreePath)
	}
	return nil
}

// replay runs git rebase with args and returns the branch's old and new tip.
// On any failure it puts the branch back on priorHead, with no rebase state
// left: a half-rebased worktree is the one outcome it must never produce.
func (m *Manager) replay(ctx context.Context, worktreePath, branch, priorHead, ontoRef string, args ...string) (*RebaseResult, error) {
	if _, rebaseErr := runGit(ctx, worktreePath, append([]string{"rebase"}, args...)...); rebaseErr != nil {
		// Classify BEFORE unwinding: the unwind erases the on-disk rebase state
		// the detector reads.
		conflicted := rebaseStoppedOnConflict(ctx, worktreePath)
		m.restoreAfterFailedRebase(ctx, worktreePath, branch, priorHead)
		sentinel := ErrRebaseFailed
		if conflicted {
			sentinel = ErrRebaseConflict
		}
		return nil, fmt.Errorf("%w: rebase %s onto %s: %v", sentinel, branch, ontoRef, rebaseErr)
	}
	newHead, err := runGit(ctx, worktreePath, "rev-parse", "HEAD")
	if err != nil {
		// The rebase landed but we cannot name the new tip, so we cannot hand a
		// lease anchor to the push half. Leaving the branch here would leave it
		// rebased-but-unpushed — local ahead of origin on a rewritten history,
		// the permanent wedge this whole path exists to avoid. Unwind.
		m.forceRestoreTip(ctx, worktreePath, branch, priorHead, "resolving HEAD after rebase failed")
		return nil, fmt.Errorf("resolve HEAD after rebase: %w", err)
	}
	return &RebaseResult{PriorHead: priorHead, NewHead: strings.TrimSpace(newHead)}, nil
}
