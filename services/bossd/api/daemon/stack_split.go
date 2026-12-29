package server

import (
	"context"
	"errors"
	"fmt"
	"regexp"

	"connectrpc.com/connect"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/kit/safego"
	"github.com/recurser/bossalib/kit/vcs"
	"github.com/recurser/bossalib/machine"
	"github.com/recurser/bossalib/models"
	"github.com/recurser/bossd/internal/domain"
	"github.com/recurser/bossd/internal/session"
)

// maxOwnParts is how many parts an agent splits its work into by itself.
const maxOwnParts = 4

var partSuffix = regexp.MustCompile(`-\d+$`)

// splitRequest ends the session's pull request and opens the next one on top of
// it. The session goes on in the next one, so its chat never moves; the finished
// one gets a session of its own, which is repaired, reviewed and merged as any
// other.
func (s *Server) splitRequest(ctx context.Context, sessionID string, req *pb.SplitSessionRequest) error {
	if req.GetFinishedTitle() == "" {
		return connect.NewError(connect.CodeInvalidArgument, errors.New("say what the finished part does"))
	}
	sess, repo, err := s.sessionToStack(ctx, sessionID)
	if err != nil {
		return err
	}
	if sess.PRNumber == nil {
		return connect.NewError(connect.CodeFailedPrecondition, errors.New("this session has no pull request to end yet"))
	}
	split, err := s.splitFrom(ctx, sess)
	if err != nil {
		return stackError(err)
	}
	if len(split)+1 >= maxOwnParts && !req.GetIsAskedFor() {
		return connect.NewError(connect.CodeFailedPrecondition, fmt.Errorf("this work is in %d parts already; go on in this one unless a person asked for more", len(split)+1))
	}
	if err := s.mayChangeBranch(ctx, sess, req.GetCallerSessionId()); err != nil {
		return err
	}
	if err := s.splitOff(ctx, repo, sess, req.GetFinishedTitle(), len(split)); err != nil {
		return stackError(err)
	}
	if err := s.lifecycle.OpenDraftPR(ctx, sess.ID); err != nil {
		return stackError(fmt.Errorf("open the next pull request: %w", err))
	}
	// With no pull request the session says why; the keeper links it later.
	next, err := s.sessions.Get(ctx, sess.ID)
	if err != nil {
		return stackError(err)
	}
	if stacker, ok := s.provider.(vcs.PRStacker); ok && next.PRNumber != nil {
		if err := stacker.JoinStack(ctx, repo.OriginURL, *sess.PRNumber, *next.PRNumber); err != nil && !errors.Is(err, vcs.ErrStacksUnsupported) {
			s.logger.Warn().Err(err).Str("session_id", sess.ID).Msg("split: link on GitHub failed")
		}
	}
	return nil
}

// splitFrom lists the sessions of the parts sess has finished.
func (s *Server) splitFrom(ctx context.Context, sess *models.Session) ([]*models.Session, error) {
	all, err := s.sessions.List(ctx, sess.RepoID)
	if err != nil {
		return nil, fmt.Errorf("list sessions: %w", err)
	}
	var parts []*models.Session
	for _, other := range all {
		if other.SplitFromSessionID != nil && *other.SplitFromSessionID == sess.ID {
			parts = append(parts, other)
		}
	}
	return parts, nil
}

// splitOff moves sess to a new branch and gives the old one, with its pull
// request, to a new session. A failure leaves everything as it was.
func (s *Server) splitOff(ctx context.Context, repo *models.Repo, sess *models.Session, title string, earlier int) error {
	release, err := s.acquireRepoMerge(ctx, repo.ID)
	if err != nil {
		return err
	}
	defer release()
	if err := s.checkBaseUnchanged(ctx, sess); err != nil {
		return err
	}
	name := sess.BranchName
	if earlier > 0 {
		name = partSuffix.ReplaceAllString(name, "")
	}
	next, err := s.stackBranches.SplitBranch(ctx, sess.WorktreePath, sess.BranchName, sessionBaseBranch(sess, repo.DefaultBaseBranch), fmt.Sprintf("%s-%d", name, earlier+2))
	if err != nil {
		return err
	}
	undo := func(cause error) error {
		back := context.WithoutCancel(ctx)
		_, err := s.sessions.Update(back, sess.ID, onPart(sess.BranchName, sess.BaseBranch, sess.PRNumber, sess.PRURL))
		return errors.Join(cause, err, s.stackBranches.UndoSplit(back, sess.WorktreePath, sess.BranchName, next))
	}
	if _, err := s.sessions.Update(ctx, sess.ID, onPart(next, sess.BranchName, nil, nil)); err != nil {
		return undo(fmt.Errorf("record the next part: %w", err))
	}
	part, err := s.startPart(ctx, sess, title)
	if err != nil {
		return undo(fmt.Errorf("start a session for the finished part: %w", err))
	}
	from := &sess.ID
	if _, err := s.sessions.Update(ctx, part, domain.UpdateSessionParams{SplitFromSessionID: &from}); err != nil {
		s.logger.Warn().Err(err).Str("session_id", part).Msg("split: record where a part came from failed")
	}
	s.finishPart(ctx, repo, *sess.PRNumber, title)
	s.partChanged(ctx, repo, sess)
	s.notifySessionUpdated(ctx, part)
	return nil
}

