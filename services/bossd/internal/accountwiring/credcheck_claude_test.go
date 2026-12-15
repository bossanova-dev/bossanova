package accountwiring

import (
	"errors"
	"testing"
	"time"

	"github.com/recurser/bossd/internal/domain"
)

// claudeSubscriptionDisabledSentinel duplicates plugins/bossd-plugin-claude/
// auth.go's ErrSubscriptionDisabled text; the plugin's TestClassifyPostExitSubscriptionDisabled
// freezes the other side.
const claudeSubscriptionDisabledSentinel = "claude subscription access disabled: ask the organization admin to enable it or use an Anthropic API key"

// TestClassifyVerificationClaudeSubscriptionDisabled drives the 2026-12-15
// incident: the runner's ExitError is the claude sentinel, the provider text
// survives only in the stripped diagnostic, and the account must end up
// auth-invalid (ineligible), never transient:unclassified.
func TestClassifyVerificationClaudeSubscriptionDisabled(t *testing.T) {
	now := time.Now()
	exitErr := errors.New("credential verification failed: " + claudeSubscriptionDisabledSentinel)
	wrapped := &smokeDiagnosticError{err: exitErr, diag: "diagnostic: organization has disabled Claude subscription access for Claude Code · Use an Anthropic API key instead, or ask your admin to enable access\",\"type\":\"result\" | [runner] exited: exit status 1"}
	outcome, class := classifyVerification(wrapped, SmokeResult{}, now)
	if outcome != domain.AuthCheckOutcomeAuthInvalid || class != authFailureAuthInvalidated {
		t.Fatalf("got %q/%q want %q/%q", outcome, class, domain.AuthCheckOutcomeAuthInvalid, authFailureAuthInvalidated)
	}
	if !(domain.AuthCheck{Outcome: outcome}).IsAuthInvalid() {
		t.Fatal("account must be ineligible for rotation")
	}
	if !isRunnerAuthSentinel(claudeSubscriptionDisabledSentinel) || isRunnerUnavailableSentinel(claudeSubscriptionDisabledSentinel) {
		t.Fatal("sentinel must be an auth sentinel only")
	}
}
