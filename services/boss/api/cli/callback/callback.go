package callback

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/recurser/boss/api/cli/cliutil"

	"charm.land/bubbles/v2/table"

	"github.com/recurser/boss/internal/domain/display"
	"github.com/recurser/boss/internal/domain/rpcerr"
	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
	"google.golang.org/protobuf/types/known/timestamppb"

	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/githubcallback"
	"github.com/recurser/bossalib/kit/vcs"
	"github.com/recurser/bossalib/models"
)

// githubCallbackJSON is the stable, documented schema emitted by
// `boss callback add|list --json`. Field names are part of the machine contract
// scripts depend on: renames are breaking changes. Timestamps are RFC3339
// strings, empty when the underlying timestamp is nil/zero. The registered
// message body is a secret and is deliberately NOT part of this schema — it is
// never echoed back on any surface.
type githubCallbackJSON struct {
	ID                      string `json:"id"`
	GroupID                 string `json:"group_id"`
	TargetChatID            string `json:"target_chat_id"`
	RepoOwner               string `json:"repo_owner"`
	RepoName                string `json:"repo_name"`
	PRNumber                int32  `json:"pr_number"`
	Trigger                 string `json:"trigger"`
	State                   string `json:"state"`
	AttemptCount            int32  `json:"attempt_count"`
	LastEvent               string `json:"last_event"`
	LastError               string `json:"last_error"`
	TriggeredAt             string `json:"triggered_at"`
	DeliveredAt             string `json:"delivered_at"`
	ExpiresAt               string `json:"expires_at"`
	CreatedAt               string `json:"created_at"`
	UpdatedAt               string `json:"updated_at"`
	ShouldRequireTransition bool   `json:"should_require_transition"`
	HasObservedBaseline     bool   `json:"has_observed_baseline"`
}

// callbackNoticePrefix is the leading token of the split-pair advisory the
// daemon composes. Tests assert this identifier rather than duplicating the
// daemon's sentence, so rewording the notice does not silently un-test it.
const callbackNoticePrefix = "warning:"

// writeCallbackNotice emits a non-empty daemon advisory on stderr, leaving
// stdout to carry only the documented result. `boss callback add --json` has a
// stable machine contract (githubCallbackJSON); an advisory written to stdout
// would either break that contract or, added as a key, silently widen it. It
// follows writeDaemonLoginNote for the same reason.
func writeCallbackNotice(cmd *cobra.Command, notice string) {
	if strings.TrimSpace(notice) == "" {
		return
	}
	_, _ = fmt.Fprintln(cmd.ErrOrStderr(), notice)
}

// githubCallbackToJSON maps a proto GitHubCallback to the stable JSON schema.
// It never copies the message body (a secret) into the output.
func githubCallbackToJSON(cb *pb.GitHubCallback) githubCallbackJSON {
	return githubCallbackJSON{
		ID:                      cb.GetId(),
		GroupID:                 cb.GetGroupId(),
		TargetChatID:            cb.GetTargetChatId(),
		RepoOwner:               cb.GetRepoOwner(),
		RepoName:                cb.GetRepoName(),
		PRNumber:                cb.GetPrNumber(),
		Trigger:                 cb.GetTrigger(),
		State:                   cb.GetState(),
		AttemptCount:            cb.GetAttemptCount(),
		LastEvent:               cb.GetLastEvent(),
		LastError:               cb.GetLastError(),
		TriggeredAt:             cliutil.Rfc3339OrEmpty(cb.GetTriggeredAt()),
		DeliveredAt:             cliutil.Rfc3339OrEmpty(cb.GetDeliveredAt()),
		ExpiresAt:               cliutil.Rfc3339OrEmpty(cb.GetExpiresAt()),
		CreatedAt:               cliutil.Rfc3339OrEmpty(cb.GetCreatedAt()),
		UpdatedAt:               cliutil.Rfc3339OrEmpty(cb.GetUpdatedAt()),
		ShouldRequireTransition: cb.GetShouldRequireTransition(),
		HasObservedBaseline:     cb.GetHasObservedBaseline(),
	}
}

// g.resolveCallbackChat picks the target chat for a callback: the explicit --chat
// flag wins, else the ambient BOSS_AGENT_SESSION_ID (the chat this agent is
// running as). Returns an actionable error when neither is available so the
// caller knows exactly how to supply it.
func (g *group) resolveCallbackChat(cmd *cobra.Command) (string, error) {
	if chat, _ := cmd.Flags().GetString("chat"); strings.TrimSpace(chat) != "" {
		return strings.TrimSpace(chat), nil
	}
	if chat := strings.TrimSpace(g.getenv("BOSS_AGENT_SESSION_ID")); chat != "" {
		return chat, nil
	}
	return "", fmt.Errorf("no target chat: pass --chat <agent-session-id> (BOSS_AGENT_SESSION_ID is unset, so there is no ambient chat to default to)")
}

