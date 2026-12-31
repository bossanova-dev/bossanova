package server

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/types/known/timestamppb"

	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/kit/safego"
	"github.com/recurser/bossalib/kit/vcs"
	"github.com/recurser/bossalib/models"
	"github.com/recurser/bossd/internal/domain"
	"github.com/recurser/bossd/internal/mergeorder"
)

// lastRunShownFor is how long the end of a merge run stays readable.
const lastRunShownFor = 24 * time.Hour

// trialMerger tries merges without touching a branch or worktree.
type trialMerger interface {
	TrialConflicts(ctx context.Context, repoPath, base string, heads []string) ([][2]string, error)
	IsSameChange(ctx context.Context, repoPath, base, headA, headB string) bool
}

// mergeOrderState holds each repository's merge run and its last trial merges.
type mergeOrderState struct {
	trialMerges trialMerger

	mergeOrderMu sync.Mutex
	mergeRuns    map[string]*mergeRun
	mergeTrials  map[string]mergeTrial
}

// mergeTrial is what the last trial merges of a repository found, for the
// exact commits in key.
type mergeTrial struct {
	key       string
	conflicts [][2]int
}

// mergeRun is a run in progress, or the last one once finished is set.
type mergeRun struct {
	run               *mergeorder.Run
	ready             map[int]readyPR
	started, finished time.Time
}

// readyPR is an open PR a person could merge now.
type readyPR struct {
	mergeorder.PR
	sessionID, head, base string
}

// SetTrialMerger lets the server work out merge orders. Call it before serving.
func (s *Server) SetTrialMerger(m trialMerger) { s.trialMerges = m }

// GetMergeOrder implements DaemonService.GetMergeOrder.
func (s *Server) GetMergeOrder(ctx context.Context, req *connect.Request[pb.GetMergeOrderRequest]) (*connect.Response[pb.GetMergeOrderResponse], error) {
	repo, err := s.mergeOrderRepo(ctx, req.Msg.GetRepoId())
	if err != nil {
		return nil, err
	}
	s.mergeOrderMu.Lock()
	last := s.mergeRuns[repo.ID]
	if last != nil && last.finished.IsZero() {
		defer s.mergeOrderMu.Unlock()
		return connect.NewResponse(&pb.GetMergeOrderResponse{Order: last.toProto(repo.ID)}), nil
	}
	resp := &pb.GetMergeOrderResponse{}
	if last != nil && time.Since(last.finished) < lastRunShownFor {
		resp.LastRun = last.toProto(repo.ID)
	}
	s.mergeOrderMu.Unlock()
	ready, err := s.readyPRs(ctx, repo)
	if err != nil {
		return nil, err
	}
	groups, err := s.planMerges(ctx, repo, ready)
	if err != nil {
		return nil, err
	}
	resp.Order = mergeOrderProto(repo.ID, groups, ready, nil)
	return connect.NewResponse(resp), nil
}

