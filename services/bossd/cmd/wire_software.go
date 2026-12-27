package main

import (
	"context"

	"github.com/rs/zerolog/log"

	"github.com/recurser/bossalib/kit/config"
	"github.com/recurser/bossalib/machine"
	"github.com/recurser/bossd/internal/software"
)

// newSoftwareManager lets a person update and restart this daemon from any of
// their apps.
func (w *daemonWiring) newSoftwareManager() *software.Manager {
	boss := software.Boss{Path: func() string { return config.ResolveTrustedExecutable("boss") }, LogDir: w.appDataDir}
	return software.NewManager(boss, w.interruptedRuns, log.Logger)
}

// interruptedRuns counts the runs with no terminal of their own, which end with
// this daemon. Chats in tmux carry on through a restart.
func (w *daemonWiring) interruptedRuns(ctx context.Context) (int, error) {
	sessions, err := w.rawSessions.ListByState(ctx, int(machine.ImplementingPlan))
	if err != nil {
		return 0, err
	}
	count := 0
	for _, s := range sessions {
		if s.ArchivedAt == nil && s.AgentSessionID != nil && s.TmuxSessionName == nil && w.agentRunner.IsRunning(*s.AgentSessionID) {
			count++
		}
	}
	return count, nil
}
