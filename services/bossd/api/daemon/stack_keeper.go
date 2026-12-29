package server

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"
	"time"

	"github.com/recurser/bossalib/kit/safego"
	"github.com/recurser/bossalib/kit/vcs"
	"github.com/recurser/bossalib/machine"
	"github.com/recurser/bossalib/models"
	"github.com/recurser/bossd/internal/domain"
	"github.com/recurser/bossd/internal/prstack"
)

const (
	// keepStacksTimeout bounds one pass over a repository's stacks.
	keepStacksTimeout = 10 * time.Minute
	// stackSettledFor is how long a stacked PR nothing happened to is left
	// alone, whether it was in place or could not be moved.
	stackSettledFor = 10 * time.Minute
	// stackRewriteWait is how long GitHub gets to rewrite the branches above a
	// merged one, which it does itself some seconds after the merge.
	stackRewriteWait = 20 * time.Second
)

var (
	// errStackWaits means a stacked session cannot be moved yet, and the next
	// pass should look again.
	errStackWaits = errors.New("not yet")
	// errStackRewriting means the PR below merged just now.
	errStackRewriting = errors.New("GitHub may still be rewriting the branch")
)

// stackRefresher recomputes a repository's stacks (*prstack.Detector).
type stackRefresher interface {
	Refresh(ctx context.Context, repo *models.Repo, sessions []*models.Session)
}

// stackKeeper refreshes the detector and then keeps the stacks it found.
type stackKeeper struct {
	detector stackRefresher
	server   *Server
}

// stackState is what the Server needs to stack sessions. Without
// stackBranches it stacks none; stacks only serves what is on GitHub.
type stackState struct {
	stacks        StackSource
	stackBranches stackBranches

	stackKeepMu      sync.Mutex
	stackKeepRunning map[string]bool
	stackSeen        map[string]stackSeen

	mergeOrderState
	handoverState
	sameCodeState
}

// StackKeeper lets sessions be stacked by moving branches, and returns the
// poller's stack refresher: detector, followed by a background pass that keeps
// each stacked session on the PR below it. Call it before serving.
func (s *Server) StackKeeper(detector stackRefresher, branches stackBranches) *stackKeeper {
	s.stackBranches = branches
	return &stackKeeper{detector: detector, server: s}
}

func (k *stackKeeper) Refresh(ctx context.Context, repo *models.Repo, sessions []*models.Session) {
	k.detector.Refresh(ctx, repo, sessions)
	k.server.enqueueKeepStacks(repo)
}

// stackSeen is the state a stacked PR was last dealt with in, and until when
// it is left alone in that state.
type stackSeen struct {
	key   string
	until time.Time
}

// enqueueKeepStacks starts a pass over repo unless one is still running. A
// pass moves branches and waits for merges, so the poller never waits for it.
func (s *Server) enqueueKeepStacks(repo *models.Repo) {
	if s.stackBranches == nil || s.stacks == nil || s.provider == nil || repo.LocalPath == "" || repo.DefaultBaseBranch == "" {
		return
	}
	s.stackKeepMu.Lock()
	defer s.stackKeepMu.Unlock()
	if s.stackKeepRunning[repo.ID] {
		return
	}
	if s.stackKeepRunning == nil {
		s.stackKeepRunning = make(map[string]bool)
	}
	s.stackKeepRunning[repo.ID] = true
	safego.Go(s.logger, func() {
		defer func() {
			s.stackKeepMu.Lock()
			defer s.stackKeepMu.Unlock()
			delete(s.stackKeepRunning, repo.ID)
		}()
		ctx, cancel := context.WithTimeout(context.Background(), keepStacksTimeout)
		defer cancel()
		s.keepStacks(ctx, repo)
	})
}

