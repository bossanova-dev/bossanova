package status

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"time"

	"github.com/recurser/bossalib/contract/plugin/claudetranscript"
	"github.com/recurser/bossd/internal/agent"
	"github.com/recurser/bossd/internal/domain"
	"github.com/recurser/bossd/internal/domain/agenttelemetry"
)

func (p *TmuxStatusPoller) recordAgentRunStopped(ctx context.Context, chat *domain.AgentChat, reason string, stoppedAt time.Time) {
	if p.agentRuns == nil || chat == nil || chat.AgentSessionID == "" {
		return
	}
	run, ok := p.openAgentRunAt(ctx, chat.SessionID, chat.AgentSessionID, stoppedAt)
	if !ok {
		return
	}
	if err := p.agentRuns.MarkStopped(ctx, run.ID, reason, stoppedAt); err != nil {
		if !errors.Is(err, domain.ErrNotFound) {
			p.logger.Warn().Err(err).Str("agent_session", chat.AgentSessionID).Str("agent_run", run.ID).Str("reason", reason).Msg("pollOnce: failed to record agent run stop")
		}
		return
	}
	p.recordAgentRunTelemetry(ctx, chat, run)
}

func (p *TmuxStatusPoller) clearObservedTmuxSessionName(ctx context.Context, agentSessionID, tmuxSessionName string) {
	if agentSessionID == "" || tmuxSessionName == "" {
		return
	}
	clearer, ok := p.chats.(tmuxSessionNameConditionalClearer)
	if !ok {
		return
	}
	if err := clearer.SetTmuxSessionNameClearedIf(ctx, agentSessionID, tmuxSessionName); err != nil && !errors.Is(err, domain.ErrNotFound) {
		p.logger.Warn().Err(err).Str("agent_session", agentSessionID).Str("tmux_session", tmuxSessionName).Msg("pollOnce: failed to clear stopped tmux session name")
	}
}

func (p *TmuxStatusPoller) recordAgentRunTelemetry(ctx context.Context, chat *domain.AgentChat, run domain.AgentRun) {
	if p.agentRuns == nil || p.sessions == nil || chat == nil || chat.AgentSessionID == "" || chat.SessionID == "" {
		return
	}
	if run.ID == "" {
		return
	}
	sess, err := p.sessions.Get(ctx, chat.SessionID)
	if err != nil || sess == nil || sess.WorktreePath == "" {
		return
	}
	counts, err := tallyInteractiveAgentRun(ctx, p.agentClients.Client(chat.AgentName), sess.WorktreePath, chat, run.StartedAt)
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			p.logger.Warn().Err(err).Str("agent_session", chat.AgentSessionID).Msg("pollOnce: failed to tally interactive agent run telemetry")
		}
		return
	}
	if err := p.agentRuns.RecordTelemetry(ctx, run.ID, domain.AgentRunTelemetryFromCounts(counts)); err != nil && !errors.Is(err, domain.ErrNotFound) {
		p.logger.Warn().Err(err).Str("agent_session", chat.AgentSessionID).Str("agent_run", run.ID).Msg("pollOnce: failed to record interactive agent run telemetry")
	}
}

func (p *TmuxStatusPoller) openAgentRunAt(ctx context.Context, sessionID, agentSessionID string, observedAt time.Time) (domain.AgentRun, bool) {
	if p.agentRuns == nil || sessionID == "" || agentSessionID == "" {
		return domain.AgentRun{}, false
	}
	runs, err := p.agentRuns.List(ctx, domain.AgentRunFilter{
		SessionID:         sessionID,
		IncludeOpen:       true,
		IncludeAllReasons: true,
		IncludeBackfilled: true,
	})
	if err != nil {
		p.logger.Warn().Err(err).Str("session", sessionID).Str("agent_session", agentSessionID).Msg("pollOnce: failed to lookup agent run start")
		return domain.AgentRun{}, false
	}
	var selected domain.AgentRun
	for _, run := range runs {
		if run.AgentSessionID != agentSessionID || run.StoppedAt != nil {
			continue
		}
		if !observedAt.IsZero() && run.StartedAt.After(observedAt) {
			continue
		}
		if selected.ID == "" || run.StartedAt.After(selected.StartedAt) {
			selected = run
		}
	}
	return selected, selected.ID != ""
}

func tallyInteractiveAgentRun(ctx context.Context, client agent.RunnerClient, worktreePath string, chat *domain.AgentChat, since time.Time) (agenttelemetry.Counts, error) {
	if chat == nil || chat.AgentSessionID == "" {
		return agenttelemetry.Counts{}, os.ErrNotExist
	}
	switch chat.AgentName {
	case "claude":
		transcript, err := claudetranscript.Path(worktreePath, chatResumeSessionID(chat))
		if err != nil {
			return agenttelemetry.Counts{}, err
		}
		return agenttelemetry.TallyClaudePathWithChildrenSince(transcript, filepath.Dir(transcript), chatResumeSessionID(chat), since)
	case "codex":
		transcripts, err := agenttelemetry.CodexTranscriptPaths(chatResumeSessionID(chat))
		if err != nil {
			return agenttelemetry.Counts{}, err
		}
		return agenttelemetry.TallyCodexPathsSince(transcripts, since)
	default:
		if counts, ok := agent.TallyRunUsage(ctx, client, worktreePath, chatResumeSessionID(chat), since, time.Time{}); ok {
			return counts, nil
		}
		return agenttelemetry.Counts{}, os.ErrNotExist
	}
}