// onPart puts a session on another pull request, with nothing left of what was
// known about the last one.
func onPart(branch, base string, pr *int, url *string) domain.UpdateSessionParams {
	state, zero := int(machine.ImplementingPlan), 0
	var none *string
	return domain.UpdateSessionParams{
		BranchName: &branch, BaseBranch: &base, PRNumber: &pr, PRURL: &url, State: &state,
		LastCheckState: &zero, LastCheckStateHeadSHA: &none, LastCheckStateAt: &none, LastObservedReviewState: &zero,
		AttemptCount: &zero, LastAttemptHeadSHA: &none, LastRepairAttemptCount: &zero, BlockedReason: &none,
	}
}

// startPart creates the session that looks after sess's finished pull request,
// and returns once it owns it. Its worktree is prepared in the background.
func (s *Server) startPart(ctx context.Context, sess *models.Session, title string) (string, error) {
	pr := clampInt32(*sess.PRNumber)
	accepted, ended := make(chan string, 1), make(chan error, 1)
	safego.Go(s.logger, func() {
		ended <- s.StreamCreateSession(context.WithoutCancel(ctx), &pb.CreateSessionRequest{
			RepoId: sess.RepoID, Title: title, PrNumber: &pr, AgentName: &sess.AgentName, Model: &sess.Model, AccountId: sess.AccountID,
		}, func(resp *pb.CreateSessionResponse) error {
			if created := resp.GetSessionCreated(); created != nil {
				select {
				case accepted <- created.GetSession().GetId():
				default:
				}
			}
			return nil
		})
	})
	select {
	case id := <-accepted:
		return id, nil
	case err := <-ended:
		return "", err
	case <-ctx.Done():
		return "", ctx.Err()
	}
}

// finishPart names a finished pull request and puts it up for review. The
// ticket goes to the part above: it is done when the last part merges, and two
// open pull requests on one ticket keep verify from telling them apart.
func (s *Server) finishPart(ctx context.Context, repo *models.Repo, pr int, title string) {
	warn := func(err error, what string) {
		if err != nil {
			s.logger.Warn().Err(err).Int("pr", pr).Msg("split: " + what + " failed")
		}
	}
	warn(s.provider.UpdatePRTitle(ctx, repo.OriginURL, pr, title), "name the finished pull request")
	if status, err := s.provider.GetPRStatus(ctx, repo.OriginURL, pr); err != nil {
		warn(err, "read the finished pull request")
	} else {
		s.writePRBody(ctx, repo, pr, status.Body, session.WithoutTicket(status.Body))
	}
	warn(s.provider.MarkReadyForReview(ctx, repo.OriginURL, pr), "put the finished pull request up for review")
}

func (s *Server) writePRBody(ctx context.Context, repo *models.Repo, pr int, was, body string) {
	updater, ok := s.provider.(vcs.PRBodyUpdater)
	if !ok || body == was {
		return
	}
	if err := updater.UpdatePRBody(ctx, repo.OriginURL, pr, body); err != nil {
		s.logger.Warn().Err(err).Int("pr", pr).Msg("stack: move the ticket failed")
	}
}

// partChanged drops what is shown of the pull request sess was on.
func (s *Server) partChanged(ctx context.Context, repo *models.Repo, sess *models.Session) {
	if s.displayTracker != nil {
		s.displayTracker.Remove(sess.ID)
	}
	if inv, ok := s.provider.(vcs.ReadInvalidator); ok && sess.PRNumber != nil {
		inv.InvalidatePR(repo.OriginURL, *sess.PRNumber)
	}
	s.notifySessionUpdated(ctx, sess.ID)
}

