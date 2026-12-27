package rotation

import (
	"context"
	"errors"
	"time"

	"github.com/rs/zerolog"
)

// ErrSwitchBusy accompanies ErrSwitchNotAttempted when a message was being typed
// into the chat for as long as the switch waited. Nothing is wrong with the chat
// or the account, so the same switch is worth another try soon.
var ErrSwitchBusy = errors.New("rotation: a message to the chat is still being sent")

// busySwitchRetry is how soon a switch refused with ErrSwitchBusy is tried again.
const busySwitchRetry = 30 * time.Second

// leaveLimited deals with a usage-limit switch that did not complete. It leaves
// the chat as it is, and calls retry later when the chat was only busy: a
// limited chat changes no status, so nothing else would bring it back. The
// retry checks everything again, and nothing is recorded or charged until then.
//
// Any other error is recorded as a failure. That includes a chat which
// recovered to WORKING before the switch ran, so the message does not say that
// the chat is still limited.
func (r *ChatRotator) leaveLimited(ctx context.Context, log zerolog.Logger, auditBase AuditEvent, decision Decision, switchErr error, retry func()) {
	if errors.Is(switchErr, ErrSwitchBusy) {
		log.Info().Str("account_id", decision.AccountID).Dur("retry_in", busySwitchRetry).
			Msg("auto-rotate: a message to the chat is still being sent; trying again later")
		r.forgetAttempt(auditBase.ChatID)
		r.deps.Schedule(busySwitchRetry, retry)
		return
	}
	log.Warn().Err(switchErr).Str("account_id", decision.AccountID).
		Msg("auto-rotate: switch did not complete; leaving chat as-is")
	failed := auditBase
	failed.ToAccount = decision.Label
	failed.Outcome = "ROTATION_OUTCOME_FAILED"
	failed.Detail = "switch did not complete"
	r.deps.Recorder.Record(ctx, failed)
}
