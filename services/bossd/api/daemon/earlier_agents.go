package server

import (
	"context"
	"slices"
	"strings"
	"time"

	"connectrpc.com/connect"

	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossd/internal/agent"
	"github.com/recurser/bossd/internal/domain"
)

// readTranscript is a transcript answer and where its last part was read.
type readTranscript struct {
	resp   *connect.Response[pb.GetChatTranscriptResponse]
	source transcriptSource
}

// transcriptOfAllAgents reads a chat's conversation. A chat that another agent
// took over has it in parts, one in each agent's own record: they are joined
// here, with a notice of each handover between them, so the chat reads as one.
func (s *Server) transcriptOfAllAgents(ctx context.Context, req *pb.GetChatTranscriptRequest, last *lastPluginRead) (readTranscript, error) {
	resp, source, err := s.readChatTranscript(ctx, connect.NewRequest(req), last)
	read := readTranscript{resp, source}
	if err != nil || s.chatHandovers == nil || source.chat == nil {
		return read, err
	}
	handovers, err := s.chatHandovers.List(ctx, source.chat.ID)
	if err != nil {
		s.logger.Warn().Err(err).Str("agent_session_id", req.GetAgentSessionId()).Msg("read a chat's earlier agents failed")
		return read, nil
	}
	// A handover the chat's own agent does not match never came about.
	if n := len(handovers); n > 0 && handovers[n-1].ToAgentName != accountAgentName(source.chat.AgentName) {
		handovers = handovers[:n-1]
	}
	if len(handovers) == 0 {
		return read, nil
	}
	limit := int(req.GetMaxMessages())
	messages := withoutBriefing(between(resp.Msg.GetMessages(), handovers[len(handovers)-1].CreatedAt, time.Time{}))
	for i, h := range slices.Backward(handovers) {
		if limit > 0 && len(messages) >= limit {
			break
		}
		var since time.Time
		if i > 0 {
			since = handovers[i-1].CreatedAt
		}
		earlier := between(s.earlierAgentMessages(ctx, req, source, h, last), since, h.CreatedAt)
		if i > 0 {
			earlier = withoutBriefing(earlier)
		}
		messages = slices.Concat(earlier, []*pb.ChatMessage{handoverMessage(h, req.GetShouldIncludeActivity())}, messages)
	}
	if limit > 0 {
		messages = messages[max(0, len(messages)-limit):]
	}
	resp.Msg.Messages, resp.Msg.Exists, resp.Msg.Reason = messages, true, ""
	return read, nil
}

// earlierAgentMessages reads what the agent h took the chat from recorded. It
// cannot change any more, so one waiting read asks for it once.
func (s *Server) earlierAgentMessages(ctx context.Context, req *pb.GetChatTranscriptRequest, source transcriptSource, h domain.ChatHandover, last *lastPluginRead) []*pb.ChatMessage {
	if messages, isRead := last.earlier[h.ID]; isRead {
		return messages
	}
	client, isLoaded := s.agentClients.Lookup(h.FromAgentName)
	if !isLoaded {
		return nil
	}
	messages := s.recordedMessages(ctx, client, &pb.ReadTranscriptRequest{
		WorkDir: source.workDir, AgentSessionId: req.GetAgentSessionId(),
		MaxMessages: req.GetMaxMessages(), ShouldIncludeActivity: req.GetShouldIncludeActivity(),
	}, h)
	if last.earlier == nil {
		last.earlier = map[int64][]*pb.ChatMessage{}
	}
	last.earlier[h.ID] = messages
	return messages
}

func (s *Server) recordedMessages(ctx context.Context, client agent.RunnerClient, req *pb.ReadTranscriptRequest, h domain.ChatHandover) []*pb.ChatMessage {
	if h.FromProviderSessionID != nil && *h.FromProviderSessionID != "" {
		req.AgentSessionId = *h.FromProviderSessionID
	}
	// An agent that came back later goes on in the same record, so the newest
	// messages may not be this part's.
	req.MaxMessages = 0
	resp, err := client.ReadTranscript(ctx, req)
	if err != nil {
		s.logger.Warn().Err(err).Str("agent", h.FromAgentName).Msg("read an earlier agent's part of a chat failed")
		return nil
	}
	return resp.GetMessages()
}

// between keeps the messages from since up to until; a zero bound is open. A
// message without a time of its own goes with the one before it.
func between(messages []*pb.ChatMessage, since, until time.Time) []*pb.ChatMessage {
	// Agents may record whole seconds.
	since = since.Truncate(time.Second)
	var kept []*pb.ChatMessage
	var at time.Time
	for _, m := range messages {
		if own, err := time.Parse(time.RFC3339, m.GetTimestamp()); err == nil {
			at = own
		}
		if !at.IsZero() && (at.Before(since) || !until.IsZero() && at.After(until)) {
			continue
		}
		kept = append(kept, m)
	}
	return kept
}

// withoutBriefing takes out what the agent was told when it took over; the
// notice of the handover says it in short.
func withoutBriefing(messages []*pb.ChatMessage) []*pb.ChatMessage {
	i := slices.IndexFunc(messages, func(m *pb.ChatMessage) bool {
		return m.GetRole() == "user" && isBriefing(m.GetText())
	})
	if i < 0 {
		return messages
	}
	return slices.Concat(messages[:i], messages[i+1:])
}

// isBriefing finds the briefing's first line anywhere: Claude Code records it in
// a pasted_content tag, and an agent without a system prompt gets its standing
// instructions in front of it.
func isBriefing(text string) bool {
	return strings.Contains("\n"+strings.TrimSpace(text), "\n"+handoverOpening)
}

func handoverMessage(h domain.ChatHandover, hasActivity bool) *pb.ChatMessage {
	text := agentTitle(h.ToAgentName) + " took over from " + agentTitle(h.FromAgentName)
	m := &pb.ChatMessage{Role: "system", Kind: "text", Text: text, Timestamp: h.CreatedAt.UTC().Format(time.RFC3339)}
	if !hasActivity {
		return m
	}
	card := &pb.ChatHandover{FromAgentName: h.FromAgentName, ToAgentName: h.ToAgentName, IsAutomatic: h.IsAutomatic}
	for _, f := range h.Facts {
		card.Facts = append(card.Facts, &pb.ChatHandoverFact{Name: f.Name, Text: f.Text})
	}
	m.Kind, m.Event = "event", &pb.ChatEvent{Source: "bossanova", Text: text, Handover: card}
	return m
}
