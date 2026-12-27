package session

import (
	"context"
	"time"

	"github.com/recurser/bossalib/models"
	"github.com/recurser/bossd/internal/agent"
	"github.com/recurser/bossd/internal/domain/agenttelemetry"
)

func (l *Lifecycle) tallyAgentRunUsage(ctx context.Context, sessionID, agentSessionID string, since time.Time) (agenttelemetry.Counts, error) {
	if err := ctx.Err(); err != nil {
		return agenttelemetry.Counts{}, err
	}
	if agentSessionID != "" && l.agents.Len() > 0 {
		agentName, workDir, usageSessionID := l.agentRunUsageTarget(ctx, sessionID, agentSessionID)
		if client := l.agents.Client(agentName); client != nil {
			if counts, ok := agent.TallyRunUsage(ctx, client, workDir, usageSessionID, since, time.Time{}); ok {
				return counts, nil
			}
		}
	}
	return l.tallyAgentRunLog(ctx, sessionID, agentSessionID, since)
}

func (l *Lifecycle) agentRunUsageTarget(ctx context.Context, sessionID, agentSessionID string) (agentName, workDir, usageSessionID string) {
	usageSessionID = agentSessionID
	var sess *models.Session
	if sessionID != "" && l.sessions != nil {
		if loaded, err := l.sessions.Get(ctx, sessionID); err == nil {
			sess = loaded
		}
	}
	if sess != nil {
		workDir = sess.WorktreePath
	}
	if l.agentChats != nil {
		if chat, err := l.agentChats.GetByAgentSessionID(ctx, agentSessionID); err == nil && chat != nil {
			if chat.ProviderSessionID != nil && *chat.ProviderSessionID != "" {
				usageSessionID = *chat.ProviderSessionID
			}
			if chat.AgentName != "" {
				return chat.AgentName, workDir, usageSessionID
			}
		}
	}
	if sess != nil {
		agentName = sess.AgentName
	}
	return agentName, workDir, usageSessionID
}
