package server

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"connectrpc.com/connect"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/kit/vcs"
	"github.com/recurser/bossalib/models"
	"github.com/recurser/bossd/internal/domain"
	"github.com/recurser/bossd/internal/prstack"
	"github.com/recurser/bossd/internal/session"
)

// stackBranches moves a stacked session's branch and remembers which branches
// bossd stacked. A branch it did not stack is never treated as part of one: a
// pull request aimed at a shared integration branch looks the same on GitHub.
type stackBranches interface {
	StackStarts(ctx context.Context, repoPath string) (map[string]string, error)
	ClearStackStart(ctx context.Context, repoPath, branch string) error
	MoveBranch(ctx context.Context, worktreePath, branch, from, onto string) (*domain.RebaseResult, error)
	SplitBranch(ctx context.Context, worktreePath, branch, base, next string) (string, error)
	UndoSplit(ctx context.Context, worktreePath, branch, next string) error
	FoldBranch(ctx context.Context, worktreePath, branch, below string) error
}

// stackChange answers the parts of an UpdateSession that change what the
// session's pull request is based on.
func (s *Server) stackChange(ctx context.Context, msg *pb.UpdateSessionRequest) error {
	switch {
	case msg.GetStackOn() != nil:
		return s.stackRequest(ctx, msg.Id, msg.GetStackOn())
	case msg.GetSplit() != nil:
		return s.splitRequest(ctx, msg.Id, msg.GetSplit())
	case msg.GetFold() != nil:
		return s.foldRequest(ctx, msg.Id, msg.GetFold())
	case msg.GetSameCode() != nil:
		return s.sameCodeRequest(ctx, msg.Id, msg.GetSameCode())
	}
	return nil
}

// stackRequest answers UpdateSession's stack_on.
func (s *Server) stackRequest(ctx context.Context, sessionID string, req *pb.StackOnRequest) error {
	sess, repo, err := s.sessionToStack(ctx, sessionID)
	if err != nil {
		return err
	}
	prs, err := s.provider.ListOpenPRs(ctx, repo.OriginURL)
	if err != nil {
		return connect.NewError(connect.CodeUnavailable, fmt.Errorf("list open pull requests: %w", err))
	}
	var below prstack.Parent
	var onto string
	if n := int(req.GetPrNumber()); n != 0 {
		if below, err = openPRToStackOn(prs, sess, n); err != nil {
			return err
		}
		onto = below.HeadBranch
	} else {
		starts, err := s.stackBranches.StackStarts(ctx, repo.LocalPath)
		if err != nil {
			return connect.NewError(connect.CodeInternal, err)
		}
		onto = stackGround(prs, starts, sess, repo.DefaultBaseBranch)
	}
	if err := s.mayChangeBranch(ctx, sess, req.GetCallerSessionId()); err != nil {
		return err
	}
	if err := s.stackOn(ctx, repo, sess, below.Number, onto); err != nil {
		return stackError(err)
	}
	if below.Number == 0 {
		s.leaveSameCode(ctx, sess.ID)
	}
	return nil
}

// sessionToStack reads the session a stack change is about, and its repo.
func (s *Server) sessionToStack(ctx context.Context, sessionID string) (*models.Session, *models.Repo, error) {
	if s.stackBranches == nil || s.lifecycle == nil {
		return nil, nil, connect.NewError(connect.CodeUnavailable, errors.New("stacking is not available on this daemon"))
	}
	// The PR a new session opens in the background would otherwise land on the
	// base this is about to replace.
	if err := s.lifecycle.WaitForBackgroundDraftPR(ctx, sessionID); err != nil {
		return nil, nil, connect.NewError(connect.CodeUnavailable, fmt.Errorf("wait for the session's pull request: %w", err))
	}
	sess, err := s.sessions.Get(ctx, sessionID)
	if err != nil {
		return nil, nil, connect.NewError(connect.CodeNotFound, fmt.Errorf("session not found: %w", err))
	}
	repo, err := s.repos.Get(ctx, sess.RepoID)
	if err != nil {
		return nil, nil, connect.NewError(connect.CodeInternal, fmt.Errorf("get repo: %w", err))
	}
	if sess.IsOpenedOutside {
		return nil, nil, connect.NewError(connect.CodeFailedPrecondition, errors.New("this pull request was opened outside Bossanova, which only stacks its own"))
	}
	return sess, repo, nil
}

