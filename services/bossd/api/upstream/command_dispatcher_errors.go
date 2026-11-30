package upstream

import (
	"errors"
	"fmt"

	"connectrpc.com/connect"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossd/internal/domain"
)

// classifyCommandError maps a connect-coded daemon error to the typed
// CommandResult_ErrorCode so bosso can translate it back to the right
// ConnectRPC code without parsing the human-readable message. The adapters
// wrap the daemon's *connect.Error with %w, so connect.CodeOf recovers the
// original code. Codes the reverse-stream protocol doesn't model collapse to
// UNSPECIFIED, which bosso treats as CodeAborted. Mirrors the typed-code path
// dispatchWakeChat already uses.
// classifyAttentionCommandError preserves validation failures for the new attention commands.
func classifyAttentionCommandError(err error) pb.CommandResult_ErrorCode {
	if connect.CodeOf(err) == connect.CodeInvalidArgument {
		return pb.CommandResult_ERROR_CODE_INVALID_ARGUMENT
	}
	return classifyCommandError(err)
}

func classifyCommandError(err error) pb.CommandResult_ErrorCode {
	if errors.Is(err, domain.ErrCloudTarget) {
		return pb.CommandResult_ERROR_CODE_CLOUD_CONTROL_DISABLED
	}
	switch connect.CodeOf(err) {
	case connect.CodeNotFound:
		return pb.CommandResult_ERROR_CODE_NOT_FOUND
	case connect.CodeFailedPrecondition:
		return pb.CommandResult_ERROR_CODE_FAILED_PRECONDITION
	default:
		return pb.CommandResult_ERROR_CODE_UNSPECIFIED
	}
}

// classifyBroadcastCommandError is classifyCommandError plus the
// INVALID_ARGUMENT arm, and it is deliberately SCOPED TO THE BROADCAST COMMAND
// rather than folded into the shared classifier.
//
// The temptation is to teach classifyCommandError the arm directly, since a
// permanently-invalid command is permanently invalid whatever its verb. But
// that classifier is shared by every inbound command, and most of them delegate
// to a bossd server handler that already returns connect.CodeInvalidArgument for
// ordinary validation failures (a malformed cron schedule, an unparseable
// filter — 170-odd sites). Those errors currently classify as UNSPECIFIED, which
// bosso's validateCommandResult renders as CodeAborted. Widening the shared
// classifier would silently re-render every one of them as CodeInvalidArgument
// on the bossanova.v1 surface — a change in the MEANING of an existing response,
// which the api-design skill puts squarely in "bump the API version and ship a
// down-convert transform" territory. That is a real change worth making
// deliberately and separately; it is not this ticket's, and smuggling it in
// under a broadcast feature would ship an unversioned behavioural change.
//
// Confining the arm here keeps BOS-558 purely additive: the only command whose
// error rendering changes is the one this ticket introduces, and it has no older
// clients to break.
func classifyBroadcastCommandError(err error) pb.CommandResult_ErrorCode {
	if connect.CodeOf(err) == connect.CodeInvalidArgument {
		// "Do not retry" — see the enum's comment. The ingress reaches this by
		// wrapping a deterministic sentinel (ErrInvalidInbound, ErrTooManyTargets)
		// in connect.CodeInvalidArgument.
		return pb.CommandResult_ERROR_CODE_INVALID_ARGUMENT
	}
	return classifyCommandError(err)
}

// classifySwitchCommandError is classifyCommandError plus the DEADLINE_EXCEEDED
// and CANCELED arms, and — exactly like classifyBroadcastCommandError above — it is
// deliberately SCOPED TO THE SWITCH COMMAND rather than folded into the shared
// classifier.
//
// The same reasoning applies, for the same reason. A deadline is a deadline and
// a cancellation is a cancellation whatever the verb, so teaching
// classifyCommandError the arms looks obviously right. But that classifier is
// shared by every inbound command, and the ~170 handler sites behind it can
// return connect.CodeDeadlineExceeded or connect.CodeCanceled for any context
// that happens to expire or be cancelled — an upstream HTTP call, a slow query,
// a cancelled parent. Those errors currently classify as UNSPECIFIED, which
// bosso's validateCommandResult renders as CodeAborted. Widening the shared
// classifier would silently re-render every one of them as CodeDeadlineExceeded
// or CodeCanceled on the bossanova.v1 surface: a change in the MEANING of an
// existing response, which the api-design skill puts squarely in "bump the API
// version and ship a down-convert transform" territory.
//
// BOS-947 and BOS-958 ARE those deliberate, separately-versioned changes — but
// only for the switch. Confining the arms here is what keeps the blast radius
// equal to the one command whose renderings the accompanying V20260820 and
// V20260821 transforms actually down-convert (SwitchDeadlineCodeChange and
// SwitchCanceledCodeChange in lib/bossalib/apiversion). Widening either later
// is a fresh version bump with its own transform, never a quiet edit here;
// classifyCommandError's own UNSPECIFIED-for-DeadlineExceeded/CodeCanceled
// behavior is pinned by tests so that edit cannot pass silently.
func classifySwitchCommandError(err error) pb.CommandResult_ErrorCode {
	code := connect.CodeOf(err)
	if code == connect.CodeDeadlineExceeded {
		// "Do not retry" — see the enum's comment. The switch reaches this when
		// its own respawn budget (config.SwitchRespawnBudgetFor, derived from
		// the configured composer-readiness deadline) ends the stop+swap+resume
		// before the composer settles.
		return pb.CommandResult_ERROR_CODE_DEADLINE_EXCEEDED
	}
	if code == connect.CodeCanceled {
		// "Do not retry" — see the enum's comment. The switch reaches this when
		// the caller abandons the request before the stop+swap+resume finishes.
		return pb.CommandResult_ERROR_CODE_CANCELED
	}
	return classifyCommandError(err)
}

func switchCommandFailure(err error) (pb.CommandResult_ErrorCode, error) {
	return classifySwitchCommandError(err), fmt.Errorf("switch session account: %w", err)
}
