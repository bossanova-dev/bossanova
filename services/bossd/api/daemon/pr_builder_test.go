package server

import (
	"context"
	"slices"
	"testing"
	"time"

	"connectrpc.com/connect"

	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/kit/vcs"
	"github.com/recurser/bossalib/models"
	"github.com/recurser/bossd/internal/domain"
	"github.com/recurser/bossd/internal/status"
)

// chatsBySession serves each session its own chats.
type chatsBySession struct{ switchChatStoreFake }

func (f *chatsBySession) ListBySession(_ context.Context, id string) ([]*domain.AgentChat, error) {
	return slices.DeleteFunc(slices.Clone(f.chats), func(c *domain.AgentChat) bool { return c.SessionID != id }), nil
}

// Merging in order took pull requests that another session's agent was still
// working on.
func TestAPullRequestIsReadyOnceItsChatFinished_Sessions_AC565402(t *testing.T) {
	w, srv, _ := newMergeOrderWorld(t)
	w.sessions["c"].IsOpenedOutside, w.sessions["c"].BuilderAgentSessionID = true, "searches"
	w.sessions["supervisor"] = &models.Session{ID: "supervisor", RepoID: "r", Title: "SO Supervisor"}
	srv.agentChats = &chatsBySession{switchChatStoreFake{chats: []*domain.AgentChat{{SessionID: "supervisor", AgentSessionID: "searches", Title: "searches"}}}}
	srv.chatStatus = status.NewTracker()
	look := func(st pb.ChatStatus, quiet time.Duration) (*pb.Session, []int32) {
		t.Helper()
		at := time.Now().Add(-quiet)
		srv.chatStatus.Update("searches", st, at)
		srv.chatStatus.SetLiveness("searches", false, at, false)
		got, err := srv.GetSession(t.Context(), connect.NewRequest(&pb.GetSessionRequest{Id: "c"}))
		if err != nil {
			t.Fatal(err)
		}
		order, err := srv.GetMergeOrder(t.Context(), connect.NewRequest(&pb.GetMergeOrderRequest{RepoId: "r"}))
		if err != nil {
			t.Fatal(err)
		}
		var numbers []int32
		for _, group := range order.Msg.GetOrder().GetGroups() {
			for _, item := range group.GetItems() {
				numbers = append(numbers, item.GetPrNumber())
			}
		}
		return got.Msg.GetSession(), numbers
	}

	for name, tc := range map[string]struct {
		status pb.ChatStatus
		quiet  time.Duration
	}{
		"works":          {pb.ChatStatus_CHAT_STATUS_WORKING, time.Hour},
		"asks something": {pb.ChatStatus_CHAT_STATUS_QUESTION, time.Hour},
		"just went idle": {pb.ChatStatus_CHAT_STATUS_IDLE, time.Minute},
	} {
		sess, order := look(tc.status, tc.quiet)
		if sess.GetAttention().GetKind() != pb.AttentionKind_ATTENTION_KIND_IN_PROGRESS || !sess.GetHasActiveChat() || sess.GetPrBuilder().GetFinishedAt() != nil {
			t.Errorf("%s: %v, active %v, builder %v; want in progress", name, sess.GetAttention(), sess.GetHasActiveChat(), sess.GetPrBuilder())
		}
		if slices.Contains(order, 3) {
			t.Errorf("%s: the merge order is %v; want it without #3", name, order)
		}
	}

	sess, order := look(pb.ChatStatus_CHAT_STATUS_IDLE, 12*time.Minute)
	builder := sess.GetPrBuilder()
	if a := sess.GetAttention(); a.GetKind() != pb.AttentionKind_ATTENTION_KIND_MERGE || a.GetSentence() != "2 checks passed" || !slices.Contains(order, 3) {
		t.Errorf("once finished: %v, merge order %v; want it ready to merge", a, order)
	}

	srv.displayTracker.Set("c", vcs.DisplayInfo{Status: vcs.DisplayStatusMerged})
	if sess, _ := look(pb.ChatStatus_CHAT_STATUS_WORKING, 0); sess.GetHasActiveChat() || sess.GetAttention().GetKind() != pb.AttentionKind_ATTENTION_KIND_DONE {
		t.Errorf("merged while the chat works on: %v, active %v; want it done", sess.GetAttention(), sess.GetHasActiveChat())
	}
	if builder.GetSessionTitle() != "SO Supervisor" || builder.GetChatTitle() != "searches" || time.Since(builder.GetFinishedAt().AsTime()).Round(time.Minute) != 12*time.Minute {
		t.Errorf("builder = %v", builder)
	}
}
