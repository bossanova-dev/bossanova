package server

import (
	"testing"
	"time"

	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/models"
	"github.com/recurser/bossd/internal/domain"
	"github.com/recurser/bossd/internal/status"
)

// The web Sessions board files a session under Working only when ListSessions
// reports an active chat, and hides it as idle otherwise.
func TestListSessions_HasActiveChatFollowsLiveChatStatus(t *testing.T) {
	cases := []struct {
		status pb.ChatStatus
		want   bool
	}{
		{pb.ChatStatus_CHAT_STATUS_WORKING, true},
		{pb.ChatStatus_CHAT_STATUS_WAITING, true},
		{pb.ChatStatus_CHAT_STATUS_LIMITED, true},
		{pb.ChatStatus_CHAT_STATUS_IDLE, false},
		{pb.ChatStatus_CHAT_STATUS_STOPPED, false},
	}
	for _, tc := range cases {
		t.Run(tc.status.String(), func(t *testing.T) {
			agentSessionID := "agent-1"
			sess, chats := implementingSessionWithChat(agentSessionID)
			tracker := status.NewTracker()
			tracker.Update(agentSessionID, tc.status, time.Now())

			got := listOneSession(t, sess, chats, tracker)

			if got.GetHasActiveChat() != tc.want {
				t.Errorf("has_active_chat = %v, want %v for a %s chat", got.GetHasActiveChat(), tc.want, tc.status)
			}
		})
	}
}

func TestListSessions_HasActiveChatFalseWithoutChats(t *testing.T) {
	sess, _ := implementingSessionWithChat("agent-1")

	got := listOneSession(t, sess, nil, status.NewTracker())

	if got.GetHasActiveChat() {
		t.Error("has_active_chat = true, want false for a session with no chats")
	}
}

// A chat held at a question is still running; ListSessions reaches it only
// through the transcript read that fills the session's attention.
func TestChatIsActive_QuestionChatIsActive(t *testing.T) {
	if !chatIsActive(pb.ChatStatus_CHAT_STATUS_QUESTION) {
		t.Error("chatIsActive(QUESTION) = false, want true")
	}
	if chatIsActive(pb.ChatStatus_CHAT_STATUS_UNSPECIFIED) {
		t.Error("chatIsActive(UNSPECIFIED) = true, want false")
	}
}

// The reverse stream feeds every other device, so it must file a session as the
// local list does, and one limited chat must not hide the ones at work.
func TestStreamedSession_WorkingChatOutranksLimitedOne_Sessions_AC551203(t *testing.T) {
	sess, chats := implementingSessionWithChat("agent-limited")
	chats[sess.ID] = append(chats[sess.ID], &domain.AgentChat{ID: "chat-2", SessionID: sess.ID, AgentSessionID: "agent-busy"})
	tracker := status.NewTracker()
	tracker.Update("agent-limited", pb.ChatStatus_CHAT_STATUS_LIMITED, time.Now())
	tracker.Update("agent-busy", pb.ChatStatus_CHAT_STATUS_WORKING, time.Now())
	s := newListSessionsDisplayStatusTestServer([]*models.Session{sess}, chats, nil, tracker)
	s.sessions = &sessionStoreFake{sess: sess}

	streamed := &pb.Session{Id: sess.ID}
	s.HydrateAttentionForStream(t.Context(), streamed)

	for name, got := range map[string]*pb.Session{"stream": streamed, "list": listOneSession(t, sess, chats, tracker)} {
		if !got.GetHasActiveChat() || got.GetAttention().GetProgressLabel() != "working" {
			t.Errorf("%s: has_active_chat = %v, progress = %q; want true and working", name, got.GetHasActiveChat(), got.GetAttention().GetProgressLabel())
		}
	}
}
