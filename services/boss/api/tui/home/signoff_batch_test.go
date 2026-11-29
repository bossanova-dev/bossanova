package home

import (
	"context"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/kit/config"
	"google.golang.org/protobuf/types/known/timestamppb"
)

func reviewSession(id string, pr int32, sentence string) *pb.Session {
	p := pr
	return &pb.Session{
		Id:       id,
		Title:    "PR " + id,
		PrNumber: &p,
		Attention: &pb.SessionAttention{
			Kind:      pb.AttentionKind_ATTENTION_KIND_REVIEW,
			Sentence:  sentence,
			ParkCodes: []string{"human-review:ui"},
		},
	}
}

func workingSession(id string, pr int32) *pb.Session {
	p := pr
	return &pb.Session{
		Id:       id,
		Title:    "PR " + id,
		PrNumber: &p,
		Attention: &pb.SessionAttention{
			Kind:          pb.AttentionKind_ATTENTION_KIND_IN_PROGRESS,
			ProgressLabel: "working",
		},
	}
}

func urgentSession(id string, pr int32, kind pb.AttentionKind, sentence, alertKey string) *pb.Session {
	p := pr
	return &pb.Session{
		Id:       id,
		Title:    "PR " + id,
		PrNumber: &p,
		Attention: &pb.SessionAttention{
			Kind:     kind,
			Sentence: sentence,
			AlertKey: alertKey,
		},
	}
}

func captureNotifications(t *testing.T) *[]NotifyRequest {
	t.Helper()
	prev := RunNotify
	t.Cleanup(func() { RunNotify = prev })
	var got []NotifyRequest
	RunNotify = func(req NotifyRequest) error {
		got = append(got, req)
		return nil
	}
	return &got
}

func applyPoll(h Model, sessions []*pb.Session) (Model, tea.Cmd) {
	updated, cmd := h.Update(SessionListMsg{Sessions: sessions})
	return updated.(Model), cmd
}

func TestSignOffBatchWindow_Sessions_AC280701(t *testing.T) {
	if signOffBatchWindow != 15*time.Minute {
		t.Fatalf("signOffBatchWindow = %v, want 15m", signOffBatchWindow)
	}

	got := captureNotifications(t)
	h := NewModel(nil, context.Background(), nil)

	s1Work := workingSession("s1", 4479)
	s2Work := workingSession("s2", 4482)
	s3Work := workingSession("s3", 4484)
	s1Rev := reviewSession("s1", 4479, "Watch the evidence video")
	s2Rev := reviewSession("s2", 4482, "Approve UI change")
	s3Rev := reviewSession("s3", 4484, "Check rules update")

	h, cmd := applyPoll(h, []*pb.Session{s1Work, s2Work, s3Work})
	if cmd != nil {
		t.Fatalf("first poll returned unexpected cmd")
	}

	h, cmd = applyPoll(h, []*pb.Session{s1Rev, s2Work, s3Work})
	if cmd == nil {
		t.Fatal("first sign-off should arm the batch tick")
	}
	if len(*got) != 0 {
		t.Fatalf("notifications before window ends = %d, want 0", len(*got))
	}
	if len(h.PendingSignOffs) != 1 {
		t.Fatalf("PendingSignOffs = %d, want 1", len(h.PendingSignOffs))
	}
	armedSeq := h.signOffBatchSeq

	h, cmd = applyPoll(h, []*pb.Session{s1Rev, s2Rev, s3Work})
	if cmd != nil {
		t.Fatal("second sign-off within armed window should not schedule another cmd")
	}
	h, cmd = applyPoll(h, []*pb.Session{s1Rev, s2Rev, s3Rev})
	if cmd != nil {
		t.Fatal("third sign-off within armed window should not schedule another cmd")
	}
	if len(*got) != 0 {
		t.Fatalf("notifications before tick = %d, want 0", len(*got))
	}
	if len(h.PendingSignOffs) != 3 {
		t.Fatalf("PendingSignOffs = %d, want 3", len(h.PendingSignOffs))
	}

	updated, cmd := h.Update(SignOffBatchTickMsg{seq: armedSeq})
	h = updated.(Model)
	if cmd == nil {
		t.Fatal("batch tick should return notification cmd")
	}
	cmd()

	if len(*got) != 1 {
		t.Fatalf("notification count = %d, want 1 (%#v)", len(*got), *got)
	}
	want := NotifyRequest{
		Title: "Bossanova",
		Body:  "3 PRs wait for your sign-off: #4479, #4482, #4484",
		Sound: true,
	}
	if (*got)[0] != want {
		t.Fatalf("notification = %#v, want %#v", (*got)[0], want)
	}
	if len(h.PendingSignOffs) != 0 || h.signOffBatchArmed {
		t.Fatalf("batch not cleared after firing: pending=%d armed=%v", len(h.PendingSignOffs), h.signOffBatchArmed)
	}

	updated, cmd = h.Update(SignOffBatchTickMsg{seq: armedSeq})
	if cmd != nil {
		t.Fatal("stale tick should be ignored")
	}
	if len(*got) != 1 {
		t.Fatalf("stale tick delivered extra notification: %#v", *got)
	}
	_ = updated
}

