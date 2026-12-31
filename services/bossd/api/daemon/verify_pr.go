package server

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"time"

	"connectrpc.com/connect"

	"github.com/recurser/bossalib/attention"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/kit/config"
	"github.com/recurser/bossalib/kit/trackerkey"
	"github.com/recurser/bossalib/kit/vcs"
	"github.com/recurser/bossd/internal/domain"
	"github.com/recurser/bossd/internal/session"
)

// VerifyVerbs is the operator surface consumed by verification handlers.
type VerifyVerbs interface {
	Accept(context.Context, domain.VerifyTarget, domain.VerifyAccept) (domain.VerifyAcceptResult, error)
	Blockers(context.Context, domain.VerifyTarget, string) (domain.VerifyBlockers, error)
	FollowUp(context.Context, domain.VerifyTarget, domain.VerifyFollowUp) (domain.VerifyFollowUpResult, error)
	SendBack(context.Context, domain.VerifyTarget, domain.VerifySendBack) (domain.VerifySendBackResult, error)
	Approve(context.Context, domain.VerifyTarget, *domain.VerifyMergeApproval) (domain.VerifyApproveResult, error)
	MarkMerged(context.Context, domain.VerifyTarget) (domain.VerifyMarkMergedResult, error)
}

// verifyVerbs remains an alias for the existing test injection hook.
type verifyVerbs = VerifyVerbs

// verifyVerbsFor returns the verbs that run with env as the child's whole
// environment. Tests substitute Server.newVerifyVerbs.
func (s *Server) verifyVerbsFor(env []string) verifyVerbs {
	if s.newVerifyVerbs != nil {
		return s.newVerifyVerbs(env)
	}
	return s.verifyVerbsFactory(env)
}

// ApproveSessionPR runs `verify-gate.mjs approve` for the session's PR on this
// host, so the operator need not be on the machine holding the worktree.
func (s *Server) ApproveSessionPR(ctx context.Context, req *connect.Request[pb.ApproveSessionPRRequest]) (*connect.Response[pb.ApproveSessionPRResponse], error) {
	target, env, err := s.verifyTarget(ctx, req.Msg.GetId(), req.Msg.GetIsDryRun())
	if err != nil {
		return nil, err
	}
	approver := approverOf(ctx)
	r, err := s.verifyVerbsFor(withApprover(env, approver)).Approve(ctx, target, nil)
	s.logApproval(req.Msg.GetId(), target.PR, approver, r, err)
	if err != nil {
		return nil, s.verifyBridgeError("approve", target, err)
	}
	return connect.NewResponse(&pb.ApproveSessionPRResponse{Result: approveResultProto(r)}), nil
}

// logApproval records who asked for an approval and how it ended. For an
// agent chat the line names the chat and its session.
func (s *Server) logApproval(id string, pr int, approver domain.CallerPrincipal, r domain.VerifyApproveResult, err error) {
	outcome := "not approved"
	switch {
	case err != nil:
		outcome = "refused"
	case r.DryRun || r.Planned:
		outcome = "planned"
	case r.Approved:
		outcome = "approved"
	}
	ev := logApprover(s.logger.Info().Str("session", id).Int("pr", pr).Str("outcome", outcome), approver)
	if err != nil {
		ev = ev.Err(err)
	}
	if r.ApprovalURL != "" {
		ev = ev.Str("approval_url", r.ApprovalURL)
	}
	ev.Msg("verify approval finished")
}

func approveResultProto(r domain.VerifyApproveResult) *pb.VerifyApproveResult {
	return &pb.VerifyApproveResult{
		IsApproved:    r.Approved,
		IsPlanned:     r.Planned,
		IsDryRun:      r.DryRun,
		Reason:        r.Reason,
		Waives:        r.Waives,
		Lifted:        r.Lifted,
		HeadSha:       r.HeadSHA,
		TrackerWrites: r.TrackerWrites,
		ApprovalUrl:   r.ApprovalURL,
		Why:           r.Why,
		Park:          r.Park,
		State:         r.State,
		SignOff:       r.SignOff,
		Detail:        r.Detail,
	}
}

// operatorMergeBudget splits OperatorMergeSession's time. total bounds the
// whole merge once it runs detached from the caller, up to the reply; approve
// is the slice the approval gets. The tracker bookkeeping runs after the reply
// on the worker's own budget. The handler is exempt from the daemon's generic
// write timeout, so a reply inside total still arrives.
type operatorMergeBudget struct {
	total, approve time.Duration
}

var defaultOperatorMergeBudget = operatorMergeBudget{total: config.OperatorMergeCeiling, approve: 60 * time.Second}

