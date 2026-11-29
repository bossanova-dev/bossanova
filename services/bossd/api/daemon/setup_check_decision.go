package server

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"connectrpc.com/connect"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/kit/config"
	"github.com/recurser/bossalib/kit/projectconfig"
	"github.com/recurser/bossd/internal/domain"
	"github.com/recurser/bossd/internal/setupcheck"
)

// SetSetupCheckDecision declines a registered setup check or clears an existing
// decline. Machine-area decisions are stored in settings.json; all other areas
// are stored in the registered repository's .boss-project.json.
func (s *Server) SetSetupCheckDecision(ctx context.Context, req *connect.Request[pb.SetSetupCheckDecisionRequest]) (*connect.Response[pb.SetSetupCheckDecisionResponse], error) {
	checkID := strings.TrimSpace(req.Msg.GetCheckId())
	area, ok := setupcheck.AreaOf(checkID)
	if !ok || checkID == "daemon-running" {
		return nil, connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("unknown or non-declinable setup check %q", checkID))
	}

	action := req.Msg.GetAction()
	var reason string
	switch action {
	case pb.SetupCheckDecisionAction_SETUP_CHECK_DECISION_ACTION_DECLINE:
		reason = strings.TrimSpace(req.Msg.GetReason())
		if reason == "" {
			return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("reason is required when declining a setup check"))
		}
	case pb.SetupCheckDecisionAction_SETUP_CHECK_DECISION_ACTION_CLEAR:
	default:
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("action must be DECLINE or CLEAR"))
	}

	repoID := strings.TrimSpace(req.Msg.GetRepoId())
	workspacePath := strings.TrimSpace(req.Msg.GetWorkspacePath())
	if repoID != "" && workspacePath != "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("set at most one of repo_id or workspace_path"))
	}

	if area == setupcheck.AreaMachine {
		return s.setMachineSetupDecision(checkID, action, reason)
	}
	return s.setRepoSetupDecision(ctx, repoID, workspacePath, checkID, action, reason)
}

func (s *Server) setMachineSetupDecision(checkID string, action pb.SetupCheckDecisionAction, reason string) (*connect.Response[pb.SetSetupCheckDecisionResponse], error) {
	s.setupDecisionMu.Lock()
	defer s.setupDecisionMu.Unlock()

	settingsPath, err := config.Path()
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, fmt.Errorf("resolve settings path: %w", err))
	}
	for range updateDaemonSettingsAttempts - 1 {
		resp, err := setMachineSetupDecisionOnce(settingsPath, checkID, action, reason)
		if !errors.Is(err, config.ErrDocumentChanged) {
			return resp, err
		}
	}
	resp, err := setMachineSetupDecisionOnce(settingsPath, checkID, action, reason)
	if errors.Is(err, config.ErrDocumentChanged) {
		return nil, connect.NewError(connect.CodeAborted, err)
	}
	return resp, err
}

func setMachineSetupDecisionOnce(settingsPath, checkID string, action pb.SetupCheckDecisionAction, reason string) (*connect.Response[pb.SetSetupCheckDecisionResponse], error) {
	doc, err := config.LoadDocument(settingsPath)
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, fmt.Errorf("load settings: %w", err))
	}
	settings, err := doc.Settings()
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, fmt.Errorf("load settings: %w", err))
	}

	var changed bool
	if action == pb.SetupCheckDecisionAction_SETUP_CHECK_DECISION_ACTION_DECLINE {
		changed = settings.SetupDecisions.Decline(checkID, reason)
	} else {
		changed = settings.SetupDecisions.Clear(checkID)
	}
	if !changed {
		return connect.NewResponse(&pb.SetSetupCheckDecisionResponse{
			Scope:       pb.SetupCheckDecisionScope_SETUP_CHECK_DECISION_SCOPE_MACHINE,
			WrittenPath: "",
			IsChanged:   false,
		}), nil
	}

	if settings.SetupDecisions.IsZero() {
		doc.Set(nil, "setup_decisions")
	} else {
		doc.Set(settings.SetupDecisions, "setup_decisions")
	}
	if err := doc.Save(); errors.Is(err, config.ErrDocumentChanged) {
		return nil, err
	} else if err != nil {
		return nil, connect.NewError(connect.CodeInternal, fmt.Errorf("save settings: %w", err))
	}

	return connect.NewResponse(&pb.SetSetupCheckDecisionResponse{
		Scope:       pb.SetupCheckDecisionScope_SETUP_CHECK_DECISION_SCOPE_MACHINE,
		WrittenPath: settingsPath,
		IsChanged:   true,
	}), nil
}