func TestSignOffBatchDropsSessionLeavingNeedsYou(t *testing.T) {
	t.Run("one remaining uses single notification body", func(t *testing.T) {
		got := captureNotifications(t)
		h := NewModel(nil, context.Background(), nil)

		s1Work := workingSession("s1", 4479)
		s2Work := workingSession("s2", 4482)
		s1Rev := reviewSession("s1", 4479, "First review")
		s2Rev := reviewSession("s2", 4482, "Watch the evidence video")

		h, _ = applyPoll(h, []*pb.Session{s1Work, s2Work})
		h, _ = applyPoll(h, []*pb.Session{s1Rev, s2Rev})
		armedSeq := h.signOffBatchSeq

		h, cmd := applyPoll(h, []*pb.Session{s1Work, s2Rev})
		if cmd != nil {
			t.Fatal("pruning with one remaining should not fire or re-arm")
		}
		if len(h.PendingSignOffs) != 1 {
			t.Fatalf("PendingSignOffs = %d, want 1", len(h.PendingSignOffs))
		}

		updated, cmd := h.Update(SignOffBatchTickMsg{seq: armedSeq})
		h = updated.(Model)
		if cmd == nil {
			t.Fatal("expected single notification cmd")
		}
		cmd()

		if len(*got) != 1 {
			t.Fatalf("notification count = %d, want 1", len(*got))
		}
		wantBody := "#4482 needs you · Watch the evidence video"
		if (*got)[0].Body != wantBody {
			t.Fatalf("body = %q, want %q", (*got)[0].Body, wantBody)
		}
	})

	t.Run("all leaving disarms batch and invalidates old tick", func(t *testing.T) {
		got := captureNotifications(t)
		h := NewModel(nil, context.Background(), nil)

		s1Work := workingSession("s1", 4479)
		s2Work := workingSession("s2", 4484)
		s1Rev := reviewSession("s1", 4479, "First review")
		s2Rev := reviewSession("s2", 4484, "Second review")

		h, _ = applyPoll(h, []*pb.Session{s1Work, s2Work})
		h, _ = applyPoll(h, []*pb.Session{s1Rev, s2Work})
		oldSeq := h.signOffBatchSeq

		h, _ = applyPoll(h, []*pb.Session{s1Work, s2Work})
		if len(h.PendingSignOffs) != 0 || h.signOffBatchArmed {
			t.Fatalf("expected empty disarmed batch, got pending=%d armed=%v", len(h.PendingSignOffs), h.signOffBatchArmed)
		}

		h, cmd := applyPoll(h, []*pb.Session{s1Work, s2Rev})
		if cmd == nil || !h.signOffBatchArmed {
			t.Fatal("new sign-off should arm a fresh batch")
		}
		newSeq := h.signOffBatchSeq

		updated, staleCmd := h.Update(SignOffBatchTickMsg{seq: oldSeq})
		h = updated.(Model)
		if staleCmd != nil {
			t.Fatal("old tick should not fire new batch")
		}
		if len(*got) != 0 {
			t.Fatalf("old tick delivered notifications: %#v", *got)
		}

		updated, fireCmd := h.Update(SignOffBatchTickMsg{seq: newSeq})
		h = updated.(Model)
		if fireCmd == nil {
			t.Fatal("new tick should fire batch")
		}
		fireCmd()
		if len(*got) != 1 || (*got)[0].Body != "#4484 needs you · Second review" {
			t.Fatalf("notifications = %#v, want single #4484", *got)
		}
	})
}

