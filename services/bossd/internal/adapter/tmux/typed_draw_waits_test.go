package tmux

import (
	"slices"
	"testing"
	"time"
)

func TestWithStartTypedDrawWaits(t *testing.T) {
	t.Parallel()

	prodSchedule := []time.Duration{5 * time.Second, 10 * time.Second, 25 * time.Second}

	tests := []struct {
		name           string
		waits          []time.Duration
		marker         string
		mutateAfterNew bool
		wantStart      []time.Duration
		wantFreshPane  []time.Duration
	}{
		{
			name:          "valid override applies to Claude start and fresh-pane paths",
			waits:         []time.Duration{300 * time.Millisecond, 400 * time.Millisecond, 500 * time.Millisecond},
			marker:        sendPlanReadyMarker,
			wantStart:     []time.Duration{300 * time.Millisecond, 400 * time.Millisecond, 500 * time.Millisecond},
			wantFreshPane: []time.Duration{300 * time.Millisecond, 400 * time.Millisecond, 500 * time.Millisecond},
		},
		{
			name:          "empty schedule keeps production schedule",
			waits:         nil,
			marker:        sendPlanReadyMarker,
			wantStart:     prodSchedule,
			wantFreshPane: prodSchedule,
		},
		{
			name:          "single zero entry keeps production schedule",
			waits:         []time.Duration{0},
			marker:        sendPlanReadyMarker,
			wantStart:     prodSchedule,
			wantFreshPane: prodSchedule,
		},
		{
			name:          "schedule containing zero entry keeps production schedule",
			waits:         []time.Duration{300 * time.Millisecond, 0, 500 * time.Millisecond},
			marker:        sendPlanReadyMarker,
			wantStart:     prodSchedule,
			wantFreshPane: prodSchedule,
		},
		{
			name:          "schedule containing negative entry keeps production schedule",
			waits:         []time.Duration{300 * time.Millisecond, -time.Millisecond, 500 * time.Millisecond},
			marker:        sendPlanReadyMarker,
			wantStart:     prodSchedule,
			wantFreshPane: prodSchedule,
		},
		{
			name:           "caller slice mutation after construction does not affect client",
			waits:          []time.Duration{100 * time.Millisecond, 200 * time.Millisecond},
			marker:         sendPlanReadyMarker,
			mutateAfterNew: true,
			wantStart:      []time.Duration{100 * time.Millisecond, 200 * time.Millisecond},
			wantFreshPane:  []time.Duration{100 * time.Millisecond, 200 * time.Millisecond},
		},
		{
			name:          "Codex fresh-pane and start paths still have no typed-draw waits",
			waits:         []time.Duration{300 * time.Millisecond, 400 * time.Millisecond, 500 * time.Millisecond},
			marker:        codexReadyMarker,
			wantStart:     nil,
			wantFreshPane: nil,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			input := slices.Clone(tt.waits)
			c := NewClient(WithStartTypedDrawWaits(input...))
			if tt.mutateAfterNew && len(input) > 0 {
				input[0] = 99 * time.Second
			}

			startOpts := c.startDeliveryOpts(tt.marker, true, nil)
			if !slices.Equal(startOpts.typedDrawWaits, tt.wantStart) {
				t.Errorf("startDeliveryOpts(%q).typedDrawWaits = %v, want %v", tt.marker, startOpts.typedDrawWaits, tt.wantStart)
			}

			freshOpts := c.freshPaneDeliveryOpts(tt.marker, true, nil)
			if !slices.Equal(freshOpts.typedDrawWaits, tt.wantFreshPane) {
				t.Errorf("freshPaneDeliveryOpts(%q).typedDrawWaits = %v, want %v", tt.marker, freshOpts.typedDrawWaits, tt.wantFreshPane)
			}

			if len(startOpts.typedDrawWaits) > 0 {
				startOpts.typedDrawWaits[0] = 77 * time.Second
				again := c.startDeliveryOpts(tt.marker, true, nil)
				if !slices.Equal(again.typedDrawWaits, tt.wantStart) {
					t.Errorf("after mutating returned slice, startDeliveryOpts(%q).typedDrawWaits = %v, want %v", tt.marker, again.typedDrawWaits, tt.wantStart)
				}
			}
		})
	}
}
