package main

import (
	"context"
	"slices"

	"github.com/recurser/bossalib/models"
	"github.com/recurser/bossd/internal/autoarchive"
	"github.com/recurser/bossd/internal/db"
	"github.com/recurser/bossd/internal/session"
	"github.com/rs/zerolog/log"
)

// newAutoArchiver builds the worker that applies the automatic archive rules.
func (w *daemonWiring) newAutoArchiver() *autoarchive.Worker {
	return autoarchive.New(autoarchive.Config{
		Sessions:     w.sessions,
		Repos:        w.repos,
		Chats:        w.agentChats,
		Records:      w.autoArchives,
		Panes:        w.tmuxClient,
		Statuses:     w.chatStatusTracker,
		Displays:     w.displayTracker,
		PullRequests: w.ghProvider,
		Archiver:     w.srv,
		Scheduled:    w.hasScheduledDelivery,
		Running:      w.agentRunner.IsRunningByAgent,
		IsZeroOutput: session.IsZeroOutputSession,
		Logger:       log.Logger.With().Str("component", "auto-archive").Logger(),
	})
}

// hasScheduledDelivery reports whether an enabled cron job or a callback still
// waiting to deliver targets one of the chats. Archiving disables both.
func (w *daemonWiring) hasScheduledDelivery(ctx context.Context, agentSessionIDs []string) (bool, error) {
	jobs, err := w.cronJobs.ListByEnabled(ctx)
	if err != nil {
		return false, err
	}
	for _, job := range jobs {
		if slices.Contains(agentSessionIDs, job.TargetChatID) {
			return true, nil
		}
	}
	for _, id := range agentSessionIDs {
		callbacks, err := w.githubCallbacks.List(ctx, db.ListGitHubCallbacksFilter{TargetChatID: &id})
		if err != nil {
			return false, err
		}
		for _, callback := range callbacks {
			switch callback.State {
			case models.GitHubCallbackStateActive, models.GitHubCallbackStateLeased, models.GitHubCallbackStateTriggered:
				return true, nil
			default:
				// Delivered, canceled and expired callbacks write nothing more.
			}
		}
	}
	return false, nil
}