// g.resolveCallbackRepo determines the owner/repo for a callback registration.
// The explicit --repo owner/repo flag wins. Otherwise, when a bare PR number
// was given, it falls back to the owning repo's origin (resolved from the local
// session context) so an agent running inside a repo need not restate it. A
// full PR URL carries its own owner/repo, so repo context is optional there and
// only validated for agreement. Returns ("", "") with nil error when no context
// is available — ParsePRRef then produces the actionable "needs repository
// context" error for a bare number, or accepts a URL as-is.
func (g *group) resolveCallbackRepo(cmd *cobra.Command, c Client) (owner, repo string) {
	if slug, _ := cmd.Flags().GetString("repo"); strings.TrimSpace(slug) != "" {
		// Explicit flag: split leniently; a malformed value surfaces via
		// ParsePRRef's disagreement/needs-context errors rather than here.
		o, r, err := githubcallback.SplitRepo(slug)
		if err != nil {
			return "", ""
		}
		return o, r
	}
	// Fall back to the owning repo's origin URL, resolved from the working
	// directory. This is a local-only convenience; a remote (bosso) client
	// returns no context and the caller must pass --repo or a URL.
	wd, err := os.Getwd()
	if err != nil {
		return "", ""
	}
	resolved, err := c.ResolveContext(cmd.Context(), wd)
	if err != nil || resolved.GetRepo() == nil {
		return "", ""
	}
	slug := vcs.RepoSlug(resolved.GetRepo().GetOriginUrl())
	if slug == "" {
		return "", ""
	}
	o, r, err := githubcallback.SplitRepo(slug)
	if err != nil {
		return "", ""
	}
	return o, r
}

func (g *group) runCallbackAdd(cmd *cobra.Command, prRef, triggerArg string) error {
	// Validate the trigger before the client is built. newClient may spawn or
	// contact the daemon, so a typo'd trigger validated after it would surface
	// as "daemon failed" instead of "unknown trigger".
	if _, err := githubcallback.ValidateTrigger(triggerArg); err != nil {
		return err
	}
	c, err := g.newClient(cmd)
	if err != nil {
		return err
	}
	return g.runCallbackAddWithClient(cmd, c, prRef, triggerArg)
}

// g.runCallbackAddWithClient is the client-injected seam `add` is tested through,
// mirroring g.runCallbackListWithClient and g.runCallbackRemoveWithClient. It is
// what lets a test assert that the daemon's advisory lands on stderr while
// --json stdout stays byte-clean, without standing up a daemon.
func (g *group) runCallbackAddWithClient(cmd *cobra.Command, c Client, prRef, triggerArg string) error {
	trigger, err := githubcallback.ValidateTrigger(triggerArg)
	if err != nil {
		return err
	}

	chat, err := g.resolveCallbackChat(cmd)
	if err != nil {
		return err
	}

	ctxOwner, ctxRepo := g.resolveCallbackRepo(cmd, c)
	ref, err := githubcallback.ParsePRRef(prRef, ctxOwner, ctxRepo)
	if err != nil {
		return err
	}

	expiresIn, _ := cmd.Flags().GetString("expires-in")
	expiresAt, err := githubcallback.ParseExpiresIn(expiresIn, time.Now().UTC())
	if err != nil {
		return err
	}

	message, _ := cmd.Flags().GetString("message")
	if strings.TrimSpace(message) == "" {
		return fmt.Errorf("--message is required (the prompt delivered to the chat when the callback fires)")
	}

	req := &pb.CreateGitHubCallbackRequest{
		TargetChatId: chat,
		RepoOwner:    ref.Owner,
		RepoName:     ref.Repo,
		PrNumber:     ref.PRNumber,
		Trigger:      string(trigger),
		Message:      message,
		ExpiresAt:    timestamppb.New(expiresAt),
	}
	if group, _ := cmd.Flags().GetString("group"); strings.TrimSpace(group) != "" {
		g := strings.TrimSpace(group)
		req.GroupId = &g
	}
	if onTransition, _ := cmd.Flags().GetBool("on-transition"); onTransition {
		req.ShouldRequireTransition = &onTransition
	}
	if independent, _ := cmd.Flags().GetBool("independent-watch"); independent {
		req.IsIndependentWatch = &independent
	}

	resp, err := c.CreateGitHubCallback(cmd.Context(), req)
	if err != nil {
		return fmt.Errorf("create github callback: %w", err)
	}
	cb := resp.GetGithubCallback()

	// Before the --json early return, so the advisory is never lost to a
	// machine-readable invocation — which is the one most likely to be arming
	// blind.
	writeCallbackNotice(cmd, resp.GetNoticeText())

	if asJSON, _ := cmd.Flags().GetBool("json"); asJSON {
		return cliutil.EmitJSON(cmd, githubCallbackToJSON(cb))
	}
	_, _ = fmt.Fprintf(cmd.OutOrStdout(),
		"Registered callback %s: notify %s when %s/%s#%d %s (expires %s)\n",
		cb.GetId(), cb.GetTargetChatId(), cb.GetRepoOwner(), cb.GetRepoName(),
		cb.GetPrNumber(), triggerLabel(cb.GetTrigger()), cliutil.Rfc3339OrEmpty(cb.GetExpiresAt()))
	return nil
}

