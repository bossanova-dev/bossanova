package server

import (
	"context"
	"time"
)

// A message a person sent keeps its session from being archived automatically
// for a month (BOS-3063), so the doors that carry messages record who spoke.
// Terminal typing does not pass through them: the archive worker reads it from
// tmux's own input clock.

type automatedSendKey struct{}

// WithAutomatedSend marks a send the daemon makes for itself, such as a
// callback or a broadcast delivery, so it does not count as a person's reply.
func WithAutomatedSend(ctx context.Context) context.Context {
	return context.WithValue(ctx, automatedSendKey{}, true)
}

// recordPersonReply notes that a person spoke to the session, unless the send
// was the daemon's own or names the agent chat that made it. A failure only
// costs the record, never the send.
func (s *Server) recordPersonReply(ctx context.Context, sessionID, requesterAgentSessionID string) {
	if s.autoArchiveRecords == nil || requesterAgentSessionID != "" {
		return
	}
	if automated, _ := ctx.Value(automatedSendKey{}).(bool); automated {
		return
	}
	if err := s.autoArchiveRecords.RecordPersonReply(context.WithoutCancel(ctx), sessionID, time.Now()); err != nil {
		s.logger.Warn().Err(err).Str("session", sessionID).Msg("record person reply")
	}
}