func (s *Server) setRepoSetupDecision(ctx context.Context, repoID, workspacePath, checkID string, action pb.SetupCheckDecisionAction, reason string) (*connect.Response[pb.SetSetupCheckDecisionResponse], error) {
	repo, err := s.resolveSetupDecisionRepo(ctx, repoID, workspacePath)
	if err != nil {
		return nil, err
	}

	s.setupDecisionMu.Lock()
	defer s.setupDecisionMu.Unlock()

	targetPath := filepath.Join(repo.LocalPath, projectconfig.FileName)
	info, err := os.Lstat(targetPath)
	if errors.Is(err, os.ErrNotExist) {
		return writeMinimalRepoSetupDecision(repo, targetPath, checkID, action, reason)
	}
	if err != nil {
		return nil, connect.NewError(connect.CodeFailedPrecondition, fmt.Errorf("stat %s: %w", targetPath, err))
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return nil, connect.NewError(connect.CodeFailedPrecondition, fmt.Errorf("refusing to modify symlink %s", targetPath))
	}
	if !info.Mode().IsRegular() {
		return nil, connect.NewError(connect.CodeFailedPrecondition, fmt.Errorf("refusing to modify non-regular %s", targetPath))
	}

	data, err := os.ReadFile(targetPath)
	if err != nil {
		return nil, connect.NewError(connect.CodeFailedPrecondition, fmt.Errorf("read %s: %w", targetPath, err))
	}

	return updateExistingRepoSetupDecision(targetPath, data, info.Mode().Perm(), checkID, action, reason)
}

func (s *Server) resolveSetupDecisionRepo(ctx context.Context, repoID, workspacePath string) (*domain.Repo, error) {
	if repoID == "" && workspacePath == "" {
		return nil, connect.NewError(connect.CodeFailedPrecondition, errors.New("repo-scoped setup check requires a registered repository"))
	}

	var repo *domain.Repo
	if repoID != "" {
		if s.repos == nil {
			return nil, connect.NewError(connect.CodeFailedPrecondition, errors.New("repository store unavailable"))
		}
		var err error
		repo, err = s.repos.Get(ctx, repoID)
		if errors.Is(err, domain.ErrNotFound) || (err == nil && repo == nil) {
			return nil, connect.NewError(connect.CodeFailedPrecondition, fmt.Errorf("repository %q is not registered", repoID))
		}
		if err != nil {
			return nil, connect.NewError(connect.CodeInternal, fmt.Errorf("get repository %q: %w", repoID, err))
		}
	} else {
		absPath, err := filepath.Abs(workspacePath)
		if err != nil {
			return nil, connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("invalid workspace path: %w", err))
		}
		if s.repos == nil || s.sessions == nil {
			return nil, connect.NewError(connect.CodeFailedPrecondition, errors.New("repository store unavailable"))
		}
		repo, _, err = s.workspaceOwner(ctx, absPath)
		if err != nil {
			return nil, err
		}
		if repo == nil {
			return nil, connect.NewError(connect.CodeFailedPrecondition, fmt.Errorf("workspace %q is not in a registered repository", absPath))
		}
	}

	if strings.TrimSpace(repo.LocalPath) == "" {
		return nil, connect.NewError(connect.CodeFailedPrecondition, fmt.Errorf("repository %q has no local checkout path", repo.ID))
	}
	info, err := os.Stat(repo.LocalPath)
	if err != nil || !info.IsDir() {
		return nil, connect.NewError(connect.CodeFailedPrecondition, fmt.Errorf("repository %q checkout path %q is unavailable", repo.ID, repo.LocalPath))
	}
	return repo, nil
}

