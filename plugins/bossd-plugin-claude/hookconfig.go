package main

import (
	"bytes"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"regexp"
	"strings"
	"syscall"

	"github.com/recurser/bossalib/contract/plugin/worktreefiles"
)

// hookMatcherKey is the matcher string we stamp on the session-keyed
// Stop-hook group so WriteHookConfig can identify and replace its own
// entry on re-runs without clobbering any Stop hooks a repo's setup
// script may have written first.
const hookMatcherKey = "bossd-finalize"

// runHookMatcherPrefix is the matcher prefix used for run-scoped Stop-hook
// groups. Each run gets its own unique matcher
// ("bossd-agent-run-{agentSessionID}"). A run-keyed write sweeps any
// pre-existing bossd-agent-run-* siblings so the file stays capped at one
// run entry; the session-keyed bossd-finalize entry is left untouched.
const runHookMatcherPrefix = "bossd-agent-run-"

// questionHookURLPrefix is the unique substring of the BOS-485 Notification
// (question) hook's POST URL. bossd keys the Notification array off this — NOT
// the Claude matcher — because that matcher is a real notification-type filter
// (an empty matcher fires on every type), a value the hook necessarily shares
// with any sibling chat's question hook or a user-authored Notification hook.
// The URL carries the agent_session_id, so "/hooks/question/{id}" uniquely
// identifies one run's entry, and the bare prefix identifies "any bossd
// question hook" for the stale-sibling sweep.
const questionHookURLPrefix = "/hooks/question/"

// promptSubmittedHookURLPrefix is the unique substring of the delivery-receipt
// UserPromptSubmit hook's POST URL. Like the question hook, bossd owns this
// entry by its URL (/hooks/prompt-submitted/{id}), never by matcher, so a
// user-authored UserPromptSubmit hook is never touched.
const promptSubmittedHookURLPrefix = "/hooks/prompt-submitted/"

// turnEndedHookURLPrefix is the unique substring of the turn-ended Stop hook's
// POST URL (/hooks/turn-ended/{id}). Owned by URL like the prompt receipt, so a
// user-authored or run-keyed Stop hook is never touched.
const turnEndedHookURLPrefix = "/hooks/turn-ended/"

// maxTurnEndedHooks caps the turn-ended entries one settings file keeps. Unlike
// the prompt receipt, every chat in a worktree needs its own (a build chat and
// a verify chat run side by side), and every Claude process there fires every
// entry, so the oldest are dropped past the cap rather than one per file.
const maxTurnEndedHooks = 8

