package server

import (
	"context"

	"github.com/recurser/bossalib/contract/plugin/userturn"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
)

// sentText is what a send types into the chat: the message, under a line that
// names the sender when no person wrote it. Without that line the agent, and
// whoever reads the chat, would take it for the person's. A message only put in
// the composer stays as it is, since a person may still change and send it.
func (s *Server) sentText(ctx context.Context, req *pb.SendChatMessageRequest, targetChatID string) string {
	from := userturn.Sender{ChatID: req.GetRequesterAgentSessionId(), IsScript: req.GetIsScript()}
	if !req.GetSubmit() || from.ChatID == "" && !from.IsScript {
		return req.GetMessage()
	}
	if from.ChatID != "" && from.ChatID != targetChatID {
		// Unknown here when the sender runs on another computer.
		if chat, err := s.agentChats.GetByAgentSessionID(ctx, from.ChatID); err == nil && chat != nil {
			from.Name = chat.Title
		}
	}
	return userturn.SentBy(from, targetChatID, req.GetMessage())
}
