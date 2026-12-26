package server

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"connectrpc.com/connect"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/kit/config"
	"github.com/recurser/bossalib/models"
	"github.com/recurser/bossalib/repomark"
	"github.com/recurser/bossd/internal/domain"
)

// --- Repo Management ---

func (s *Server) RegisterRepo(ctx context.Context, req *connect.Request[pb.RegisterRepoRequest]) (*connect.Response[pb.RegisterRepoResponse], error) {
	msg := req.Msg
	if msg.LocalPath == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("local_path is required"))
	}

	// Validate the path exists, is a directory, and is a git repo.
	info, err := os.Stat(msg.LocalPath)
	if err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("path does not exist: %s", msg.LocalPath))
	}
	if !info.IsDir() {
		return nil, connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("path is not a directory: %s", msg.LocalPath))
	}
	if !s.worktrees.IsGitRepo(ctx, msg.LocalPath) {
		return nil, connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("not a git repository: %s", msg.LocalPath))
	}

	worktreeBaseDir, err := resolveRepoWorktreeBaseDir(msg.WorktreeBaseDir, config.Load)
	if err != nil {
		return nil, err
	}

	serveScript, err := s.repoServeScript(msg.ServeScript)
	if err != nil {
		return nil, err
	}
	var setupScript *string
	if msg.SetupScript != nil {
		setupScript = msg.SetupScript
	} else if msg.GetShouldDetectSetupScript() {
		setupScript = s.detectedSetupScript(ctx, msg.LocalPath)
	}

	// Auto-detect origin URL from git config.
	originURL, _ := s.worktrees.DetectOriginURL(ctx, msg.LocalPath)
	originURL = domain.CloneURLWithoutCredentials(originURL)

	repo, err := s.repos.Create(ctx, domain.CreateRepoParams{
		DisplayName:       msg.DisplayName,
		LocalPath:         msg.LocalPath,
		OriginURL:         originURL,
		DefaultBaseBranch: msg.DefaultBaseBranch,
		WorktreeBaseDir:   worktreeBaseDir,
		SetupScript:       setupScript,
		ServeScript:       serveScript,
		IsTrusted:         msg.GetIsTrusted(),
	})
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, fmt.Errorf("create repo: %w", err))
	}
	s.installFactorySkills(ctx, "repo-register")
	s.seedStageCrons(context.WithoutCancel(ctx), repo)
	s.enqueueTrackerLabelSeed(repo)

	return connect.NewResponse(&pb.RegisterRepoResponse{Repo: repoToProto(repo)}), nil
}

func (s *Server) CloneAndRegisterRepo(ctx context.Context, req *connect.Request[pb.CloneAndRegisterRepoRequest]) (*connect.Response[pb.CloneAndRegisterRepoResponse], error) {
	msg := req.Msg
	if msg.CloneUrl == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("clone_url is required"))
	}
	if msg.LocalPath == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("local_path is required"))
	}
	// Refuse option-shaped, <transport>:: and unrecognised URL forms, and a
	// relative destination, before anything touches disk.
	if err := domain.ValidateCloneURL(msg.CloneUrl); err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("clone_url: %w", err))
	}
	if !filepath.IsAbs(msg.LocalPath) {
		return nil, connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("local_path must be absolute"))
	}

	serveScript, err := s.repoServeScript(msg.ServeScript)
	if err != nil {
		return nil, err
	}

	// Resolve the worktree base before cloning so a bad value never leaves a
	// cloned directory behind with no registration.
	worktreeBaseDir, err := resolveRepoWorktreeBaseDir(msg.WorktreeBaseDir, config.Load)
	if err != nil {
		return nil, err
	}

	// Check if the target path already exists.
	if info, err := os.Stat(msg.LocalPath); err == nil {
		if !info.IsDir() {
			return nil, connect.NewError(connect.CodeAlreadyExists, fmt.Errorf("local_path exists and is not a directory"))
		}
		// Directory exists — check if it's already a git repo with matching origin.
		existingOrigin, _ := s.worktrees.DetectOriginURL(ctx, msg.LocalPath)
		if existingOrigin == "" {
			return nil, connect.NewError(connect.CodeAlreadyExists, fmt.Errorf("local_path already exists but is not a git repository"))
		}
		// Origin exists but doesn't match — error. Clone records an http(s)
		// URL's origin without its user:password, so a retry with the same
		// credentialed URL matches the stripped origin; an older clone that
		// kept the credentials in origin still matches the URL as given.
		if existingOrigin != msg.CloneUrl && existingOrigin != domain.CloneURLWithoutCredentials(msg.CloneUrl) {
			return nil, connect.NewError(connect.CodeAlreadyExists, fmt.Errorf("local_path is a git repo with different origin %q", domain.RedactURLCredentials(existingOrigin)))
		}
		// Matching origin — skip clone, just register.
	} else {
		// Path doesn't exist — clone.
		if err := s.worktrees.Clone(ctx, msg.CloneUrl, msg.LocalPath); err != nil {
			return nil, connect.NewError(connect.CodeInternal, fmt.Errorf("clone: %w", err))
		}
	}

	// Auto-detect origin URL from the cloned repo.
	originURL, _ := s.worktrees.DetectOriginURL(ctx, msg.LocalPath)
	originURL = domain.CloneURLWithoutCredentials(originURL)

	var setupScript *string
	if msg.SetupScript != nil {
		setupScript = msg.SetupScript
	} else if msg.GetShouldDetectSetupScript() {
		setupScript = s.detectedSetupScript(ctx, msg.LocalPath)
	}

	repo, err := s.repos.Create(ctx, domain.CreateRepoParams{
		DisplayName:       msg.DisplayName,
		LocalPath:         msg.LocalPath,
		OriginURL:         originURL,
		DefaultBaseBranch: msg.DefaultBaseBranch,
		WorktreeBaseDir:   worktreeBaseDir,
		SetupScript:       setupScript,
		ServeScript:       serveScript,
		IsTrusted:         msg.GetIsTrusted(),
	})
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, fmt.Errorf("create repo: %w", err))
	}
	s.installFactorySkills(ctx, "repo-register")
	s.seedStageCrons(context.WithoutCancel(ctx), repo)
	s.enqueueTrackerLabelSeed(repo)

	return connect.NewResponse(&pb.CloneAndRegisterRepoResponse{Repo: repoToProto(repo)}), nil
}