// WriteHookConfig writes (or merges) a Stop-hook entry into
// worktreePath/.claude/settings.local.json. The entry POSTs to the
// bossd loopback hook server with a Bearer token so FinalizeSession (or,
// for run-scoped entries, the per-run completion handler) runs when
// Claude finishes producing output in the worktree.
//
// Note: Claude's Stop hook fires at the end of EVERY main-agent turn, including
// mid-run pauses (e.g. awaiting a background subagent), so the POST is a per-turn
// hint, not a completion signal. The cron path's run-completion gating lives on
// the bossd side in CronCompletionGate (cronRunIsOver); a Stop alone never
// finalizes a still-working cron session.
//
// When agentSessionID == "" (legacy / cron path):
//   - Matcher is "bossd-finalize".
//   - URL is /hooks/finalize/{sessionID}.
//
// When agentSessionID != "" (run-scoped path, e.g. repair chat runs):
//   - Matcher is "bossd-agent-run-{agentSessionID}" — unique per run.
//   - URL is /hooks/agent-run-complete/{agentSessionID}.
//   - Coexists with any existing session-keyed entry; both can fire.
//
// Merge semantics:
//   - Missing file → a new file is created.
//   - Empty file  → treated as "{}".
//   - Top-level JSON must be an object; non-object JSON is an error.
//   - All existing keys are preserved. "hooks" and "hooks.Stop" are
//     created only when absent.
//   - Inside Stop[], the first entry whose matcher matches the one we're
//     installing is replaced in place. On a run-keyed write, all other
//     bossd-agent-run-* entries are pruned first (stale leak recovery).
//     The session-keyed bossd-finalize entry and any user/repo Stop hooks
//     are always left untouched.
//
// Reads and writes stay inside the worktree; symlinked .claude directories
// and settings.local.json files are refused.
//
// Writes are atomic: JSON is serialised to a sibling temp file inside
// the same .claude directory and renamed over the target, so a crash
// mid-write can't leave a half-written file visible to Claude.
func WriteHookConfig(worktreePath, sessionID, agentSessionID, token string, port int) error {
	if worktreePath == "" {
		return errors.New("worktreePath is required")
	}
	if sessionID == "" {
		return errors.New("sessionID is required")
	}
	if token == "" {
		return errors.New("token is required")
	}
	if port <= 0 {
		return fmt.Errorf("port must be positive, got %d", port)
	}

	hookConfigMu.Lock()
	defer hookConfigMu.Unlock()
	worktree, err := openClaudeDir(worktreePath, true)
	if err != nil {
		return err
	}

	defer func() { _ = worktree.Close() }()
	root, err := loadHookAndHealConfig(worktree, worktreePath)
	if err != nil {
		return err
	}

	hooks := asMap(root, "hooks")
	stops := asSlice(hooks, "Stop")
	var staleRunIDs, staleNotifIDs []string

	// Run-keyed writes sweep stale sibling run entries first so the file can't
	// grow one bossd-agent-run-* entry per run forever. The legacy/finalize
	// path (agentSessionID == "") upserts in place and may legitimately coexist
	// with an active run entry, so it does not sweep.
	stopKind, stopIdentity := hookAuthKindStopFinalize, sessionID
	if agentSessionID != "" {
		stopKind, stopIdentity = hookAuthKindStopRun, agentSessionID
		stops, staleRunIDs = pruneRunHooks(stops)
	}

	stopHeaderPath, err := writeHookAuthFile(worktreePath, stopKind, stopIdentity, token)
	if err != nil {
		return err
	}
	matcher, urlPath := hookEntryShape(sessionID, agentSessionID)
	entry, err := bossdStopEntry(matcher, urlPath, stopHeaderPath, port)
	if err != nil {
		return err
	}

	stops = upsertByMatcher(stops, matcher, entry)
	hooks["Stop"] = stops

	// Run-scoped writes also install a Claude Code Notification hook (BOS-485)
	// so a "needs the human" event drives CHAT_STATUS_QUESTION via an explicit
	// signal instead of the pane regex. It POSTs the SAME per-run token to
	// /hooks/question/{agentSessionID}, forwarding the notification payload on
	// stdin so bossd can classify by notification_type. The session-keyed
	// finalize path (agentSessionID == "") has no agent_session_id to key or
	// POST, so it installs no Notification hook.
	//
	// Unlike Stop, Claude's Notification event FILTERS its matcher by
	// notification TYPE (permission_prompt, idle_prompt, …); a synthetic per-run
	// identifier there matches no type, so the hook would never fire (the
	// original BOS-485 inert bug). We therefore install an EMPTY matcher — fire
	// on every type — and let bossd decide which types mean "needs the human".
	// Because the matcher is no longer a unique per-run key, bossd owns this
	// entry by the unique substring of its POST URL (/hooks/question/{id})
	// rather than by matcher — see questionHookURLPrefix. pruneQuestionHooks
	// also sweeps the pre-fix inert entry (same URL, old matcher), so an upgrade
	// heals itself.
	if agentSessionID != "" {
		notifURL := questionHookURLPrefix + agentSessionID
		var notifs []any
		notifs, staleNotifIDs = pruneQuestionHooks(asSlice(hooks, "Notification"))
		notifHeaderPath, err := writeHookAuthFile(worktreePath, hookAuthKindNotification, agentSessionID, token)
		if err != nil {
			return err
		}
		notifEntry, err := bossdNotificationEntry(notifURL, notifHeaderPath, port)
		if err != nil {
			return err
		}
		notifs = upsertByCommandURL(notifs, notifURL, notifEntry)
		hooks["Notification"] = notifs
	}

	root["hooks"] = hooks
	if err := writeHookConfigJSON(worktree, root); err != nil {
		return err
	}
	if agentSessionID == "" {
		return nil
	}
	return errors.Join(
		removeStaleHookAuthFiles(worktreePath, hookAuthKindStopRun, staleRunIDs, agentSessionID),
		removeStaleHookAuthFiles(worktreePath, hookAuthKindNotification, staleNotifIDs, agentSessionID),
	)
}