// RunMergeOrder implements DaemonService.RunMergeOrder.
func (s *Server) RunMergeOrder(ctx context.Context, req *connect.Request[pb.RunMergeOrderRequest]) (*connect.Response[pb.RunMergeOrderResponse], error) {
	repo, err := s.mergeOrderRepo(ctx, req.Msg.GetRepoId())
	if err != nil {
		return nil, err
	}
	if req.Msg.GetShouldStop() {
		s.mergeOrderMu.Lock()
		defer s.mergeOrderMu.Unlock()
		resp := &pb.RunMergeOrderResponse{}
		if last := s.mergeRuns[repo.ID]; last != nil {
			last.run.Stop()
			resp.Order = last.toProto(repo.ID)
		}
		return connect.NewResponse(resp), nil
	}
	ready, err := s.readyPRs(ctx, repo)
	if err != nil {
		return nil, err
	}
	picked, err := pickReady(ready, req.Msg.GetPicks())
	if err != nil {
		return nil, connect.NewError(connect.CodeFailedPrecondition, err)
	}
	groups, err := s.planMerges(ctx, repo, picked)
	if err != nil {
		return nil, err
	}
	asked := make(map[int]string, len(picked))
	for n, pr := range picked {
		asked[n] = pr.head
	}
	started := &mergeRun{
		run:   mergeorder.New(&mergeRunRepo{server: s, repo: repo, prs: picked, approver: approverOf(ctx)}, groups, asked),
		ready: picked, started: time.Now(),
	}
	s.mergeOrderMu.Lock()
	defer s.mergeOrderMu.Unlock()
	if last := s.mergeRuns[repo.ID]; last != nil && last.finished.IsZero() {
		return nil, connect.NewError(connect.CodeFailedPrecondition, errors.New("this repository's pull requests are already being merged"))
	}
	if s.mergeRuns == nil {
		s.mergeRuns = make(map[string]*mergeRun)
	}
	s.mergeRuns[repo.ID] = started
	runCtx := context.WithoutCancel(ctx)
	safego.Go(s.logger, func() {
		defer func() {
			s.mergeOrderMu.Lock()
			defer s.mergeOrderMu.Unlock()
			started.finished = time.Now()
		}()
		started.run.Do(runCtx)
		s.logger.Info().Str("repo_id", repo.ID).Int("pull_requests", len(picked)).Dur("took", time.Since(started.started)).Msg("merge run finished")
	})
	return connect.NewResponse(&pb.RunMergeOrderResponse{Order: started.toProto(repo.ID)}), nil
}

func (s *Server) mergeOrderRepo(ctx context.Context, repoID string) (*models.Repo, error) {
	if repoID == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("repo_id is required"))
	}
	if s.trialMerges == nil {
		return nil, connect.NewError(connect.CodeUnavailable, errors.New("merge orders are not available on this daemon"))
	}
	repo, err := s.repos.Get(ctx, repoID)
	if errors.Is(err, domain.ErrNotFound) {
		return nil, connect.NewError(connect.CodeNotFound, fmt.Errorf("repository not found: %s", repoID))
	}
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, fmt.Errorf("get repo: %w", err))
	}
	return repo, nil
}

// readyPRs returns repo's open PRs that wait for nothing but a person to merge
// them, by number. A part of a stack counts once everything below it does.
func (s *Server) readyPRs(ctx context.Context, repo *models.Repo) (map[int]readyPR, error) {
	sessions, err := s.sessions.ListActive(ctx, repo.ID)
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, fmt.Errorf("list sessions: %w", err))
	}
	ready := make(map[int]readyPR)
	for _, sess := range sessions {
		if sess.PRNumber == nil {
			continue
		}
		got, err := s.GetSession(ctx, connect.NewRequest(&pb.GetSessionRequest{Id: sess.ID}))
		if connect.CodeOf(err) == connect.CodeNotFound {
			continue
		}
		if err != nil {
			return nil, err
		}
		p := got.Msg.GetSession()
		if p.GetAttention().GetKind() != pb.AttentionKind_ATTENTION_KIND_MERGE || p.GetPrDisplayHeadSha() == "" {
			continue
		}
		pr := readyPR{
			PR: mergeorder.PR{Number: *sess.PRNumber}, sessionID: sess.ID, head: p.GetPrDisplayHeadSha(),
			base: cmp.Or(p.GetPrBaseBranch(), sessionBaseBranch(sess, repo.DefaultBaseBranch)),
		}
		for _, below := range p.GetPrStackedOn() {
			if below.GetIsBaseBranch() {
				pr.Needs = int(below.GetPrNumber())
			}
		}
		ready[pr.Number] = pr
	}
	for changed := true; changed; {
		changed = false
		for n, pr := range ready {
			if _, ok := ready[pr.Needs]; pr.Needs != 0 && !ok {
				delete(ready, n)
				changed = true
			}
		}
	}
	return ready, nil
}