// mayChangeBranch refuses to move sess's branch under an agent at work, unless
// that agent asks.
func (s *Server) mayChangeBranch(ctx context.Context, sess *models.Session, callerID string) error {
	if callerID == sess.ID {
		return nil
	}
	if busy := s.busyChatStatus(ctx, sess.ID); busy != "" {
		return connect.NewError(connect.CodeFailedPrecondition, fmt.Errorf("this session's agent is still at work (%s); try again when the turn has finished", busy))
	}
	return nil
}

// stackError tells what the caller can put right from what it cannot.
func stackError(err error) error {
	var said *connect.Error
	if err == nil || errors.As(err, &said) {
		return err
	}
	for _, own := range []error{domain.ErrRebaseConflict, domain.ErrBranchNotPushed, domain.ErrNothingToSplit} {
		if errors.Is(err, own) {
			return connect.NewError(connect.CodeFailedPrecondition, err)
		}
	}
	return connect.NewError(connect.CodeInternal, err)
}

// prsByHead indexes open PRs by their head branch.
func prsByHead(prs []vcs.PRSummary) map[string]vcs.PRSummary {
	byHead := make(map[string]vcs.PRSummary, len(prs))
	for _, pr := range prs {
		byHead[pr.HeadBranch] = pr
	}
	return byHead
}

// stackGround returns the branch the stack sess is in was built on, which may
// be one where work is collected first, or fallback when it is in none.
func stackGround(prs []vcs.PRSummary, starts map[string]string, sess *models.Session, fallback string) string {
	byHead := prsByHead(prs)
	branch, base := sess.BranchName, sess.BaseBranch
	for range prs {
		if starts[branch] == "" {
			break
		}
		below, ok := byHead[base]
		if !ok {
			break
		}
		branch, base, fallback = below.HeadBranch, below.BaseBranch, below.BaseBranch
	}
	return fallback
}

// openPRToStackOn finds the open PR number in prs and refuses one that sits on
// sess's own branch, directly or further up.
func openPRToStackOn(prs []vcs.PRSummary, sess *models.Session, number int) (prstack.Parent, error) {
	byHead := prsByHead(prs)
	at := slices.IndexFunc(prs, func(pr vcs.PRSummary) bool { return pr.Number == number })
	if at < 0 {
		return prstack.Parent{}, connect.NewError(connect.CodeFailedPrecondition, fmt.Errorf("#%d is not an open pull request of this repository", number))
	}
	below := prs[at]
	for range prs {
		if below.HeadBranch == sess.BranchName {
			return prstack.Parent{}, connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("#%d already needs this session's changes, so this session cannot be stacked on it", number))
		}
		next, ok := byHead[below.BaseBranch]
		if !ok {
			break
		}
		below = next
	}
	return prstack.Parent{Number: number, HeadBranch: prs[at].HeadBranch, HeadSHA: prs[at].HeadSHA}, nil
}

// stackOn moves sess's branch and PR onto the branch onto, which is the head of
// the open PR below, or the ground of a stack when below is 0. The branch is pushed before the PR changes
// its base, so a failure in between leaves a PR that merely shows more
// commits, which the keeper or a second call finishes.
func (s *Server) stackOn(ctx context.Context, repo *models.Repo, sess *models.Session, below int, onto string) error {
	release, err := s.acquireRepoMerge(ctx, repo.ID)
	if err != nil {
		return err
	}
	defer release()
	if err := s.checkBaseUnchanged(ctx, sess); err != nil {
		return err
	}
	from := sessionBaseBranch(sess, repo.DefaultBaseBranch)
	res, err := s.stackBranches.MoveBranch(ctx, sess.WorktreePath, sess.BranchName, from, onto)
	if err != nil {
		return err
	}
	s.keepReview(ctx, repo, sess, res)
	stacker, canStack := s.provider.(vcs.PRStacker)
	if canStack && sess.PRNumber != nil {
		status, err := s.provider.GetPRStatus(ctx, repo.OriginURL, *sess.PRNumber)
		if err != nil {
			return fmt.Errorf("read PR #%d: %w", *sess.PRNumber, err)
		}
		if status.BaseBranch != onto {
			if err := stacker.SetPRBase(ctx, repo.OriginURL, *sess.PRNumber, onto); err != nil {
				return err
			}
		}
	}
	if err := s.recordBase(ctx, repo, sess, onto, below != 0); err != nil {
		return err
	}
	if canStack && sess.PRNumber != nil && below != 0 {
		if err := stacker.JoinStack(ctx, repo.OriginURL, below, *sess.PRNumber); err != nil && !errors.Is(err, vcs.ErrStacksUnsupported) {
			// The two are stacked either way; the keeper asks GitHub again.
			s.logger.Warn().Err(err).Str("session_id", sess.ID).Int("below", below).Msg("stack: link on GitHub failed")
		}
	}
	return nil
}