// hookEntryShape returns (matcher, urlPath) for the Stop-hook entry
// WriteHookConfig should install. agentSessionID == "" picks the legacy
// session-keyed shape; otherwise the run-keyed shape is used.
func hookEntryShape(sessionID, agentSessionID string) (string, string) {
	if agentSessionID != "" {
		return runHookMatcherPrefix + agentSessionID,
			"/hooks/agent-run-complete/" + agentSessionID
	}
	return hookMatcherKey, "/hooks/finalize/" + sessionID
}

// upsertByMatcher replaces the first entry in stops whose matcher equals
// the supplied key, or appends entry if no match exists. Other entries
// (including run-keyed siblings or unrelated user hooks) are left
// untouched. Returns a fresh slice — never aliases or mutates the input
// backing array (matching pruneRunHooks).
func upsertByMatcher(stops []any, matcher string, entry map[string]any) []any {
	out := make([]any, len(stops), len(stops)+1)
	copy(out, stops)
	for i, raw := range out {
		m, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		existing, _ := m["matcher"].(string)
		if existing == matcher {
			out[i] = entry
			return out
		}
	}
	return append(out, entry)
}

// pruneRunHooks drops every Stop entry whose matcher carries the run-scoped
// prefix (runHookMatcherPrefix) and returns the removed agent session IDs. The
// session-keyed bossd-finalize entry and any user/repo Stop hooks are
// preserved. Returns a fresh slice — never aliases or mutates the input backing
// array.
//
// Safe because runs are sequential per worktree (see Global Constraints): any
// pre-existing run entry belongs to a finished run whose RemoveAgentRunHook
// cleanup was missed (e.g. a daemon crash), so removing it can't orphan a live
// run's completion ping.
func pruneRunHooks(stops []any) ([]any, []string) {
	kept := make([]any, 0, len(stops))
	var removedIDs []string
	for _, raw := range stops {
		if m, ok := raw.(map[string]any); ok {
			if matcher, _ := m["matcher"].(string); strings.HasPrefix(matcher, runHookMatcherPrefix) {
				if id := strings.TrimPrefix(matcher, runHookMatcherPrefix); id != "" {
					removedIDs = append(removedIDs, id)
				}
				continue
			}
		}
		kept = append(kept, raw)
	}
	return kept, removedIDs
}

func entryCommandURLIdentity(raw any, urlPrefix string) (string, bool) {
	m, ok := raw.(map[string]any)
	if !ok {
		return "", false
	}
	inner, ok := m["hooks"].([]any)
	if !ok {
		return "", false
	}
	for _, h := range inner {
		hm, ok := h.(map[string]any)
		if !ok {
			continue
		}
		cmd, _ := hm["command"].(string)
		idx := strings.Index(cmd, urlPrefix)
		if idx < 0 {
			continue
		}
		rest := cmd[idx+len(urlPrefix):]
		if end := strings.IndexAny(rest, " \t\r\n'\"&|;><"); end >= 0 {
			rest = rest[:end]
		}
		return rest, true
	}
	return "", false
}

// entryCommandContains reports whether raw is a Claude hook group whose inner
// {type,command} entries include a command containing substr. This is how the
// Notification array identifies bossd's own question hook — by its POST URL
// rather than by matcher, since the matcher is now a shared type filter.
func entryCommandContains(raw any, substr string) bool {
	_, ok := entryCommandURLIdentity(raw, substr)
	return ok
}

// pruneQuestionHooks drops every Notification entry that is one of bossd's
// question hooks (its command POSTs to questionHookURLPrefix), regardless of
// agent_session_id, and returns the removed agent session IDs. User/repo
// Notification hooks are preserved. Returns a fresh slice — never aliases or
// mutates the input backing array. The URL-based analogue of pruneRunHooks, and
// safe for the same reason: runs are sequential per worktree, so a pre-existing
// question hook belongs to a finished run whose cleanup was missed. It also
// sweeps the pre-fix inert entry (same URL, old per-run matcher), so an upgrade
// heals itself.
func pruneQuestionHooks(notifs []any) ([]any, []string) {
	return pruneCommandURLHooks(notifs, questionHookURLPrefix)
}

