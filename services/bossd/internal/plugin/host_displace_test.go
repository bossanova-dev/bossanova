package plugin

import (
	"strings"
	"testing"
	"time"

	bossanovav1 "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossd/internal/status"
	"google.golang.org/grpc/codes"
	grpcstatus "google.golang.org/grpc/status"
)

func TestChatDisplaceable(t *testing.T) {
	now := time.Now()

	const agentID = "agent-1"

	cases := []struct {
		name string
		// seed, when non-nil, upserts a tracker entry before the call. When
		// nil the tracker is left empty (Get returns nil → fail-closed).
		seedStatus   *bossanovav1.ChatStatus
		lastOutputAt time.Time
		observed     time.Time
		pol          DisplacePolicy
		wantAllow    bool
	}{
		{
			name:      "no_tracker_entry_refuses",
			pol:       DisplacePolicy{MinIdle: 5 * time.Minute},
			wantAllow: false,
		},
		{
			name:         "working_refuses",
			seedStatus:   statusPtr(bossanovav1.ChatStatus_CHAT_STATUS_WORKING),
			lastOutputAt: now.Add(-1 * time.Hour),
			pol:          DisplacePolicy{MinIdle: 5 * time.Minute, QuestionIdle: 15 * time.Minute},
			wantAllow:    false,
		},
		{
			name:         "question_refuses_under_window",
			seedStatus:   statusPtr(bossanovav1.ChatStatus_CHAT_STATUS_QUESTION),
			lastOutputAt: now.Add(-10 * time.Minute),
			pol:          DisplacePolicy{MinIdle: 5 * time.Minute, QuestionIdle: 15 * time.Minute},
			wantAllow:    false,
		},
		{
			name:         "question_allows_past_window",
			seedStatus:   statusPtr(bossanovav1.ChatStatus_CHAT_STATUS_QUESTION),
			lastOutputAt: now.Add(-16 * time.Minute),
			pol:          DisplacePolicy{MinIdle: 5 * time.Minute, QuestionIdle: 15 * time.Minute},
			wantAllow:    true,
		},
		{
			name:         "question_zero_window_never_allows",
			seedStatus:   statusPtr(bossanovav1.ChatStatus_CHAT_STATUS_QUESTION),
			lastOutputAt: now.Add(-10 * time.Hour),
			pol:          DisplacePolicy{MinIdle: 5 * time.Minute, QuestionIdle: 0},
			wantAllow:    false,
		},
		{
			name:         "idle_refuses_under_min",
			seedStatus:   statusPtr(bossanovav1.ChatStatus_CHAT_STATUS_IDLE),
			lastOutputAt: now.Add(-2 * time.Minute),
			pol:          DisplacePolicy{MinIdle: 5 * time.Minute},
			wantAllow:    false,
		},
		{
			name:         "idle_allows_past_min",
			seedStatus:   statusPtr(bossanovav1.ChatStatus_CHAT_STATUS_IDLE),
			lastOutputAt: now.Add(-6 * time.Minute),
			pol:          DisplacePolicy{MinIdle: 5 * time.Minute},
			wantAllow:    true,
		},
		{
			name:         "stopped_allows",
			seedStatus:   statusPtr(bossanovav1.ChatStatus_CHAT_STATUS_STOPPED),
			lastOutputAt: now.Add(-1 * time.Second),
			pol:          DisplacePolicy{MinIdle: 5 * time.Minute},
			wantAllow:    true,
		},
		{
			// The post-snapshot output is still FRESH (younger than MinIdle):
			// the chat may currently be producing, so the refusal stands.
			name:         "output_after_snapshot_fresh_refuses",
			seedStatus:   statusPtr(bossanovav1.ChatStatus_CHAT_STATUS_IDLE),
			lastOutputAt: now.Add(-2 * time.Minute),
			observed:     now.Add(-10 * time.Minute), // snapshot older than last output → chat spoke since
			pol:          DisplacePolicy{MinIdle: 5 * time.Minute},
			wantAllow:    false,
		},
		{
			// BOS-515: the chat spoke once since the caller's (never-advanced)
			// snapshot and has been quiet past MinIdle ever since. It must not
			// stay pinned forever against that stale snapshot.
			name:         "output_after_snapshot_stale_idle_allows",
			seedStatus:   statusPtr(bossanovav1.ChatStatus_CHAT_STATUS_IDLE),
			lastOutputAt: now.Add(-6 * time.Minute),
			observed:     now.Add(-10 * time.Minute),
			pol:          DisplacePolicy{MinIdle: 5 * time.Minute},
			wantAllow:    true,
		},
		{
			// Falling through to the status switch must not weaken it: a
			// WORKING chat is still refused however stale its last output is.
			name:         "output_after_snapshot_stale_working_refuses",
			seedStatus:   statusPtr(bossanovav1.ChatStatus_CHAT_STATUS_WORKING),
			lastOutputAt: now.Add(-30 * time.Minute),
			observed:     now.Add(-40 * time.Minute),
			pol:          DisplacePolicy{MinIdle: 5 * time.Minute, QuestionIdle: 15 * time.Minute},
			wantAllow:    false,
		},
		{
			// …and a QUESTION still owes QuestionIdle, not just MinIdle.
			name:         "output_after_snapshot_stale_question_under_window_refuses",
			seedStatus:   statusPtr(bossanovav1.ChatStatus_CHAT_STATUS_QUESTION),
			lastOutputAt: now.Add(-10 * time.Minute),
			observed:     now.Add(-20 * time.Minute),
			pol:          DisplacePolicy{MinIdle: 5 * time.Minute, QuestionIdle: 15 * time.Minute},
			wantAllow:    false,
		},
		{
			// Fail-closed: a policy with no MinIdle has no staleness yardstick,
			// so the post-snapshot output can never be judged quiet.
			name:         "output_after_snapshot_zero_min_idle_refuses",
			seedStatus:   statusPtr(bossanovav1.ChatStatus_CHAT_STATUS_IDLE),
			lastOutputAt: now.Add(-10 * time.Hour),
			observed:     now.Add(-20 * time.Hour),
			pol:          DisplacePolicy{MinIdle: 0},
			wantAllow:    false,
		},
		{
			name:         "zero_observed_skips_snapshot_check",
			seedStatus:   statusPtr(bossanovav1.ChatStatus_CHAT_STATUS_IDLE),
			lastOutputAt: now.Add(-6 * time.Minute),
			observed:     time.Time{}, // zero → snapshot check skipped
			pol:          DisplacePolicy{MinIdle: 5 * time.Minute},
			wantAllow:    true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tr := status.NewTracker()
			if tc.seedStatus != nil {
				tr.Update(agentID, *tc.seedStatus, tc.lastOutputAt)
			}

			err := CheckChatDisplaceable(tr, agentID, tc.observed, tc.pol, now)

			if tc.wantAllow {
				if err != nil {
					t.Fatalf("expected displaceable (allow), got error: %v", err)
				}
				return
			}
			if err == nil {
				t.Fatalf("expected refusal, got nil error")
			}
			if got := grpcstatus.Code(err); got != codes.FailedPrecondition {
				t.Fatalf("expected FailedPrecondition, got code=%s err=%v", got, err)
			}
		})
	}
}

