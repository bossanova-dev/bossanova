package server

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"connectrpc.com/connect"
	"github.com/recurser/bossalib/daemonstate"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/kit/projectconfig"
	"github.com/recurser/bossd/internal/domain"
	"github.com/recurser/bossd/internal/setuppr"
)

type SetupPR interface {
	Open(context.Context, setuppr.Input) (setuppr.Result, error)
}
type SetupPRHost struct {
	AppDataDir, SocketPath, FallbackName string
}

func (s *Server) OpenSetupPR(ctx context.Context, req *connect.Request[pb.OpenSetupPRRequest]) (*connect.Response[pb.OpenSetupPRResponse], error) {
	id := strings.TrimSpace(req.Msg.GetRepoId())
	if id == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("repo_id is required"))
	}
	if s.repos == nil {
		return nil, connect.NewError(connect.CodeInternal, errors.New("repo store is not configured"))
	}
	repo, err := s.repos.Get(ctx, id)
	if errors.Is(err, domain.ErrNotFound) || err == nil && repo == nil {
		return nil, connect.NewError(connect.CodeNotFound, errors.New("repository not found"))
	}
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}
	if strings.TrimSpace(repo.OriginURL) == "" {
		return nil, connect.NewError(connect.CodeFailedPrecondition, errors.New("repository has no origin URL"))
	}
	if s.setupPR == nil {
		return nil, connect.NewError(connect.CodeUnavailable, errors.New("setup PR service is not configured"))
	}
	var jobs []*pb.CronJob
	if s.cronJobs != nil {
		listed, e := s.ListCronJobs(ctx, connect.NewRequest(&pb.ListCronJobsRequest{RepoId: &id}))
		if e != nil {
			return nil, e
		}
		jobs = listed.Msg.GetCronJobs()
	}
	slug, setup, archive, warning := projectconfig.ReadCarryOver(filepath.Join(repo.LocalPath, projectconfig.FileName))
	var warnings []string
	if warning != "" {
		warnings = append(warnings, warning)
	}
	md, readErr := daemonstate.Read(s.setupPRHost.AppDataDir)
	identity, _ := projectconfig.LocalIdentityFromState(md, readErr, s.setupPRHost.SocketPath, s.setupPRHost.FallbackName)
	checkout, err := filepath.EvalSymlinks(repo.LocalPath)
	if err != nil {
		return nil, connect.NewError(connect.CodeFailedPrecondition, fmt.Errorf("resolve checkout: %w", err))
	}
	home, _ := os.UserHomeDir()
	cfg, notes, err := projectconfig.Export(projectconfig.ExportInput{
		ExistingProject: slug, Setup: setup, Archive: archive, Repo: repoToProto(repo), CronJobs: jobs,
		Daemon: identity, CheckoutPath: checkout, HomeDir: home, Classifier: projectconfig.DefaultFactoryStages(),
	})
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}
	encoded, err := projectconfig.Encode(cfg)
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}
	result, err := s.setupPR.Open(ctx, setuppr.Input{
		RepoID: repo.ID, RepoPath: repo.LocalPath, OriginURL: repo.OriginURL, BaseBranch: repo.DefaultBaseBranch,
		Project: encoded, IncludePaths: req.Msg.GetIncludePaths(), Warnings: append(warnings, notes...),
	})
	if err != nil {
		code := connect.CodeUnavailable
		if errors.Is(err, setuppr.ErrPrecondition) {
			code = connect.CodeFailedPrecondition
		}
		return nil, connect.NewError(code, fmt.Errorf("open setup PR: %w", err))
	}
	return connect.NewResponse(&pb.OpenSetupPRResponse{
		Outcome: pb.SetupPROutcome(result.Outcome), PrUrl: result.PRURL, PrNumber: clampInt32(result.PRNumber),
		BranchName: result.BranchName, FilePaths: result.FilePaths, Warnings: result.Warnings, CarriedPaths: result.CarriedPaths,
	}), nil
}
