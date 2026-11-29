package server

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"connectrpc.com/connect"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/kit/config"
	"github.com/recurser/bossd/internal/domain"
	"github.com/recurser/bossd/internal/setupcheck"
	"google.golang.org/protobuf/types/known/timestamppb"
)

// MarkSetupChecksReviewed records that the user has seen every registered
// setup check: the machine record always, and the repository's record when
// one resolves.
func (s *Server) MarkSetupChecksReviewed(ctx context.Context, req *connect.Request[pb.MarkSetupChecksReviewedRequest]) (*connect.Response[pb.MarkSetupChecksReviewedResponse], error) {
	repoID := strings.TrimSpace(req.Msg.GetRepoId())
	workspacePath := strings.TrimSpace(req.Msg.GetWorkspacePath())
	if repoID != "" && workspacePath != "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("set at most one of repo_id or workspace_path"))
	}

	resolvedRepoID, err := s.resolveSetupReviewRepoID(ctx, repoID, workspacePath)
	if err != nil {
		return nil, err
	}

	s.setupDecisionMu.Lock()
	defer s.setupDecisionMu.Unlock()

	settingsPath, err := config.Path()
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, fmt.Errorf("resolve settings path: %w", err))
	}

	machineIDs := setupcheck.IDsInScope(true)
	var repoIDs []string
	if resolvedRepoID != "" {
		repoIDs = setupcheck.IDsInScope(false)
	}
	now := time.Now().UTC().Round(0)

	for range updateDaemonSettingsAttempts - 1 {
		resp, err := markSetupChecksReviewedOnce(settingsPath, resolvedRepoID, machineIDs, repoIDs, now)
		if !errors.Is(err, config.ErrDocumentChanged) {
			return resp, err
		}
	}
	resp, err := markSetupChecksReviewedOnce(settingsPath, resolvedRepoID, machineIDs, repoIDs, now)
	if errors.Is(err, config.ErrDocumentChanged) {
		return nil, connect.NewError(connect.CodeAborted, err)
	}
	return resp, err
}

func (s *Server) resolveSetupReviewRepoID(ctx context.Context, repoID, workspacePath string) (string, error) {
	if repoID != "" {
		if s.repos == nil {
			return "", connect.NewError(connect.CodeFailedPrecondition, errors.New("repository store unavailable"))
		}
		repo, err := s.repos.Get(ctx, repoID)
		if errors.Is(err, domain.ErrNotFound) || (err == nil && repo == nil) {
			return "", connect.NewError(connect.CodeNotFound, errors.New("repository not found"))
		}
		if err != nil {
			return "", connect.NewError(connect.CodeInternal, fmt.Errorf("get repository %q: %w", repoID, err))
		}
		return repo.ID, nil
	}

	if workspacePath == "" {
		return "", nil
	}

	absPath, err := filepath.Abs(workspacePath)
	if err != nil {
		return "", connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("invalid workspace path: %w", err))
	}
	if s.repos == nil || s.sessions == nil {
		return "", connect.NewError(connect.CodeFailedPrecondition, errors.New("repository store unavailable"))
	}
	repo, _, err := s.workspaceOwner(ctx, absPath)
	if err != nil {
		return "", err
	}
	if repo == nil {
		return "", nil
	}
	return repo.ID, nil
}

func markSetupChecksReviewedOnce(settingsPath, resolvedRepoID string, machineIDs, repoIDs []string, now time.Time) (*connect.Response[pb.MarkSetupChecksReviewedResponse], error) {
	doc, err := config.LoadDocument(settingsPath)
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, fmt.Errorf("load settings: %w", err))
	}
	settings, err := doc.Settings()
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, fmt.Errorf("load settings: %w", err))
	}

	settings.SetupDecisions.MarkMachineReviewed(machineIDs, now)
	count := len(machineIDs)
	if resolvedRepoID != "" {
		settings.SetupDecisions.MarkRepoReviewed(resolvedRepoID, repoIDs, now)
		count += len(repoIDs)
	}

	doc.Set(settings.SetupDecisions, "setup_decisions")
	if err := doc.Save(); errors.Is(err, config.ErrDocumentChanged) {
		return nil, err
	} else if err != nil {
		return nil, connect.NewError(connect.CodeInternal, fmt.Errorf("save settings: %w", err))
	}

	return connect.NewResponse(&pb.MarkSetupChecksReviewedResponse{
		ReviewedAt:         timestamppb.New(now),
		RepoId:             resolvedRepoID,
		ReviewedCheckCount: int32(count),
		WrittenPath:        settingsPath,
	}), nil
}
