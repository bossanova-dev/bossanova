package evidence

import (
	"context"
	"time"

	"github.com/recurser/bossalib/kit/safego"
)

// commentReadDelay is how soon after a PR conversation comment's webhook the
// head's comments are read when the refresh throttle skipped the observation.
// Verify posts its records in a burst, the page-bearing one last; every
// comment of a burst inside the delay shares one read, and the last one is
// read within the delay of its webhook.
const commentReadDelay = 3 * time.Second

// trailingRead is a read the refresh throttle deferred. It fires on its own
// timer, so it needs no later poll, and is dropped when a read started after
// the observation it owes has already succeeded.
type trailingRead struct {
	// ctx is the observation's context without its cancellation: a webhook's
	// context ends with its dispatch, long before the read fires.
	ctx context.Context
	obs Observation
	// at is when the read fires.
	at time.Time
	// since is the earliest observation the read answers.
	since time.Time
	stop  func() bool
}

// trailAt returns when a read the throttle skipped at now is still owed: at
// the end of the refresh window when the observation would be due then, and
// within commentReadDelay of a comment event, whichever comes first. It is
// zero when no read is owed.
func (st *headState) trailAt(now time.Time, interval time.Duration, active, concluded, ended, comment bool) time.Time {
	var at time.Time
	if end := st.fetchedAt.Add(interval); st.due(end, interval, active, concluded, ended) {
		at = end
	}
	if soon := now.Add(commentReadDelay); comment && (at.IsZero() || soon.Before(at)) {
		at = soon
	}
	return at
}

// trail owes st a read at at for an observation made at now, unless a read
// already pending for st fires no later: that one starts after now, so it
// answers this observation too. An earlier at replaces the pending read.
// r.mu must be held.
func (r *Reader) trail(ctx context.Context, st *headState, obs Observation, now, at time.Time) {
	if at.IsZero() {
		return
	}
	since := now
	if pending := st.trail; pending != nil {
		if !at.Before(pending.at) {
			return
		}
		pending.stop()
		since = pending.since
	}
	tr := &trailingRead{ctx: context.WithoutCancel(ctx), obs: obs, at: at, since: since}
	timer := time.AfterFunc(at.Sub(now), func() {
		safego.Go(r.logger, func() { r.runTrailing(st, tr) })
	})
	tr.stop = timer.Stop
	st.trail = tr
}

// runTrailing performs tr for st when st is still the session's state and tr
// its pending read. A successful read scheduled after tr.since has already
// read every comment tr was owed for.
func (r *Reader) runTrailing(st *headState, tr *trailingRead) {
	id := tr.obs.SessionID
	r.mu.Lock()
	if r.sessions[id] != st || st.trail != tr {
		r.mu.Unlock()
		return
	}
	st.trail = nil
	if st.fetchedAt.After(tr.since) && !st.failed {
		r.mu.Unlock()
		return
	}
	seq := st.schedule(r.now())
	head := st.head
	r.mu.Unlock()
	found, err := r.read(tr.ctx, tr.obs, head)
	r.store(tr.ctx, id, st, seq, found, err)
}

// stopTrail cancels st's pending read; st may be nil. r.mu must be held.
func (st *headState) stopTrail() {
	if st != nil && st.trail != nil {
		st.trail.stop()
		st.trail = nil
	}
}
