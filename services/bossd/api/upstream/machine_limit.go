package upstream

import (
	"context"
	"time"

	"github.com/recurser/bossalib/contract/cloud/freetier"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
)

// The free plan covers a fixed number of machines, and bosso refuses the next
// one. That refusal is not a fault: nothing is wrong with the credentials or the
// network, and it lasts until the user removes a machine or starts Cloud. So the
// daemon says so once, asks again slowly and recovers by itself. Local work
// never depends on the answer.
//
// This pacing is the client's own: bosso does not rate limit registration or
// streams yet (BOS-3081).
const (
	// machineLimitRetryInterval is how long the stream waits before asking again.
	machineLimitRetryInterval = time.Minute
	// machineLimitRegisterHold is how long the Registrar answers a refused
	// registration itself, so the other self-heal paths do not ask bosso on their
	// own cadence. It is shorter than the retry interval so each retry asks.
	machineLimitRegisterHold = 45 * time.Second
	// machineLimitSettle is how long a stream must stay open before the refusal
	// is over: bosso answers a refused stream as soon as it reads the snapshot.
	machineLimitSettle = 5 * time.Second
)

// waitOutMachineLimit records the refusal and sleeps until it is time to ask
// again, or until a login asks for an immediate reconnect. It reports false when
// ctx ended.
func (c *StreamClient) waitOutMachineLimit(ctx context.Context, refusal *pb.DaemonLimitExceeded) bool {
	c.noteMachineLimit(refusal)
	select {
	case <-ctx.Done():
		return false
	case <-c.reconnectCh:
	case <-c.clock.After(machineLimitRetryInterval):
	}
	return true
}

// noteMachineLimit remembers the refusal and logs it once per refusal run.
func (c *StreamClient) noteMachineLimit(refusal *pb.DaemonLimitExceeded) {
	c.mu.Lock()
	first := c.machineLimit == nil
	c.machineLimit = refusal
	// A refused machine's stream may first be rejected as unauthenticated,
	// because it was never issued a session token. That is not an auth wedge.
	c.resetAuthFailureLocked()
	c.mu.Unlock()

	event := c.logger.Debug()
	if first {
		event = c.logger.Warn()
	}
	event.Int32("max_daemon_count", refusal.GetMaxDaemonCount()).
		Msg("cloud sync is waiting; local work continues. " + freetier.RefusedMessage(refusal.GetMaxDaemonCount(), freetier.PlaceHolder(refusal)))
}

// IsOverMachineLimit reports whether bosso is refusing this machine because the
// free plan's places are taken. Nil-safe for local-only mode.
func (c *StreamClient) IsOverMachineLimit() bool {
	return c != nil && c.AuthSnapshot().MaxDaemonCount > 0
}

// maxDaemonCountLocked is the refused limit, or zero when this machine is not
// being refused. Caller holds c.mu.
func (c *StreamClient) maxDaemonCountLocked() int32 {
	if c.machineLimit == nil {
		return 0
	}
	if c.streamOpen && !c.streamOpenedAt.IsZero() && c.clock.Now().Sub(c.streamOpenedAt) >= machineLimitSettle {
		return 0
	}
	return max(c.machineLimit.GetMaxDaemonCount(), 1)
}

// clearMachineLimit ends a refusal run once bosso has accepted the machine.
func (c *StreamClient) clearMachineLimit() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.machineLimit = nil
}