// keepStacks brings every stacked session of repo into place.
func (s *Server) keepStacks(ctx context.Context, repo *models.Repo) {
	sessions, err := s.sessions.ListActive(ctx, repo.ID)
	if err != nil {
		s.logger.Warn().Err(err).Str("repo_id", repo.ID).Msg("stack: list sessions failed")
		return
	}
	starts, err := s.stackBranches.StackStarts(ctx, repo.LocalPath)
	if err != nil {
		s.logger.Warn().Err(err).Str("repo_id", repo.ID).Msg("stack: read stacked branches failed")
		return
	}
	byPR := make(map[int]*models.Session, len(sessions))
	for _, sess := range sessions {
		if sess.PRNumber != nil {
			byPR[*sess.PRNumber] = sess
		}
	}
	for _, sess := range sessions {
		if ctx.Err() != nil {
			return
		}
		if sess.PRNumber == nil || sess.WorktreePath == "" || sess.BranchName == "" {
			continue
		}
		r, ok := s.stacks.Stack(sess.ID)
		if !ok || r.PRNumber != *sess.PRNumber {
			continue
		}
		below := baseParent(r)
		if starts[sess.BranchName] == "" {
			if below = carriedPR(r, byPR); below == nil {
				continue
			}
		}
		key := fmt.Sprint(r.HeadSHA, " ", r.BaseBranch, " ", sess.BaseBranch)
		if below != nil {
			key += fmt.Sprint(" ", below.Number, " ", below.HeadSHA)
		}
		last := s.lastStackSeen(sess.ID)
		if last.key == key && time.Now().Before(last.until) {
			continue
		}
		log := s.logger.With().Str("session_id", sess.ID).Int("pr", r.PRNumber).Str("base", r.BaseBranch).Logger()
		if starts[sess.BranchName] == "" {
			err = s.adoptStacked(ctx, repo, sess, *below)
		} else {
			err = s.keepStacked(ctx, repo, sess, r, below, byPR, starts[sess.BranchName], last.key == key)
		}
		settled := stackSeen{key: key, until: time.Now().Add(stackSettledFor)}
		switch {
		case errors.Is(err, errStackWaits):
			log.Debug().Err(err).Msg("stack: waiting")
			continue
		case errors.Is(err, errStackRewriting):
			settled.until = time.Now().Add(stackRewriteWait)
		case errors.Is(err, domain.ErrRebaseConflict):
			// The PR shows the conflict, and its repair takes over from there.
			log.Info().Err(err).Msg("stack: left for repair")
		case err != nil:
			log.Warn().Err(err).Msg("stack: keep failed")
		}
		s.setStackSeen(sess.ID, settled)
	}
	s.keepSameCode(ctx, repo)
}

func (s *Server) lastStackSeen(sessionID string) stackSeen {
	s.stackKeepMu.Lock()
	defer s.stackKeepMu.Unlock()
	return s.stackSeen[sessionID]
}

func (s *Server) setStackSeen(sessionID string, seen stackSeen) {
	s.stackKeepMu.Lock()
	defer s.stackKeepMu.Unlock()
	if s.stackSeen == nil {
		s.stackSeen = make(map[string]stackSeen)
	}
	s.stackSeen[sessionID] = seen
}

// adoptStacked stacks a session whose PR carries copies of all of below's
// commits, which is how agents build on work that has not merged. The copies
// go, and the PR shows its own change.
func (s *Server) adoptStacked(ctx context.Context, repo *models.Repo, sess *models.Session, below prstack.Parent) error {
	if reason := s.keepCurrentSkipReason(ctx, sess, repo.DefaultBaseBranch); reason != "" {
		return fmt.Errorf("%w: %s", errStackWaits, reason)
	}
	if err := s.stackOn(ctx, repo, sess, below.Number, below.HeadBranch); err != nil {
		return err
	}
	s.logger.Info().Str("session_id", sess.ID).Int("below", below.Number).Msg("stack: put a PR on the one whose commits it carried")
	return nil
}

// carriedPR returns the PR nearest to r whose commits r carries whole while
// aiming at the same branch, itself or through PRs r carries too. Only a PR another active session is working on
// counts: an abandoned attempt at the same change must not hold this one up.
func carriedPR(r prstack.Result, byPR map[int]*models.Session) *prstack.Parent {
	aims := func(p prstack.Parent) bool {
		base := p.BaseBranch
		for range r.StackedOn {
			i := slices.IndexFunc(r.StackedOn, func(q prstack.Parent) bool { return q.IsContained && q.HeadBranch == base })
			if base == r.BaseBranch || i < 0 {
				break
			}
			base = r.StackedOn[i].BaseBranch
		}
		return base == r.BaseBranch
	}
	var nearest *prstack.Parent
	for i := range r.StackedOn {
		p := &r.StackedOn[i]
		if p.IsContained && !p.IsBaseBranch && aims(*p) && byPR[p.Number] != nil && (nearest == nil || p.Commits > nearest.Commits) {
			nearest = p
		}
	}
	return nearest
}

