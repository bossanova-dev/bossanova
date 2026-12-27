package server

import (
	"context"

	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossd/internal/domain"
)

// questionKind is ChatQuestion.kind for a question the agent asked through
// its question tool, as against a tool-permission prompt.
const questionKind = "question"

// dismissQuestionMenu closes the question menu a Claude chat waits on, so a
// message sent meanwhile reaches the agent instead of being refused by the
// delivery gate (BOS-600). Escape declines the question: Claude records it as
// declined and returns to its composer, where the message is then typed as
// the operator's next prompt. A permission prompt is left alone, since Escape
// would deny the tool call. Best effort: a chat that shows no question menu,
// an agent that cannot read one, or a menu that will not close leaves the
// pane as it is, and the delivery gate decides as before.
func (s *Server) dismissQuestionMenu(ctx context.Context, chat *domain.AgentChat, tmuxName string) {
	if !isClaudeChat(chat.AgentName) {
		return
	}
	reader, ok := s.agentClients.Client(accountAgentName(chat.AgentName)).(questionMenuReader)
	pane, isPane := s.chatTmux.(ChatPane)
	if !ok || !isPane || !showsQuestionMenu(ctx, reader, pane, tmuxName) {
		return
	}
	if err := pane.SendPaneInputs(ctx, tmuxName, []domain.PaneInput{{Key: "Escape"}}); err != nil {
		s.logger.Warn().Err(err).Str("chat_id", chat.ID).Msg("dismiss question menu before a message")
		return
	}
	closed := awaitQuestionMenuClosed(ctx, reader, pane, tmuxName)
	s.logger.Info().
		Str("chat_id", chat.ID).
		Str("agent_session_id", chat.AgentSessionID).
		Bool("is_closed", closed).
		Msg("question menu dismissed for a message")
}

// showsQuestionMenu reports whether the chat's pane shows a question menu the
// agent's plugin can read.
func showsQuestionMenu(ctx context.Context, reader questionMenuReader, pane ChatPane, tmuxName string) bool {
	shown, err := pane.CapturePane(ctx, tmuxName)
	if err != nil {
		return false
	}
	read, err := reader.ReadQuestionMenu(ctx, &pb.ReadQuestionMenuRequest{PaneContent: []byte(shown)})
	return err == nil && read.GetQuestion().GetKind() == questionKind
}

// awaitQuestionMenuClosed reports whether the question menu left the pane
// within answerConfirmWait.
func awaitQuestionMenuClosed(ctx context.Context, reader questionMenuReader, pane ChatPane, tmuxName string) bool {
	return pollPane(ctx, func() bool { return !showsQuestionMenu(ctx, reader, pane, tmuxName) })
}