func TestSignOffBatchUrgentNotificationFlushesPending(t *testing.T) {
	tests := []struct {
		name     string
		urgent   *pb.Session
		wantBody string
	}{
		{
			name:     "fix flushes pending sign-offs",
			urgent:   urgentSession("u1", 4500, pb.AttentionKind_ATTENTION_KIND_FIX, "Checks failing", "checks:fail"),
			wantBody: "#4500 needs a fix · Checks failing",
		},
		{
			name:     "question flushes pending sign-offs",
			urgent:   urgentSession("u1", 4500, pb.AttentionKind_ATTENTION_KIND_QUESTION, "Which option?", ""),
			wantBody: "Which option?",
		},
		{
			name:     "merge flushes pending sign-offs",
			urgent:   urgentSession("u1", 4500, pb.AttentionKind_ATTENTION_KIND_MERGE, "Ready to merge", ""),
			wantBody: "#4500 is ready to merge",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := captureNotifications(t)
			h := NewModel(nil, context.Background(), nil)
			h.Focused = false

			s1Work := workingSession("s1", 4479)
			s2Work := workingSession("s2", 4482)
			uWork := workingSession("u1", 4500)
			s1Rev := reviewSession("s1", 4479, "Review 1")
			s2Rev := reviewSession("s2", 4482, "Review 2")

			h, _ = applyPoll(h, []*pb.Session{s1Work, s2Work, uWork})
			h, _ = applyPoll(h, []*pb.Session{s1Rev, s2Work, uWork})
			armedSeq := h.signOffBatchSeq
			h, _ = applyPoll(h, []*pb.Session{s1Rev, s2Rev, uWork})

			h, cmd := applyPoll(h, []*pb.Session{s1Rev, s2Rev, tc.urgent})
			if cmd == nil {
				t.Fatal("urgent poll should return notification cmd")
			}
			cmd()

			if len(*got) != 2 {
				t.Fatalf("notification count = %d, want 2 (%#v)", len(*got), *got)
			}
			if (*got)[0].Body != tc.wantBody {
				t.Errorf("first body = %q, want %q", (*got)[0].Body, tc.wantBody)
			}
			wantBatch := "2 PRs wait for your sign-off: #4479, #4482"
			if (*got)[1].Body != wantBatch {
				t.Errorf("second body = %q, want %q", (*got)[1].Body, wantBatch)
			}
			if len(h.PendingSignOffs) != 0 || h.signOffBatchArmed {
				t.Fatalf("pending sign-offs should be cleared after flush: pending=%d armed=%v", len(h.PendingSignOffs), h.signOffBatchArmed)
			}
			if h.PendingAttentionSessionID != "u1" {
				t.Errorf("PendingAttentionSessionID = %q, want u1", h.PendingAttentionSessionID)
			}

			_, staleCmd := h.Update(SignOffBatchTickMsg{seq: armedSeq})
			if staleCmd != nil {
				t.Fatal("stale tick after flush should return nil")
			}
			if len(*got) != 2 {
				t.Fatalf("stale tick delivered extra notification: %#v", *got)
			}
		})
	}
}

func TestSignOffBatchNotificationsDisabled(t *testing.T) {
	disabled := false
	disabledSettings := config.Settings{NotificationsEnabled: &disabled}

	t.Run("disabled at poll time queues nothing", func(t *testing.T) {
		got := captureNotifications(t)
		h := NewModel(nil, context.Background(), nil)
		h.SetSettings(disabledSettings)

		s1Work := workingSession("s1", 4479)
		s1Rev := reviewSession("s1", 4479, "Watch video")

		h, _ = applyPoll(h, []*pb.Session{s1Work})
		h, cmd := applyPoll(h, []*pb.Session{s1Rev})
		if cmd != nil {
			t.Fatal("disabled notifications should return nil cmd")
		}
		if len(h.PendingSignOffs) != 0 || h.signOffBatchArmed {
			t.Fatalf("disabled notifications left state pending: pending=%d armed=%v", len(h.PendingSignOffs), h.signOffBatchArmed)
		}
		if len(*got) != 0 {
			t.Fatalf("notifications = %#v, want empty", *got)
		}
	})

	t.Run("disabled via SetSettings before tick clears pending", func(t *testing.T) {
		got := captureNotifications(t)
		h := NewModel(nil, context.Background(), nil)

		s1Work := workingSession("s1", 4479)
		s1Rev := reviewSession("s1", 4479, "Watch video")

		h, _ = applyPoll(h, []*pb.Session{s1Work})
		h, _ = applyPoll(h, []*pb.Session{s1Rev})
		armedSeq := h.signOffBatchSeq
		if len(h.PendingSignOffs) != 1 {
			t.Fatalf("expected 1 pending sign-off, got %d", len(h.PendingSignOffs))
		}

		h.SetSettings(disabledSettings)
		if len(h.PendingSignOffs) != 0 || h.signOffBatchArmed {
			t.Fatalf("SetSettings(disabled) should clear pending sign-offs: pending=%d armed=%v", len(h.PendingSignOffs), h.signOffBatchArmed)
		}

		_, cmd := h.Update(SignOffBatchTickMsg{seq: armedSeq})
		if cmd != nil {
			t.Fatal("tick after disabling notifications should return nil")
		}
		if len(*got) != 0 {
			t.Fatalf("notifications = %#v, want empty", *got)
		}
	})
}

