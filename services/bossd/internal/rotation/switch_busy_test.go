package rotation

import (
	"context"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/recurser/bossd/internal/domain"
)

func (f *fakeDeps) setSwitchErr(err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.switchErr = err
}

func TestChatRotator_RetriesASwitchThatMetABusyChat_Chat_AC534614(t *testing.T) {
	busy := fmt.Errorf("%w: %w", ErrSwitchNotAttempted, ErrSwitchBusy)
	for name, signal := range map[string]func(*ChatRotator){
		"over its usage limit": func(r *ChatRotator) {
			r.OnChatStatus(testChatID, chatStatusLimited(), time.Time{})
		},
		"signed out": func(r *ChatRotator) { r.OnAuthFailed(testChatID) },
	} {
		t.Run(name, func(t *testing.T) {
			now := time.Date(2026, 12, 26, 12, 0, 0, 0, time.UTC)
			f := &fakeDeps{
				status: chatStatusLimited(), authFailed: true, authResult: AuthProbeConfirmed401,
				decision: Decision{Kind: DecisionSwitch, AccountID: "acct-b", Label: "b"}, switchErr: busy,
			}
			store := &lockedAuditStore{}
			r := f.authRotator(&now, store)
			r.deps.RateLimitProbe = func(context.Context, string) (domain.UsageSnapshot, error) {
				return limitedSnapshot(now.Add(time.Hour)), nil
			}
			signal(r)
			waitIdle(t, r)
			if got := store.outcomes(); len(got) != 0 {
				t.Fatalf("recorded %v for a chat that was only busy", got)
			}
			f.setSwitchErr(nil)
			if !f.sched.fire() {
				t.Fatal("nothing will try the switch again")
			}
			waitIdle(t, r)
			if got := f.switched(); len(got) != 2 || got[1].AccountID != "acct-b" {
				t.Fatalf("switches = %+v, want a second one to acct-b", got)
			}
			if got := store.outcomes(); !slices.Equal(got, []string{"ROTATION_OUTCOME_ROTATED"}) {
				t.Fatalf("recorded %v, want only the switch that ran", got)
			}
		})
	}
}
