package session

import (
	"context"
	"fmt"

	"github.com/recurser/bossalib/machine"
	"github.com/recurser/bossalib/models"
	"github.com/recurser/bossd/internal/db"
)

// recordStarted moves a session whose agent runs to ImplementingPlan. The work
// on a pull request that was opened outside Bossanova was done elsewhere, so
// what is left there is what follows a plan.
func (l *Lifecycle) recordStarted(ctx context.Context, sm *machine.Machine, session *models.Session, agentSessionID string) error {
	if err := sm.FireCtx(ctx, machine.AgentStarted); err != nil {
		return fmt.Errorf("fire agent_started: %w", err)
	}
	state := int(machine.ImplementingPlan)
	if session.IsOpenedOutside && agentSessionID == "" {
		if err := sm.FireCtx(ctx, machine.PlanComplete); err != nil {
			return fmt.Errorf("fire plan_complete: %w", err)
		}
		state = int(machine.AwaitingChecks)
	}
	if _, err := l.sessions.Update(ctx, session.ID, db.UpdateSessionParams{State: &state}); err != nil {
		return fmt.Errorf("set the state of a started session: %w", err)
	}
	return nil
}

// stateAfterResurrect is AwaitingChecks for a session that never had an agent to
// start again.
func stateAfterResurrect(session *models.Session) int {
	if session.IsOpenedOutside && session.AgentSessionID == nil {
		return int(machine.AwaitingChecks)
	}
	return int(machine.ImplementingPlan)
}
