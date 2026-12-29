package main

import (
	"context"
	"errors"

	"github.com/rs/zerolog/log"

	"github.com/recurser/bossalib/kit/gatecmd"
	"github.com/recurser/bossalib/machine"
	"github.com/recurser/bossalib/models"
	server "github.com/recurser/bossd/api/daemon"
	"github.com/recurser/bossd/internal/adapter/mergerules"
	cronpkg "github.com/recurser/bossd/internal/cron"
	"github.com/recurser/bossd/internal/domain"
	"github.com/recurser/bossd/internal/mergerule"
	"github.com/recurser/bossd/internal/taskorchestrator"
)

// wireMergeRules reads what may merge without a person, and suggests more.
func (w *daemonWiring) wireMergeRules() {
	w.mergeRules = mergerule.New(mergerule.Config{
		Repos: w.repos,
		Rules: &mergerules.Reader{Options: func(repo *models.Repo, command string) gatecmd.Options {
			job := &domain.CronJob{Name: "Merge rules", GateCommand: command}
			return cronpkg.GateOptions(repo, job, w.proofEnv, false, nil, w.ghUsageShim)
		}},
		Store:  w.mergeRuleStore,
		IsOver: w.isRuleChangeOver,
		Start: func(ctx context.Context, repo *models.Repo, title, prompt string) (string, error) {
			sess, err := w.sessionCreator.CreateSession(ctx, taskorchestrator.CreateSessionOpts{
				RepoID: repo.ID, Title: title, Plan: prompt, BaseBranch: repo.DefaultBaseBranch, Detach: true, DeferPR: true,
			})
			if err != nil {
				return "", err
			}
			return sess.ID, nil
		},
		Logger: log.Logger.With().Str("component", "merge-rules").Logger(),
	})
	w.srv.SetMergeRules(w.mergeRules)
}

func (w *daemonWiring) isRuleChangeOver(ctx context.Context, sessionID string) (bool, error) {
	sess, err := w.sessions.Get(ctx, sessionID)
	if errors.Is(err, domain.ErrNotFound) {
		return true, nil
	}
	if err != nil {
		return false, err
	}
	return sess.ArchivedAt != nil || sess.State == machine.Merged || sess.State == machine.Closed, nil
}

var _ server.MergeRules = (*mergerule.Keeper)(nil)
