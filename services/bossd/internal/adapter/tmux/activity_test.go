package tmux

import (
	"testing"
	"time"
)

// The clocks are tmux's: attaching advances session_activity, so input counts
// as typed only when it is later than both the creation and the last attach.
func TestSessionActivityTypedAt(t *testing.T) {
	created := time.Unix(1_000_000, 0)
	for name, tc := range map[string]struct {
		input, attached time.Duration
		typed           bool
	}{
		"never touched":               {0, -1, false},
		"replies to the first attach": {time.Minute, time.Minute, false},
		"typed after attaching":       {2 * time.Minute, time.Minute, true},
		"re-attached since typing":    {3 * time.Minute, 3 * time.Minute, false},
	} {
		activity := SessionActivity{Created: created, LastInput: created.Add(tc.input)}
		if tc.attached >= 0 {
			activity.LastAttached = created.Add(tc.attached)
		}
		if got := !activity.TypedAt().IsZero(); got != tc.typed {
			t.Errorf("%s: typed = %v, want %v", name, got, tc.typed)
		}
	}
}
