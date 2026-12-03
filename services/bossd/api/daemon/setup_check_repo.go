package server

import (
	"cmp"
	"context"
	"fmt"

	"github.com/recurser/bossalib/kit/projectconfig"
	"github.com/recurser/bossd/internal/domain"
	"github.com/recurser/bossd/internal/setupcheck"
)

func (s *Server) setupCheckRepoFacts(ctx context.Context, repo *domain.Repo, facts *setupcheck.Facts) {
	facts.RepoRegistered = true
	facts.RepoID = repo.ID
	facts.RepoLocalPath = repo.LocalPath
	facts.Repo = setupcheck.RepoFacts{
		IsTrusted:   repo.IsTrusted,
		SetupScript: derefString(repo.SetupScript),
		ServeScript: derefString(repo.ServeScript),
	}
	s.setupCheckRepoCrons(ctx, repo.ID, &facts.Repo)
	s.setupCheckRepoConfig(ctx, repo, facts)
}

func (s *Server) setupCheckRepoCrons(ctx context.Context, repoID string, facts *setupcheck.RepoFacts) {
	if s.cronJobs == nil {
		facts.CronError = "cron store unavailable"
		return
	}
	jobs, err := s.cronJobs.ListByRepo(ctx, repoID)
	if err != nil {
		facts.CronError = err.Error()
		return
	}
	facts.Crons = make(map[string]setupcheck.CronFact)
	for _, stage := range projectconfig.DefaultFactoryStages() {
		var fact setupcheck.CronFact
		for _, job := range jobs {
			if job == nil || (!stage.MatchesPrompt(job.Prompt) && !stage.MatchesGate(job.GateCommand)) {
				continue
			}
			name := cmp.Or(job.Name, job.ID)
			if job.IsEnabled {
				fact.Enabled = append(fact.Enabled, name)
			} else {
				fact.Disabled = append(fact.Disabled, name)
			}
		}
		facts.Crons[stage.Stage] = fact
	}
}

func (s *Server) setupCheckRepoConfig(ctx context.Context, repo *domain.Repo, gathered *setupcheck.Facts) {
	facts := &gathered.Repo
	if s.repoSetup == nil {
		facts.ResolverError = "skill-config resolver is not configured"
		return
	}
	fields := s.repoSetup.ResolveRepoSetup(ctx, domain.RepoSetupRequest(s.repoTrackerRequest(repo)))
	byKey := make(map[string]domain.RepoSetupField, len(fields))
	for _, field := range fields {
		if field.ErrorMessage != "" {
			facts.ResolverError = field.ErrorMessage
			return
		}
		byKey[field.Key] = field
	}
	for _, key := range []string{domain.RepoSetupKeyCommandBuild, domain.RepoSetupKeyCommandTest, domain.RepoSetupKeyCommandLint, domain.RepoSetupKeyTracker, domain.RepoSetupKeyTrackerTeam, domain.RepoSetupKeyTrackerReadiness, domain.RepoSetupKeyMergePolicy} {
		if _, ok := byKey[key]; !ok {
			facts.ResolverError = fmt.Sprintf("resolver omitted %s", key)
			return
		}
	}
	facts.Commands = map[string]setupcheck.CommandFact{}
	for _, command := range []struct{ name, key string }{
		{"build", domain.RepoSetupKeyCommandBuild},
		{"test", domain.RepoSetupKeyCommandTest},
		{"lint", domain.RepoSetupKeyCommandLint},
	} {
		field := byKey[command.key]
		facts.Commands[command.name] = setupcheck.CommandFact{Value: field.Value, Source: string(field.Source)}
	}
	facts.Tracker = byKey[domain.RepoSetupKeyTracker].Value
	facts.TrackerTeam = byKey[domain.RepoSetupKeyTrackerTeam].Value
	facts.TrackerReadiness = byKey[domain.RepoSetupKeyTrackerReadiness].Value
	facts.MergePolicy = byKey[domain.RepoSetupKeyMergePolicy].Value
	s.setupCheckTrackerFacts(ctx, repo, byKey, gathered)
}
