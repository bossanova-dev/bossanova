package server

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	"connectrpc.com/connect"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/kit/gatecmd"
	"github.com/recurser/bossalib/kit/projectconfig"
	"github.com/recurser/bossalib/kit/trackerkey"
	"github.com/recurser/bossd/internal/domain"
)

type repoTrackerDetector interface {
	DetectTracker(context.Context, domain.TrackerDetectionRequest) (domain.TrackerDetection, error)
}

func (s *Server) GetRepoFactory(ctx context.Context, req *connect.Request[pb.GetRepoFactoryRequest]) (*connect.Response[pb.GetRepoFactoryResponse], error) {
	repoID := req.Msg.GetRepoId()
	if strings.TrimSpace(repoID) == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("repo_id is required"))
	}

	repo, err := s.repos.Get(ctx, repoID)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return nil, connect.NewError(connect.CodeNotFound, fmt.Errorf("repo not found: %w", err))
		}
		return nil, connect.NewError(connect.CodeInternal, fmt.Errorf("get repo: %w", err))
	}
	if repo == nil {
		return nil, connect.NewError(connect.CodeNotFound, fmt.Errorf("repo not found: %s", repoID))
	}

	if s.cronJobs == nil {
		return nil, connect.NewError(connect.CodeInternal, fmt.Errorf("cron job store is not configured"))
	}
	jobs, err := s.cronJobs.ListByRepo(ctx, repo.ID)
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, fmt.Errorf("list cron jobs: %w", err))
	}

	gating := s.gatingJobIDs()
	pbJobs := make([]*pb.CronJob, len(jobs))
	jobProto := func(i int) *pb.CronJob {
		if pbJobs[i] == nil {
			pbJobs[i] = cronJobToProto(ctx, jobs[i], s.sessions, s.cronActivity, gating)
		}
		return pbJobs[i]
	}

	defaultStages := projectconfig.DefaultFactoryStages()
	stages := make([]*pb.RepoFactoryStage, 0, len(defaultStages))
	for _, st := range defaultStages {
		var (
			matched    []*domain.CronJob
			stageJobs  []*pb.CronJob
			anyEnabled bool
		)
		for i, j := range jobs {
			if j == nil || !st.ServesJob(j.Name, j.Prompt, j.GateCommand) {
				continue
			}
			matched = append(matched, j)
			stageJobs = append(stageJobs, jobProto(i))
			if j.IsEnabled {
				anyEnabled = true
			}
		}

		stageResp := &pb.RepoFactoryStage{
			Stage:    st.Stage,
			JobName:  st.JobName,
			CronJobs: stageJobs,
		}
		switch {
		case len(matched) == 0:
			stageResp.State = pb.RepoFactoryStageState_REPO_FACTORY_STAGE_STATE_MISSING
		case anyEnabled:
			stageResp.State = pb.RepoFactoryStageState_REPO_FACTORY_STAGE_STATE_ENABLED
		default:
			stageResp.State = pb.RepoFactoryStageState_REPO_FACTORY_STAGE_STATE_DISABLED
			stageResp.PreflightFailures, stageResp.IsPreflightChecked = s.disabledStagePreflightFailures(st, matched)
		}
		stages = append(stages, stageResp)
	}

	return connect.NewResponse(&pb.GetRepoFactoryResponse{
		Stages:   stages,
		Settings: repoToRepoSettings(repo),
		Tracker:  s.repoFactoryTracker(ctx, repo),
	}), nil
}

func (s *Server) repoTrackerRequest(repo *domain.Repo) domain.TrackerDetectionRequest {
	var (
		hasLinearKey    bool
		trackerOverride string
		home            string
	)
	if s.environmentOverlay != nil {
		overlay := s.environmentOverlay(map[string]string{}, repo.LocalPath, repo)
		hasLinearKey = overlay["LINEAR_API_KEY"] != "" || hasTeamKey(repo, func(team trackerkey.Team) string { return overlay[team.KeyEnv] })
		if candidate := strings.TrimSpace(overlay["TRACKER"]); candidate == "linear" || candidate == "github" {
			trackerOverride = candidate
		}
		if rawHome := strings.TrimSpace(overlay["HOME"]); rawHome != "" {
			if !filepath.IsAbs(rawHome) && strings.TrimSpace(repo.LocalPath) != "" {
				home = filepath.Join(repo.LocalPath, rawHome)
			} else {
				home = rawHome
			}
		}
	} else {
		hasLinearKey = repo.LinearAPIKey != "" || hasTeamKey(repo, func(team trackerkey.Team) string { return storedTeamKey(repo, team) })
	}
	return domain.TrackerDetectionRequest{
		Dir:             repo.LocalPath,
		HasLinearKey:    hasLinearKey,
		TrackerOverride: trackerOverride,
		Home:            home,
	}
}

func (s *Server) repoFactoryTracker(ctx context.Context, repo *domain.Repo) *pb.RepoFactoryTracker {
	if s.repoTracker == nil {
		return nil
	}
	det, err := s.repoTracker.DetectTracker(ctx, s.repoTrackerRequest(repo))
	if err != nil {
		s.logger.Warn().Err(err).Str("repo_id", repo.ID).Msg("GetRepoFactory: tracker detection failed")
		return &pb.RepoFactoryTracker{ErrorMessage: err.Error()}
	}
	return &pb.RepoFactoryTracker{
		Tracker:          det.Tracker,
		Reason:           det.Reason,
		GithubRepository: det.GitHubRepository,
	}
}

func (s *Server) disabledStagePreflightFailures(st projectconfig.FactoryStage, matched []*domain.CronJob) ([]string, bool) {
	type preflightKey struct{ agent, nodePath string }
	checked := make(map[preflightKey]bool)
	seenFailures := make(map[string]bool)
	var (
		failures    []string
		checkedJobs int
	)
	for _, j := range matched {
		nodePath, ok := s.seededStageNodePath(st, j)
		if !ok {
			continue
		}
		checkedJobs++
		key := preflightKey{
			agent:    projectconfig.EffectiveAgent(j.AgentName),
			nodePath: nodePath,
		}
		if checked[key] {
			continue
		}
		checked[key] = true
		for _, failure := range s.stageGatePreflightForNode(st, key.agent, key.nodePath) {
			if seenFailures[failure] {
				continue
			}
			seenFailures[failure] = true
			failures = append(failures, failure)
		}
	}
	return failures, len(failures) > 0 || (len(matched) > 0 && checkedJobs == len(matched))
}

func (s *Server) seededStageNodePath(st projectconfig.FactoryStage, j *domain.CronJob) (string, bool) {
	if s.stageCronHost == nil {
		return "", false
	}
	nodeWord, nodePath, parsed := st.ParseFactoryGateNode(j.GateCommand)
	if !parsed {
		return "", false
	}
	home := s.stageCronHost.HomeDir()
	root, err := s.stageCronHost.SkillRoot(projectconfig.EffectiveAgent(j.AgentName))
	if err != nil {
		if j.ManagedBy == projectconfig.DefaultsMarker && j.GateCommand == st.GateCommand(nodeWord, "", home) {
			return nodePath, true
		}
		return "", false
	}
	expected := st.GateCommand(nodeWord, root, home)
	if !gatecmd.Equivalent(j.GateCommand, expected, home) {
		return "", false
	}
	return nodePath, true
}
