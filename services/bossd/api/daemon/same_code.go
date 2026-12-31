package server

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"
	"time"

	"connectrpc.com/connect"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/kit/safego"
	"github.com/recurser/bossalib/kit/vcs"
	"github.com/recurser/bossalib/machine"
	"github.com/recurser/bossalib/models"
	"github.com/recurser/bossd/internal/domain"
	"github.com/recurser/bossd/internal/samecode"
	"github.com/recurser/bossd/internal/session"
)

const (
	// workReadFor and idleWorkReadFor are how long what a session changed is
	// taken as read, while its agent works and while it does not.
	workReadFor     = 2 * time.Minute
	idleWorkReadFor = 10 * time.Minute
	// freshWork is how old the last commit of a session that is not at work may
	// be for another one to be stacked on it: an attempt nobody came back to
	// must not hold up a new one.
	freshWork = 3 * 24 * time.Hour
	// tellAgentTimeout bounds typing one message into an agent's terminal.
	tellAgentTimeout = time.Minute
)

// workReader reads what a session has changed so far.
type workReader interface {
	OwnWork(ctx context.Context, worktreePath, branch, base string) (samecode.Work, error)
}

// sameCodeStore keeps what was decided about two sessions.
type sameCodeStore interface {
	Upsert(ctx context.Context, p domain.SameCodePair) error
	List(ctx context.Context) ([]domain.SameCodePair, error)
	Delete(ctx context.Context, sessionID, otherSessionID string) error
}

// sameCodeState finds sessions that change the same function, and stacks the
// newer one on the older one.
type sameCodeState struct {
	works         workReader
	sameCodeStore sameCodeStore
	// tellAgent types text into a chat, and reports whether it got there.
	tellAgent func(ctx context.Context, chatID, text string) bool

	sameCodeMu sync.Mutex
	workRead   map[string]readWork
	// sameCodeFound holds, by newer session, what a person is to decide about.
	// That can be a move Bossanova had decided on, see finishSameCode.
	sameCodeFound map[string]domain.SameCodePair
	// sameCodePairs mirrors the store, which only this process writes; nil
	// until it is read.
	sameCodePairs map[sameCodeKey]domain.SameCodePair
	// sameCodeTried holds the head a move ran into a conflict at.
	sameCodeTried map[string]string
	// sameCodeReviewed holds the sessions whose pull request was reviewed. That
	// does not end, so it is read from GitHub only until it is so.
	sameCodeReviewed map[string]bool
}

type sameCodeKey struct{ newer, older string }

type readWork struct {
	work  samecode.Work
	until time.Time
}

// SetSameCode turns on finding sessions that change the same function. Call it
// before serving.
func (s *Server) SetSameCode(works workReader, store sameCodeStore) {
	s.works, s.sameCodeStore = works, store
	s.tellAgent = s.typeToAgent
}

// typeToAgent sends text to a chat as the daemon's own message.
func (s *Server) typeToAgent(ctx context.Context, chatID, text string) bool {
	ctx, cancel := context.WithTimeout(WithAutomatedSend(ctx), tellAgentTimeout)
	defer cancel()
	res, err := s.SendChatMessage(ctx, connect.NewRequest(&pb.SendChatMessageRequest{
		AgentSessionId: chatID, Message: text, Submit: true, WakeIfAsleep: true, ShouldHoldIfBlocked: true,
	}))
	if err != nil {
		s.logger.Warn().Err(err).Str("chat", chatID).Msg("same code: tell an agent failed")
		return false
	}
	return res.Msg.GetDelivered() || res.Msg.GetDeliveryState() == pb.SendChatMessageResponse_DELIVERY_STATE_HELD
}