func (g *group) runCallbackList(cmd *cobra.Command) error {
	c, err := g.newClient(cmd)
	if err != nil {
		return err
	}
	return g.runCallbackListWithClient(cmd, c)
}

func (g *group) runCallbackListWithClient(cmd *cobra.Command, c Client) error {
	req := &pb.ListGitHubCallbacksRequest{}
	// --chat filters by target chat; unset means "all chats" for a remote fan-out
	// or every callback on the local daemon.
	if cmd.Flags().Changed("chat") {
		chat, _ := cmd.Flags().GetString("chat")
		req.TargetChatId = &chat
	}
	if cmd.Flags().Changed("repo") {
		slug, _ := cmd.Flags().GetString("repo")
		owner, repo, err := githubcallback.SplitRepo(slug)
		if err != nil {
			return err
		}
		req.RepoOwner = &owner
		req.RepoName = &repo
	}
	if cmd.Flags().Changed("state") {
		state, _ := cmd.Flags().GetString("state")
		req.State = &state
	}
	if cmd.Flags().Changed("trigger") {
		trig, _ := cmd.Flags().GetString("trigger")
		trigger, err := githubcallback.ValidateTrigger(trig)
		if err != nil {
			return err
		}
		s := string(trigger)
		req.Trigger = &s
	}

	prNumber, err := callbackPRFilter(cmd)
	if err != nil {
		return err
	}
	callbacks, err := listScopedCallbacks(cmd, c, req, prNumber)
	if err != nil {
		return err
	}
	if cmd.Flags().Changed("id") {
		id, _ := cmd.Flags().GetString("id")
		id = strings.TrimSpace(id)
		filtered := callbacks[:0]
		for _, cb := range callbacks {
			if cb.GetId() == id {
				filtered = append(filtered, cb)
			}
		}
		callbacks = filtered
		if len(callbacks) == 0 {
			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "Callback %s not found.\n", id)
			return fmt.Errorf("github callback %s not found", id)
		}
	}

	if asJSON, _ := cmd.Flags().GetBool("json"); asJSON {
		out := make([]githubCallbackJSON, len(callbacks))
		for i, cb := range callbacks {
			out[i] = githubCallbackToJSON(cb)
		}
		return cliutil.EmitJSON(cmd, out)
	}

	if len(callbacks) == 0 {
		_, _ = fmt.Fprintln(cmd.OutOrStdout(), "No GitHub callbacks.")
		_, _ = fmt.Fprintln(cmd.OutOrStdout(), "0 callbacks (complete listing)")
		return nil
	}

	ids := make([]string, len(callbacks))
	prs := make([]string, len(callbacks))
	triggers := make([]string, len(callbacks))
	states := make([]string, len(callbacks))
	chats := make([]string, len(callbacks))
	expiries := make([]string, len(callbacks))
	reasons := make([]string, len(callbacks))
	for i, cb := range callbacks {
		ids[i] = cb.GetId()
		prs[i] = fmt.Sprintf("%s/%s#%d", cb.GetRepoOwner(), cb.GetRepoName(), cb.GetPrNumber())
		triggers[i] = cb.GetTrigger()
		states[i], reasons[i] = callbackListState(cb)
		chats[i] = cb.GetTargetChatId()
		expiries[i] = cliutil.OrDash(cliutil.Rfc3339OrEmpty(cb.GetExpiresAt()))
	}

	cols := callbackListColumns(ids, prs, triggers, states, chats, expiries)
	waiting := slices.ContainsFunc(reasons, func(r string) bool { return r != "" })
	if waiting {
		cols = append(cols, table.Column{Title: "REASON", Width: display.MaxColWidth("REASON", reasons, 0)})
	}
	rows := make([]table.Row, len(callbacks))
	for i := range callbacks {
		rows[i] = table.Row{ids[i], prs[i], triggers[i], states[i], chats[i], expiries[i]}
		if waiting {
			rows[i] = append(rows[i], reasons[i])
		}
	}
	t := table.New(
		table.WithColumns(cols),
		table.WithRows(rows),
		table.WithHeight(len(rows)+1),
		table.WithWidth(display.CLIColumnsWidth(cols)),
		table.WithStyles(display.CLITableStyles()),
		table.WithFocused(false),
	)
	_, _ = fmt.Fprintln(cmd.OutOrStdout(), t.View())
	_, _ = fmt.Fprintf(cmd.OutOrStdout(), "%d callbacks (complete listing)\n", len(callbacks))
	_, _ = fmt.Fprintln(cmd.OutOrStdout(), callbackGroupSummary(callbacks))
	return nil
}