func (s *Server) ListRepos(ctx context.Context, req *connect.Request[pb.ListReposRequest]) (*connect.Response[pb.ListReposResponse], error) {
	repos, err := s.repos.List(ctx)
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, fmt.Errorf("list repos: %w", err))
	}

	pbRepos := make([]*pb.Repo, len(repos))
	for i, r := range repos {
		pbRepos[i] = s.liveRepoToProto(r)
	}

	return connect.NewResponse(&pb.ListReposResponse{Repos: pbRepos}), nil
}

// WebhookEvidence reports repos GitHub webhooks evidently never reach this
// daemon for. upstream.WebhookHealth implements it.
type WebhookEvidence interface {
	WebhooksMissing(repo string) bool
}

// liveRepoToProto is repoToProto plus the daemon's live, never-persisted repo
// state. Every response the repo settings view adopts as its repo goes through
// it, so a save never drops what the list showed.
func (s *Server) liveRepoToProto(r *models.Repo) *pb.Repo {
	p := repoToProto(r)
	p.IsMissingWebhooks = s.webhookEvidence != nil && s.webhookEvidence.WebhooksMissing(r.OriginURL)
	return p
}

func (s *Server) RemoveRepo(ctx context.Context, req *connect.Request[pb.RemoveRepoRequest]) (*connect.Response[pb.RemoveRepoResponse], error) {
	if req.Msg.Id == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("id is required"))
	}
	// Deleting the repo deletes every session row with it, so their worktrees
	// go first (BOS-2228). Detached: archiving kills the sessions' tmux panes,
	// which can include the caller's own.
	ctx = context.WithoutCancel(ctx)
	if err := s.archiveRepoWorktrees(ctx, req.Msg.Id, req.Msg.GetShouldDiscardFiles()); err != nil {
		return nil, err
	}

	if err := s.repos.Delete(ctx, req.Msg.Id); err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return nil, connect.NewError(connect.CodeNotFound, fmt.Errorf("repo not found: %s", req.Msg.Id))
		}
		return nil, connect.NewError(connect.CodeInternal, fmt.Errorf("remove repo: %w", err))
	}

	return connect.NewResponse(&pb.RemoveRepoResponse{}), nil
}

// archiveRepoWorktrees archives the worktree of every unarchived session of
// repoID. Without shouldDiscardFiles it first checks all of them and refuses,
// changing nothing, when any holds work (BOS-3091). It stops at the first
// failure, leaving the repo row and every remaining session row in place. With
// no lifecycle (tests and cut-down wirings) worktrees are left as before.
func (s *Server) archiveRepoWorktrees(ctx context.Context, repoID string, shouldDiscardFiles bool) error {
	if s.lifecycle == nil {
		return nil
	}
	sessions, err := s.sessions.List(ctx, repoID)
	if err != nil {
		return connect.NewError(connect.CodeInternal, fmt.Errorf("remove repo: list sessions: %w", err))
	}
	if !shouldDiscardFiles {
		if err := s.repoRemovalRefusal(ctx, sessions); err != nil {
			return err
		}
	}
	for _, sess := range sessions {
		if !s.removesWorktree(sess) {
			continue
		}
		// Asked again at the moment of removal.
		if !shouldDiscardFiles {
			if err := s.repoRemovalRefusal(ctx, []*models.Session{sess}); err != nil {
				return err
			}
		}
		if err := s.archiveForRemoval(ctx, sess.ID); err != nil {
			return connect.NewError(connect.CodeFailedPrecondition, fmt.Errorf("remove repo: session %s: %w", sess.ID, err))
		}
	}
	return nil
}

