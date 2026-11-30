package server

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"connectrpc.com/connect"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/kit/projectconfig"
	"github.com/recurser/bossalib/models"
	"github.com/recurser/bossd/internal/domain"
)

type RepoSetupResolver interface {
	ResolveRepoSetup(ctx context.Context, req domain.RepoSetupRequest) []domain.RepoSetupField
}

func (s *Server) GetRepoSetup(ctx context.Context, req *connect.Request[pb.GetRepoSetupRequest]) (*connect.Response[pb.GetRepoSetupResponse], error) {
	repoID := strings.TrimSpace(req.Msg.GetRepoId())
	if repoID == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("repo_id is required"))
	}
	if s.repos == nil {
		return nil, connect.NewError(connect.CodeInternal, fmt.Errorf("repo store is not configured"))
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

	var jobs []*domain.CronJob
	if s.cronJobs != nil {
		jobs, err = s.cronJobs.ListByRepo(ctx, repo.ID)
		if err != nil {
			return nil, connect.NewError(connect.CodeInternal, fmt.Errorf("list cron jobs: %w", err))
		}
	}

	var skillFields []domain.RepoSetupField
	if s.repoSetup != nil {
		skillFields = s.repoSetup.ResolveRepoSetup(ctx, domain.RepoSetupRequest(s.repoTrackerRequest(repo)))
	} else {
		skillFields = domain.SkillConfigSetupErrorFields("skill-config resolver is not configured")
	}

	byKey := make(map[string]domain.RepoSetupField, len(skillFields))
	for _, f := range skillFields {
		byKey[f.Key] = f
	}

	fields := make([]*pb.RepoSetupField, 0, len(domain.RepoSetupFieldKeys))
	for _, key := range domain.SkillConfigSetupFieldKeys {
		f, ok := byKey[key]
		if !ok {
			fields = append(fields, &pb.RepoSetupField{
				Key:    key,
				Source: pb.RepoSetupSource_REPO_SETUP_SOURCE_DEFAULT,
			})
			continue
		}
		fields = append(fields, repoSetupFieldToProto(f))
	}

	setupScript := derefString(repo.SetupScript)
	serveScript := derefString(repo.ServeScript)
	stages := enabledFactoryStages(jobs)
	mergeStrategy := string(models.ParseMergeStrategy(string(repo.MergeStrategy)))

	fields = append(fields,
		&pb.RepoSetupField{
			Key:    domain.RepoSetupKeySetupScript,
			Value:  protoString(setupScript),
			Source: pb.RepoSetupSource_REPO_SETUP_SOURCE_REPO_SETTINGS,
		},
		&pb.RepoSetupField{
			Key:    domain.RepoSetupKeyServeScript,
			Value:  protoString(serveScript),
			Source: pb.RepoSetupSource_REPO_SETUP_SOURCE_REPO_SETTINGS,
		},
		&pb.RepoSetupField{
			Key:    domain.RepoSetupKeyStages,
			Value:  protoString(stages),
			Source: pb.RepoSetupSource_REPO_SETUP_SOURCE_CRON_JOBS,
		},
		&pb.RepoSetupField{
			Key:    domain.RepoSetupKeyMergeStrategy,
			Value:  protoString(mergeStrategy),
			Source: pb.RepoSetupSource_REPO_SETUP_SOURCE_REPO_SETTINGS,
		},
		&pb.RepoSetupField{
			Key:    domain.RepoSetupKeyCanAutoMerge,
			Value:  strconv.FormatBool(repo.CanAutoMerge),
			Source: pb.RepoSetupSource_REPO_SETUP_SOURCE_REPO_SETTINGS,
		},
		&pb.RepoSetupField{
			Key:    domain.RepoSetupKeyCanAutoMergeDependabot,
			Value:  strconv.FormatBool(repo.CanAutoMergeDependabot),
			Source: pb.RepoSetupSource_REPO_SETUP_SOURCE_REPO_SETTINGS,
		},
		&pb.RepoSetupField{
			Key:    domain.RepoSetupKeyCanAutoRepair,
			Value:  strconv.FormatBool(repo.CanAutoRepair),
			Source: pb.RepoSetupSource_REPO_SETUP_SOURCE_REPO_SETTINGS,
		},
		&pb.RepoSetupField{
			Key:    domain.RepoSetupKeyIsTrusted,
			Value:  strconv.FormatBool(repo.IsTrusted),
			Source: pb.RepoSetupSource_REPO_SETUP_SOURCE_REPO_SETTINGS,
		},
	)

	return connect.NewResponse(&pb.GetRepoSetupResponse{Fields: fields}), nil
}

func repoSetupFieldToProto(f domain.RepoSetupField) *pb.RepoSetupField {
	return &pb.RepoSetupField{
		Key:          protoString(f.Key),
		Value:        protoString(f.Value),
		Source:       repoSetupSourceToProto(f.Source),
		ErrorMessage: protoString(f.ErrorMessage),
	}
}

func repoSetupSourceToProto(s domain.RepoSetupSource) pb.RepoSetupSource {
	switch s {
	case domain.RepoSetupSourceDefault:
		return pb.RepoSetupSource_REPO_SETUP_SOURCE_DEFAULT
	case domain.RepoSetupSourceDetected:
		return pb.RepoSetupSource_REPO_SETUP_SOURCE_DETECTED
	case domain.RepoSetupSourceSkillsConfig:
		return pb.RepoSetupSource_REPO_SETUP_SOURCE_SKILLS_CONFIG
	case domain.RepoSetupSourceRepoSettings:
		return pb.RepoSetupSource_REPO_SETUP_SOURCE_REPO_SETTINGS
	case domain.RepoSetupSourceCronJobs:
		return pb.RepoSetupSource_REPO_SETUP_SOURCE_CRON_JOBS
	default:
		return pb.RepoSetupSource_REPO_SETUP_SOURCE_UNSPECIFIED
	}
}

func derefString(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

func enabledFactoryStages(jobs []*domain.CronJob) string {
	table := projectconfig.DefaultFactoryStages()
	enabled := make(map[string]bool, len(table))
	for _, j := range jobs {
		if j == nil || !j.IsEnabled {
			continue
		}
		stage, ok := table.Classify(&pb.CronJob{
			Name:      j.Name,
			Prompt:    j.Prompt,
			AgentName: j.AgentName,
		})
		if ok {
			enabled[stage] = true
		}
	}
	ordered := make([]string, 0, len(enabled))
	for _, st := range table {
		if enabled[st.Stage] {
			ordered = append(ordered, st.Stage)
		}
	}
	return strings.Join(ordered, ",")
}