// callbackListState returns the STATE cell for a callback row, and the reason
// when it is waiting. A triggered callback whose delivery waits for the chat to
// take it reads "waiting"; the worker records why in last_error.
func callbackListState(cb *pb.GitHubCallback) (state, reason string) {
	isWaiting := cb.GetLastError() == models.GitHubCallbackComposerOccupiedWait || cb.GetLastError() == models.GitHubCallbackChatBusyWait
	if cb.GetState() == string(models.GitHubCallbackStateTriggered) && isWaiting {
		return "waiting", cb.GetLastError()
	}
	return cb.GetState(), ""
}

// ungroupedListLabel names the ungrouped bucket in the list footer.
const ungroupedListLabel = "ungrouped"

// callbackGroupSummary tallies how many of the LISTED callbacks share each
// group, so a pass/fail pair split across two groups of one is visible on
// inspection instead of only at registration time.
//
// The count is deliberately scoped to the rows shown, and the text says so: the
// tally is computed client-side from group_id, which is already on the wire, so
// a filtered listing cannot see a sibling it filtered out. A footer that read
// as a daemon-wide group size would be wrong under every --chat/--repo/--state
// filter.
//
// Ungrouped rows are NOT summed into one bucket. An ungrouped callback is its
// own group of one — which is exactly why it cancels nothing — so reporting
// three of them as a group of three would invert the fact the footer exists to
// show. They are reported as a count of groups of one.
func callbackGroupSummary(callbacks []*pb.GitHubCallback) string {
	sizes := map[string]int{}
	var ungrouped int
	for _, cb := range callbacks {
		if g := strings.TrimSpace(cb.GetGroupId()); g != "" {
			sizes[g]++
			continue
		}
		ungrouped++
	}

	names := make([]string, 0, len(sizes))
	for g := range sizes {
		names = append(names, g)
	}
	sort.Strings(names)

	parts := make([]string, 0, len(names)+1)
	for _, g := range names {
		parts = append(parts, fmt.Sprintf("%s=%d", g, sizes[g]))
	}
	if ungrouped > 0 {
		parts = append(parts, fmt.Sprintf("%s=%d (each its own group of one)", ungroupedListLabel, ungrouped))
	}
	if len(parts) == 0 {
		return "Group sizes among the callbacks shown: none"
	}
	return "Group sizes among the callbacks shown: " + strings.Join(parts, ", ")
}

// triggerColCap is the TRIGGER column cap for `boss callback list`. It is
// derived from the trigger vocabulary instead of hard-coded because the table
// silently clips a cell to its column width: a cap shorter than the longest
// valid trigger renders `checks_passed_ready` as `checks_passed_re`. Deriving
// it means growing the vocabulary can never reintroduce that truncation, while
// still bounding the column against an unrecognised (arbitrarily long) trigger
// echoed back by the daemon.
func triggerColCap() int {
	widest := len("TRIGGER")
	for _, tr := range githubcallback.ValidTriggers() {
		if n := len(string(tr)); n > widest {
			widest = n
		}
	}
	return widest
}

// callbackListColumns builds the `boss callback list` table columns. Extracted
// so the widths — and the no-truncation guarantee for the TRIGGER column — are
// testable without a daemon.
func callbackListColumns(ids, prs, triggers, states, chats, expiries []string) []table.Column {
	return []table.Column{
		{Title: "ID", Width: display.MaxColWidth("ID", ids, 0)},
		{Title: "PR", Width: display.MaxColWidth("PR", prs, 30)},
		{Title: "TRIGGER", Width: display.MaxColWidth("TRIGGER", triggers, triggerColCap())},
		{Title: "STATE", Width: display.MaxColWidth("STATE", states, 12)},
		{Title: "CHAT", Width: display.MaxColWidth("CHAT", chats, 0)},
		{Title: "EXPIRES", Width: display.MaxColWidth("EXPIRES", expiries, 20)},
	}
}

func (g *group) runCallbackRemove(cmd *cobra.Command, args []string) error {
	all, err := validateCallbackRemoveArgs(cmd, args)
	if err != nil {
		return err
	}
	c, err := g.newClient(cmd)
	if err != nil {
		return err
	}
	if all {
		return g.runCallbackRemoveAllWithClient(cmd, c)
	}
	return g.runCallbackRemoveWithClient(cmd, c, args[0])
}