func (s *Server) UpdateRepo(ctx context.Context, req *connect.Request[pb.UpdateRepoRequest]) (*connect.Response[pb.UpdateRepoResponse], error) {
	msg := req.Msg
	if msg.Id == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("id is required"))
	}

	serveScript, err := s.repoServeScript(msg.ServeScript)
	if err != nil {
		return nil, err
	}
	params := domain.UpdateRepoParams{}
	if msg.ServeScript != nil {
		params.ServeScript = &serveScript
	}
	if msg.DisplayName != nil {
		params.DisplayName = msg.DisplayName
	}
	if msg.CanAutoMerge != nil {
		params.CanAutoMerge = msg.CanAutoMerge
	}
	if msg.CanAutoMergeDependabot != nil {
		params.CanAutoMergeDependabot = msg.CanAutoMergeDependabot
	}
	if msg.CanAutoRepair != nil {
		params.CanAutoRepair = msg.CanAutoRepair
	}
	if msg.ShouldArchiveSessionsAfterMerge != nil {
		params.ShouldArchiveSessionsAfterMerge = msg.ShouldArchiveSessionsAfterMerge
	}
	// Unset stays nil, which leaves the column alone.
	params.ShouldArchiveSessionsAfterPRClose = msg.ShouldArchiveSessionsAfterPrClose
	params.ShouldArchiveIdleSessions = msg.ShouldArchiveIdleSessions
	if msg.ShouldKeepBranchesCurrent != nil {
		params.ShouldKeepBranchesCurrent = msg.ShouldKeepBranchesCurrent
	}
	if msg.CanAutoDeleteBranches != nil {
		params.CanAutoDeleteBranches = msg.CanAutoDeleteBranches
	}
	if msg.CanAutoRotate != nil {
		params.CanAutoRotate = msg.CanAutoRotate
	}
	if msg.IsTrusted != nil {
		params.IsTrusted = msg.IsTrusted
	}
	if msg.MergeStrategy != nil {
		// Normalize at the storage boundary so an empty/unknown legacy string is
		// persisted as the default 'merge' rather than written verbatim (scanRepo
		// normalizes on read, but keep invalid values out of the column too).
		ms := models.ParseMergeStrategy(*msg.MergeStrategy)
		params.MergeStrategy = &ms
	}
	if msg.SetupScript != nil {
		if *msg.SetupScript == "" {
			// Empty string clears the setup command (set DB to NULL).
			params.SetupScript = new(*string)
		} else {
			params.SetupScript = &msg.SetupScript
		}
	}
	// Secret fields: the tri-state SecretUpdate is authoritative and wins over
	// the legacy plaintext field. UNCHANGED/UNSPECIFIED (or a nil message) leaves
	// the param nil so the stored key is never blanked on a save-without-retype.
	params.LinearAPIKey = secretUpdateToParam(msg.LinearKey, msg.LinearApiKey)
	params.SentryAPIKey = secretUpdateToParam(msg.SentryKey, msg.SentryApiKey)
	if msg.SentryOrg != nil {
		params.SentryOrg = msg.SentryOrg
	}
	if msg.WorktreeBaseDir != nil {
		// Present-but-empty is rejected rather than clearing the column: an
		// empty base is exactly the state that blocks session creation.
		dir, err := validateRepoWorktreeBaseDir(*msg.WorktreeBaseDir)
		if err != nil {
			return nil, err
		}
		params.WorktreeBaseDir = &dir
	}
	if msg.DefaultSubagentPool != nil {
		pool, err := s.validDefaultSubagentPool(ctx, msg.GetDefaultSubagentPool())
		if err != nil {
			return nil, err
		}
		params.DefaultSubagentPool = &pool
	}
	if err := setRepoMarkParams(&params, msg); err != nil {
		return nil, err
	}
	if msg.ExpectedUpdatedAt != nil {
		t := msg.ExpectedUpdatedAt.AsTime()
		params.ExpectedUpdatedAt = &t
	}
	repo, err := s.repos.Update(ctx, msg.Id, params)
	if err != nil {
		switch {
		case errors.Is(err, domain.ErrStaleRepoUpdate):
			return nil, connect.NewError(connect.CodeAborted, fmt.Errorf("repo changed since last read: %w", err))
		case errors.Is(err, domain.ErrNotFound):
			return nil, connect.NewError(connect.CodeNotFound, fmt.Errorf("repo not found: %w", err))
		default:
			return nil, connect.NewError(connect.CodeInternal, fmt.Errorf("update repo: %w", err))
		}
	}
	if changesSessionRepoFields(msg) {
		s.republishRepoSessions(ctx, repo.ID)
	}

	return connect.NewResponse(&pb.UpdateRepoResponse{Repo: s.liveRepoToProto(repo)}), nil
}

