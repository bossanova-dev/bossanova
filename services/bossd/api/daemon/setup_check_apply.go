package server

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"connectrpc.com/connect"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/kit/vcs"
	"github.com/recurser/bossd/internal/setupcheck"
)

type setupCheckApplier func(context.Context, string) error

func (s *Server) setupCheckAppliers() map[string]setupCheckApplier {
	return map[string]setupCheckApplier{"repo-registered": s.applySetupRepoRegistered}
}

// ApplySetupCheck evaluates the underlying check, serializes its typed fix, and
// evaluates it again without consulting remembered declines.
func (s *Server) ApplySetupCheck(ctx context.Context, req *connect.Request[pb.ApplySetupCheckRequest]) (*connect.Response[pb.ApplySetupCheckResponse], error) {
	msg := req.Msg
	if msg.GetCheckId() == "" || (msg.GetRepoId() != "" && msg.GetWorkspacePath() != "") {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("check_id is required; set at most one of repo_id or workspace_path"))
	}
	area, ok := setupcheck.AreaOf(msg.GetCheckId())
	if !ok {
		return nil, connect.NewError(connect.CodeNotFound, errors.New("unknown setup check: "+msg.GetCheckId()))
	}
	selector := &pb.ListSetupChecksRequest{RepoId: msg.GetRepoId(), WorkspacePath: msg.GetWorkspacePath()}
	target, err := s.setupCheckApplyTarget(ctx, msg.GetCheckId(), selector)
	if err != nil {
		return nil, err
	}
	if area == setupcheck.AreaMachine {
		target = "machine"
	}
	release, _, err := s.setupApplyGates.Acquire(ctx, msg.GetCheckId()+":"+target, 30*time.Second)
	if err != nil {
		return nil, connect.NewError(connect.CodeDeadlineExceeded, err)
	}
	defer release()
	facts, repoID, _, err := s.gatherSetupCheckFacts(ctx, selector)
	if err != nil {
		return nil, err
	}
	result := evaluatedSetupCheck(facts, msg.GetCheckId())
	_, outcome, fix := setupcheck.Plan(result)
	detail := result.Evidence
	if outcome == setupcheck.ApplyOutcomeUnspecified {
		applier := s.setupCheckAppliers()[msg.GetCheckId()]
		if applier == nil {
			return nil, connect.NewError(connect.CodeInternal, errors.New("setup applier unavailable: "+msg.GetCheckId()))
		}
		if err := applier(ctx, target); err != nil {
			return nil, err
		}
		facts, repoID, _, err = s.gatherSetupCheckFacts(ctx, selector)
		if err != nil {
			return nil, err
		}
		result = evaluatedSetupCheck(facts, msg.GetCheckId())
		if result.Status != setupcheck.StatusOK {
			return nil, connect.NewError(connect.CodeInternal, errors.New("setup fix left check not OK: "+msg.GetCheckId()))
		}
		outcome = setupcheck.ApplyApplied
		detail = "Applied " + msg.GetCheckId() + "."
	}
	check := setupCheckResultToProto(result)
	var pbFix *pb.SetupCheckFix
	if fix != nil {
		pbFix = &pb.SetupCheckFix{Kind: setupCheckFixKindToProto(fix.Kind), Command: fix.Command, AgentTask: fix.AgentTask}
	}
	return connect.NewResponse(&pb.ApplySetupCheckResponse{Outcome: setupCheckApplyOutcomeToProto(outcome), Check: check, Fix: pbFix, Detail: detail, RepoId: repoID}), nil
}

func evaluatedSetupCheck(facts setupcheck.Facts, id string) setupcheck.Result {
	for _, result := range setupcheck.Evaluate(facts) {
		if result.ID == id {
			return result
		}
	}
	return setupcheck.Result{ID: id, Status: setupcheck.StatusBlocked, Evidence: "check unavailable"}
}

func (s *Server) setupCheckApplyTarget(ctx context.Context, id string, selector *pb.ListSetupChecksRequest) (string, error) {
	var facts setupcheck.Facts
	_, repoPath, err := s.gatherSetupCheckRepo(ctx, selector, &facts)
	if err != nil {
		return "", err
	}
	if repoPath != "" {
		return canonicalWorkspacePath(repoPath), nil
	}
	target := selector.GetWorkspacePath()
	if target == "" {
		return "machine", nil
	}
	if id != "repo-registered" {
		return canonicalWorkspacePath(target), nil
	}
	main, err := setupCheckMainCheckout(ctx, target)
	if err != nil {
		return "", err
	}
	selector.WorkspacePath = main
	return main, nil
}