// keepSameCode looks for sessions of repo that change the same function, and
// finishes the moves that were decided on.
func (s *Server) keepSameCode(ctx context.Context, repo *models.Repo) {
	if s.works == nil || s.sameCodeStore == nil {
		return
	}
	// The pass before this one may have stacked some.
	sessions, err := s.sessions.ListActive(ctx, repo.ID)
	if err != nil {
		s.logger.Warn().Err(err).Str("repo_id", repo.ID).Msg("same code: list sessions failed")
		return
	}
	sessions = slices.DeleteFunc(slices.Clone(sessions), func(sess *models.Session) bool {
		return sess.PRNumber == nil || sess.IsOpenedOutside || sess.WorktreePath == "" || sess.BranchName == "" ||
			sess.State == machine.Merged || sess.State == machine.Closed || sess.State == machine.Orphaned
	})
	slices.SortFunc(sessions, func(a, b *models.Session) int {
		return cmp.Or(a.CreatedAt.Compare(b.CreatedAt), cmp.Compare(a.ID, b.ID))
	})
	if err := s.loadSameCode(ctx); err != nil {
		s.logger.Warn().Err(err).Msg("same code: read pairs failed")
		return
	}
	s.findSameCode(ctx, repo, sessions)
	byID := make(map[string]*models.Session, len(sessions))
	for _, sess := range sessions {
		byID[sess.ID] = sess
	}
	for _, pair := range s.sameCodeDecided() {
		if newer := byID[pair.SessionID]; newer != nil {
			s.finishSameCode(ctx, repo, pair, newer, byID[pair.OtherSessionID])
		}
	}
}

// findSameCode compares every unfinished session, sorted by age, with the older
// ones. An unattended one is stacked right away where the repository allows it,
// unless its pull request was reviewed: moving it changes the commits the review
// is about. The rest wait for a person.
func (s *Server) findSameCode(ctx context.Context, repo *models.Repo, sessions []*models.Session) {
	byBranch := make(map[string]*models.Session, len(sessions))
	for _, sess := range sessions {
		byBranch[sess.BranchName] = sess
	}
	for i, newer := range sessions {
		if ctx.Err() != nil {
			return
		}
		if slices.ContainsFunc(s.sameCodeOf(newer.ID), isSameCodeMoving) {
			continue
		}
		pair, below, ok := s.olderWithSameCode(ctx, repo, newer, sessions[:i], byBranch)
		if ok && repo.ShouldStackSameCode && session.IsUnattendedSession(newer) {
			reviewed, err := s.isReviewed(ctx, repo, newer)
			if err == nil && !reviewed && below < maxOwnParts {
				s.stackSameCode(ctx, pair, newer)
			}
			ok, pair.IsReviewed = reviewed, reviewed
		}
		s.setSameCodeFound(ctx, newer.ID, pair, ok)
	}
}

// isReviewed reports whether somebody reviewed sess's pull request.
func (s *Server) isReviewed(ctx context.Context, repo *models.Repo, sess *models.Session) (bool, error) {
	reader, ok := s.provider.(vcs.ReviewedReader)
	if !ok || sess.PRNumber == nil {
		return false, nil
	}
	s.sameCodeMu.Lock()
	known := s.sameCodeReviewed[sess.ID]
	s.sameCodeMu.Unlock()
	if known {
		return true, nil
	}
	reviewed, err := reader.IsReviewed(ctx, repo.OriginURL, *sess.PRNumber)
	if err != nil {
		s.logger.Debug().Err(err).Str("session_id", sess.ID).Msg("same code: read whether a pull request was reviewed failed")
		return false, err
	}
	if reviewed {
		s.sameCodeMu.Lock()
		if s.sameCodeReviewed == nil {
			s.sameCodeReviewed = make(map[string]bool)
		}
		s.sameCodeReviewed[sess.ID] = true
		s.sameCodeMu.Unlock()
	}
	return reviewed, nil
}

// olderWithSameCode returns the session newer should be stacked on, the last to
// start of those that change a function it changes too, and how many pull
// requests are below newer then.
func (s *Server) olderWithSameCode(ctx context.Context, repo *models.Repo, newer *models.Session, older []*models.Session, byBranch map[string]*models.Session) (domain.SameCodePair, int, bool) {
	var none domain.SameCodePair
	// An epic run orders its own tickets, and one that is stacked already is
	// left where it was put.
	if len(older) == 0 || newer.EpicTrackerID != nil || sessionBaseBranch(newer, repo.DefaultBaseBranch) != repo.DefaultBaseBranch ||
		!s.isUnfinished(ctx, newer) {
		return none, 0, false
	}
	mine := s.ownWork(ctx, repo, newer)
	if len(mine.Functions) == 0 {
		return none, 0, false
	}
	for _, other := range slices.Backward(older) {
		below := branchesBelow(other, byBranch)
		if other.State == machine.Blocked || slices.Contains(below, newer.BranchName) || s.isSameCodeKnown(newer.ID, other.ID) {
			continue
		}
		theirs := s.ownWork(ctx, repo, other)
		if time.Since(theirs.CommittedAt) > freshWork && s.busyChatStatus(ctx, other.ID) == "" {
			continue
		}
		if f, ok := samecode.Shared(theirs.Functions, mine.Functions); ok {
			return domain.SameCodePair{
				SessionID: newer.ID, OtherSessionID: other.ID, OtherBranch: other.BranchName, FunctionName: f.Name, File: f.File,
			}, len(below) + 1, true
		}
	}
	return none, 0, false
}