func (s *Server) mergeBudget() operatorMergeBudget {
	if s.operatorMergeBudget.total > 0 {
		return s.operatorMergeBudget
	}
	return defaultOperatorMergeBudget
}

// OperatorMergeSession is the operator's merge from a review or merge row, in
// one order that never merges what the operator did not see: refuse a FIX,
// check the live gate at the pinned head, record the head-bound approval
// (review rows and unverified heads), merge at that head, then owe the
// post-merge tracker bookkeeping to the worker and reply. Nothing is recorded
// when the gate refuses or the head moved. A merge the operator confirmed
// finishes even if they leave: the TUI lets them walk away, and quitting it
// drops the request context.
func (s *Server) OperatorMergeSession(ctx context.Context, req *connect.Request[pb.OperatorMergeSessionRequest]) (*connect.Response[pb.OperatorMergeSessionResponse], error) {
	pin, ok := vcs.NormalizeHeadSHA(req.Msg.GetExpectedHeadSha())
	if !ok {
		return nil, connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("expected_head_sha must be a 40-character hex commit SHA"))
	}
	budget := s.mergeBudget()
	runCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), budget.total)
	defer cancel()
	approver := approverOf(ctx)
	started := time.Now()
	var phases operatorMergePhases
	resp, pr, err := s.operatorMerge(runCtx, req.Msg, pin, budget, approver, &phases)
	phases.total = time.Since(started)
	s.logOperatorMergeOutcome(req.Msg.GetId(), pr, ctx.Err() != nil, resp, err, approver, phases)
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(resp), nil
}

// operatorMergePhases is how long each step of an operator merge took, for the
// outcome log: the live gate, the approval verb (zero when none ran), the
// merge from the repo lock through the post-merge display refresh, and the
// whole request up to its reply. The tracker bookkeeping runs after the reply
// and logs its own finish.
type operatorMergePhases struct {
	gate, approve, merge, total time.Duration
}

// operatorMerge is OperatorMergeSession on its detached context. It also
// returns the session's PR once known, for the outcome log, and records how
// long each phase took in phases.
func (s *Server) operatorMerge(ctx context.Context, req *pb.OperatorMergeSessionRequest, pin string, budget operatorMergeBudget, approver domain.CallerPrincipal, phases *operatorMergePhases) (*pb.OperatorMergeSessionResponse, int, error) {
	id := req.GetId()
	// An archive waits until the merge is over: the approval runs in the
	// session worktree, and the merge can archive the session. The tracker
	// bookkeeping, which also runs in the worktree, takes its own hold when it
	// is handed off, released once the worker has run it.
	defer s.archiveDeferral().hold(id)()
	target, env, err := s.verifyTarget(ctx, id, false)
	if err != nil {
		return nil, 0, err
	}
	if err := s.refuseFixAttention(ctx, id, target.PR); err != nil {
		return nil, target.PR, err
	}
	// Hold "merging" from the gate until the merge returns, so every client
	// sees the merge the operator asked for until it has landed and the
	// display has been re-polled. MergeSession takes its own hold inside this
	// one; releasing it leaves this one standing.
	releaseMerging := func() {}
	if s.displayTracker != nil {
		releaseMerging = s.displayTracker.HoldMerging(id)
	}
	defer releaseMerging()
	verbs := s.verifyVerbsFor(withApprover(env, approver))
	resp := &pb.OperatorMergeSessionResponse{}
	c, err := s.clearMerge(ctx, verbs, target, id, pin, req.GetWaives(), req.GetShouldApprove(), budget, phases)
	if err != nil {
		return nil, target.PR, err
	}
	if resp.Approval = c.approval; c.approval != nil && !c.approval.GetIsApproved() {
		return resp, target.PR, nil
	}
	mergeStarted := time.Now()
	merged, err := s.mergeSession(ctx, id, c.gate)
	phases.merge = time.Since(mergeStarted)
	releaseMerging()
	if err != nil {
		if resp.Approval != nil {
			return nil, target.PR, approvalStandsError(err, resp.Approval)
		}
		return nil, target.PR, err
	}
	resp.IsMerged = true
	resp.Session = merged.Msg.GetSession()
	resp.MergeDetail = merged.Msg.GetDetail()
	o := s.handOffTrackerMerge(ctx, id, verbs, target)
	resp.TrackerWrites, resp.TrackerWhy, resp.TrackerTicket = o.writes, o.why, o.ticket
	return resp, target.PR, nil
}

