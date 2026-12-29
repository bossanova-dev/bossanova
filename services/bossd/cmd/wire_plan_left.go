package main

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/rs/zerolog/log"

	"github.com/recurser/bossalib/kit/config"
	"github.com/recurser/bossalib/kit/gatecmd"
	"github.com/recurser/bossalib/models"
	server "github.com/recurser/bossd/api/daemon"
	"github.com/recurser/bossd/internal/adapter/plannedtickets"
	cronpkg "github.com/recurser/bossd/internal/cron"
	"github.com/recurser/bossd/internal/domain"
	"github.com/recurser/bossd/internal/planleft"
	"github.com/recurser/bossd/internal/taskorchestrator"
)

// justStarted is how long a new session counts as working before its agent
// reports anything.
const justStarted = 5 * time.Minute

// wirePlanLeft offers planned tickets for what is left of a weekly limit.
func (w *daemonWiring) wirePlanLeft() {
	w.planLeft = planleft.New(planleft.Config{
		Accounts:  w.accounts,
		ReadLimit: w.srv.ReadAgentAccountLimit,
		Repos:     w.repos,
		Tickets: &plannedtickets.Reader{Options: func(repo *models.Repo, command string) gatecmd.Options {
			job := &domain.CronJob{Name: "Planned tickets", GateCommand: command}
			return cronpkg.GateOptions(repo, job, w.proofEnv, false, nil, w.ghUsageShim)
		}},
		Store: w.planLeftStore,
		Settings: func() config.PlanLeft {
			settings, err := config.Load()
			if err != nil {
				log.Warn().Err(err).Msg("read the settings for what is left of a plan failed")
				return config.PlanLeft{Offer: new(false)}
			}
			return settings.PlanLeft
		},
		WaitingPRs: w.srv.CountWaitingPRs,
		Session:    w.planLeftSession,
		Start:      w.startPlannedTicket,
		Pause:      w.srv.PauseSessionUntil,
		Changed:    w.srv.PublishAgentAccountsChanged,
		Logger:     log.Logger.With().Str("component", "plan-left").Logger(),
	})
	w.srv.SetPlanLeft(w.planLeft)
}

func (w *daemonWiring) planLeftSession(ctx context.Context, sessionID string) (planleft.Session, error) {
	sess, err := w.sessions.Get(ctx, sessionID)
	if errors.Is(err, domain.ErrNotFound) {
		return planleft.Session{IsGone: true}, nil
	}
	if err != nil {
		return planleft.Session{}, err
	}
	return planleft.Session{
		IsWorking: sess.ArchivedAt == nil && (time.Since(sess.CreatedAt) < justStarted || w.srv.IsSessionBusy(ctx, sessionID)),
		HasPR:     sess.PRNumber != nil,
		IsGone:    sess.ArchivedAt != nil,
	}, nil
}

// startPlannedTicket builds a ticket the way an epic builds its own, on the
// account whose limit it is for.
func (w *daemonWiring) startPlannedTicket(ctx context.Context, account *domain.AgentAccount, ticket domain.PlanLeftTicket) (string, error) {
	repo, err := w.repos.Get(ctx, ticket.RepoID)
	if err != nil {
		return "", err
	}
	opts := taskorchestrator.CreateSessionOpts{
		RepoID: repo.ID, Title: strings.TrimSpace(fmt.Sprintf("[%s] %s", ticket.ID, ticket.Title)),
		Plan: "/boss-build " + ticket.ID, BaseBranch: repo.DefaultBaseBranch, AgentName: string(account.Provider),
		AccountID: account.ID, Detach: true, DeferPR: true, TrackerID: &ticket.ID,
	}
	if ticket.URL != "" {
		opts.TrackerURL = &ticket.URL
	}
	sess, err := w.sessionCreator.CreateSession(ctx, opts)
	if err != nil {
		return "", err
	}
	return sess.ID, nil
}

var _ server.PlanLeft = (*planleft.Keeper)(nil)