// keepReview marks a moved branch as reviewed by its build when it was so
// before and its own change is the same. Its checks still run again. A failure
// only costs a second review.
func (s *Server) keepReview(ctx context.Context, repo *models.Repo, sess *models.Session, res *domain.RebaseResult) {
	poster, ok := s.provider.(vcs.CommitStatusPoster)
	if !ok || s.displayTracker == nil || !res.IsSameChange || res.NewHead == res.PriorHead {
		return
	}
	entry := s.displayTracker.Get(sess.ID)
	if entry == nil || entry.ReceiptHeadSHA != res.PriorHead {
		return
	}
	if err := poster.PostCommitStatus(ctx, repo.OriginURL, res.NewHead, vcs.CommitStatus{
		Context:     vcs.BuildReceiptContext,
		State:       "success",
		Description: session.CarriedReceiptDescription(res.PriorHead, entry.ReceiptUnreviewed),
	}); err != nil {
		s.logger.Warn().Err(err).Str("session_id", sess.ID).Msg("stack: keep the review on a moved branch failed")
	}
}

// recordBase stores the branch sess is now based on, and forgets that it was
// stacked unless isStacked.
func (s *Server) recordBase(ctx context.Context, repo *models.Repo, sess *models.Session, base string, isStacked bool) error {
	if sess.BaseBranch != base {
		if _, err := s.sessions.Update(ctx, sess.ID, domain.UpdateSessionParams{BaseBranch: &base}); err != nil {
			return fmt.Errorf("record base branch: %w", err)
		}
	}
	if !isStacked {
		if err := s.stackBranches.ClearStackStart(ctx, repo.LocalPath, sess.BranchName); err != nil {
			return err
		}
	}
	// The branch was pushed, so what was read about its PR is out of date.
	if inv, ok := s.provider.(vcs.ReadInvalidator); ok && sess.PRNumber != nil {
		inv.InvalidatePR(repo.OriginURL, *sess.PRNumber)
	}
	s.notifySessionUpdated(ctx, sess.ID)
	return nil
}

// stackedOnOpenPR refuses to merge a session stacked on a PR that is still
// open. GitHub refuses this itself only inside one of its own stacks; anywhere
// else it would merge into the other PR's branch.
func (s *Server) stackedOnOpenPR(ctx context.Context, repo *models.Repo, sess *models.Session, liveBase string) error {
	if s.stackBranches == nil || s.stacks == nil || sess.PRNumber == nil || liveBase == repo.DefaultBaseBranch {
		return nil
	}
	r, ok := s.stacks.Stack(sess.ID)
	if !ok {
		return nil
	}
	below := baseParent(r)
	if below == nil || below.HeadBranch != liveBase {
		return nil
	}
	starts, err := s.stackBranches.StackStarts(ctx, repo.LocalPath)
	if err != nil {
		return connect.NewError(connect.CodeInternal, err)
	}
	if starts[sess.BranchName] == "" {
		return nil
	}
	return connect.NewError(connect.CodeFailedPrecondition, &vcs.StackedBelowError{PR: *sess.PRNumber, Below: []int{below.Number}})
}

// baseParent returns the open PR whose branch is r's base, or nil.
func baseParent(r prstack.Result) *prstack.Parent {
	for i := range r.StackedOn {
		if r.StackedOn[i].IsBaseBranch {
			return &r.StackedOn[i]
		}
	}
	return nil
}