// keepStacked brings one stacked session into place: onto the branch its PR
// aims at once the PR below has merged, back onto that PR once it has changed
// and passed, and into its stack on GitHub. isSeen is set when an earlier pass
// found it in this same state, and start is where its own work starts.
func (s *Server) keepStacked(ctx context.Context, repo *models.Repo, sess *models.Session, r prstack.Result, below *prstack.Parent, byPR map[int]*models.Session, start string, isSeen bool) error {
	base := sessionBaseBranch(sess, repo.DefaultBaseBranch)
	stacker, canStack := s.provider.(vcs.PRStacker)
	if r.BaseBranch != base {
		// A session stacked since the listing was read looks the same in it as
		// one whose PR moved on GitHub.
		live, err := s.provider.GetPRStatus(ctx, repo.OriginURL, r.PRNumber)
		if err != nil {
			return err
		}
		if live.BaseBranch != r.BaseBranch {
			return fmt.Errorf("%w: the listing is behind", errStackWaits)
		}
	}
	switch {
	case r.BaseBranch != base:
		// The PR below merged, or someone moved this one by hand. Either way
		// the branch it aims at now is not a part bossd stacked it on.
		if !isSeen {
			return errStackRewriting
		}
		return s.moveStacked(ctx, repo, sess, base, r.BaseBranch, false)
	case below == nil && base == repo.DefaultBaseBranch:
		return s.stackBranches.ClearStackStart(ctx, repo.LocalPath, sess.BranchName)
	case below == nil:
		// The PR below is gone but this one still points at its branch.
		ground, err := s.mergedInto(ctx, repo, base)
		if err != nil || ground == "" || !canStack {
			return err
		}
		if err := stacker.SetPRBase(ctx, repo.OriginURL, r.PRNumber, ground); err != nil {
			return err
		}
		return s.moveStacked(ctx, repo, sess, base, ground, false)
	}
	linear, err := s.worktrees.IsAncestor(ctx, repo.LocalPath, below.HeadSHA, r.HeadSHA)
	if err != nil {
		return err
	}
	if !linear {
		if reason := s.stillChanging(ctx, repo, *below, byPR[below.Number]); reason != "" {
			return fmt.Errorf("%w: #%d %s", errStackWaits, below.Number, reason)
		}
		return s.moveStacked(ctx, repo, sess, base, below.HeadBranch, true)
	}
	if start != below.HeadSHA {
		// GitHub, or someone else, already moved the branch on the remote; the
		// worktree has to follow before its agent works in it again.
		if err := s.moveStacked(ctx, repo, sess, base, below.HeadBranch, true); err != nil {
			return err
		}
	}
	if !canStack {
		return nil
	}
	if err := stacker.JoinStack(ctx, repo.OriginURL, below.Number, r.PRNumber); err != nil && !errors.Is(err, vcs.ErrStacksUnsupported) {
		return err
	}
	return nil
}

// moveStacked replays sess's own commits onto onto, unless something is using
// its worktree. isStacked says whether onto is another PR's branch.
func (s *Server) moveStacked(ctx context.Context, repo *models.Repo, sess *models.Session, from, onto string, isStacked bool) error {
	if reason := s.keepCurrentSkipReason(ctx, sess, from); reason != "" {
		return fmt.Errorf("%w: %s", errStackWaits, reason)
	}
	release, err := s.acquireRepoMerge(ctx, repo.ID)
	if err != nil {
		return err
	}
	defer release()
	if err := s.checkBaseUnchanged(ctx, sess); err != nil {
		return err
	}
	res, err := s.stackBranches.MoveBranch(ctx, sess.WorktreePath, sess.BranchName, from, onto)
	if err != nil {
		return err
	}
	s.keepReview(ctx, repo, sess, res)
	s.logger.Info().Str("session_id", sess.ID).Str("from", from).Str("onto", onto).Str("prior_head", res.PriorHead).Str("new_head", res.NewHead).Msg("stack: moved a session")
	return s.recordBase(ctx, repo, sess, onto, isStacked)
}

// checkBaseUnchanged fails when sess was stacked elsewhere since it was read.
// Call it holding the repository's merge gate.
func (s *Server) checkBaseUnchanged(ctx context.Context, sess *models.Session) error {
	fresh, err := s.sessions.Get(ctx, sess.ID)
	if err != nil {
		return err
	}
	if fresh.BaseBranch != sess.BaseBranch {
		return fmt.Errorf("%w: it was stacked on %s meanwhile", errStackWaits, fresh.BaseBranch)
	}
	return nil
}

// stillChanging says why the PR below is not worth following yet, or "". The
// parts above move once it has passed, not at every push to it.
func (s *Server) stillChanging(ctx context.Context, repo *models.Repo, below prstack.Parent, sess *models.Session) string {
	if sess != nil {
		if busy := s.busyChatStatus(ctx, sess.ID); busy != "" {
			return busy
		}
	}
	set, err := vcs.ReadCheckSet(vcs.WithCachedReads(ctx), s.provider, repo.OriginURL, below.Number, below.HeadSHA)
	if verdict := vcs.EvaluateChecks(below.HeadSHA, set.Checks, err); !verdict.IsGreen() {
		return "checks are " + verdict.State.String()
	}
	return ""
}

// mergedInto returns the branch a merged session's PR went into when branch was
// that session's, or "".
func (s *Server) mergedInto(ctx context.Context, repo *models.Repo, branch string) (string, error) {
	sessions, err := s.sessions.List(ctx, repo.ID)
	if err != nil {
		return "", err
	}
	for _, sess := range sessions {
		if sess.BranchName == branch && sess.State == machine.Merged {
			return cmp.Or(sess.PRTargetBranch, sess.BaseBranch, repo.DefaultBaseBranch), nil
		}
	}
	return "", nil
}