// clearedMerge is a session an operator may merge at its pin: the live gate
// passed there and, where verify had not, so did an approval. A refused
// approval leaves gate without one.
type clearedMerge struct {
	id       string
	target   domain.VerifyTarget
	verbs    verifyVerbs
	gate     mergeGate
	approval *pb.VerifyApproveResult
}

// clearMerge runs the live gate at pin, then records an approval there when
// the caller asks for one or verify has not passed it.
func (s *Server) clearMerge(ctx context.Context, verbs verifyVerbs, target domain.VerifyTarget, id, pin string, waives []string, shouldApprove bool, budget operatorMergeBudget, phases *operatorMergePhases) (clearedMerge, error) {
	c := clearedMerge{id: id, target: target, verbs: verbs}
	gateStarted := time.Now()
	verdict, err := s.operatorMergeGate(ctx, id, target.PR, pin)
	phases.gate = time.Since(gateStarted)
	if err != nil {
		return c, err
	}
	c.gate = mergeGate{pin: pin, passed: &verdict}
	if !shouldApprove && verdict.verified {
		return c, nil
	}
	approveCtx, cancel := context.WithTimeout(ctx, budget.approve)
	defer cancel()
	approveStarted := time.Now()
	r, err := verbs.Approve(approveCtx, target, &domain.VerifyMergeApproval{Head: pin, Waives: waives})
	phases.approve = time.Since(approveStarted)
	if err != nil {
		return c, s.verifyBridgeError("approve", target, err)
	}
	c.approval = approveResultProto(r)
	if approved, ok := vcs.NormalizeHeadSHA(r.HeadSHA); r.Approved && ok && strings.EqualFold(approved, pin) {
		c.gate.approvedHead = pin
	}
	return c, nil
}

// logOperatorMergeOutcome records how an operator merge ended and how long
// each phase took, so the outcome of one the operator left before it answered
// is still on record and a slow merge says where its time went.
func (s *Server) logOperatorMergeOutcome(id string, pr int, operatorLeft bool, resp *pb.OperatorMergeSessionResponse, err error, approver domain.CallerPrincipal, phases operatorMergePhases) {
	outcome := "not approved"
	switch {
	case err != nil:
		outcome = "refused"
	case resp.GetIsMerged():
		outcome = "merged"
	}
	ev := logApprover(s.logger.Info().Str("session", id).Int("pr", pr).Str("outcome", outcome).Bool("operator_left", operatorLeft), approver).
		Dur("gate", phases.gate).Dur("approve", phases.approve).Dur("merge", phases.merge).Dur("total", phases.total)
	if err != nil {
		ev = ev.Err(err)
	}
	if resp.GetIsMerged() {
		ev = ev.Str("tracker_writes", resp.GetTrackerWrites()).Str("tracker_why", resp.GetTrackerWhy())
	}
	if a := resp.GetApproval(); a != nil && !a.GetIsApproved() {
		ev = ev.Str("reason", a.GetReason()).Str("detail", a.GetDetail())
	}
	ev.Msg("operator merge finished")
}

func (s *Server) refuseFixAttention(ctx context.Context, id string, pr int) error {
	got, err := s.GetSession(withOwnFaults(ctx), connect.NewRequest(&pb.GetSessionRequest{Id: id}))
	if err != nil {
		return err
	}
	a := got.Msg.GetSession().GetAttention()
	if a.GetKind() != pb.AttentionKind_ATTENTION_KIND_FIX {
		return nil
	}
	override := fmt.Sprintf("use boss merge %s to override", id)
	if slices.ContainsFunc(a.GetParkCodes(), func(code string) bool { return !attention.IsAdmissionHoldCode(code) }) {
		override = fmt.Sprintf("use boss pr approve %d to override", pr)
	}
	return connect.NewError(connect.CodeFailedPrecondition, fmt.Errorf("PR #%d is blocked: %s; %s", pr, a.GetSentence(), override))
}

