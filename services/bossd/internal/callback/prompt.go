// Package callback contains the bossd runtime that fires durable GitHub
// callbacks (registered via the GitHubCallbackStore) and delivers their
// registered chat message once the requested pull-request event is verified
// against authoritative GitHub state.
//
// State flow (as enforced by services/bossd/internal/db/github_callback_store.go):
//
//	Create                         -> active
//	Evaluator.MarkGroupTriggered(event)  -> active/leased -> triggered
//	                                  (still-active/leased group siblings -> canceled)
//	Worker.SetLease            -> triggered stays triggered, lease_owner set
//	Worker deliver ok -> MarkDelivered -> delivered   (terminal)
//	Worker deliver err -> SetRetry -> triggered, lease released, next_attempt_at set
//	MarkExpired(now) (lazy sweep) -> active/leased/triggered past expiry -> expired (terminal)
//
// The evaluator only ever advances a callback to triggered; the delivery worker
// owns the triggered -> delivered transition. Both tolerate the store's CAS
// sentinels (ErrGitHubCallbackTriggerConflict, ErrGitHubCallbackLeaseConflict)
// as benign lost races so concurrent evaluators/workers never double-fire.
package callback

import (
	"fmt"
	"strings"

	"github.com/recurser/bossd/internal/domain"
)

// BuildCallbackPrompt renders the prompt a fired callback delivers to its target
// chat: what fired and on which pull request, then the registered message
// verbatim. verifiedState is a short human label for the authoritative PR/check
// state the evaluator verified (e.g. "merged", "checks_failed"); callers pass the
// trigger name when nothing richer is known.
//
// cb.Message is a secret payload: it is never logged.
func BuildCallbackPrompt(cb *domain.GitHubCallback, verifiedState string) string {
	prURL := fmt.Sprintf("https://github.com/%s/%s/pull/%d", cb.RepoOwner, cb.RepoName, cb.PRNumber)
	if cb.BlockedGitHubCallbackID != nil {
		return buildBlockedNoticePrompt(cb, prURL)
	}
	verified := "verified"
	if verifiedState != string(cb.Trigger) {
		verified += " " + verifiedState
	}

	var b strings.Builder
	fmt.Fprintf(&b, "GitHub callback: %s (%s) · %s/%s#%d · id %s", cb.Trigger, verified, cb.RepoOwner, cb.RepoName, cb.PRNumber, cb.ID)
	if cb.GroupID != nil && strings.TrimSpace(*cb.GroupID) != "" {
		fmt.Fprintf(&b, " · group %s", *cb.GroupID)
	}
	fmt.Fprintf(&b, "%s\n%s\n\n%s\n", repeatDelivery(cb), prURL, cb.Message)
	return b.String()
}

// buildBlockedNoticePrompt renders a notice the evaluator queued for a merged
// wait whose PR cannot merge until someone acts.
func buildBlockedNoticePrompt(cb *domain.GitHubCallback, prURL string) string {
	waitID := *cb.BlockedGitHubCallbackID
	var b strings.Builder
	fmt.Fprintf(&b, "GitHub callback: merge blocked (%s) · %s/%s#%d · id %s · merged wait %s%s\n", cb.Trigger, cb.RepoOwner, cb.RepoName, cb.PRNumber, cb.ID, waitID, repeatDelivery(cb))
	fmt.Fprintf(&b, "%s\n\n", prURL)
	b.WriteString("Your merged callback on this PR cannot fire until someone acts.\n")
	b.WriteString(cb.Message)
	b.WriteString("\nRead the failed checks and any review findings on the PR, then fix and push, or report why you cannot.\n")
	fmt.Fprintf(&b, "Merged callback %s stays armed and still fires when the PR merges. A block on a new head is reported again.\n", waitID)
	return b.String()
}

// repeatDelivery marks a header whose callback may already have reached the
// chat: delivery is at-least-once.
func repeatDelivery(cb *domain.GitHubCallback) string {
	if cb.AttemptCount == 0 {
		return ""
	}
	return fmt.Sprintf(" · repeat delivery, attempt %d", cb.AttemptCount+1)
}