// pickReady narrows ready to picks, and refuses one that is not ready at the
// commit the person was shown, or that is stacked on one not picked.
func pickReady(ready map[int]readyPR, picks []*pb.MergePick) (map[int]readyPR, error) {
	if len(picks) == 0 {
		return nil, errors.New("pick at least one pull request")
	}
	bySession := make(map[string]readyPR, len(ready))
	for _, pr := range ready {
		bySession[pr.sessionID] = pr
	}
	picked := make(map[int]readyPR, len(picks))
	for _, pick := range picks {
		pr, ok := bySession[pick.GetSessionId()]
		if !ok {
			return nil, errors.New("one of these is no longer ready to merge; look at the order again")
		}
		if !strings.EqualFold(pr.head, pick.GetExpectedHeadSha()) {
			return nil, fmt.Errorf("%w: #%d has changed since you looked", vcs.ErrHeadMismatch, pr.Number)
		}
		picked[pr.Number] = pr
	}
	for _, pr := range picked {
		if _, ok := picked[pr.Needs]; pr.Needs != 0 && !ok {
			return nil, fmt.Errorf("#%d needs #%d, which has to merge with it", pr.Number, pr.Needs)
		}
	}
	return picked, nil
}

// planMerges works out the order of prs, trying merges between those aimed at
// the same branch.
func (s *Server) planMerges(ctx context.Context, repo *models.Repo, prs map[int]readyPR) ([]mergeorder.Group, error) {
	numbers := slices.Sorted(maps.Keys(prs))
	list := make([]mergeorder.PR, 0, len(prs))
	byHead := make(map[string]int, len(prs))
	headsOn := make(map[string][]string)
	var key strings.Builder
	for _, n := range numbers {
		pr := prs[n]
		list = append(list, pr.PR)
		byHead[pr.head] = n
		ground := pr
		for ground.Needs != 0 {
			ground = prs[ground.Needs]
		}
		headsOn[ground.base] = append(headsOn[ground.base], pr.head)
		fmt.Fprintf(&key, "%d %s %s\n", n, pr.head, ground.base)
	}
	s.mergeOrderMu.Lock()
	trial := s.mergeTrials[repo.ID]
	s.mergeOrderMu.Unlock()
	if trial.key != key.String() {
		trial = mergeTrial{key: key.String()}
		for _, base := range slices.Sorted(maps.Keys(headsOn)) {
			conflicts, err := s.trialMerges.TrialConflicts(ctx, repo.LocalPath, base, headsOn[base])
			if err != nil {
				return nil, connect.NewError(connect.CodeInternal, fmt.Errorf("try the merges: %w", err))
			}
			for _, pair := range conflicts {
				trial.conflicts = append(trial.conflicts, [2]int{byHead[pair[0]], byHead[pair[1]]})
			}
		}
		s.mergeOrderMu.Lock()
		if s.mergeTrials == nil {
			s.mergeTrials = make(map[string]mergeTrial)
		}
		s.mergeTrials[repo.ID] = trial
		s.mergeOrderMu.Unlock()
	}
	return mergeorder.Plan(list, trial.conflicts), nil
}

// mergeRunRepo is the repository a merge run works on.
type mergeRunRepo struct {
	server   *Server
	repo     *models.Repo
	prs      map[int]readyPR
	approver domain.CallerPrincipal
}

// Look implements mergeorder.Repo.
func (m *mergeRunRepo) Look(ctx context.Context, number int, asked string) mergeorder.Look {
	got, err := m.server.GetSession(withOwnFaults(ctx), connect.NewRequest(&pb.GetSessionRequest{Id: m.prs[number].sessionID}))
	if connect.CodeOf(err) == connect.CodeNotFound {
		return mergeorder.Look{Skip: mergeorder.SkipClosed}
	}
	if err != nil {
		m.server.logger.Warn().Err(err).Int("pr", number).Msg("merge run: read session failed")
		return mergeorder.Look{}
	}
	p := got.Msg.GetSession()
	if p.GetState() == pb.SessionState_SESSION_STATE_MERGED {
		return mergeorder.Look{IsMerged: true}
	}
	if p.GetState() == pb.SessionState_SESSION_STATE_CLOSED {
		return mergeorder.Look{Skip: mergeorder.SkipClosed}
	}
	switch p.GetAttention().GetKind() {
	case pb.AttentionKind_ATTENTION_KIND_MERGE:
		head := p.GetPrDisplayHeadSha()
		// A rebase leaves the change the person saw; solving a conflict makes
		// another one, which verify has to pass or a person has to see.
		if p.GetAttention().GetIsUnverified() && !m.server.trialMerges.IsSameChange(ctx, m.repo.LocalPath, cmp.Or(p.GetPrBaseBranch(), m.repo.DefaultBaseBranch), asked, head) {
			return mergeorder.Look{Skip: mergeorder.SkipNeedsPerson}
		}
		return mergeorder.Look{Head: head}
	case pb.AttentionKind_ATTENTION_KIND_FIX:
		return mergeorder.Look{Skip: mergeorder.SkipFailed}
	case pb.AttentionKind_ATTENTION_KIND_QUESTION, pb.AttentionKind_ATTENTION_KIND_REVIEW:
		return mergeorder.Look{Skip: mergeorder.SkipNeedsPerson}
	default:
		return mergeorder.Look{}
	}
}