func TestSignOffBatchPendingAttentionSessionID(t *testing.T) {
	t.Run("sets newest pending sign-off when backgrounded", func(t *testing.T) {
		got := captureNotifications(t)
		h := NewModel(nil, context.Background(), nil)
		h.Focused = false

		s1Work := workingSession("s1", 4479)
		s2Work := workingSession("s2", 4482)
		s1Rev := reviewSession("s1", 4479, "Review 1")
		s2Rev := reviewSession("s2", 4482, "Review 2")

		h, _ = applyPoll(h, []*pb.Session{s1Work, s2Work})
		h, _ = applyPoll(h, []*pb.Session{s1Rev, s2Work})
		armedSeq := h.signOffBatchSeq
		h, _ = applyPoll(h, []*pb.Session{s1Rev, s2Rev})
		if h.PendingAttentionSessionID != "" {
			t.Fatalf("PendingAttentionSessionID before tick = %q, want empty", h.PendingAttentionSessionID)
		}

		updated, cmd := h.Update(SignOffBatchTickMsg{seq: armedSeq})
		h = updated.(Model)
		if cmd == nil {
			t.Fatal("expected notification cmd on tick")
		}
		cmd()
		if len(*got) != 1 {
			t.Fatalf("notification count = %d, want 1", len(*got))
		}
		if h.PendingAttentionSessionID != "s2" {
			t.Fatalf("PendingAttentionSessionID = %q, want s2", h.PendingAttentionSessionID)
		}
	})

	t.Run("does not set PendingAttentionSessionID while focused", func(t *testing.T) {
		got := captureNotifications(t)
		h := NewModel(nil, context.Background(), nil)

		s1Work := workingSession("s1", 4479)
		s1Rev := reviewSession("s1", 4479, "Review 1")

		h, _ = applyPoll(h, []*pb.Session{s1Work})
		h, _ = applyPoll(h, []*pb.Session{s1Rev})
		armedSeq := h.signOffBatchSeq

		updated, cmd := h.Update(SignOffBatchTickMsg{seq: armedSeq})
		h = updated.(Model)
		if cmd == nil {
			t.Fatal("expected notification cmd on tick")
		}
		cmd()
		if len(*got) != 1 {
			t.Fatalf("notification count = %d, want 1", len(*got))
		}
		if h.PendingAttentionSessionID != "" {
			t.Fatalf("PendingAttentionSessionID while focused = %q, want empty", h.PendingAttentionSessionID)
		}
	})
}

func TestSignOffBatchDirectMapFallbackOrder(t *testing.T) {
	got := captureNotifications(t)
	h := NewModel(nil, context.Background(), nil)
	h.PendingSignOffs = map[string]*pb.Session{
		"s-b": reviewSession("s-b", 4482, "Review B"),
		"s-a": reviewSession("s-a", 4479, "Review A"),
	}
	h.signOffBatchArmed = true
	h.signOffBatchSeq = 7

	updated, cmd := h.Update(SignOffBatchTickMsg{seq: 7})
	h = updated.(Model)
	if cmd == nil {
		t.Fatal("expected notification cmd")
	}
	cmd()

	if len(*got) != 1 {
		t.Fatalf("notification count = %d, want 1", len(*got))
	}
	want := "2 PRs wait for your sign-off: #4479, #4482"
	if (*got)[0].Body != want {
		t.Fatalf("body = %q, want %q", (*got)[0].Body, want)
	}
	if len(h.PendingSignOffs) != 0 {
		t.Fatalf("PendingSignOffs = %d, want 0", len(h.PendingSignOffs))
	}
}

