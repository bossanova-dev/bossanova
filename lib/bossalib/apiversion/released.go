package apiversion

import "slices"

// ReleasedVersions is the append-only golden ledger of every API version that
// has ever shipped in DefaultRegistry(). It is the backwards-compatibility
// contract made structural: once a dated version appears here it MUST remain
// supported forever (within the support window) and MUST NEVER be removed or
// renamed. TestDefaultRegistry_IsAppendOnlySupersetOfReleased asserts that
// DefaultRegistry().All() is a superset of this list, so dropping or renaming a
// shipped version fails CI instead of silently regressing production clients
// that still request the removed version.
//
// The entries are intentionally RAW date literals, not the Baseline / V2026xxxx
// constants: pinning the literal string is what catches a *rename* (e.g.
// re-pointing a constant at a different date). Referencing the constants here
// would let the golden ledger and the registry drift together and defeat the
// guard.
//
// Adding a new API version is an APPEND here (newest last), in lockstep with
// appending it to DefaultRegistry() and setting it Current. Never edit or delete
// an existing entry. See docs/structure/contracts.md for the full procedure.
//
// Note: the example/test-only version V20260701 ("2026-07-01") is deliberately
// absent — it never shipped in the production registry (see version.go).
var ReleasedVersions = []Version{
	"2026-06-29", // Baseline — launch baseline.
	"2026-07-04", // V20260704 — OrphanedStateChange (SESSION_STATE_ORPHANED).
	"2026-07-05", // V20260705 — AgentAuthFailedChange (ATTENTION_REASON_AGENT_AUTH_FAILED).
	"2026-07-06", // V20260706 — UnmanagedLabelChange + LimitedChatStatusChange.
	"2026-07-11", // V20260711 — NoEligibleAccountChange (ROTATION_OUTCOME_STATUS_ONLY_NO_ELIGIBLE_ACCOUNT).
	"2026-07-18", // V20260718 — ErroredStatusChange (BOS-430 orphaned/blocked display recolor).
	"2026-07-23", // V20260723 — RespawnSameAccountOutcomeChange (ROTATION_OUTCOME_RESPAWNED_SAME_ACCOUNT + RESPAWN_CAP_EXHAUSTED).
	"2026-08-03", // V20260803 — AgentStalledChange (ATTENTION_REASON_AGENT_STALLED).
	"2026-08-04", // V20260804 — WaitingChatStatusChange (CHAT_STATUS_WAITING + waiting_reason).
	"2026-08-12", // V20260812 — DraftPRFailureLabelChange (BOS-855 "? PR failed" ranks below live activity).
	"2026-08-16", // V20260816 — GateFailedOutcomeChange (BOS-881 gate_failed / CRON_JOB_STATUS_FAILED for a gate that could not run).
	"2026-08-20", // V20260820 — SwitchDeadlineCodeChange (BOS-947 relayed switch deadline surfaces DEADLINE_EXCEEDED, not ABORTED).
	"2026-08-21", // V20260821 — SwitchResultCeilingMessageChange + SwitchCanceledCodeChange.
	"2026-08-25", // V20260825 — StaleCheckStateChange (last_check_state serves only head-current demonstrated verdicts).
	"2026-09-02", // V20260902 — organization-scoped visibility handler gate.
	"2026-09-03", // V20260903 — SwitchActiveOrganization retired in favor of AuthKit switchToOrganization.
	"2026-09-04", // V20260904 — AbandonedCheckoutStatusChange (BOS-1076 abandoned checkout no longer reports an activating subscription).
	"2026-09-05", // V20260905 — cross-organization repository and daemon reads (BOS-1157, BOS-1159; each spans every membership and takes an organization_id filter).
	"2026-09-06", // V20260906 — cloud access resolves across every organization the caller belongs to (BOS-1152), handler-gated.
	"2026-09-07", // V20260907 — CloudAccessOrganizationChange (BOS-1155 CloudAccessStatus.workos_org_id is populated).
	"2026-09-08", // V20260908 — session commands route across every organization the caller belongs to (BOS-1166), handler-gated.
	"2026-09-09", // V20260909 — ProxyListSessionsOwnerResolutionChange (BOS-1169 owner-store outages no longer look like empty results).
	"2026-09-10", // V20260910 — cross-organization cron/fleet reads, ProxyListReposHolderResolutionChange, and PendingInvitationResponseChange (BOS-1158, BOS-1161, BOS-1162, BOS-1122, BOS-1123).
	"2026-09-11", // V20260911 — AcceptedInvitationResponseChange (BOS-1124 accepted invitation placeholders).
	"2026-09-12", // V20260912 — cross-organization session reads (BOS-1165, optional organization_id filter).
	"2026-09-13", // V20260913 — SupersededCredentialClassChange (BOS-1175 AuthCheck.failure_class "credential_superseded" alongside a healthy outcome).
	"2026-09-14", // V20260914 — RefreshChainUnprovenOutcomeChange (BOS-1174 clean check that could not prove the refresh chain).
	"2026-09-15", // V20260915 — SessionListRankOrderChange and WaitingDemotionLabelChange (BOS-1232 manual session rank order, BOS-1269 waiting demotion).
	"2026-09-16", // V20260916 — VerifyDisplayStatusChange and ReadyDisplayLabelChange (BOS-1382 Verifying / Needs human, Ready label).
	"2026-09-17", // V20260917 — SessionAttentionChange (BOS-1534 Session.attention).
	"2026-09-18", // V20260918 — NeedsHumanWaitDemotionChange, ResumeAttentionActionsChange, VerifyParkSplitChange and WorkingOverWaitingChange.
	"2026-09-19", // V20260919 — BlockedParkAttentionChange (a blocked verify park's attention is a FIX, not a REVIEW).
	"2026-09-20", // V20260920 — UnverifiedMergeAttentionChange, DeadBootstrapAttentionChange and ParkMergeAttentionChange.
	"2026-09-21", // V20260921 — NoVerifyStageMergeAttentionChange (an unverified green PR is ready to merge).
	"2026-09-22", // V20260922 — FactoryReviewParkSentenceChange, ReviewOnlyParkChange, VerifiedNotMergedChange and ParkSinceChange.
	"2026-09-23", // V20260923 — RunBlockedLabelChange and EndedBlockHintChange.
	"2026-09-24", // V20260924 — ResumeGaveUpSentenceChange ("so automatic retries stopped").
	"2026-09-25", // V20260925 — DaemonLacksCommandCodeChange.
	"2026-09-26", // V20260926 — WaitingForVerifyLabelChange.
	"2026-09-27", // V20260927 — GitHubAppUnavailableCodeChange.
	"2026-09-28", // V20260928 — short wait labels.
	"2026-09-29", // V20260929 — ending-state intent.
	"2026-09-30", // V20260930 — caller head pin for PR merges.
	"2026-10-31", // V20261031 — ParkVerdictSentenceChange.
	"2026-11-01", // V20261101 — ProofAttentionChange and StatusPhraseChange.
	"2026-11-02", // V20261102 — CandidateHoldLabelChange.
	"2026-11-03", // V20261103 — CloudControlDisabledCodeChange.
	"2026-11-04", // V20261104 — organization-filtered daemon listing.
	"2026-11-05", // V20261105 — ServePinnedActionChange (Services action pin).
	"2026-11-06", // V20261106 — organization repo-mapped reads.
	"2026-11-07", // V20261107 — foreign repository create refusal.
	"2026-11-08",
	"2026-11-09",
	"2026-11-10",
	"2026-11-11",
}

// MissingReleased returns every ReleasedVersions entry that is NOT present in
// supported, preserving ReleasedVersions order. A non-empty result means the
// registry has dropped or renamed a previously-shipped version, violating the
// append-only backwards-compatibility contract. supported is typically
// DefaultRegistry().All().
//
// It is the shared core of the append-only guard: the guard test asserts the
// result is empty for the real registry, and the same helper demonstrably
// reports the dropped version for a simulated removal.
func MissingReleased(supported []Version) []Version {
	var missing []Version
	for _, rv := range ReleasedVersions {
		if !slices.Contains(supported, rv) {
			missing = append(missing, rv)
		}
	}
	return missing
}