// Merge implements mergeorder.Repo.
func (m *mergeRunRepo) Merge(ctx context.Context, parts []mergeorder.Pin) (int, error) {
	merged, err := m.server.mergeTogether(ctx, m.repo, m.prs, parts, m.approver)
	if err != nil {
		m.server.logger.Warn().Err(err).Int("pr", parts[merged].Number).Int("merged_below", merged).Msg("merge run: merge refused")
	}
	return merged, err
}

// mergeTogether merges parts, a stack from its bottom up or a single PR, in one
// go. Each part passes the same gate as an operator's merge of it alone before
// any merges; one that does not stays behind with those above it. It returns
// how many merged and why the next one did not.
func (s *Server) mergeTogether(ctx context.Context, repo *models.Repo, prs map[int]readyPR, parts []mergeorder.Pin, approver domain.CallerPrincipal) (int, error) {
	budget := s.mergeBudget()
	ctx, cancel := context.WithTimeout(ctx, budget.total*time.Duration(len(parts)))
	defer cancel()
	cleared := make([]clearedMerge, 0, len(parts))
	var refused error
	for _, part := range parts {
		id := prs[part.Number].sessionID
		defer s.archiveDeferral().hold(id)()
		c, err := s.clearPart(ctx, id, part.Head, budget, approver)
		if err != nil {
			refused = err
			break
		}
		cleared = append(cleared, c)
	}
	if len(cleared) == 0 {
		return 0, refused
	}
	top := len(cleared) - 1
	if top > 0 {
		bottom, err := s.provider.GetPRStatus(ctx, repo.OriginURL, parts[0].Number)
		if err != nil {
			return 0, fmt.Errorf("read #%d: %w", parts[0].Number, err)
		}
		cleared[top].gate.ground = bottom.BaseBranch
		for _, part := range parts[:top] {
			cleared[top].gate.below = append(cleared[top].gate.below, vcs.PinnedPR{Number: part.Number, ExpectedHeadSHA: part.Head})
		}
	}
	// The top one takes the rest with it; each of those then only finds its
	// own merge made, and settles its session and ticket.
	for i := top; i >= 0; i-- {
		c := cleared[i]
		if _, err := s.mergeSession(ctx, c.id, c.gate); err != nil {
			if i == top {
				return 0, err
			}
			s.logger.Warn().Err(err).Int("pr", c.target.PR).Msg("merge: settle a part that merged with the one above it failed")
			continue
		}
		s.handOffTrackerMerge(ctx, c.id, c.verbs, c.target)
	}
	return len(cleared), refused
}

// clearPart clears one session of a merge run, whose pick was the approval.
func (s *Server) clearPart(ctx context.Context, id, pin string, budget operatorMergeBudget, approver domain.CallerPrincipal) (clearedMerge, error) {
	target, env, err := s.verifyTarget(ctx, id, false)
	if err != nil {
		return clearedMerge{}, err
	}
	if err := s.refuseFixAttention(ctx, id, target.PR); err != nil {
		return clearedMerge{}, err
	}
	c, err := s.clearMerge(ctx, s.verifyVerbsFor(withApprover(env, approver)), target, id, pin, nil, false, budget, &operatorMergePhases{})
	if err != nil {
		return clearedMerge{}, err
	}
	if c.approval != nil && !c.approval.GetIsApproved() {
		return clearedMerge{}, fmt.Errorf("the approval of #%d was refused: %s", target.PR, c.approval.GetReason())
	}
	return c, nil
}