// branchesBelow lists the branches of other sessions sess is stacked on.
func branchesBelow(sess *models.Session, byBranch map[string]*models.Session) []string {
	var out []string
	for next := byBranch[sess.BaseBranch]; next != nil && !slices.Contains(out, next.BranchName); next = byBranch[next.BaseBranch] {
		out = append(out, next.BranchName)
	}
	return out
}

// isUnfinished reports whether sess is still being worked on. A finished one is
// about to merge, and is not made to wait for another.
func (s *Server) isUnfinished(ctx context.Context, sess *models.Session) bool {
	if s.displayTracker != nil {
		if e := s.displayTracker.Get(sess.ID); e != nil && e.Status == vcs.DisplayStatusDraft {
			return true
		}
	}
	return s.busyChatStatus(ctx, sess.ID) != ""
}

// ownWork returns what sess changes, read at most every few minutes. What
// cannot be read counts as nothing.
func (s *Server) ownWork(ctx context.Context, repo *models.Repo, sess *models.Session) samecode.Work {
	s.sameCodeMu.Lock()
	got, ok := s.workRead[sess.ID]
	s.sameCodeMu.Unlock()
	if ok && time.Now().Before(got.until) {
		return got.work
	}
	work, err := s.works.OwnWork(ctx, sess.WorktreePath, sess.BranchName, sessionBaseBranch(sess, repo.DefaultBaseBranch))
	if err != nil {
		s.logger.Debug().Err(err).Str("session_id", sess.ID).Msg("same code: read a session's work failed")
		work = samecode.Work{}
	}
	keep := idleWorkReadFor
	if s.busyChatStatus(ctx, sess.ID) != "" {
		keep = workReadFor
	}
	s.sameCodeMu.Lock()
	defer s.sameCodeMu.Unlock()
	if s.workRead == nil {
		s.workRead = make(map[string]readWork)
	}
	s.workRead[sess.ID] = readWork{work: work, until: time.Now().Add(keep)}
	return work
}

// stackSameCode decides that newer goes on the older session of pair, and tells
// the agents that are at work. The move itself is finishSameCode's, unless
// newer's agent makes it first.
func (s *Server) stackSameCode(ctx context.Context, pair domain.SameCodePair, newer *models.Session) {
	older, err := s.sessions.Get(ctx, pair.OtherSessionID)
	if err != nil || older.PRNumber == nil {
		return
	}
	pair.State = domain.SameCodeStacking
	pair.IsTold = s.tellIfWorking(ctx, newer.ID, fmt.Sprintf(
		"Bossanova: the session “%s” (#%d) also changes `%s` in %s, and it started before this one. Stack this session on it: commit and push your work, then run "+
			"`boss session stack-on \"$BOSS_SESSION_ID\" %d`. If that reports conflicts, %s, and run it again. Then go on with your task from there; `%s` may look different now. Don't wait for #%d to be merged.",
		older.Title, *older.PRNumber, pair.FunctionName, pair.File, *older.PRNumber, resolveByHand(older), pair.FunctionName, *older.PRNumber))
	pair.IsOtherTold = s.tellIfWorking(ctx, older.ID, fmt.Sprintf(
		"Bossanova: the session “%s” (#%d) also changes `%s` in %s, and is being stacked on this session's pull request. Carry on with your task. "+
			"Push once your change to `%s` is settled, because the other session builds on it. Leave the other session's branch alone.",
		newer.Title, *newer.PRNumber, pair.FunctionName, pair.File, pair.FunctionName))
	s.logger.Info().Str("session_id", newer.ID).Str("onto_session", older.ID).Str("function", pair.FunctionName).Str("file", pair.File).Bool("told", pair.IsTold).Msg("same code: stacking a session")
	s.saveSameCode(ctx, pair)
}

