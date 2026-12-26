package session

import pb "github.com/recurser/bossalib/gen/bossanova/v1"

// newDetachRequest builds the CreateSessionRequest for the non-interactive
// `boss new --repo --prompt` scripting path. Detach is always true here: the
// prompt runs as a headless agent pass (codex exec / claude --print) on the
// daemon. The local --detach flag only governs whether this CLI waits/attaches
// after creating the session; interactive TUI sessions leave Detach false and
// start the agent on attach instead. agentName and model are optional
// (empty → server/agent default) and stay unset in the request when empty.
// account is optional and carries flag PRESENCE: nil omits account_id (the
// daemon applies its default-account policy), a non-nil pointer (even to "")
// binds explicitly — "" is the account-0 opt-out that skips the policy.
//
// It takes a named options struct rather than a positional parameter list:
// the list was already at six arguments and the tracker/tmux flags would have
// taken it to ten same-typed strings and bools, where a transposed pair is
// invisible at the call site and silently sends the URL as the id.
func newDetachRequest(opts newSessionOpts) *pb.CreateSessionRequest {
	req := &pb.CreateSessionRequest{
		RepoId:     opts.RepoID,
		BaseBranch: opts.BaseBranch,
		// Verbatim. The daemon only auto-submits an unattended prompt when it is
		// one trimmed line starting with `/` or `$`, so the CLI must not wrap,
		// prefix, trim or reflow it on the way in.
		Plan:  opts.Prompt,
		Title: opts.Title,
		// Detach and IsTmuxUnattended are orthogonal, not alternatives: the
		// daemon carries both on StartSessionOpts and mints a finalize hook
		// token when EITHER is set. Detach means "run the initial agent pass
		// headlessly"; is_tmux_unattended means "host it in a durable tmux pane
		// that survives a daemon restart". --tmux-unattended therefore adds to
		// this scripting path's always-true Detach rather than replacing it.
		Detach:           true,
		IsTmuxUnattended: opts.TmuxUnattended,
		// Plain proto bools use false for "not requested"; unlike --account,
		// they need no presence pointer. Preserve Detach: it mints the finalize
		// hook token, which opens a deferred PR when the run produces commits.
		// Paneless runs reach finalize through the run-completion poller.
		DeferPr:      opts.DeferPR,
		IsQuickChat:  opts.QuickChat,
		IsVerifyOnly: opts.VerifyOnly,
		PolicyRef:    opts.PolicyRef,
		Force:        opts.Force,
	}
	if opts.AgentName != "" {
		req.AgentName = &opts.AgentName
	}
	if opts.Model != "" {
		req.Model = &opts.Model
	}
	if opts.Effort != "" {
		req.Effort = &opts.Effort
	}
	if opts.Account != nil {
		req.AccountId = opts.Account
	}
	req.Pool = opts.Pool
	req.SubagentPool = opts.SubagentPool
	// The tracker fields are `optional` in the proto, so an omitted flag must
	// leave the field nil: a present-but-empty pointer is a different wire
	// signal, and the daemon's tracker-id dedup keys on presence.
	if opts.TrackerID != "" {
		req.TrackerId = &opts.TrackerID
	}
	if opts.TrackerSource != "" {
		req.TrackerSource = &opts.TrackerSource
	}
	if opts.TrackerURL != "" {
		req.TrackerUrl = &opts.TrackerURL
	}
	// pr_number is `optional`: nil keeps the fresh-branch path, a value selects
	// the daemon's existing-pr path.
	if opts.PrNumber != nil {
		n := *opts.PrNumber
		req.PrNumber = &n
	}
	if opts.ParentTicket != "" {
		req.EpicTrackerId = &opts.ParentTicket
	}
	if opts.CreatorSession != "" {
		req.CreatorSessionId = &opts.CreatorSession
	}
	return req
}

// newSessionOpts carries the `boss new` non-interactive flag set through to the
// CreateSessionRequest builder. Named fields, not positional arguments — see
// newDetachRequest.
type newSessionOpts struct {
	RepoID     string
	BaseBranch string
	Prompt     string
	Title      string
	AgentName  string
	Model      string
	Effort     string
	// Account carries flag PRESENCE: nil = absent, non-nil (even "") = explicit.
	Account *string
	// Pool binds the main agent to a pool's best key; SubagentPool runs its
	// no-model subagents on another. Both nil when the flag is absent.
	Pool         *string
	SubagentPool *string
	// TmuxUnattended requests a durable tmux-hosted pane that survives a daemon
	// restart. Independent of Detach — see newDetachRequest.
	TmuxUnattended bool
	// DeferPR opens a PR at finalize only if the run committed work, while
	// still creating a worktree and branch. No-op runs leave no empty PR.
	DeferPR bool
	// QuickChat creates a session in the repo checkout without a worktree,
	// branch, PR or initial agent run. runNewDetach reports the absent chat id
	// on stderr and in JSON next_action. runNew rejects pairing with DeferPR.
	QuickChat bool
	// VerifyOnly prevents automatic repair for a session adopted to verify a PR.
	VerifyOnly bool
	PolicyRef  string // origin branch a verify-only session reads trial verify policy from
	// Force bypasses the daemon's already-shipped and duplicate-session guards.
	Force bool
	// Tracker* bind the session to an external issue. Empty = flag absent, which
	// leaves the corresponding optional proto field unset.
	TrackerID     string
	TrackerSource string
	TrackerURL    string
	// PrNumber binds an existing PR's head; nil creates a fresh branch.
	PrNumber *int32
	// ParentTicket is the epic ticket an epic run launches under.
	ParentTicket string
	// CreatorSession is the session this command runs in, so the daemon can
	// nest the new one under an orchestrator.
	CreatorSession string
}
