package main

import (
	"context"
	"time"

	"google.golang.org/grpc/codes"
	grpcstatus "google.golang.org/grpc/status"

	bossanovav1 "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/sessionreason"
)

const repairStartBlockReprobeAfter = 15 * time.Minute

func (m *repairMonitor) releaseStartBlock(ctx context.Context, sessionID string, info sessionInfo, displayStatus bossanovav1.DisplayStatus) bool {
	leg := ""
	base := ""
	if info.StartBlock.HeadMoved(info.HeadSHA) {
		leg = "head-moved"
	} else {
		if info.StartBlock.BaseSHA != "" {
			base, _ = m.currentBaseSHA(ctx, info, displayStatus)
		}
		if info.StartBlock.BaseMoved(base) {
			leg = "base-moved"
		} else if !info.LastRepairBlockedAt.IsZero() && time.Since(info.LastRepairBlockedAt) >= repairStartBlockReprobeAfter {
			leg = "contention-reprobe"
		}
	}
	if leg == "" {
		return false
	}
	if _, err := m.host.FireSessionEvent(ctx, &bossanovav1.FireSessionEventRequest{SessionId: sessionID, Event: bossanovav1.SessionEvent_SESSION_EVENT_UNBLOCK}); err != nil {
		m.mu.Lock()
		m.cooldowns[sessionID] = time.Now()
		m.mu.Unlock()
		m.logger.Warn().Err(err).Str("session_id", sessionID).Str("leg", leg).Msg("could not release repair start block")
		return false
	}
	m.clearRefusals(sessionID)
	if leg == "contention-reprobe" {
		m.mu.Lock()
		m.refusals[sessionID] = refusalStreak{headSHA: info.HeadSHA, first: info.LastRepairBlockedAt, count: maxRepairLoopAttempts, escalated: true}
		m.mu.Unlock()
	}
	m.logger.Info().Str("session_id", sessionID).Str("leg", leg).Str("head", info.HeadSHA).Str("base", base).Msg("released repair start block")
	return true
}

func (m *repairMonitor) evaluateRepairSession(ctx context.Context, sessionID string, displayStatus bossanovav1.DisplayStatus) sessionInfo {
	info := m.lookupSession(ctx, sessionID, displayStatus)
	if info.StartBlock != nil && m.releaseStartBlock(ctx, sessionID, info, displayStatus) {
		info = m.lookupSession(ctx, sessionID, displayStatus)
	} else if info.Repairable {
		m.clearReleasedStartBlock(sessionID)
	}
	if !info.Repairable && info.StartBlock == nil {
		m.clearRefusals(sessionID)
	}
	return info
}

func (m *repairMonitor) clearReleasedStartBlock(sessionID string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.refusals[sessionID].blocked {
		delete(m.refusals, sessionID)
	}
}

// blockIfAlwaysRefused blocks the session once its start refusals persist. An
// Aborted start found the chat taking a message or moving to a new chat: it is
// in use, so however often that happens it blocks nothing.
func (m *repairMonitor) blockIfAlwaysRefused(ctx context.Context, refusal error, sessionID, headSHA, baseSHA string) {
	if grpcstatus.Code(refusal) == codes.Aborted {
		return
	}
	if streak, escalate := m.noteRefusal(sessionID, headSHA, time.Now()); escalate {
		m.blockSession(ctx, sessionID, sessionreason.RepairCouldNotStart(streak.count, time.Since(streak.first), headSHA, baseSHA, grpcstatus.Convert(refusal).Message()))
	}
}

func isStartRefusal(err error) bool {
	code := grpcstatus.Code(err)
	return code == codes.FailedPrecondition || code == codes.Aborted
}

func (m *repairMonitor) markRefusalBlocked(sessionID string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	streak := m.refusals[sessionID]
	streak.blocked = true
	m.refusals[sessionID] = streak
}