// resolveByHand tells an agent how to put its branch on older's when git cannot.
func resolveByHand(older *models.Session) string {
	return fmt.Sprintf("run `git fetch origin && git rebase origin/%s`, keep what both changes are for and push", older.BranchName)
}

// tellIfWorking sends text to the session's chat that is in the middle of a
// turn, if there is one. Waking an agent only to tell it would cost a turn.
func (s *Server) tellIfWorking(ctx context.Context, sessionID, text string) bool {
	return s.tellChat(ctx, sessionID, text, func(chat *domain.AgentChat) bool {
		entry := s.chatStatus.Get(chat.AgentSessionID)
		return entry != nil && entry.Status == pb.ChatStatus_CHAT_STATUS_WORKING
	})
}

// withdrawStacking takes back what the agent of newerID was told about going on
// older, once it is in a turn: only then can it still act on it.
func (s *Server) withdrawStacking(ctx context.Context, newerID string, older *models.Session) bool {
	return s.tellChat(ctx, newerID, fmt.Sprintf(
		"Bossanova: don't stack this session on “%s” (#%d) after all. Leave out `boss session stack-on` and go on with your task on the branch as it is. A person decides about it later.",
		older.Title, *older.PRNumber), func(chat *domain.AgentChat) bool {
		entry := s.chatStatus.Get(chat.AgentSessionID)
		return entry != nil && (entry.Status == pb.ChatStatus_CHAT_STATUS_WORKING || entry.Status == pb.ChatStatus_CHAT_STATUS_QUESTION)
	})
}

func (s *Server) tellChat(ctx context.Context, sessionID, text string, isTheOne func(*domain.AgentChat) bool) bool {
	if s.agentChats == nil || s.chatStatus == nil || s.tellAgent == nil {
		return false
	}
	chats, err := s.agentChats.ListBySession(ctx, sessionID)
	if err != nil {
		return false
	}
	at := slices.IndexFunc(chats, func(chat *domain.AgentChat) bool { return chat != nil && isTheOne(chat) })
	return at >= 0 && s.tellAgent(ctx, chats[at].AgentSessionID, text)
}

// finishSameCode moves newer onto older, nil when that one is gone, as pair
// says, once nothing is at work in newer's worktree.
func (s *Server) finishSameCode(ctx context.Context, repo *models.Repo, pair domain.SameCodePair, newer, older *models.Session) {
	if older == nil {
		// It merged or was given up; newer reads its result from the base.
		s.forgetSameCode(ctx, pair)
		return
	}
	if newer.BaseBranch == older.BranchName {
		pair.State = domain.SameCodeStacked
		s.saveSameCode(ctx, pair)
		return
	}
	if !pair.IsAsked {
		reviewed, err := s.isReviewed(ctx, repo, newer)
		if err != nil {
			return
		}
		if reviewed || !repo.ShouldStackSameCode {
			// The review came, or the switch went off, after the decision. The pair is
			// kept, so that a person can still decide once the session is finished.
			if pair.IsTold && s.withdrawStacking(ctx, newer.ID, older) {
				pair.IsTold = false
				s.saveSameCode(ctx, pair)
			}
			pair.IsReviewed = reviewed && repo.ShouldStackSameCode
			s.setSameCodeFound(ctx, newer.ID, pair, true)
			return
		}
		s.setSameCodeFound(ctx, newer.ID, pair, false)
	}
	if reason := s.keepCurrentSkipReason(ctx, newer, repo.DefaultBaseBranch); reason != "" {
		return
	}
	head := s.headOf(newer.ID)
	if head != "" && s.sameCodeTriedAt(newer.ID) == head {
		return
	}
	err := s.stackOn(ctx, repo, newer, *older.PRNumber, older.BranchName)
	log := s.logger.With().Str("session_id", newer.ID).Str("onto_session", older.ID).Logger()
	switch {
	case err == nil:
		log.Info().Msg("same code: stacked a session")
		pair.State = domain.SameCodeStacked
		s.saveSameCode(ctx, pair)
	case errors.Is(err, errStackWaits):
	case errors.Is(err, domain.ErrRebaseConflict):
		s.setSameCodeTried(newer.ID, head)
		if pair.State == domain.SameCodeConflicting {
			return
		}
		pair.State = domain.SameCodeConflicting
		if s.tellChat(ctx, newer.ID, fmt.Sprintf(
			"Bossanova: this session and “%s” (#%d) both change `%s` in %s, so this one goes on top of that one, but the two conflict. Please %s, then run `boss session stack-on \"$BOSS_SESSION_ID\" %d`.",
			older.Title, *older.PRNumber, pair.FunctionName, pair.File, resolveByHand(older), *older.PRNumber), func(*domain.AgentChat) bool { return true }) {
			pair.IsTold = true
		}
		s.saveSameCode(ctx, pair)
	default:
		log.Warn().Err(err).Msg("same code: stack a session failed")
	}
}