// operatorMergeGate runs a stricter live gate than MergeSession's before an
// approval is recorded, so an approval is never left standing on a head that
// could not merge, is a draft, has checks still running, or moved since the
// operator looked. The verdict it passes is the one the merge then trusts.
func (s *Server) operatorMergeGate(ctx context.Context, id string, pr int, pin string) (mergeVerdict, error) {
	sess, err := s.sessions.Get(ctx, id)
	if err != nil {
		return mergeVerdict{}, connect.NewError(connect.CodeInternal, fmt.Errorf("get session: %w", err))
	}
	repo, err := s.repos.Get(ctx, sess.RepoID)
	if err != nil {
		return mergeVerdict{}, connect.NewError(connect.CodeInternal, fmt.Errorf("get repo: %w", err))
	}
	mb, verdict, err := s.liveMergeBlock(ctx, repo.OriginURL, pr, pin, operatorApprovalBlocks)
	switch {
	case errors.Is(err, vcs.ErrHeadMismatch):
		return mergeVerdict{}, connect.NewError(connect.CodeFailedPrecondition, fmt.Errorf("%w; nothing was approved or merged", err))
	case err != nil:
		return mergeVerdict{}, connect.NewError(connect.CodeCanceled, fmt.Errorf("merge abandoned while checking the live merge gate: %w", err))
	case mb != nil:
		return mergeVerdict{}, connect.NewError(connect.CodeFailedPrecondition, fmt.Errorf("merge blocked: gate=%s; %s; nothing was approved or merged", mb.Gate.Slug(), mb.Detail))
	}
	return verdict, nil
}

// approvalStandsError keeps a refused merge's code and says that the approval
// recorded just before it still stands on that head.
func approvalStandsError(err error, approval *pb.VerifyApproveResult) error {
	msg := err.Error()
	var ce *connect.Error
	if errors.As(err, &ce) {
		msg = ce.Message()
	}
	return connect.NewError(connect.CodeOf(err), fmt.Errorf("%s; the approval of %s (%s) stays recorded", msg, approval.GetHeadSha(), approval.GetApprovalUrl()))
}

// markMerged runs the toolbox's post-merge tracker bookkeeping on what is left
// of the merge's detached budget, and is skipped when nothing is. A failure is
// reported, never returned.
func (s *Server) markMerged(ctx context.Context, verbs verifyVerbs, target domain.VerifyTarget) trackerMergeOutcome {
	if ctx.Err() != nil {
		s.logger.Warn().Int("pr", target.PR).Str("repo", target.Repo).Msg("operator merge: no time left for tracker bookkeeping")
		return trackerMergeOutcome{writes: "failed", why: "no time was left to update the tracker"}
	}
	r, err := verbs.MarkMerged(ctx, target)
	switch {
	case err != nil:
		s.logger.Warn().Err(err).Int("pr", target.PR).Str("repo", target.Repo).Msg("operator merge: tracker bookkeeping failed")
		return trackerMergeOutcome{writes: "failed", why: err.Error()}
	case !r.Merged:
		return trackerMergeOutcome{writes: "skipped", why: r.Reason}
	}
	return trackerMergeOutcome{writes: r.TrackerWrites, why: r.Why, ticket: r.Ticket()}
}

// verifyTarget resolves the session's PR, repo slug and worktree, and the
// environment the verb runs under: this daemon's, then the tracker keys from
// the worktree .env and the repo's stored secrets, with every proof key pinned
// empty. The repo's LINEAR_API_KEY is what lets the verb remove the
// needs-human label; an operator's shell rarely carries it.
func (s *Server) verifyTarget(ctx context.Context, id string, dryRun bool) (domain.VerifyTarget, []string, error) {
	return s.verifyTargetIn(ctx, id, dryRun, false)
}

// verifyTargetIn is verifyTarget; with orCheckout, a session whose worktree is
// gone (archived since its merge) runs in the repo's own checkout instead.
func (s *Server) verifyTargetIn(ctx context.Context, id string, dryRun, orCheckout bool) (domain.VerifyTarget, []string, error) {
	if id == "" {
		return domain.VerifyTarget{}, nil, connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("id is required"))
	}
	sess, err := s.sessions.Get(ctx, id)
	if errors.Is(err, domain.ErrNotFound) {
		return domain.VerifyTarget{}, nil, connect.NewError(connect.CodeNotFound, fmt.Errorf("session not found: %s", id))
	}
	if err != nil {
		return domain.VerifyTarget{}, nil, connect.NewError(connect.CodeInternal, fmt.Errorf("get session: %w", err))
	}
	if sess.PRNumber == nil || *sess.PRNumber < 1 {
		return domain.VerifyTarget{}, nil, connect.NewError(connect.CodeFailedPrecondition, fmt.Errorf("session %s has no pull request", id))
	}
	if sess.WorktreePath == "" {
		return domain.VerifyTarget{}, nil, connect.NewError(connect.CodeFailedPrecondition, fmt.Errorf("session %s has no worktree", id))
	}
	repo := session.RepoForSessionEnv(ctx, s.repos, sess.RepoID, sess.ID, "verify verb", s.logger)
	var slug string
	dir := sess.WorktreePath
	if repo != nil {
		slug = strings.ToLower(vcs.RepoSlug(repo.OriginURL))
		if info, err := os.Stat(dir); orCheckout && (err != nil || !info.IsDir()) && repo.LocalPath != "" {
			dir = repo.LocalPath
		}
	}
	env := os.Environ()
	var dropped []string
	for k, v := range s.environmentOverlay(map[string]string{}, dir, repo) {
		switch {
		case slices.Contains(verbTrackerKeys, k) || trackerkey.IsVariable(k):
			env = append(env, k+"="+v)
		case !slices.Contains(s.verifyProofKeys, k):
			dropped = append(dropped, k)
		}
	}
	// The verbs never use a proof credential, so every proof key is pinned
	// empty whatever the daemon or the repo's .env holds.
	for _, k := range s.verifyProofKeys {
		env = append(env, k+"=")
	}
	if len(dropped) > 0 {
		slices.Sort(dropped)
		s.logger.Debug().Str("session", id).Strs("dropped_keys", dropped).Msg("verify verb: .env keys outside the tracker allowlist not passed")
	}
	return domain.VerifyTarget{PR: *sess.PRNumber, Repo: slug, Dir: dir, DryRun: dryRun}, env, nil
}