// validateCallbackRemoveArgs enforces that `remove` names exactly one target:
// either a positional <callback-id> or --all, never both and never neither. The
// scope flags (--pr, --repo) and --json only describe a bulk removal, so they
// are refused beside a single id rather than silently ignored. It runs before
// the client is built so a malformed invocation never reaches the daemon.
func validateCallbackRemoveArgs(cmd *cobra.Command, args []string) (all bool, err error) {
	all, _ = cmd.Flags().GetBool("all")
	switch {
	case all && len(args) > 0:
		return false, cliutil.CodedError(cliutil.CodeInvalidArgument, fmt.Errorf("pass either <callback-id> or --all, not both"))
	case !all && len(args) == 0:
		return false, cliutil.CodedError(cliutil.CodeInvalidArgument, fmt.Errorf("pass a <callback-id> to remove one callback, or --all to remove every active callback for the chat"))
	}
	if !all {
		for _, name := range []string{"pr", "repo", "json"} {
			if cmd.Flags().Changed(name) {
				return false, cliutil.CodedError(cliutil.CodeInvalidArgument, fmt.Errorf("--%s only applies with --all", name))
			}
		}
	}
	return all, nil
}

// callbackPRFilter reads the optional --pr filter, returning 0 when --pr was
// not given. The filter is applied client-side on pr_number (the list RPC has
// no PR field), which keeps this a CLI-only change with no API version bump.
func callbackPRFilter(cmd *cobra.Command) (int32, error) {
	if !cmd.Flags().Changed("pr") {
		return 0, nil
	}
	pr, err := cmd.Flags().GetInt32("pr")
	if err != nil {
		return 0, err
	}
	if pr <= 0 {
		return 0, cliutil.CodedError(cliutil.CodeInvalidArgument, fmt.Errorf("--pr must be a positive PR number, got %d", pr))
	}
	return pr, nil
}

// listScopedCallbacks is the one scoped read `list` and `remove --all` share, so
// the two can never disagree about which rows a scope selects. The server-side
// filters travel in req; prNumber (0 = any) narrows the result client-side. It
// returns a fresh slice, never the client's own backing array.
func listScopedCallbacks(cmd *cobra.Command, c Client, req *pb.ListGitHubCallbacksRequest, prNumber int32) ([]*pb.GitHubCallback, error) {
	callbacks, err := c.ListGitHubCallbacks(cmd.Context(), req)
	if err != nil {
		return nil, fmt.Errorf("list github callbacks: %w", err)
	}
	out := make([]*pb.GitHubCallback, 0, len(callbacks))
	for _, cb := range callbacks {
		if prNumber != 0 && cb.GetPrNumber() != prNumber {
			continue
		}
		out = append(out, cb)
	}
	return out, nil
}

// callbackStateActive is the armed, not-yet-matched state.
const callbackStateActive = "active"

// callbackLiveStates are the non-terminal states `remove --all` removes and
// its post-condition counts. A leased or triggered row has not delivered yet
// and still wakes the chat, so leaving one behind would be a silent armed
// watch; a terminal row (delivered/canceled/expired) is no longer live, so one
// that finished between the list and the delete must not fail the cleanup.
var callbackLiveStates = map[string]bool{callbackStateActive: true, "leased": true, "triggered": true}

// callbackRemoveAllJSON is the stable, documented schema emitted by
// `boss callback remove --all --json`. Like githubCallbackJSON, field names are
// a machine contract: renames are breaking changes. removed lists every
// selected id that is no longer active after the removal (deleted now, or
// already gone when the delete ran); remaining_active lists every id the
// post-condition re-list still found active — non-empty means the cleanup
// failed and the command exited non-zero. pr_number is null when --pr was not
// given.
type callbackRemoveAllJSON struct {
	Removed         []string `json:"removed"`
	RemainingActive []string `json:"remaining_active"`
	Chat            string   `json:"chat"`
	PRNumber        *int32   `json:"pr_number"`
}