func (s *Server) headOf(sessionID string) string {
	if s.stacks == nil {
		return ""
	}
	r, _ := s.stacks.Stack(sessionID)
	return r.HeadSHA
}

// sameCodeRequest answers UpdateSession's same_code: a person stacks the
// session on the older one, or keeps the two side by side.
func (s *Server) sameCodeRequest(ctx context.Context, sessionID string, req *pb.SameCodeRequest) error {
	s.sameCodeMu.Lock()
	pair, ok := s.sameCodeFound[sessionID]
	s.sameCodeMu.Unlock()
	if !ok || pair.OtherSessionID != req.GetOtherSessionId() {
		return connect.NewError(connect.CodeFailedPrecondition, errors.New("the two sessions no longer change the same code"))
	}
	if req.GetShouldIgnore() {
		pair.State = domain.SameCodeIgnored
		s.saveSameCode(ctx, pair)
		return nil
	}
	sess, repo, err := s.sessionToStack(ctx, sessionID)
	if err != nil {
		return err
	}
	// A move that conflicted before is tried again, which tells the agent.
	s.setSameCodeTried(sessionID, "")
	// Typing to an agent and moving a branch both outlast a click.
	pair.State, pair.IsAsked = domain.SameCodeStacking, true
	s.saveSameCode(ctx, pair)
	safego.Go(s.logger, func() {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), keepStacksTimeout)
		defer cancel()
		s.stackSameCode(ctx, pair, sess)
		s.enqueueKeepStacks(repo)
	})
	return nil
}

// leaveSameCode remembers that somebody took sess off the session it was
// stacked on, so it is not put back.
func (s *Server) leaveSameCode(ctx context.Context, sessionID string) {
	for _, pair := range s.sameCodeOf(sessionID) {
		if pair.State != domain.SameCodeIgnored {
			pair.State = domain.SameCodeIgnored
			s.saveSameCode(ctx, pair)
		}
	}
}

// hydrateSameCode serves what is known about row and an older session that
// changes the same function.
func (s *Server) hydrateSameCode(ctx context.Context, p *pb.Session, row *models.Session) {
	p.SameCode = nil
	if row == nil || s.sameCodeStore == nil {
		return
	}
	s.sameCodeMu.Lock()
	pair, ok := s.sameCodeFound[row.ID]
	s.sameCodeMu.Unlock()
	state := pb.SameCodeState_SAME_CODE_STATE_FOUND
	for _, decided := range s.sameCodeOf(row.ID) {
		switch {
		case decided.State == domain.SameCodeIgnored:
		case row.BaseBranch == decided.OtherBranch:
			pair, ok, state = decided, true, pb.SameCodeState_SAME_CODE_STATE_STACKED
		case ok && decided.OtherSessionID == pair.OtherSessionID:
			// Decided once, and then left to a person.
		case decided.State != domain.SameCodeStacked:
			pair, ok, state = decided, true, pb.SameCodeState_SAME_CODE_STATE_STACKING
		}
	}
	if !ok {
		return
	}
	other, err := s.sessions.Get(ctx, pair.OtherSessionID)
	if err != nil || other.PRNumber == nil {
		return
	}
	p.SameCode = &pb.SameCode{
		OtherSessionId: other.ID, OtherTitle: other.Title, PrNumber: clampInt32(*other.PRNumber),
		FunctionName: pair.FunctionName, File: pair.File, State: state, IsTold: pair.IsTold, IsOtherTold: pair.IsOtherTold,
		IsReviewed: pair.IsReviewed && state == pb.SameCodeState_SAME_CODE_STATE_FOUND,
	}
}