func TestRetainSignOffBatch(t *testing.T) {
	t.Run("preserves pending batch and isolates storage across rebuild", func(t *testing.T) {
		got := captureNotifications(t)
		prev := NewModel(nil, context.Background(), nil)
		s1Work := workingSession("s1", 4479)
		s2Work := workingSession("s2", 4482)
		s1Rev := reviewSession("s1", 4479, "Review 1")
		s2Rev := reviewSession("s2", 4482, "Review 2")

		prev, _ = applyPoll(prev, []*pb.Session{s1Work, s2Work})
		prev, _ = applyPoll(prev, []*pb.Session{s1Rev, s2Work})
		armedSeq := prev.signOffBatchSeq

		rebuilt := NewModel(nil, context.Background(), nil)
		rebuilt.Sessions = append([]*pb.Session(nil), prev.Sessions...)
		rebuilt.ShownParks = prev.ShownParks
		rebuilt.ToldAttention = prev.ToldAttention
		rebuilt.RetainSignOffBatch(prev)

		// Mutating the prior model must not disturb the rebuilt model.
		prev.clearPendingSignOffs()
		if len(rebuilt.PendingSignOffs) != 1 || !rebuilt.signOffBatchArmed || rebuilt.signOffBatchSeq != armedSeq {
			t.Fatalf("rebuilt lost retained batch: pending=%d armed=%v seq=%d", len(rebuilt.PendingSignOffs), rebuilt.signOffBatchArmed, rebuilt.signOffBatchSeq)
		}

		rebuilt, cmd := applyPoll(rebuilt, []*pb.Session{s1Rev, s2Rev})
		if cmd != nil {
			t.Fatal("adding second sign-off to retained armed batch should not re-arm")
		}
		updated, cmd := rebuilt.Update(SignOffBatchTickMsg{seq: armedSeq})
		rebuilt = updated.(Model)
		if cmd == nil {
			t.Fatal("retained batch should fire on original armed tick")
		}
		cmd()
		if len(*got) != 1 || (*got)[0].Body != "2 PRs wait for your sign-off: #4479, #4482" {
			t.Fatalf("notifications = %#v, want #4479 and #4482", *got)
		}
	})

	t.Run("clears retained batch when rebuilt Home has notifications disabled", func(t *testing.T) {
		prev := NewModel(nil, context.Background(), nil)
		prev, _ = applyPoll(prev, []*pb.Session{workingSession("s1", 4479)})
		prev, _ = applyPoll(prev, []*pb.Session{reviewSession("s1", 4479, "Review 1")})
		armedSeq := prev.signOffBatchSeq

		disabled := false
		rebuilt := NewModel(nil, context.Background(), nil)
		rebuilt.SetSettings(config.Settings{NotificationsEnabled: &disabled})
		rebuilt.RetainSignOffBatch(prev)
		if len(rebuilt.PendingSignOffs) != 0 || rebuilt.signOffBatchArmed || rebuilt.signOffBatchSeq <= armedSeq {
			t.Fatalf("disabled rebuild should clear batch and advance seq: pending=%d armed=%v seq=%d (prev %d)", len(rebuilt.PendingSignOffs), rebuilt.signOffBatchArmed, rebuilt.signOffBatchSeq, armedSeq)
		}
	})
}

func reviewSessionWithIdentity(id string, pr int32, sentence, headSHA string, since time.Time) *pb.Session {
	s := reviewSession(id, pr, sentence)
	s.PrDisplayHeadSha = headSHA
	s.Attention.Since = timestamppb.New(since)
	return s
}