// upsertByCommandURL replaces the first Notification entry whose command
// contains urlPath, or appends entry when none match. Ownership key for the
// Notification array (see questionHookURLPrefix) — the URL-based analogue of
// upsertByMatcher. Returns a fresh slice — never aliases or mutates the input.
func upsertByCommandURL(notifs []any, urlPath string, entry map[string]any) []any {
	out := make([]any, len(notifs), len(notifs)+1)
	copy(out, notifs)
	for i, raw := range out {
		if entryCommandContains(raw, urlPath) {
			out[i] = entry
			return out
		}
	}
	return append(out, entry)
}

// removeCommandURLFromHookArray drops the entry from hooks[key] whose command
// contains urlPath. URL-based analogue of removeMatcherFromHookArray for the
// Notification array. Returns true when an entry was removed and the slice
// rewritten back into hooks. A missing key or wrong-typed value is a no-op
// returning false.
func removeCommandURLFromHookArray(hooks map[string]any, key, urlPath string) bool {
	arr, ok := hooks[key].([]any)
	if !ok {
		return false
	}
	kept := make([]any, 0, len(arr))
	for _, raw := range arr {
		if entryCommandContains(raw, urlPath) {
			continue
		}
		kept = append(kept, raw)
	}
	if len(kept) == len(arr) {
		return false
	}
	hooks[key] = kept
	return true
}

// RemoveRunHookConfig deletes the run-scoped Stop-hook entry
// (matcher runHookMatcherPrefix+agentSessionID) from
// worktreePath/.claude/settings.local.json. Inverse of WriteHookConfig's
// run-keyed path; the daemon calls it when a run completes so a finished
// run's completion ping can't linger. Missing file, missing hooks/Stop, or
// an already-absent entry are all no-ops (no error, no rewrite). The
// bossd-finalize entry and any user hooks are left untouched. Writes are
// atomic and confined to the worktree, refusing symlinked directories or files.
func RemoveRunHookConfig(worktreePath, agentSessionID string) error {
	if worktreePath == "" {
		return errors.New("worktreePath is required")
	}
	if agentSessionID == "" {
		return errors.New("agentSessionID is required")
	}
	hookConfigMu.Lock()
	defer hookConfigMu.Unlock()
	worktree, err := openClaudeDir(worktreePath, false)
	if errors.Is(err, fs.ErrNotExist) {
		return removeRunHookAuthFiles(worktreePath, agentSessionID)
	}
	if err != nil {
		return err
	}

	defer func() { _ = worktree.Close() }()
	root, err := loadHookConfig(worktree)
	if err != nil {
		return err
	}
	if hooks, ok := root["hooks"].(map[string]any); ok {
		// Remove the run-keyed entry from BOTH the Stop and Notification arrays
		// (BOS-485 added the Notification run hook). Each removal is independent —
		// a file that only ever had a Stop entry (pre-BOS-485, or a session-keyed
		// write) still cleans up correctly. Only rewrite when something changed.
		//
		// The Stop entry is keyed by its unique per-run matcher, but the Notification
		// entry uses an empty (type-filter) matcher, so it must be removed by the
		// unique substring of its POST URL instead — the same ownership key
		// WriteHookConfig upserts on (see questionHookURLPrefix). Matching the full
		// per-run URL removes only THIS run's entry, never a sibling's.
		matcher := runHookMatcherPrefix + agentSessionID
		changed := false
		changed = removeMatcherFromHookArray(hooks, "Stop", matcher) || changed
		changed = removeCommandURLFromHookArray(hooks, "Notification", questionHookURLPrefix+agentSessionID) || changed
		changed = removeCommandURLFromHookArray(hooks, "UserPromptSubmit", promptSubmittedHookURLPrefix+agentSessionID) || changed
		// The turn-ended entry stays: it belongs to the chat, not the run. The
		// run's last Stop can record a subagent still running, and only the chat's
		// next Stop reports it finished; maxTurnEndedHooks bounds the leftovers.
		if changed {
			if err := writeHookConfigJSON(worktree, root); err != nil {
				return err
			}
		}
	}
	return removeRunHookAuthFiles(worktreePath, agentSessionID)
}

