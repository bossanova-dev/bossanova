package plugin

import (
	"context"
	"time"

	bossalog "github.com/recurser/bossalib/kit/log"
	"github.com/recurser/bossd/internal/agent"
	"github.com/recurser/bossd/internal/domain/agenttelemetry"
)

func (s *HostServiceServer) tallyChatRunUsage(ctx context.Context, agentSessionID, telemetrySessionID string, since time.Time) (agenttelemetry.Counts, error) {
	if err := ctx.Err(); err != nil {
		return agenttelemetry.Counts{}, err
	}
	worktreePath := s.chatRunWorktreePath(ctx, agentSessionID)
	agentName, usageSessionID := s.chatRunAgentAndSessionID(ctx, agentSessionID, telemetrySessionID)
	if agentName != "" {
		if client := s.agentClients.Client(agentName); client != nil {
			if counts, ok := agent.TallyRunUsage(ctx, client, worktreePath, usageSessionID, since, time.Time{}); ok {
				return counts, nil
			}
		}
	}
	return tallyAgentLog(ctx, bossalog.AgentLogFile(s.agentLogsDir, agentSessionID), worktreePath, telemetrySessionID, since)
}

func (s *HostServiceServer) chatRunAgentAndSessionID(ctx context.Context, agentSessionID, fallbackSessionID string) (string, string) {
	usageSessionID := fallbackSessionID
	if s.agentChats != nil && agentSessionID != "" {
		if chat, err := s.agentChats.GetByAgentSessionID(ctx, agentSessionID); err == nil && chat != nil {
			if chat.ProviderSessionID != nil && *chat.ProviderSessionID != "" {
				usageSessionID = *chat.ProviderSessionID
			}
			if chat.AgentName != "" {
				return chat.AgentName, usageSessionID
			}
		}
	}
	s.runMu.Lock()
	agentName := s.agentSessionByID[agentSessionID]
	sessionID := s.runSessionByID[agentSessionID]
	s.runMu.Unlock()
	if agentName != "" {
		return agentName, usageSessionID
	}
	if s.sessionStore != nil && sessionID != "" {
		if sess, err := s.sessionStore.Get(ctx, sessionID); err == nil && sess != nil && sess.AgentName != "" {
			return sess.AgentName, usageSessionID
		}
	}
	return "", usageSessionID
}
