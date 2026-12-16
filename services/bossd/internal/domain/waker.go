package domain

// Waker is a coalescing, non-blocking nudge for a poll-driven worker. A
// producer calls Wake after committing work the worker should pick up now; the
// worker selects on C alongside its fallback ticker. Pending nudges collapse
// into one, so a burst of triggers costs one extra scan. A nil *Waker is a
// no-op, so producers need no wiring check.
type Waker struct {
	ch chan struct{}
}

// NewWaker returns a Waker with room for one pending nudge.
func NewWaker() *Waker { return &Waker{ch: make(chan struct{}, 1)} }

// Wake signals the worker without blocking.
func (w *Waker) Wake() {
	if w == nil {
		return
	}
	select {
	case w.ch <- struct{}{}:
	default:
	}
}

// C is the channel the worker receives from. A nil Waker yields a nil channel,
// which blocks forever in a select, leaving the ticker as the only trigger.
func (w *Waker) C() <-chan struct{} {
	if w == nil {
		return nil
	}
	return w.ch
}