// WritePromptSubmitHookConfig installs the delivery-receipt UserPromptSubmit
// hook for one chat into worktreePath/.claude/settings.local.json. It POSTs the
// hook payload (which carries Claude's session_id) to
// /hooks/prompt-submitted/{agentSessionID}, where bossd records that the
// chat's prompt was submitted.
//
// receiptToken is the per-chat bearer token bossd derives and expects as
// "Authorization: Bearer <token>"; bossd rejects a receipt without it. The
// token is written to an owner-only header file (passed to curl via -H @<file>)
// so it never appears in process argv. An empty token (an older bossd that
// sends none) writes the command without the header. The token must be URL-safe
// base64/hex characters only. Every Claude process in the worktree fires every
// entry, so bossd also discards a payload whose session_id names another chat.
//
// The command can never block or alter a prompt: UserPromptSubmit treats exit
// code 2 as "block and erase the prompt" and adds stdout to the model context,
// so curl's output is discarded and its exit status is forced to 0.
//
// Exactly one bossd entry is kept per file: other prompt-submitted entries
// belong to earlier chats whose start window has passed (one chat starts at a
// time per worktree), so they are pruned, as the question hook does. User
// hooks are never touched. Reads and atomic writes are confined to the worktree;
// symlinked .claude directories or settings.local.json files are refused.
func WritePromptSubmitHookConfig(worktreePath, agentSessionID string, port int, receiptToken string) error {
	if worktreePath == "" {
		return errors.New("worktreePath is required")
	}
	if agentSessionID == "" {
		return errors.New("agentSessionID is required")
	}
	if port <= 0 {
		return fmt.Errorf("port must be positive, got %d", port)
	}
	if !receiptTokenPattern.MatchString(receiptToken) {
		return errors.New("receipt token contains characters that are unsafe in a shell command")
	}
	hookConfigMu.Lock()
	defer hookConfigMu.Unlock()
	worktree, err := openClaudeDir(worktreePath, true)
	if err != nil {
		return err
	}
	defer func() { _ = worktree.Close() }()
	root, err := loadHookAndHealConfig(worktree, worktreePath)
	if err != nil {
		return err
	}
	hooks := asMap(root, "hooks")
	urlPath := promptSubmittedHookURLPrefix + agentSessionID
	submits, staleSubmitIDs := pruneCommandURLHooks(asSlice(hooks, "UserPromptSubmit"), promptSubmittedHookURLPrefix)

	var submitHeaderPath, keepSubmitID string
	var staleTurnIDs []string
	// The turn-ended hook reports the background work a finished turn leaves
	// running, so a chat idle at its prompt over a running subagent reads
	// WORKING. bossd authenticates it with the receipt token, so an older bossd
	// that sends none gets no entry.
	if receiptToken != "" {
		submitHeaderPath, err = writeHookAuthFile(worktreePath, hookAuthKindPromptSubmitted, agentSessionID, receiptToken)
		if err != nil {
			return err
		}
		keepSubmitID = agentSessionID

		turnHeaderPath, err := writeHookAuthFile(worktreePath, hookAuthKindTurnEnded, agentSessionID, receiptToken)
		if err != nil {
			return err
		}
		turnURL := turnEndedHookURLPrefix + agentSessionID
		stops, _ := pruneCommandURLHooks(asSlice(hooks, "Stop"), turnURL)
		turnEntry, err := bossdTurnEndedEntry(turnURL, port, turnHeaderPath)
		if err != nil {
			return err
		}
		stops = append(stops, turnEntry)
		hooks["Stop"], staleTurnIDs = capCommandURLHooks(stops, turnEndedHookURLPrefix, maxTurnEndedHooks)
	}

	submitEntry, err := bossdPromptSubmittedEntry(urlPath, port, submitHeaderPath)
	if err != nil {
		return err
	}
	hooks["UserPromptSubmit"] = append(submits, submitEntry)
	root["hooks"] = hooks

	if err := writeHookConfigJSON(worktree, root); err != nil {
		return err
	}
	return errors.Join(
		removeStaleHookAuthFiles(worktreePath, hookAuthKindPromptSubmitted, staleSubmitIDs, keepSubmitID),
		removeStaleHookAuthFiles(worktreePath, hookAuthKindTurnEnded, staleTurnIDs, agentSessionID),
	)
}

