package upstream

import (
	"context"
	"time"

	"github.com/rs/zerolog"
)

// awaitReconnect waits out the gap before the next dial and returns the backoff
// for the attempt after it. It reports true when ctx ended.
func (c *TerminalStreamClient) awaitReconnect(ctx context.Context, err error, wasHealthy bool, backoff time.Duration) (time.Duration, bool) {
	refused := c.isOverMachineLimit != nil && c.isOverMachineLimit()
	wait, level := backoff, zerolog.WarnLevel
	if refused {
		wait, level = machineLimitRetryInterval, zerolog.DebugLevel
	}
	if err != nil {
		c.logger.WithLevel(level).Err(err).Dur("backoff", wait).Msg("terminal stream closed, reconnecting")
	}

	if refused {
		if !c.awaitMachineAdmission(ctx) {
			return backoff, true
		}
		return terminalStreamInitialBackoff, false
	}
	select {
	case <-ctx.Done():
		return backoff, true
	case <-c.clock.After(wait):
	}

	// Only ramp the backoff when this attempt failed quickly enough that we
	// have no evidence the stream was ever healthy.
	if err != nil && !wasHealthy {
		return min(backoff*2, terminalStreamMaxBackoff), false
	}
	return backoff, false
}

// awaitMachineAdmission waits one slow retry interval, or less once the
// DaemonStream is no longer refused. It polls because the handshake wake is
// sent before bosso has answered. It reports false when ctx ended.
func (c *TerminalStreamClient) awaitMachineAdmission(ctx context.Context) bool {
	retry := c.clock.After(machineLimitRetryInterval)
	for c.isOverMachineLimit() {
		select {
		case <-ctx.Done():
			return false
		case <-retry:
			return true
		case <-c.clock.After(machineLimitSettle):
		}
	}
	return true
}