func setupCheckMainCheckout(ctx context.Context, dir string) (string, error) {
	resolved, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return "", connect.NewError(connect.CodeInvalidArgument, errors.New("cannot resolve repository path"))
	}
	probeCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	current, err := setupCheckGitPath(probeCtx, resolved, "--show-toplevel")
	if err != nil {
		return "", err
	}
	gitDir, err := setupCheckGitPath(probeCtx, resolved, "--git-dir")
	if err != nil {
		return "", err
	}
	common, err := setupCheckGitPath(probeCtx, resolved, "--git-common-dir")
	if err != nil {
		return "", err
	}
	if gitDir == common {
		return canonicalWorkspacePath(current), nil
	}
	cmd := exec.CommandContext(probeCtx, "git", "-C", resolved, "worktree", "list", "--porcelain", "-z")
	cmd.WaitDelay = time.Second
	output, err := cmd.Output()
	if err != nil {
		return "", connect.NewError(connect.CodeInvalidArgument, errors.New("cannot list repository worktrees"))
	}
	field, _, _ := strings.Cut(string(output), "\x00")
	main, ok := strings.CutPrefix(field, "worktree ")
	if !ok || main == "" {
		return "", connect.NewError(connect.CodeInvalidArgument, errors.New("cannot resolve main checkout"))
	}
	main, err = setupCheckGitPath(probeCtx, main, "--show-toplevel")
	if err != nil {
		return "", err
	}
	return canonicalWorkspacePath(main), nil
}

func setupCheckGitPath(ctx context.Context, dir, flag string) (string, error) {
	cmd := exec.CommandContext(ctx, "git", "-C", dir, "rev-parse", "--path-format=absolute", flag)
	cmd.WaitDelay = time.Second
	output, err := cmd.Output()
	if err != nil {
		return "", connect.NewError(connect.CodeInvalidArgument, errors.New("registration requires a git working checkout"))
	}
	return strings.TrimSuffix(string(output), "\n"), nil
}

func (s *Server) applySetupRepoRegistered(ctx context.Context, main string) error {
	validation, err := s.ValidateRepoPath(ctx, connect.NewRequest(&pb.ValidateRepoPathRequest{LocalPath: main}))
	if err != nil {
		return err
	}
	if !validation.Msg.GetIsValid() {
		return connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("cannot register checkout: %s", validation.Msg.GetErrorMessage()))
	}
	name, branch := vcs.RepoNameAndBranch(main, validation.Msg.GetOriginUrl(), validation.Msg.GetIsGithub(), validation.Msg.GetDefaultBranch())
	_, err = s.RegisterRepo(ctx, connect.NewRequest(&pb.RegisterRepoRequest{LocalPath: main, DisplayName: name, DefaultBaseBranch: branch}))
	return err
}

func setupCheckApplyOutcomeToProto(outcome setupcheck.ApplyOutcome) pb.SetupCheckApplyOutcome {
	switch outcome {
	case setupcheck.ApplyApplied:
		return pb.SetupCheckApplyOutcome_SETUP_CHECK_APPLY_OUTCOME_APPLIED
	case setupcheck.ApplyAlreadyOK:
		return pb.SetupCheckApplyOutcome_SETUP_CHECK_APPLY_OUTCOME_ALREADY_OK
	case setupcheck.ApplyWrittenToCheckout:
		return pb.SetupCheckApplyOutcome_SETUP_CHECK_APPLY_OUTCOME_WRITTEN_TO_CHECKOUT
	case setupcheck.ApplyRefusedAgentTask:
		return pb.SetupCheckApplyOutcome_SETUP_CHECK_APPLY_OUTCOME_REFUSED_AGENT_TASK
	case setupcheck.ApplyRefusedRunCommand:
		return pb.SetupCheckApplyOutcome_SETUP_CHECK_APPLY_OUTCOME_REFUSED_RUN_COMMAND
	case setupcheck.ApplyRefusedNeedsHuman:
		return pb.SetupCheckApplyOutcome_SETUP_CHECK_APPLY_OUTCOME_REFUSED_NEEDS_HUMAN
	case setupcheck.ApplyRefusedBlocked:
		return pb.SetupCheckApplyOutcome_SETUP_CHECK_APPLY_OUTCOME_REFUSED_BLOCKED
	default:
		return pb.SetupCheckApplyOutcome_SETUP_CHECK_APPLY_OUTCOME_UNSPECIFIED
	}
}