const hookConfigPath = worktreefiles.ClaudeHookConfig

// openClaudeDir confines operations to an existing worktree. Symlinked .claude
// directories are refused, including links within the worktree. Only .claude
// may be created: an archived worktree must never be re-created (BOS-2228).
func openClaudeDir(worktreePath string, create bool) (*os.Root, error) {
	root, err := os.OpenRoot(worktreePath)
	if err != nil {
		return nil, fmt.Errorf("worktree %q does not exist or cannot be opened; not re-creating it: %w", worktreePath, err)
	}
	info, err := root.Lstat(".claude")
	if errors.Is(err, fs.ErrNotExist) && create {
		if err := root.Mkdir(".claude", 0o700); err != nil && !errors.Is(err, fs.ErrExist) {
			_ = root.Close()
			return nil, fmt.Errorf("create .claude dir: %w", err)
		}
		info, err = root.Lstat(".claude")
	}
	if err != nil {
		_ = root.Close()
		return nil, fmt.Errorf("check .claude dir: %w", err)
	}
	if !info.IsDir() {
		_ = root.Close()
		return nil, errors.New("unsafe hook config directory .claude")
	}
	return root, nil
}

// checkHookConfigFile refuses symlinks and non-regular files. A missing file
// is safe for callers to create; Root confines operations if a parent changes.
func checkHookConfigFile(root *os.Root) error {
	info, err := root.Lstat(hookConfigPath)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("check %s: %w", hookConfigPath, err)
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("unsafe hook config file %q", hookConfigPath)
	}
	return nil
}

// receiptTokenPattern bounds the prompt-receipt token to URL-safe base64/hex
// characters (bossd sends lowercase hex).
var receiptTokenPattern = regexp.MustCompile(`^[A-Za-z0-9._~+/=-]*$`)

// pruneCommandURLHooks drops every entry whose command contains urlPrefix and
// returns the trailing URL identifiers of the removed entries. Returns a fresh
// slice — never aliases or mutates the input backing array.
func pruneCommandURLHooks(entries []any, urlPrefix string) ([]any, []string) {
	kept := make([]any, 0, len(entries)+1)
	var removedIDs []string
	for _, raw := range entries {
		if id, ok := entryCommandURLIdentity(raw, urlPrefix); ok {
			if id != "" {
				removedIDs = append(removedIDs, id)
			}
			continue
		}
		kept = append(kept, raw)
	}
	return kept, removedIDs
}

// capCommandURLHooks keeps at most limit entries whose command contains
// urlPrefix, dropping the oldest (earliest in the slice) and returning their
// trailing URL identifiers; every other entry is kept in place. Returns a fresh
// slice.
func capCommandURLHooks(entries []any, urlPrefix string, limit int) ([]any, []string) {
	owned := 0
	for _, raw := range entries {
		if entryCommandContains(raw, urlPrefix) {
			owned++
		}
	}
	drop := owned - limit
	kept := make([]any, 0, len(entries))
	var removedIDs []string
	for _, raw := range entries {
		if drop > 0 {
			if id, ok := entryCommandURLIdentity(raw, urlPrefix); ok {
				drop--
				if id != "" {
					removedIDs = append(removedIDs, id)
				}
				continue
			}
		}
		kept = append(kept, raw)
	}
	return kept, removedIDs
}