func writeMinimalRepoSetupDecision(repo *domain.Repo, targetPath, checkID string, action pb.SetupCheckDecisionAction, reason string) (*connect.Response[pb.SetSetupCheckDecisionResponse], error) {
	if action == pb.SetupCheckDecisionAction_SETUP_CHECK_DECISION_ACTION_CLEAR {
		return connect.NewResponse(&pb.SetSetupCheckDecisionResponse{
			Scope:       pb.SetupCheckDecisionScope_SETUP_CHECK_DECISION_SCOPE_REPO,
			WrittenPath: "",
			IsChanged:   false,
		}), nil
	}

	cfg, err := projectconfig.NewMinimalForSetup(repo.OriginURL, &projectconfig.Setup{
		Declined: []projectconfig.SetupDecision{{ID: checkID, Reason: reason}},
	})
	if err != nil {
		return nil, connect.NewError(connect.CodeFailedPrecondition, fmt.Errorf("cannot create %s: %w", projectconfig.FileName, err))
	}
	if err := projectconfig.Validate(cfg); err != nil {
		return nil, connect.NewError(connect.CodeFailedPrecondition, fmt.Errorf("validate minimal %s: %w", projectconfig.FileName, err))
	}
	encoded, err := projectconfig.Encode(cfg)
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, fmt.Errorf("encode %s: %w", projectconfig.FileName, err))
	}
	if err := writeProjectConfigAtomically(targetPath, encoded, 0o644); err != nil {
		return nil, connect.NewError(connect.CodeInternal, fmt.Errorf("write %s: %w", targetPath, err))
	}

	return connect.NewResponse(&pb.SetSetupCheckDecisionResponse{
		Scope:       pb.SetupCheckDecisionScope_SETUP_CHECK_DECISION_SCOPE_REPO,
		WrittenPath: targetPath,
		IsChanged:   true,
	}), nil
}

func updateExistingRepoSetupDecision(targetPath string, data []byte, mode os.FileMode, checkID string, action pb.SetupCheckDecisionAction, reason string) (*connect.Response[pb.SetSetupCheckDecisionResponse], error) {
	cfg, warnings, err := projectconfig.Decode(data)
	if err != nil {
		return nil, connect.NewError(connect.CodeFailedPrecondition, fmt.Errorf("refusing to rewrite %s: %w", projectconfig.FileName, err))
	}
	if len(warnings) > 0 {
		return nil, connect.NewError(connect.CodeFailedPrecondition, fmt.Errorf("refusing to rewrite %s without dropping content: %s", projectconfig.FileName, strings.Join(warnings, "; ")))
	}
	if err := projectconfig.Validate(cfg); err != nil {
		return nil, connect.NewError(connect.CodeFailedPrecondition, fmt.Errorf("refusing to rewrite invalid %s: %w", projectconfig.FileName, err))
	}

	var changed bool
	if action == pb.SetupCheckDecisionAction_SETUP_CHECK_DECISION_ACTION_DECLINE {
		if cfg.Setup == nil {
			cfg.Setup = &projectconfig.Setup{}
		}
		changed = cfg.Setup.SetDeclined(checkID, reason)
	} else {
		changed = cfg.Setup != nil && cfg.Setup.ClearDeclined(checkID)
	}
	if !changed {
		return connect.NewResponse(&pb.SetSetupCheckDecisionResponse{
			Scope:       pb.SetupCheckDecisionScope_SETUP_CHECK_DECISION_SCOPE_REPO,
			WrittenPath: "",
			IsChanged:   false,
		}), nil
	}

	if cfg.Setup != nil && cfg.Setup.IsEmpty() {
		cfg.Setup = nil
	}
	if err := projectconfig.Validate(cfg); err != nil {
		return nil, connect.NewError(connect.CodeFailedPrecondition, fmt.Errorf("validate updated %s: %w", projectconfig.FileName, err))
	}
	encoded, err := projectconfig.Encode(cfg)
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, fmt.Errorf("encode %s: %w", projectconfig.FileName, err))
	}

	if err := writeProjectConfigAtomically(targetPath, encoded, mode); err != nil {
		return nil, connect.NewError(connect.CodeInternal, fmt.Errorf("write %s: %w", targetPath, err))
	}

	return connect.NewResponse(&pb.SetSetupCheckDecisionResponse{
		Scope:       pb.SetupCheckDecisionScope_SETUP_CHECK_DECISION_SCOPE_REPO,
		WrittenPath: targetPath,
		IsChanged:   true,
	}), nil
}

func writeProjectConfigAtomically(targetPath string, data []byte, mode os.FileMode) error {
	dir := filepath.Dir(targetPath)
	tmp, err := os.CreateTemp(dir, ".boss-project-*.tmp")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()

	if err := tmp.Chmod(mode); err != nil {
		_ = tmp.Close()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpPath, targetPath); err != nil {
		return err
	}
	cleanup = false
	return nil
}