// toProto renders the run. Call it holding mergeOrderMu.
func (r *mergeRun) toProto(repoID string) *pb.MergeOrder {
	order := mergeOrderProto(repoID, r.run.Groups(), r.ready, r.run)
	order.IsRunning = r.finished.IsZero()
	order.StartedAt = timestamppb.New(r.started)
	if !order.IsRunning {
		order.FinishedAt = timestamppb.New(r.finished)
	}
	return order
}

func mergeOrderProto(repoID string, groups []mergeorder.Group, prs map[int]readyPR, run *mergeorder.Run) *pb.MergeOrder {
	order := &pb.MergeOrder{RepoId: repoID}
	for _, g := range groups {
		group := &pb.MergeOrderGroup{Kind: mergeGroupKinds[g.Kind]}
		for _, item := range g.Items {
			out := &pb.MergeOrderItem{
				SessionId: prs[item.Number].sessionID, PrNumber: clampInt32(item.Number), HeadSha: prs[item.Number].head,
				NeedsPrNumber: clampInt32(item.Needs), State: pb.MergeOrderItemState_MERGE_ORDER_ITEM_STATE_PLANNED,
			}
			for _, n := range item.RebaseAfter {
				out.RebaseAfterPrNumbers = append(out.RebaseAfterPrNumbers, clampInt32(n))
			}
			if run != nil {
				at := run.Progress(item.Number)
				out.State, out.SkipReason = mergeItemStates[at.State], mergeSkipReasons[at.Skip]
			}
			group.Items = append(group.Items, out)
		}
		order.Groups = append(order.Groups, group)
	}
	return order
}

var mergeGroupKinds = map[mergeorder.Kind]pb.MergeOrderGroupKind{
	mergeorder.Independent: pb.MergeOrderGroupKind_MERGE_ORDER_GROUP_KIND_INDEPENDENT,
	mergeorder.Stack:       pb.MergeOrderGroupKind_MERGE_ORDER_GROUP_KIND_STACK,
	mergeorder.Overlapping: pb.MergeOrderGroupKind_MERGE_ORDER_GROUP_KIND_OVERLAPPING,
}

var mergeItemStates = map[mergeorder.State]pb.MergeOrderItemState{
	mergeorder.Planned: pb.MergeOrderItemState_MERGE_ORDER_ITEM_STATE_PLANNED,
	mergeorder.Waiting: pb.MergeOrderItemState_MERGE_ORDER_ITEM_STATE_WAITING,
	mergeorder.Merging: pb.MergeOrderItemState_MERGE_ORDER_ITEM_STATE_MERGING,
	mergeorder.Merged:  pb.MergeOrderItemState_MERGE_ORDER_ITEM_STATE_MERGED,
	mergeorder.Skipped: pb.MergeOrderItemState_MERGE_ORDER_ITEM_STATE_SKIPPED,
}

var mergeSkipReasons = map[mergeorder.Skip]pb.MergeSkipReason{
	mergeorder.NotSkipped:       pb.MergeSkipReason_MERGE_SKIP_REASON_UNSPECIFIED,
	mergeorder.SkipFailed:       pb.MergeSkipReason_MERGE_SKIP_REASON_FAILED,
	mergeorder.SkipNeedsPerson:  pb.MergeSkipReason_MERGE_SKIP_REASON_NEEDS_PERSON,
	mergeorder.SkipNeedsSkipped: pb.MergeSkipReason_MERGE_SKIP_REASON_NEEDS_SKIPPED,
	mergeorder.SkipClosed:       pb.MergeSkipReason_MERGE_SKIP_REASON_CLOSED,
	mergeorder.SkipTimedOut:     pb.MergeSkipReason_MERGE_SKIP_REASON_TIMED_OUT,
	mergeorder.SkipRefused:      pb.MergeSkipReason_MERGE_SKIP_REASON_REFUSED,
	mergeorder.SkipStopped:      pb.MergeSkipReason_MERGE_SKIP_REASON_STOPPED,
}