// g.runCallbackRemoveAllWithClient removes every active callback owned by the
// resolved chat (optionally narrowed by --pr / --repo), then re-lists the same
// scope and fails, naming every id, when any active row remains. Both the
// zero-match case and success print an explicit count, so "matched nothing"
// and "cleaned up" are each stated rather than read off silence.
func (g *group) runCallbackRemoveAllWithClient(cmd *cobra.Command, c Client) error {
	asJSON, _ := cmd.Flags().GetBool("json")
	chat, err := g.resolveCallbackChat(cmd)
	if err != nil {
		return err
	}
	prNumber, err := callbackPRFilter(cmd)
	if err != nil {
		return err
	}
	// No server-side state filter: listActive keeps every live state.
	req := &pb.ListGitHubCallbacksRequest{TargetChatId: &chat}
	if cmd.Flags().Changed("repo") {
		slug, _ := cmd.Flags().GetString("repo")
		owner, repo, err := githubcallback.SplitRepo(slug)
		if err != nil {
			return err
		}
		req.RepoOwner = &owner
		req.RepoName = &repo
	}

	// listActive re-applies the chat and state scope client-side as well: the
	// post-condition must count only this chat's active rows even if a daemon
	// ever widened its server-side filtering.
	listActive := func() ([]*pb.GitHubCallback, error) {
		rows, err := listScopedCallbacks(cmd, c, req, prNumber)
		if err != nil {
			return nil, err
		}
		active := rows[:0]
		for _, cb := range rows {
			if cb.GetTargetChatId() == chat && callbackLiveStates[strings.ToLower(cb.GetState())] {
				active = append(active, cb)
			}
		}
		return active, nil
	}

	selected, err := listActive()
	if err != nil {
		return err
	}
	var deleteErrs []error
	for _, cb := range selected {
		id := cb.GetId()
		resp, err := c.DeleteGitHubCallback(cmd.Context(), chat, id)
		if err != nil {
			// A row that fired or expired between the list and the delete is
			// gone, which is what this command wants.
			if rpcerr.KindOf(err) == rpcerr.NotFound {
				continue
			}
			deleteErrs = append(deleteErrs, fmt.Errorf("remove github callback %s: %w", id, err))
			continue
		}
		switch outcome := resp.GetOutcome(); outcome {
		case "", "deleted", "not_found":
		default:
			deleteErrs = append(deleteErrs, fmt.Errorf("remove github callback %s: outcome %q", id, outcome))
		}
	}

	remaining, err := listActive()
	if err != nil {
		return errors.Join(append(deleteErrs, fmt.Errorf("verify cleanup: %w", err))...)
	}
	remainingIDs := make([]string, 0, len(remaining))
	still := make(map[string]bool, len(remaining))
	for _, cb := range remaining {
		remainingIDs = append(remainingIDs, cb.GetId())
		still[cb.GetId()] = true
	}
	removedIDs := make([]string, 0, len(selected))
	for _, cb := range selected {
		if !still[cb.GetId()] {
			removedIDs = append(removedIDs, cb.GetId())
		}
	}

	var failure error
	if len(remainingIDs) > 0 {
		deleteErrs = append(deleteErrs, fmt.Errorf("cleanup incomplete: %d active callback(s) remain for chat %s%s: %s",
			len(remainingIDs), chat, callbackPRSuffix(prNumber), strings.Join(remainingIDs, ", ")))
	}
	if len(deleteErrs) > 0 {
		failure = errors.Join(deleteErrs...)
	}

	if asJSON {
		out := callbackRemoveAllJSON{Removed: removedIDs, RemainingActive: remainingIDs, Chat: chat}
		if prNumber != 0 {
			pr := prNumber
			out.PRNumber = &pr
		}
		if failure != nil {
			return cliutil.EmitJSONReportedFailure(cmd, out, failure)
		}
		return cliutil.EmitJSON(cmd, out)
	}
	line := fmt.Sprintf("Removed %d callback(s) for chat %s%s; %d active remain", len(removedIDs), chat, callbackPRSuffix(prNumber), len(remainingIDs))
	if len(remainingIDs) > 0 {
		line += ": " + strings.Join(remainingIDs, ", ")
	}
	_, _ = fmt.Fprintln(cmd.OutOrStdout(), line+".")
	return failure
}

func callbackPRSuffix(prNumber int32) string {
	if prNumber == 0 {
		return ""
	}
	return fmt.Sprintf(" PR #%d", prNumber)
}