func TestSignOffBatchTransientFlickerBeforeDelivery(t *testing.T) {
	since := time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC)

	t.Run("sole queued sign-off re-queues after IN_PROGRESS flicker and suppresses flicker after delivery", func(t *testing.T) {
		got := captureNotifications(t)
		h := NewModel(nil, context.Background(), nil)

		s1Work := workingSession("s1", 4479)
		s1Rev := reviewSessionWithIdentity("s1", 4479, "Watch the evidence video", "head-4479", since)

		h, _ = applyPoll(h, []*pb.Session{s1Work})
		h, cmd := applyPoll(h, []*pb.Session{s1Rev})
		if cmd == nil || len(h.PendingSignOffs) != 1 {
			t.Fatalf("expected queued sign-off, cmd=%v pending=%d", cmd != nil, len(h.PendingSignOffs))
		}
		firstSeq := h.signOffBatchSeq

		// Another poll while still queued must not prematurely mark ToldAttention.
		h, _ = applyPoll(h, []*pb.Session{s1Rev})

		// Transient flicker to IN_PROGRESS (daemon restart or brief chat turn)
		// prunes the pending batch before delivery.
		h, _ = applyPoll(h, []*pb.Session{s1Work})
		if len(h.PendingSignOffs) != 0 || h.signOffBatchArmed {
			t.Fatalf("expected pruned batch after flicker, pending=%d armed=%v", len(h.PendingSignOffs), h.signOffBatchArmed)
		}

		// Returning to the exact same REVIEW identity must re-queue and arm a new tick.
		h, cmd = applyPoll(h, []*pb.Session{s1Rev})
		if cmd == nil || len(h.PendingSignOffs) != 1 || !h.signOffBatchArmed {
			t.Fatalf("returned REVIEW after pre-delivery flicker was dropped: cmd=%v pending=%d armed=%v", cmd != nil, len(h.PendingSignOffs), h.signOffBatchArmed)
		}
		secondSeq := h.signOffBatchSeq
		if secondSeq == firstSeq {
			t.Fatal("expected a fresh batch sequence after disarm and re-arm")
		}

		updated, fireCmd := h.Update(SignOffBatchTickMsg{seq: secondSeq})
		h = updated.(Model)
		if fireCmd == nil {
			t.Fatal("expected delivery cmd on batch tick")
		}
		fireCmd()
		if len(*got) != 1 || (*got)[0].Body != "#4479 needs you · Watch the evidence video" {
			t.Fatalf("notifications = %#v, want #4479", *got)
		}

		// Once delivered, a later IN_PROGRESS flicker back to the same REVIEW
		// identity must stay silent.
		h, _ = applyPoll(h, []*pb.Session{s1Work})
		h, cmd = applyPoll(h, []*pb.Session{s1Rev})
		if cmd != nil || len(h.PendingSignOffs) != 0 || h.signOffBatchArmed {
			t.Fatalf("post-delivery flicker re-queued already-told sign-off: cmd=%v pending=%d armed=%v", cmd != nil, len(h.PendingSignOffs), h.signOffBatchArmed)
		}
	})

	t.Run("flickering sign-off rejoins an active sibling batch", func(t *testing.T) {
		got := captureNotifications(t)
		h := NewModel(nil, context.Background(), nil)

		s1Work := workingSession("s1", 4479)
		s2Work := workingSession("s2", 4482)
		s1Rev := reviewSessionWithIdentity("s1", 4479, "Review 1", "head-4479", since)
		s2Rev := reviewSessionWithIdentity("s2", 4482, "Review 2", "head-4482", since.Add(time.Minute))

		h, _ = applyPoll(h, []*pb.Session{s1Work, s2Work})
		h, _ = applyPoll(h, []*pb.Session{s1Rev, s2Rev})
		armedSeq := h.signOffBatchSeq

		// s1 flickers out while s2 keeps the batch armed, then s1 returns.
		h, _ = applyPoll(h, []*pb.Session{s1Work, s2Rev})
		h, cmd := applyPoll(h, []*pb.Session{s1Rev, s2Rev})
		if cmd != nil {
			t.Fatal("rejoining an already-armed batch should not arm a duplicate tick")
		}

		updated, fireCmd := h.Update(SignOffBatchTickMsg{seq: armedSeq})
		h = updated.(Model)
		if fireCmd == nil {
			t.Fatal("expected batched delivery cmd")
		}
		fireCmd()
		if len(*got) != 1 || (*got)[0].Body != "2 PRs wait for your sign-off: #4482, #4479" {
			t.Fatalf("notifications = %#v, want batched #4482 and #4479", *got)
		}
	})

	t.Run("REVIEW already present at startup stays silent across IN_PROGRESS flicker", func(t *testing.T) {
		got := captureNotifications(t)
		h := NewModel(nil, context.Background(), nil)

		s1Work := workingSession("s1", 4479)
		s1Rev := reviewSessionWithIdentity("s1", 4479, "Already waiting", "head-4479", since)

		h, _ = applyPoll(h, []*pb.Session{s1Rev})
		h, _ = applyPoll(h, []*pb.Session{s1Work})
		h, cmd := applyPoll(h, []*pb.Session{s1Rev})
		if cmd != nil || len(h.PendingSignOffs) != 0 || len(*got) != 0 {
			t.Fatalf("startup REVIEW re-queued after flicker: cmd=%v pending=%d got=%#v", cmd != nil, len(h.PendingSignOffs), *got)
		}
	})
}