// foldRequest makes one pull request of the session's parts again, down to the
// lowest one still open.
func (s *Server) foldRequest(ctx context.Context, sessionID string, req *pb.FoldSessionRequest) error {
	sess, repo, err := s.sessionToStack(ctx, sessionID)
	if err != nil {
		return err
	}
	if err := s.mayChangeBranch(ctx, sess, req.GetCallerSessionId()); err != nil {
		return err
	}
	for folded := 0; ; folded++ {
		part, err := s.partBelow(ctx, repo, sess)
		if err != nil {
			return stackError(err)
		}
		if part == nil {
			if folded == 0 {
				return connect.NewError(connect.CodeFailedPrecondition, errors.New("this session's work is one pull request already"))
			}
			return nil
		}
		if err := s.foldOnto(ctx, repo, sess, part); err != nil {
			return stackError(err)
		}
		if sess, err = s.sessions.Get(ctx, sess.ID); err != nil {
			return stackError(err)
		}
	}
}

// partBelow returns the session of the part sess is stacked on while its pull
// request is open, or nil.
func (s *Server) partBelow(ctx context.Context, repo *models.Repo, sess *models.Session) (*models.Session, error) {
	parts, err := s.splitFrom(ctx, sess)
	if err != nil {
		return nil, err
	}
	for _, part := range parts {
		if part.ArchivedAt != nil || part.PRNumber == nil || part.BranchName != sess.BaseBranch {
			continue
		}
		prs, err := s.provider.ListOpenPRs(ctx, repo.OriginURL)
		if err != nil {
			return nil, fmt.Errorf("list open pull requests: %w", err)
		}
		if _, isOpen := prsByHead(prs)[part.BranchName]; isOpen {
			return part, nil
		}
	}
	return nil, nil
}

// foldOnto puts sess's work on the pull request of the part below, whose
// session goes. GitHub closes sess's own as merged once the push arrives, so
// the session is off it by then: a merged session is archived.
func (s *Server) foldOnto(ctx context.Context, repo *models.Repo, sess, part *models.Session) error {
	release, err := s.acquireRepoMerge(ctx, repo.ID)
	if err != nil {
		return err
	}
	defer release()
	if err := s.partIsIdle(ctx, repo, part); err != nil {
		return err
	}
	if _, err := s.stackBranches.MoveBranch(ctx, sess.WorktreePath, sess.BranchName, part.BranchName, part.BranchName); err != nil {
		return err
	}
	// From here on it is finished even if the caller goes away.
	ctx = context.WithoutCancel(ctx)
	if err := s.ArchiveSessionAndNotify(ctx, part.ID); err != nil {
		return err
	}
	var none *string
	if _, err := s.sessions.Update(ctx, part.ID, domain.UpdateSessionParams{SplitFromSessionID: &none}); err != nil {
		return fmt.Errorf("forget the part: %w", err)
	}
	if _, err := s.sessions.Update(ctx, sess.ID, onPart(part.BranchName, part.BaseBranch, part.PRNumber, part.PRURL)); err != nil {
		return fmt.Errorf("record the pull request: %w", err)
	}
	if err := s.stackBranches.FoldBranch(ctx, sess.WorktreePath, sess.BranchName, part.BranchName); err != nil {
		return err
	}
	if status, err := s.provider.GetPRStatus(ctx, repo.OriginURL, *part.PRNumber); err == nil {
		title, body := session.WithTicket(sess, sess.Title, status.Body)
		if err := s.provider.UpdatePRTitle(ctx, repo.OriginURL, *part.PRNumber, title); err != nil {
			s.logger.Warn().Err(err).Int("pr", *part.PRNumber).Msg("fold: name the pull request failed")
		}
		s.writePRBody(ctx, repo, *part.PRNumber, status.Body, body)
	}
	s.partChanged(ctx, repo, sess)
	return nil
}

// partIsIdle refuses to end a part's session while something there is unsaved
// or under way.
func (s *Server) partIsIdle(ctx context.Context, repo *models.Repo, part *models.Session) error {
	refuse := func(why string) error {
		return connect.NewError(connect.CodeFailedPrecondition, fmt.Errorf("#%d %s; try again in a while", *part.PRNumber, why))
	}
	if part.State == machine.CreatingWorktree || part.WorktreePath == "" {
		return refuse("is still being set up")
	}
	if busy := s.busyChatStatus(ctx, part.ID); busy != "" {
		return refuse("has an agent at work (" + busy + ")")
	}
	dirty, err := s.worktrees.Status(ctx, part.WorktreePath)
	if err != nil {
		return fmt.Errorf("read the part's worktree: %w", err)
	}
	unpushed, err := s.worktrees.BranchHoldsUnsharedCommits(ctx, repo.LocalPath, part.BranchName, nil)
	if err != nil {
		return fmt.Errorf("compare the part's branch with origin: %w", err)
	}
	if dirty != "" || unpushed {
		return refuse("has changes that are not pushed")
	}
	return nil
}