// setRepoMarkParams accepts "" (the default mark) or a well-formed name for
// each half of a repository's mark. It does not check the name against this
// daemon's own palette, so a newer client's choice survives an older daemon;
// anything that is not a name, a hex colour included, is refused.
func setRepoMarkParams(params *domain.UpdateRepoParams, msg *pb.UpdateRepoRequest) error {
	if msg.MarkColor != nil && !repomark.IsStorable(*msg.MarkColor) {
		return connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("mark_color %q is not a color name", *msg.MarkColor))
	}
	if msg.MarkIcon != nil && !repomark.IsStorable(*msg.MarkIcon) {
		return connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("mark_icon %q is not an icon name", *msg.MarkIcon))
	}
	params.MarkColor, params.MarkIcon = msg.MarkColor, msg.MarkIcon
	return nil
}

// changesSessionRepoFields reports whether an update touches a repo field the
// session projection carries: display name, serve command or mark.
func changesSessionRepoFields(msg *pb.UpdateRepoRequest) bool {
	return msg.ServeScript != nil || msg.DisplayName != nil || msg.MarkColor != nil || msg.MarkIcon != nil
}

// republishRepoSessions resends a repo's active sessions upstream after a
// change to a repo field the session projection carries, so the web sees it
// without waiting for an unrelated session change.
func (s *Server) republishRepoSessions(ctx context.Context, repoID string) {
	if s.onSessionUpdated == nil || s.sessions == nil {
		return
	}
	sessions, err := s.sessions.ListActive(ctx, repoID)
	if err != nil {
		s.logger.Warn().Err(err).Str("repo_id", repoID).Msg("list sessions to republish after repo update")
		return
	}
	ids := make([]string, 0, len(sessions))
	for _, sess := range sessions {
		ids = append(ids, sess.ID)
	}
	s.notifySessionIDsUpdated(ctx, ids)
}

// secretUpdateToParam translates a tri-state SecretUpdate into an
// UpdateRepoParams secret pointer, falling back to the legacy plaintext field.
//   - SET   → &value (write the provided secret; "" when no value is supplied)
//   - CLEAR → pointer to "" (clear the stored key)
//   - UNCHANGED/UNSPECIFIED or a nil message → the legacy field (nil = no write)
//
// The SecretUpdate therefore wins over the legacy field whenever it carries an
// actionable SET/CLEAR; only an absent or UNCHANGED action defers to legacy.
func secretUpdateToParam(su *pb.SecretUpdate, legacy *string) *string {
	if su != nil {
		switch su.GetAction() {
		case pb.SecretAction_SECRET_ACTION_SET:
			v := su.GetValue()
			return &v
		case pb.SecretAction_SECRET_ACTION_CLEAR:
			empty := ""
			return &empty
		case pb.SecretAction_SECRET_ACTION_UNSPECIFIED, pb.SecretAction_SECRET_ACTION_UNCHANGED:
			// Defer to the legacy field below (no actionable secret mutation).
		}
	}
	return legacy
}

// GetRepoSettings returns the web-safe, secret-masked settings for a repo. The
// response carries has_linear_key/has_sentry_key booleans and the non-secret
// sentry_org — never the plaintext key material — plus updated_at as the
// optimistic-concurrency token the client echoes back on the next UpdateRepo.
func (s *Server) GetRepoSettings(ctx context.Context, req *connect.Request[pb.GetRepoSettingsRequest]) (*connect.Response[pb.GetRepoSettingsResponse], error) {
	if req.Msg.Id == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("id is required"))
	}

	repo, err := s.repos.Get(ctx, req.Msg.Id)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return nil, connect.NewError(connect.CodeNotFound, fmt.Errorf("repo not found: %w", err))
		}
		return nil, connect.NewError(connect.CodeInternal, fmt.Errorf("get repo: %w", err))
	}

	return connect.NewResponse(&pb.GetRepoSettingsResponse{Settings: repoToRepoSettings(repo)}), nil
}

func (s *Server) repoServeScript(value *string) (*string, error) {
	if value == nil || *value == "" {
		return nil, nil
	}
	if s.validateRepoScript == nil {
		return nil, connect.NewError(connect.CodeInternal, fmt.Errorf("repo script validator is not configured"))
	}
	if err := s.validateRepoScript(*value); err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("serve_script: %w", err))
	}
	return value, nil
}
