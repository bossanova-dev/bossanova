package server

import (
	"context"
	"testing"
	"testing/synctest"

	"connectrpc.com/connect"

	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/models"
	"github.com/recurser/bossd/internal/domain"
)

func TestAnswerChat_AnswersLikeTheUpstreamCommand(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		planner := &fakePlanner{plans: []*pb.PlanQuestionAnswerResponse{pendingPlan(answerKeyTwo...), answeredPlan()}}
		pane := &fakeChatPane{live: true, pane: "the menu"}
		s := newAnswerTestServer(t, planner, pane)

		res, err := s.AnswerChat(t.Context(), connect.NewRequest(&pb.AnswerChatRequest{
			AgentSessionId: "agent-1", QuestionId: "toolu_1",
			Answer: &pb.AnswerChatRequest_OptionIndex{OptionIndex: 1},
		}))
		if err != nil {
			t.Fatalf("AnswerChat: %v", err)
		}
		if !res.Msg.GetIsAnswered() {
			t.Fatal("is_answered = false, want true")
		}
		if len(pane.sent) != 1 || pane.sent[0][0] != (domain.PaneInput{Key: "2"}) {
			t.Fatalf("sent %v, want the planned key 2", pane.sent)
		}
	})
}

func TestAnswerChat_RefusesARequestWithNoAnswer(t *testing.T) {
	s := newAnswerTestServer(t, &fakePlanner{}, &fakeChatPane{live: true})
	_, err := s.AnswerChat(t.Context(), connect.NewRequest(&pb.AnswerChatRequest{AgentSessionId: "agent-1", QuestionId: "q"}))
	if connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Fatalf("err = %v, want InvalidArgument", err)
	}
}

func TestStopChatAgent_StopsTheNamedChat(t *testing.T) {
	var stopped []string
	s := &Server{
		agentChats: &chatStoreFake{chat: &domain.AgentChat{ID: "c2", AgentSessionID: "agent-2", SessionID: "s1"}},
		sessions:   &sessionStoreFake{sess: &models.Session{ID: "s1", RepoID: "r1"}},
		wakeHook: wakeHook{stopChat: func(_ context.Context, sessionID, agentSessionID string) error {
			stopped = append(stopped, sessionID+"/"+agentSessionID)
			return nil
		}},
	}
	if _, err := s.StopChatAgent(t.Context(), connect.NewRequest(&pb.StopChatAgentRequest{SessionId: "s1", AgentSessionId: "agent-2"})); err != nil {
		t.Fatalf("StopChatAgent: %v", err)
	}
	if len(stopped) != 1 || stopped[0] != "s1/agent-2" {
		t.Fatalf("stopped %v, want s1/agent-2 once", stopped)
	}
	if _, err := s.StopChatAgent(t.Context(), connect.NewRequest(&pb.StopChatAgentRequest{SessionId: "s1"})); connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Fatalf("missing chat id: err = %v, want InvalidArgument", err)
	}
}
