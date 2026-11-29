package server

import (
	"context"
	"time"

	"github.com/recurser/bossalib/kit/ghlabel"
	"github.com/recurser/bossalib/kit/safego"
	"github.com/recurser/bossalib/models"
	"github.com/recurser/bossd/internal/domain"
	"github.com/recurser/bossd/internal/domain/repotrust"
)

const trackerLabelSeedTimeout = 6 * time.Minute

type trackerLabelSeeder interface {
	Seed(ctx context.Context, repoPath string) domain.TrackerLabelReport
}

type trackerLabelSeedHook func(done <-chan struct{})

func (s *Server) SetTrackerLabelSeedHookForTest(hook func(done <-chan struct{})) {
	s.trackerLabelSeedHook = hook
}

func (s *Server) enqueueTrackerLabelSeed(repo *models.Repo) {
	if s.trackerLabels == nil {
		return
	}
	if !repotrust.Allowed(repo) {
		repoID := ""
		if repo != nil {
			repoID = repo.ID
		}
		s.logger.Info().
			Str("repo_id", repoID).
			Msg("skipping repository tracker label seeding: repository is not trusted")
		return
	}
	repoID := repo.ID
	repoPath := repo.LocalPath
	seeder := s.trackerLabels
	done := safego.Go(s.logger, func() {
		ctx, cancel := context.WithTimeout(context.Background(), trackerLabelSeedTimeout)
		defer cancel()
		s.logTrackerLabelReport(repoID, seeder.Seed(ctx, repoPath))
	})
	if s.trackerLabelSeedHook != nil {
		s.trackerLabelSeedHook(done)
	}
}

func (s *Server) logTrackerLabelReport(repoID string, report domain.TrackerLabelReport) {
	if report.Gap != "" || len(report.Missing) > 0 {
		remedy := ghlabel.MissingRemedy(report.Missing)
		if remedy == "" {
			remedy = "run boss init --merge --create-labels"
		}
		ev := s.logger.Warn().
			Str("repo_id", repoID).
			Str("tracker", report.Tracker).
			Str("gap", report.Gap).
			Str("remedy", remedy)
		if report.Repository != "" {
			ev = ev.Str("repository", report.Repository)
		}
		if len(report.Created) > 0 {
			ev = ev.Strs("created", report.Created)
		}
		if len(report.Missing) > 0 {
			ev = ev.Strs("missing", report.Missing)
		}
		ev.Msg("seed repository tracker labels incomplete")
		return
	}

	if len(report.Created) > 0 {
		s.logger.Info().
			Str("repo_id", repoID).
			Str("repository", report.Repository).
			Strs("created", report.Created).
			Msg("seeded repository tracker labels")
		return
	}

	if report.Tracker != "github" {
		s.logger.Debug().
			Str("repo_id", repoID).
			Str("tracker", report.Tracker).
			Msg("skipping repository tracker label seeding for non-GitHub tracker")
		return
	}

	s.logger.Debug().
		Str("repo_id", repoID).
		Str("repository", report.Repository).
		Msg("repository tracker labels already present")
}
