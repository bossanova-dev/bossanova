package attention

import (
	"slices"
	"strings"
)

// Alert keys of the fix rows bossd derives from session facts, matched against
// Input.DismissedAlertKey. A key names the kind of fault, not one occurrence,
// so the same fault recurring stays dismissed while a different one shows
// again (the rule resumepolicy.AlertKey follows for resume alerts).
//
// Every alert key belongs to a closed grammar of fixed keys and validated
// parameterized constructors so it can stay in a plaintext session header
// without ever carrying user content.
const (
	// RepairFailedAlertKey is an automatic repair that ran and failed.
	RepairFailedAlertKey = "repair:failed"
	// RepairRefusedAlertKey is an automatic repair the daemon refused to start.
	RepairRefusedAlertKey = "repair:refused"
	// BlockedAlertKey is a session parked in the Blocked state.
	BlockedAlertKey = "blocked"
	// RepairExhaustedAlertKey is an automatic repair that exhausted its attempts.
	RepairExhaustedAlertKey = "repair-exhausted"
	// RepairPausedAlertKey is a session whose automatic repair is paused.
	RepairPausedAlertKey = "repair-paused"
	// AuthWedgeAlertKey is an agent authentication failure wedge.
	AuthWedgeAlertKey = "auth-wedge"
	// MergeConflictAlertKey is a PR merge conflict requiring operator action.
	MergeConflictAlertKey = "merge-conflict"
)

const (
	alertKeyUnknown         = "unknown"
	alertKeyMaxIdentLen     = 64
	alertKeyMinSHALen       = 7
	alertKeyMaxSHALen       = 64
	alertKeyPrefixBlocked   = "blocked:"
	alertKeyPrefixResume    = "resume:"
	alertKeyPrefixRotation  = "rotation:"
	alertKeyPrefixStuckWait = "stuck-wait:"
)

var alertKeyPrefixes = []string{
	RepairFailedAlertKey,
	RepairRefusedAlertKey,
	BlockedAlertKey,
	RepairExhaustedAlertKey,
	RepairPausedAlertKey,
	AuthWedgeAlertKey,
	MergeConflictAlertKey,
	alertKeyPrefixBlocked,
	alertKeyPrefixResume,
	alertKeyPrefixRotation,
	alertKeyPrefixStuckWait,
}

// AlertKeyPrefixes returns the closed list of fixed alert keys and
// colon-terminated parameterized prefixes covering every valid alert key family.
func AlertKeyPrefixes() []string { return slices.Clone(alertKeyPrefixes) }

// RotationAlertKey is the key of a rotation incident the daemon gave up on:
// "rotation:<trigger>", the trigger being the RotationTrigger enum name with
// its ROTATION_TRIGGER_ prefix dropped, lower-cased (for example
// "rotation:auth_invalidated"). An invalid trigger is replaced with "unknown".
func RotationAlertKey(trigger string) string {
	normalized := strings.ToLower(strings.TrimPrefix(strings.TrimSpace(trigger), "ROTATION_TRIGGER_"))
	return alertKeyPrefixRotation + sanitizeAlertKeyIdent(normalized)
}

// BlockedStateAlertKey is the key of a blocked or orphaned run fix row:
// "blocked:<state>". An invalid state is replaced with "unknown".
func BlockedStateAlertKey(state string) string {
	return alertKeyPrefixBlocked + sanitizeAlertKeyIdent(state)
}

// ResumeAlertKey is the key of a resume-exhausted alert: "resume:<class>".
// An invalid class is replaced with "unknown".
func ResumeAlertKey(class string) string {
	return alertKeyPrefixResume + sanitizeAlertKeyIdent(class)
}

// StuckWaitAlertKey is the key of a wait that cannot fire:
// "stuck-wait:<blocker>:<headSHA>". An invalid blocker or headSHA is replaced
// with "unknown".
func StuckWaitAlertKey(blocker, headSHA string) string {
	return alertKeyPrefixStuckWait + sanitizeAlertKeyIdent(blocker) + ":" + sanitizeAlertKeyHeadSHA(headSHA)
}

// ValidAlertKey reports whether key belongs to the closed alert key grammar
// produced by the constants and constructors in this package.
func ValidAlertKey(key string) bool {
	switch key {
	case RepairFailedAlertKey,
		RepairRefusedAlertKey,
		BlockedAlertKey,
		RepairExhaustedAlertKey,
		RepairPausedAlertKey,
		AuthWedgeAlertKey,
		MergeConflictAlertKey:
		return true
	}
	if rest, ok := strings.CutPrefix(key, alertKeyPrefixRotation); ok {
		return isAlertKeyIdent(rest)
	}
	if rest, ok := strings.CutPrefix(key, alertKeyPrefixBlocked); ok {
		return isAlertKeyIdent(rest)
	}
	if rest, ok := strings.CutPrefix(key, alertKeyPrefixResume); ok {
		return isAlertKeyIdent(rest)
	}
	if rest, ok := strings.CutPrefix(key, alertKeyPrefixStuckWait); ok {
		blocker, head, hasSep := strings.Cut(rest, ":")
		return hasSep && isAlertKeyIdent(blocker) && (head == alertKeyUnknown || isAlertKeyHeadSHA(head))
	}
	return false
}

func sanitizeAlertKeyIdent(s string) string {
	if isAlertKeyIdent(s) {
		return s
	}
	return alertKeyUnknown
}

func sanitizeAlertKeyHeadSHA(headSHA string) string {
	if isAlertKeyHeadSHA(headSHA) {
		return headSHA
	}
	return alertKeyUnknown
}

func isAlertKeyIdent(s string) bool {
	if len(s) == 0 || len(s) > alertKeyMaxIdentLen {
		return false
	}
	if s[0] < 'a' || s[0] > 'z' {
		return false
	}
	for i := 1; i < len(s); i++ {
		c := s[i]
		if (c < 'a' || c > 'z') && (c < '0' || c > '9') && c != '_' {
			return false
		}
	}
	return true
}

func isAlertKeyHeadSHA(s string) bool {
	if len(s) < alertKeyMinSHALen || len(s) > alertKeyMaxSHALen {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}