func (g *group) runCallbackRemoveWithClient(cmd *cobra.Command, c Client, id string) error {
	if ids := splitCallbackIDBlob(id); len(ids) > 1 {
		return fmt.Errorf("callback id must be one id, got %d ids: %s", len(ids), strings.Join(ids, ", "))
	}
	chat, err := g.resolveCallbackChat(cmd)
	if err != nil {
		return err
	}
	resp, err := c.DeleteGitHubCallback(cmd.Context(), chat, strings.TrimSpace(id))
	if err != nil {
		switch rpcerr.KindOf(err) {
		case rpcerr.NotFound:
			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "Callback %s not found.\n", strings.TrimSpace(id))
		case rpcerr.PermissionDenied:
			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "Callback %s not owned by %s.\n", strings.TrimSpace(id), chat)
		default:
		}
		return fmt.Errorf("remove github callback: %w", err)
	}
	outcome := resp.GetOutcome()
	if outcome == "" {
		outcome = "deleted"
	}
	switch outcome {
	case "deleted":
		_, _ = fmt.Fprintf(cmd.OutOrStdout(), "Removed callback %s.\n", strings.TrimSpace(id))
	case "not_found":
		_, _ = fmt.Fprintf(cmd.OutOrStdout(), "Callback %s not found.\n", strings.TrimSpace(id))
		return fmt.Errorf("github callback %s not found", strings.TrimSpace(id))
	case "not_owned":
		_, _ = fmt.Fprintf(cmd.OutOrStdout(), "Callback %s not owned by %s.\n", strings.TrimSpace(id), chat)
		return fmt.Errorf("github callback %s not owned by %s", strings.TrimSpace(id), chat)
	default:
		return fmt.Errorf("remove github callback: unknown outcome %q", outcome)
	}
	return nil
}

func splitCallbackIDBlob(id string) []string {
	return strings.FieldsFunc(strings.TrimSpace(id), func(r rune) bool {
		return r == ',' || r == ' ' || r == '\t' || r == '\n' || r == '\r'
	})
}

// triggerLabels maps each known trigger constant to its short natural-language
// clause for human output ("is merged", "passes checks", …). Keyed on the
// models.GitHubCallbackTrigger constants, never on a positional index or a
// bare string literal, so the mapping stays correct regardless of the order
// ValidTriggers() returns them in.
var triggerLabels = map[models.GitHubCallbackTrigger]string{
	models.GitHubCallbackTriggerMerged:            "is merged",
	models.GitHubCallbackTriggerClosed:            "is closed",
	models.GitHubCallbackTriggerChecksPassed:      "passes checks",
	models.GitHubCallbackTriggerChecksFailed:      "fails checks",
	models.GitHubCallbackTriggerReadyForReview:    "is ready for review",
	models.GitHubCallbackTriggerChecksPassedReady: "passes checks while ready for review",
}

// triggerLabel renders a trigger as a short natural-language clause for human
// output ("is merged", "passes checks", …). Delivery is only a signal that the
// event fired; callers must still verify the PR's actual state. Falls back to
// the raw trigger string for an unknown key.
func triggerLabel(trigger string) string {
	if label, ok := triggerLabels[models.GitHubCallbackTrigger(trigger)]; ok {
		return label
	}
	return trigger
}

// callbackAddSignatureHint is appended when `boss callback add` is handed an
// event-shaped flag. `--on` is borrowed from `boss broadcast subscribe`, and
// `--trigger` / `--pr` guess at a flag form; add takes both positionally.
const callbackAddSignatureHint = "boss callback add takes the PR and trigger positionally: " +
	"boss callback add <pr> <trigger> --message <prompt> (--on belongs to boss broadcast subscribe)"

// callbackAddEventFlags are the unknown flags that earn the signature hint.
var callbackAddEventFlags = map[string]bool{"on": true, "trigger": true, "pr": true}

// callbackAddFlagErrorHook wraps the root cliutil.FlagErrorHook for `add`: an unknown
// --on/--trigger/--pr returns the original error plus the real signature, and
// every other rejection is exactly what the root hook would have produced.
// cobra consults a command's own FlagErrorFunc before its parent's, so this
// must delegate rather than replace. The result is still an INVALID_ARGUMENT
// cliutil.CodedError, so the cliutil.EmitRootJSONFailure backstop renders it under --json.
func callbackAddFlagErrorHook(cmd *cobra.Command, err error) error {
	var notExist *pflag.NotExistError
	if errors.As(err, &notExist) && notExist.GetSpecifiedShortnames() == "" &&
		callbackAddEventFlags[notExist.GetSpecifiedName()] {
		return cliutil.CodedError(cliutil.CodeInvalidArgument, fmt.Errorf("%w; %s", err, callbackAddSignatureHint))
	}
	return cliutil.FlagErrorHook(cmd, err)
}