func statusPtr(s bossanovav1.ChatStatus) *bossanovav1.ChatStatus { return &s }

func TestChatDisplaceable_RepairWaitsForARunningCommand(t *testing.T) {
	now := time.Now()
	for age, killed := range map[time.Duration]bool{15 * time.Minute: false, 31 * time.Minute: true} {
		tracker := status.NewTracker()
		tracker.Update("a", bossanovav1.ChatStatus_CHAT_STATUS_WORKING, now.Add(-age))
		tracker.SetBackgroundHold("a", now.Add(time.Hour))
		if err := CheckChatDisplaceable(tracker, "a", time.Time{}, RepairDisplacePolicy(RepairDisplaceMinIdle), now); (err == nil) != killed {
			t.Errorf("quiet for %s: killed=%v (%v), want %v", age, err == nil, err, killed)
		}
	}
}

func TestChatDisplaceable_Sessions_AC162_BackgroundHold(t *testing.T) {
	now := time.Now()
	for _, tt := range []struct {
		name     string
		age      time.Duration
		held     bool
		observed time.Time
		refusal  string
	}{
		{"held old", 6 * time.Minute, true, time.Time{}, ""},
		{"held young", 2 * time.Minute, true, time.Time{}, "(background hold)"},
		{"live working", time.Hour, false, time.Time{}, "is working"},
		{"fresh output after snapshot", 2 * time.Minute, true, now.Add(-10 * time.Minute), "produced output after idle snapshot"},
		{"old output after snapshot", 6 * time.Minute, true, now.Add(-10 * time.Minute), ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			tracker := status.NewTracker()
			tracker.Update("a", bossanovav1.ChatStatus_CHAT_STATUS_WORKING, now.Add(-tt.age))
			if tt.held {
				tracker.SetBackgroundHold("a", now.Add(time.Hour))
			}
			err := CheckChatDisplaceable(tracker, "a", tt.observed, DisplacePolicy{MinIdle: 5 * time.Minute}, now)
			if tt.refusal == "" {
				if err != nil {
					t.Fatal(err)
				}
			} else if err == nil || !strings.Contains(err.Error(), tt.refusal) {
				t.Fatalf("got %v, want %s", err, tt.refusal)
			}
		})
	}
}
