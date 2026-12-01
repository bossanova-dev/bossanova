package server

import (
	"context"
	"errors"

	"connectrpc.com/connect"

	pb "github.com/recurser/bossalib/gen/bossanova/v1"
)

// AnswerChat answers a chat's question for a client on this machine, such as
// the Mac app signed out. It runs the same checks and keys as the
// AnswerChatQuestionCommand bosso sends.
func (s *Server) AnswerChat(ctx context.Context, req *connect.Request[pb.AnswerChatRequest]) (*connect.Response[pb.AnswerChatResponse], error) {
	cmd := &pb.AnswerChatQuestionCommand{AgentSessionId: req.Msg.GetAgentSessionId(), QuestionId: req.Msg.GetQuestionId()}
	switch a := req.Msg.GetAnswer().(type) {
	case *pb.AnswerChatRequest_OptionIndex:
		cmd.Answer = &pb.AnswerChatQuestionCommand_OptionIndex{OptionIndex: a.OptionIndex}
	case *pb.AnswerChatRequest_Text:
		cmd.Answer = &pb.AnswerChatQuestionCommand_Text{Text: a.Text}
	case *pb.AnswerChatRequest_Choices:
		cmd.Answer = &pb.AnswerChatQuestionCommand_Choices{Choices: a.Choices}
	default:
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("an answer is required"))
	}
	out, err := s.AnswerChatQuestion(ctx, cmd)
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&pb.AnswerChatResponse{IsAnswered: out.GetIsAnswered()}), nil
}

// StopChatAgent stops one chat's agent for a client on this machine, as the
// StopChatCommand bosso sends does.
func (s *Server) StopChatAgent(ctx context.Context, req *connect.Request[pb.StopChatAgentRequest]) (*connect.Response[pb.StopChatAgentResponse], error) {
	err := s.StopChat(ctx, &pb.StopChatCommand{SessionId: req.Msg.GetSessionId(), AgentSessionId: req.Msg.GetAgentSessionId()})
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&pb.StopChatAgentResponse{}), nil
}