// verbTrackerKeys, and the variables of named tracker keys, are the only .env
// and stored-secret keys the verbs take: the tracker adapter's
// (tracker/adapter.mjs) and the repo's stored secrets. The
// verbs run gh, git and boss as the account boss merges with, the daemon's, so
// anything else a .env sets (a stale GITHUB_TOKEN, HOME, a proxy, GH_HOST)
// could change who gh acts as or where its traffic goes.
var verbTrackerKeys = []string{"TRACKER", "LINEAR_API_KEY", "LINEAR_API_ENDPOINT", "SENTRY_API_KEY", "SENTRY_ORG"}

// verifyBridgeError maps a bridge failure onto a connect code. A timeout stays
// distinguishable so the caller can say an approval may already be posted.
func (s *Server) verifyBridgeError(verb string, t domain.VerifyTarget, err error) error {
	s.logger.Warn().Err(err).Str("verb", verb).Int("pr", t.PR).Str("repo", t.Repo).Msg("verify verb failed")
	code := connect.CodeInternal
	switch {
	case errors.Is(err, domain.ErrVerifyNodeTimeout):
		code = connect.CodeDeadlineExceeded
	case errors.Is(err, domain.ErrVerifyInvalidTarget),
		errors.Is(err, domain.ErrVerifyToolboxMissing),
		errors.Is(err, domain.ErrVerifyNodeMissing):
		code = connect.CodeFailedPrecondition
	}
	return connect.NewError(code, err)
}

// FollowUpSessionPRNotes files selected verify notes on the daemon host.
func (s *Server) FollowUpSessionPRNotes(ctx context.Context, req *connect.Request[pb.FollowUpSessionPRNotesRequest]) (*connect.Response[pb.FollowUpSessionPRNotesResponse], error) {
	selection, err := (domain.VerifyFollowUp{VerifyNoteIDs: req.Msg.GetVerifyNoteIds(), All: req.Msg.GetShouldFollowUpAll()}).Normalize()
	if err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, err)
	}
	runCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), domain.VerifyVerbTimeout)
	defer cancel()
	target, env, err := s.verifyTargetIn(runCtx, req.Msg.GetId(), req.Msg.GetIsDryRun(), true)
	if err != nil {
		return nil, err
	}
	r, err := s.verifyVerbsFor(env).FollowUp(runCtx, target, selection)
	if err != nil {
		return nil, s.verifyBridgeError("follow-up", target, err)
	}
	return connect.NewResponse(&pb.FollowUpSessionPRNotesResponse{Result: followUpResultProto(r)}), nil
}

func followUpResultProto(r domain.VerifyFollowUpResult) *pb.VerifyFollowUpResult {
	out := &pb.VerifyFollowUpResult{IsOk: r.OK, IsDryRun: r.DryRun, Reason: r.Reason, UnknownVerifyNoteIds: r.UnknownVerifyNoteIDs, HeadSha: r.HeadSHA, Comment: r.Comment}
	for _, n := range r.Notes {
		note := &pb.VerifyNoteFollowUp{VerifyNoteId: n.VerifyNoteID, Outcome: n.Outcome, IsLinked: n.IsLinked, Reason: n.Reason}
		if n.Ticket != nil {
			note.TicketIdentifier = n.Ticket.Identifier
			note.TicketUrl = n.Ticket.URL
		}
		out.Notes = append(out.Notes, note)
	}
	return out
}