func (g *group) callbackCmd() *cobra.Command {
	callback := &cobra.Command{
		Use:   "callback",
		Short: "Manage GitHub PR callbacks (durable one-shot event notifications)",
		Long: "Register a durable, one-shot notification that fires a prompt into a chat " +
			"when a GitHub pull request reaches a chosen state (merged, closed, checks passed, " +
			"checks failed, ready for review, or checks passed while ready for review). " +
			"Delivery is a signal that the event fired — always verify the " +
			"PR's actual state before acting on it. A merged wait is also told, " +
			"once per blocked head and without firing, when a check fails or the PR " +
			"is closed unmerged, so it can fix the PR and still hear the merge.",
	}

	add := &cobra.Command{
		Use:   "add <pr> <trigger>",
		Short: "Register a callback for a pull request event",
		Long: "Register a one-shot callback. <pr> is a PR number (with repository context) " +
			"or a full https://github.com/owner/repo/pull/N URL. <trigger> is one of: " +
			strings.Join(githubcallback.ValidTriggerStrings(), ", ") + ". " +
			"Triggers match on PR state, not on transitions, so arming one against a PR " +
			"that already satisfies it fires on the next evaluation.",
		Args: cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			return g.runCallbackAdd(cmd, args[0], args[1])
		},
	}
	add.Flags().String("chat", "", "Target agent-session (chat) id to notify (default: $BOSS_AGENT_SESSION_ID)")
	add.Flags().String("repo", "", "Repository as owner/repo (default: the current repository's origin)")
	add.Flags().String("message", "", "Prompt delivered to the chat when the callback fires (required)")
	add.Flags().String("expires-in", "", "Expiry as a duration (e.g. 24h, 7d, 2w); default 24h, max 30d. A watch must outlast the wait it backs")
	add.Flags().String("group", "", "Optional group id; siblings in a group cancel each other on first fire")
	add.Flags().Bool("on-transition", false, "Fire only after the trigger transitions from unsatisfied to satisfied")
	add.Flags().Bool("independent-watch", false, "This watch is meant to outlive any sibling, so do not warn that a mutually exclusive callback is armed under another group. Records intent; it changes nothing about when the callback fires")
	add.Flags().Bool("json", false, "Emit the created callback as a stable JSON schema on stdout only")
	add.SetFlagErrorFunc(callbackAddFlagErrorHook)

	list := &cobra.Command{
		Use:     "list",
		Aliases: []string{"ls"},
		Short:   "List registered GitHub callbacks",
		RunE: func(cmd *cobra.Command, args []string) error {
			return g.runCallbackList(cmd)
		},
	}
	list.Flags().String("chat", "", "Filter by target agent-session (chat) id")
	list.Flags().String("repo", "", "Filter by repository as owner/repo")
	list.Flags().String("trigger", "", "Filter by trigger ("+strings.Join(githubcallback.ValidTriggerStrings(), ", ")+")")
	list.Flags().String("state", "", "Filter by state (active, leased, triggered, delivered, canceled, expired)")
	list.Flags().String("id", "", "Filter by callback id")
	list.Flags().Int32("pr", 0, "Filter by pull request number (matched on pr_number)")
	list.Flags().Bool("json", false, "Emit a stable JSON schema instead of a table, on stdout only")

	remove := &cobra.Command{
		Use:     "remove (<callback-id> | --all)",
		Aliases: []string{"rm"},
		Short:   "Remove a GitHub callback by id, or every active callback for the chat",
		Long: "Remove one callback by id, or with --all every active callback owned by the " +
			"resolved chat (optionally narrowed by --pr and --repo), then re-list that scope " +
			"and exit non-zero naming any id still active.",
		Args: cobra.RangeArgs(0, 1),
		RunE: g.runCallbackRemove,
	}
	remove.Flags().String("chat", "", "Owning chat id (default: $BOSS_AGENT_SESSION_ID). Honoured locally as well as remotely: it is the ownership guard, so removing a callback owned by another chat is refused, and it is the routing key for a remote daemon")
	remove.Flags().Bool("all", false, "Remove every active callback owned by the chat (instead of one <callback-id>), then verify none remain")
	remove.Flags().Int32("pr", 0, "With --all: only callbacks for this pull request number")
	remove.Flags().String("repo", "", "With --all: only callbacks for this repository (owner/repo)")
	remove.Flags().Bool("json", false, "With --all: emit {removed, remaining_active, chat, pr_number} as JSON on stdout only")

	callback.AddCommand(add, list, remove)
	return callback
}

// Client is the command group transport surface.
type Client interface {
	CreateGitHubCallback(ctx context.Context, req *pb.CreateGitHubCallbackRequest) (*pb.CreateGitHubCallbackResponse, error)
	DeleteGitHubCallback(ctx context.Context, targetChatID, id string) (*pb.DeleteGitHubCallbackResponse, error)
	ListGitHubCallbacks(ctx context.Context, req *pb.ListGitHubCallbacksRequest) ([]*pb.GitHubCallback, error)
	ResolveContext(ctx context.Context, workingDir string) (*pb.ResolveContextResponse, error)
}

type group struct {
	newClient cliutil.ClientFactory[Client]
	getenv    func(string) string
}

// New builds commands with execution-time transport and environment dependencies.
func New(factory cliutil.ClientFactory[Client], getenv func(string) string) *cobra.Command {
	return (&group{newClient: factory, getenv: getenv}).callbackCmd()
}