func removeRunHookAuthFiles(worktreePath, agentSessionID string) error {
	var errs []error
	for _, kind := range []string{
		hookAuthKindStopRun,
		hookAuthKindNotification,
		hookAuthKindPromptSubmitted,
	} {
		if err := removeHookAuthFile(worktreePath, kind, agentSessionID); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

func removeStaleHookAuthFiles(worktreePath, hookKind string, removedIDs []string, keepID string) error {
	var errs []error
	for _, id := range removedIDs {
		if id == "" || id == keepID {
			continue
		}
		if err := removeHookAuthFile(worktreePath, hookKind, id); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

func writeHookConfigJSON(worktree *os.Root, root map[string]any) error {
	out, err := json.MarshalIndent(root, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal hook config: %w", err)
	}
	// Trailing newline is a user-friendliness convention for JSON files
	// a human might open; keep the file hygienic on disk.
	out = append(out, '\n')
	return atomicWrite(worktree, out)
}

func commandHookEntry(matcher, cmd string) map[string]any {
	return map[string]any{
		"matcher": matcher,
		"hooks": []any{
			map[string]any{
				"type":    "command",
				"command": cmd,
			},
		},
	}
}

// bossdTurnEndedEntry returns the Stop group that forwards the hook payload
// (its session_id and background_tasks) to bossd when a turn ends. Like the
// prompt receipt it can never alter the turn: a Stop hook's exit code 2 or a
// JSON "block" decision on stdout would keep Claude running, so curl's output
// is discarded and its exit status forced to 0.
func bossdTurnEndedEntry(urlPath string, port int, headerPath string) (map[string]any, error) {
	authArg, err := curlAuthHeaderArg(headerPath)
	if err != nil {
		return nil, err
	}
	cmd := fmt.Sprintf(
		`curl -s --max-time 2 -X POST %s -H "Content-Type: application/json" --data-binary @- http://127.0.0.1:%d%s >/dev/null 2>&1 || true`,
		authArg, port, urlPath,
	)
	return commandHookEntry("", cmd), nil
}

// bossdPromptSubmittedEntry returns the UserPromptSubmit group for the
// delivery receipt. The empty matcher fires on every prompt; the payload is
// forwarded from stdin so bossd can check its session_id.
func bossdPromptSubmittedEntry(urlPath string, port int, headerPath string) (map[string]any, error) {
	auth := ""
	if headerPath != "" {
		authArg, err := curlAuthHeaderArg(headerPath)
		if err != nil {
			return nil, err
		}
		auth = authArg + " "
	}
	cmd := fmt.Sprintf(
		`curl -s --max-time 2 -X POST %s-H "Content-Type: application/json" --data-binary @- http://127.0.0.1:%d%s >/dev/null 2>&1 || true`,
		auth, port, urlPath,
	)
	return commandHookEntry("", cmd), nil
}

// removeMatcherFromHookArray drops the entry with the given matcher from
// hooks[key] (a []any of Claude hook groups). Returns true when an entry was
// removed and the slice rewritten back into hooks. A missing key or
// wrong-typed value is a no-op returning false. Other entries (user hooks,
// the session-keyed finalize entry) are preserved.
func removeMatcherFromHookArray(hooks map[string]any, key, matcher string) bool {
	arr, ok := hooks[key].([]any)
	if !ok {
		return false
	}
	kept := make([]any, 0, len(arr))
	for _, raw := range arr {
		if m, ok := raw.(map[string]any); ok {
			if existing, _ := m["matcher"].(string); existing == matcher {
				continue
			}
		}
		kept = append(kept, raw)
	}
	if len(kept) == len(arr) {
		return false
	}
	hooks[key] = kept
	return true
}

// loadHookConfig reads and parses the existing settings.local.json.
// A missing file or empty file both return an empty map so callers can
// start from a clean slate; any other read or parse error is surfaced
// so we don't silently clobber a malformed config.
func loadHookConfig(root *os.Root) (map[string]any, error) {
	if err := checkHookConfigFile(root); err != nil {
		return nil, err
	}
	file, err := root.OpenFile(hookConfigPath, os.O_RDONLY|syscall.O_NOFOLLOW, 0)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return map[string]any{}, nil
	case err != nil:
		return nil, fmt.Errorf("open %s: %w", hookConfigPath, err)
	}
	defer func() { _ = file.Close() }()
	data, err := io.ReadAll(file)
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", hookConfigPath, err)
	}
	if len(bytes.TrimSpace(data)) == 0 {
		return map[string]any{}, nil
	}
	var config map[string]any
	if err := json.Unmarshal(data, &config); err != nil {
		return nil, fmt.Errorf("parse %s: %w", hookConfigPath, err)
	}
	if config == nil {
		return nil, fmt.Errorf("parse %s: top-level JSON must be an object", hookConfigPath)
	}
	return config, nil
}

// loadHookAndHealConfig loads the settings and heals every bossd hook's auth
// header reference in them (see healHookAuthRefs), so any write bossd makes,
// such as the re-arm it issues for every surviving chat at startup, also
// restores the other hooks of that worktree. Healing is best effort: a hook it
// cannot restore must not fail the write, and the background healer retries
// and logs it.
func loadHookAndHealConfig(worktree *os.Root, worktreePath string) (map[string]any, error) {
	root, err := loadHookConfig(worktree)
	if err != nil {
		return nil, err
	}
	_, _ = healHookAuthRefs(worktreePath, root)
	return root, nil
}

// atomicWrite writes only inside the worktree, refusing symlinked settings.
// A sibling temp file is created owner-only and removed on every error path.
func atomicWrite(root *os.Root, data []byte) error {
	if err := checkHookConfigFile(root); err != nil {
		return err
	}
	tmpPath := worktreefiles.ClaudeHookConfigTempPrefix + rand.Text()
	tmp, err := root.OpenFile(tmpPath, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return fmt.Errorf("create temp file: %w", err)
	}
	defer func() { _ = root.Remove(tmpPath) }()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("write temp file: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("close temp file: %w", err)
	}
	if err := checkHookConfigFile(root); err != nil {
		return err
	}
	if err := root.Rename(tmpPath, hookConfigPath); err != nil {
		return fmt.Errorf("rename to %s: %w", hookConfigPath, err)
	}
	return nil
}

// bossdStopEntry returns the Stop-hook group we insert into Stop[].
// Shape follows Claude Code's hook schema: a group with a matcher key
// (we use it as an identifier, not a pattern) and an inner hooks array
// of {type, command} pairs.
//
// The curl flags are deliberate:
//   - -s  silent — suppress progress noise in the Claude transcript.
//   - -f  fail on HTTP 4xx/5xx so a rotated token shows up as a hook
//     error instead of silently completing.
//   - --max-time 5 — the server dispatches the completion handler
//     asynchronously and returns 200 in milliseconds, so a real
//     response will never approach this ceiling; the cap exists to
//     keep a wedged daemon from blocking the Stop hook forever.
func bossdStopEntry(matcher, urlPath, headerPath string, port int) (map[string]any, error) {
	authArg, err := curlAuthHeaderArg(headerPath)
	if err != nil {
		return nil, err
	}
	cmd := fmt.Sprintf(
		`curl -sf --max-time 5 -X POST %s http://127.0.0.1:%d%s`,
		authArg, port, urlPath,
	)
	return commandHookEntry(matcher, cmd), nil
}

// bossdNotificationEntry returns the Notification-hook group for BOS-485. It
// mirrors bossdStopEntry's curl flags but differs in two ways that the
// Notification event demands:
//
//   - EMPTY matcher. Claude's Notification event filters its matcher by
//     notification TYPE, so a synthetic per-run identifier would match nothing
//     and the hook would never fire. An empty matcher fires on every type;
//     bossd classifies server-side which types mean "needs the human".
//   - `--data-binary @-` + Content-Type: application/json. The notification
//     payload arrives on the hook's stdin; forwarding it verbatim lets bossd
//     read notification_type and ignore benign types (auth_success, idle_prompt).
func bossdNotificationEntry(urlPath, headerPath string, port int) (map[string]any, error) {
	authArg, err := curlAuthHeaderArg(headerPath)
	if err != nil {
		return nil, err
	}
	cmd := fmt.Sprintf(
		`curl -sf --max-time 5 -X POST %s -H "Content-Type: application/json" --data-binary @- http://127.0.0.1:%d%s`,
		authArg, port, urlPath,
	)
	return commandHookEntry("", cmd), nil
}

// asMap returns root[key] coerced to a map. If the key is absent or the
// existing value is not a JSON object, a fresh map is installed at
// root[key] and returned — so the caller can safely mutate it and know
// root will reflect the changes.
func asMap(root map[string]any, key string) map[string]any {
	if existing, ok := root[key].(map[string]any); ok {
		return existing
	}
	m := map[string]any{}
	root[key] = m
	return m
}

// asSlice returns root[key] coerced to a []any. Returns an empty slice
// if absent or of the wrong type. The caller is responsible for writing
// the potentially-grown slice back to root.
func asSlice(root map[string]any, key string) []any {
	if existing, ok := root[key].([]any); ok {
		return existing
	}
	return []any{}
}
