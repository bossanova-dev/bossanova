package main

import (
	"context"
	"errors"
	"path/filepath"
	"time"

	"github.com/rs/zerolog"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/recurser/bossalib/contract/plugin/agenterr"
	"github.com/recurser/bossalib/contract/plugin/agentruntime"
	"github.com/recurser/bossalib/contract/plugin/agentturns"
	sharedplugin "github.com/recurser/bossalib/contract/plugin/plugin"
	"github.com/recurser/bossalib/contract/plugin/plugin/hostclient"
	"github.com/recurser/bossalib/contract/plugin/userturn"
	"github.com/recurser/bossalib/contract/plugin/workdirs"
	bossanovav1 "github.com/recurser/bossalib/gen/bossanova/v1"
)

const (
	pluginName    = "grok"
	pluginVersion = "1"
)

// Server implements AgentRunnerService for grok.
type Server struct {
	bossanovav1.UnimplementedAgentRunnerServiceServer
	host   hostclient.Client
	logger zerolog.Logger
	runner *Runner
	store  grokStore
}

func newServer(host hostclient.Client, logger zerolog.Logger, runnerOpts ...Option) *Server {
	return &Server{host: host, logger: logger, runner: NewRunner(logger, runnerOpts...), store: newGrokStore()}
}

func (s *Server) GetInfo(_ context.Context, _ *bossanovav1.AgentRunnerServiceGetInfoRequest) (*bossanovav1.AgentRunnerServiceGetInfoResponse, error) {
	return &bossanovav1.AgentRunnerServiceGetInfoResponse{Info: &bossanovav1.PluginInfo{
		Name:         pluginName,
		Version:      pluginVersion,
		Capabilities: []string{"agent_runner"},
		UserSettings: []*bossanovav1.UserSetting{
			{
				Key:          "dangerously_skip_permissions",
				Label:        "Skip permission prompts",
				Description:  "Run Grok with --always-approve. Use only in trusted worktrees.",
				Type:         bossanovav1.UserSettingType_USER_SETTING_TYPE_BOOL,
				DefaultValue: "false",
			},
			{
				Key:           "permission_mode",
				Label:         "Permission mode",
				Description:   "What Grok asks about before it acts. Empty uses Grok's own setting.",
				Type:          bossanovav1.UserSettingType_USER_SETTING_TYPE_ENUM,
				AllowedValues: append([]string{""}, grokPermissionModes...),
			},
			{
				Key:         "model",
				Label:       "Model",
				Description: "Used when a chat doesn't choose its own model. Empty uses Grok's default.",
				Type:        bossanovav1.UserSettingType_USER_SETTING_TYPE_STRING,
			},
			{
				Key:         "effort",
				Label:       "Reasoning effort",
				Description: "Used when a chat doesn't choose its own effort. Empty uses the model's default.",
				Type:        bossanovav1.UserSettingType_USER_SETTING_TYPE_STRING,
			},
		},
	}}, nil
}

// StartAgentRun detaches the run from the RPC context, which gRPC cancels on
// return and would otherwise SIGTERM the new process.
func (s *Server) StartAgentRun(_ context.Context, req *bossanovav1.StartAgentRunRequest) (*bossanovav1.StartAgentRunResponse, error) {
	if err := requireTrustedProject(req.GetProjectTrust()); err != nil {
		return nil, err
	}
	id, err := s.runner.startRun(context.Background(), s.store, req)
	if err != nil {
		return nil, status.Errorf(codes.Internal, "start run: %v", err)
	}
	return &bossanovav1.StartAgentRunResponse{SessionId: id}, nil
}

func (s *Server) StopRun(_ context.Context, req *bossanovav1.StopAgentRunRequest) (*bossanovav1.StopAgentRunResponse, error) {
	if err := s.runner.stop(req.GetSessionId()); err != nil {
		return nil, status.Errorf(codes.NotFound, "stop run: %v", err)
	}
	return &bossanovav1.StopAgentRunResponse{}, nil
}

func (s *Server) IsRunning(_ context.Context, req *bossanovav1.IsAgentRunningRequest) (*bossanovav1.IsAgentRunningResponse, error) {
	return &bossanovav1.IsAgentRunningResponse{Running: s.runner.isRunning(req.GetSessionId())}, nil
}

func (s *Server) ExitStatus(_ context.Context, req *bossanovav1.AgentExitStatusRequest) (*bossanovav1.AgentExitStatusResponse, error) {
	if s.runner.isRunning(req.GetSessionId()) {
		return &bossanovav1.AgentExitStatusResponse{IsComplete: false}, nil
	}
	resp := &bossanovav1.AgentExitStatusResponse{IsComplete: true}
	err := s.runner.exitError(req.GetSessionId())
	if err == nil {
		return resp, nil
	}
	resp.ExitError = err.Error()
	var limit agenterr.ErrUsageLimited
	var kind string
	switch {
	case errors.Is(err, ErrAuthRequired):
		kind = agenterr.KindAuthInvalidated.String()
	case errors.As(err, &limit):
		kind = agenterr.KindUsageExhausted.String()
		if !limit.ResetAt.IsZero() {
			resp.ResetAt = timestamppb.New(limit.ResetAt)
		}
	case errors.As(err, new(agenterr.ErrRateLimited)):
		kind = agenterr.KindRateLimited.String()
	default:
		return resp, nil
	}
	resp.FailureClass = &kind
	return resp, nil
}

// ConfigureFinalizeHook reports unsupported, so bossd polls ExitStatus. Grok
// reads hooks only from files in its home folder or the repository, so a hook
// for one run would mean writing into one of those.
func (s *Server) ConfigureFinalizeHook(_ context.Context, _ *bossanovav1.ConfigureFinalizeHookRequest) (*bossanovav1.ConfigureFinalizeHookResponse, error) {
	return &bossanovav1.ConfigureFinalizeHookResponse{IsSupported: false}, nil
}

func (s *Server) RemoveAgentRunHook(_ context.Context, _ *bossanovav1.RemoveAgentRunHookRequest) (*bossanovav1.RemoveAgentRunHookResponse, error) {
	return &bossanovav1.RemoveAgentRunHookResponse{IsSupported: false}, nil
}

func (s *Server) BuildInteractiveCommand(_ context.Context, req *bossanovav1.BuildInteractiveCommandRequest) (*bossanovav1.BuildInteractiveCommandResponse, error) {
	if err := requireTrustedProject(req.GetProjectTrust()); err != nil {
		return nil, err
	}
	return s.runner.buildInteractiveCommand(s.store, req)
}

// ResolveInteractiveSessionID answers with the id bossd chose, which every
// launch passes to grok.
func (s *Server) ResolveInteractiveSessionID(_ context.Context, req *bossanovav1.ResolveInteractiveSessionIDRequest) (*bossanovav1.ResolveInteractiveSessionIDResponse, error) {
	path, ok := s.store.transcriptPath(req.GetRequestedSessionId())
	if !ok {
		return &bossanovav1.ResolveInteractiveSessionIDResponse{Reason: "grok has not started this session yet"}, nil
	}
	return &bossanovav1.ResolveInteractiveSessionIDResponse{Found: true, SessionId: req.GetRequestedSessionId(), TranscriptPath: path}, nil
}

// ListIgnoredDirtyFiles is empty: the plugin writes nothing into a worktree.
func (s *Server) ListIgnoredDirtyFiles(_ context.Context, _ *bossanovav1.ListIgnoredDirtyFilesRequest) (*bossanovav1.ListIgnoredDirtyFilesResponse, error) {
	return &bossanovav1.ListIgnoredDirtyFilesResponse{Paths: []string{}}, nil
}

// GetChatTitle is the title grok gave the session, or the first thing the user
// said until it has one. Only a title the user typed with /rename is explicit.
func (s *Server) GetChatTitle(_ context.Context, req *bossanovav1.GetChatTitleRequest) (*bossanovav1.GetChatTitleResponse, error) {
	resp := &bossanovav1.GetChatTitleResponse{Supported: true}
	summary := s.store.summary(req.GetSessionId())
	title := summary.GeneratedTitle
	resp.Explicit = summary.TitleIsManual && title != ""
	if title == "" {
		if path, ok := s.store.transcriptPath(req.GetSessionId()); ok {
			title = firstUserMessage(path)
		}
	}
	resp.Title = userturn.Title(title)
	return resp, nil
}

// SuggestPRTitle has no opinion for an untrusted repository, because the
// one-shot would load the repository's own grok configuration.
func (s *Server) SuggestPRTitle(ctx context.Context, req *bossanovav1.SuggestPRTitleRequest) (*bossanovav1.SuggestPRTitleResponse, error) {
	if !req.GetShouldTrustProjectConfig() {
		return &bossanovav1.SuggestPRTitleResponse{Supported: false}, nil
	}
	title, err := s.runner.suggestPRTitle(ctx, req)
	if err != nil {
		s.logger.Warn().Err(err).Msg("grok SuggestPRTitle failed; daemon will fall back to its deterministic title")
	}
	return &bossanovav1.SuggestPRTitleResponse{Supported: title != "", Title: title}, nil
}

// HasQuestionPrompt also counts the sign-in screen, which only the person can
// clear. The folder trust question blocks input without being one to answer:
// every launch passes --trust, so it means that failed.
func (s *Server) HasQuestionPrompt(_ context.Context, req *bossanovav1.HasQuestionPromptRequest) (*bossanovav1.HasQuestionPromptResponse, error) {
	p := readPane(req.GetPaneContent())
	hasPrompt := p.isAsking() || p.isSignIn()
	return &bossanovav1.HasQuestionPromptResponse{HasPrompt: hasPrompt, BlocksInput: hasPrompt || p.isTrustPrompt()}, nil
}

func (s *Server) HasWorkingIndicator(_ context.Context, req *bossanovav1.HasWorkingIndicatorRequest) (*bossanovav1.HasWorkingIndicatorResponse, error) {
	return &bossanovav1.HasWorkingIndicatorResponse{IsWorking: readPane(req.GetPaneContent()).isWorking()}, nil
}

func (s *Server) DetectUsageLimit(_ context.Context, req *bossanovav1.DetectUsageLimitRequest) (*bossanovav1.DetectUsageLimitResponse, error) {
	isLimited, resetAt := readPane(req.GetPaneContent()).usageLimit(time.Now())
	resp := &bossanovav1.DetectUsageLimitResponse{Limited: isLimited}
	if resetAt != nil {
		resp.ResetAt = timestamppb.New(*resetAt)
	}
	return resp, nil
}

// ProbeRateLimit reads the plan usage of the account credential_env selects.
// An empty overlay names no account, and any failure reports UNSUPPORTED so a
// broken probe never blocks work.
func (s *Server) ProbeRateLimit(ctx context.Context, req *bossanovav1.ProbeRateLimitRequest) (*bossanovav1.ProbeRateLimitResponse, error) {
	unsupported := &bossanovav1.ProbeRateLimitResponse{Status: &bossanovav1.RateLimitStatus{
		Status: bossanovav1.RateLimitPlanStatus_RATE_LIMIT_PLAN_STATUS_UNSUPPORTED,
	}}
	if len(req.GetCredentialEnv()) == 0 {
		return unsupported, nil
	}
	st, err := s.runner.probeUsage(ctx, req.GetCredentialEnv())
	if err != nil {
		s.logger.Warn().Err(err).Msg("grok usage probe failed")
		return unsupported, nil
	}
	return &bossanovav1.ProbeRateLimitResponse{Status: st}, nil
}

func (s *Server) LastTurnIsUser(_ context.Context, req *bossanovav1.LastTurnIsUserRequest) (*bossanovav1.LastTurnIsUserResponse, error) {
	records, _ := s.recentRecords(req.GetAgentSessionId())
	return &bossanovav1.LastTurnIsUserResponse{IsUser: lastTurnIsUser(records)}, nil
}

func (s *Server) TranscriptExists(_ context.Context, req *bossanovav1.TranscriptExistsRequest) (*bossanovav1.TranscriptExistsResponse, error) {
	path, ok := s.store.transcriptPath(req.GetAgentSessionId())
	if !ok || !agentruntime.NonEmptyFile(path) {
		return &bossanovav1.TranscriptExistsResponse{}, nil
	}
	return agentruntime.JSONLTranscriptFound(req, path, lineTime)
}

func (s *Server) ReadTranscript(_ context.Context, req *bossanovav1.ReadTranscriptRequest) (*bossanovav1.ReadTranscriptResponse, error) {
	path, ok := s.store.transcriptPath(req.GetAgentSessionId())
	if !ok || !agentruntime.NonEmptyFile(path) {
		return &bossanovav1.ReadTranscriptResponse{}, nil
	}
	revision := agentruntime.FileRevision(path, filepath.Join(filepath.Dir(path), planFile))
	if revision != "" && revision == req.GetKnownRevision() {
		return &bossanovav1.ReadTranscriptResponse{Revision: revision}, nil
	}
	c, err := readConversation(path, req.GetWorkDir(), req.GetShouldIncludeActivity(), 0)
	if err != nil {
		return nil, status.Errorf(codes.Internal, "read transcript: %v", err)
	}
	read := agentturns.Answer(c.messages, req)
	return &bossanovav1.ReadTranscriptResponse{
		Messages:             read.Messages,
		FinalAssistantText:   c.finalAssistant,
		Exists:               true,
		LastTurnErrorMessage: c.turnError,
		Revision:             revision,
		HasAgentTurns:        read.HasAgentTurns, HasPersonTurns: read.HasPersonTurns,
	}, nil
}

func (s *Server) ProbeProgressLiveness(_ context.Context, req *bossanovav1.ProbeProgressLivenessRequest) (*bossanovav1.ProbeProgressLivenessResponse, error) {
	records, _ := s.recentRecords(req.GetAgentSessionId())
	p, ok := lastProgress(records)
	if !ok {
		return &bossanovav1.ProbeProgressLivenessResponse{Phase: bossanovav1.AgentProgressPhase_AGENT_PROGRESS_PHASE_UNKNOWN}, nil
	}
	resp := &bossanovav1.ProbeProgressLivenessResponse{LastProgressAt: timestamppb.New(p.at), Phase: p.phase, IsKnown: true}
	if !p.assistantAt.IsZero() {
		resp.LastAssistantMessageAt = timestamppb.New(p.assistantAt)
	}
	return resp, nil
}

func (s *Server) recentRecords(sessionID string) ([]record, error) {
	path, ok := s.store.transcriptPath(sessionID)
	if !ok {
		return nil, nil
	}
	return readTail(path)
}

func (s *Server) ListRecentWorkDirs(ctx context.Context, req *bossanovav1.ListRecentWorkDirsRequest) (*bossanovav1.ListRecentWorkDirsResponse, error) {
	ctx, cancel := context.WithTimeout(ctx, sharedplugin.AgentWorkDirScanTimeout)
	defer cancel()
	collector := workdirs.NewCollector(req.GetExcludedPathPrefixes())
	isTruncated := s.store.recentWorkDirs(ctx, collector)
	return collector.Response(workdirs.Limit(req.GetMaxCount()), isTruncated), nil
}

func (s *Server) RotationCapability(_ context.Context, _ *bossanovav1.RotationCapabilityRequest) (*bossanovav1.RotationCapabilityResponse, error) {
	return &bossanovav1.RotationCapabilityResponse{SupportsRotation: true, AuthKind: bossanovav1.AuthKind_AUTH_KIND_HOME_DIR}, nil
}

// MaterializeAgentAccount writes an account's stored auth.json where grok reads
// one when its home folder is moved. The blob is NEVER logged. bossd's own
// launches point GROK_AUTH_PATH at the file instead, which keeps the user's
// sessions, folder trust and MCP servers.
func (s *Server) MaterializeAgentAccount(_ context.Context, req *bossanovav1.MaterializeAgentAccountRequest) (*bossanovav1.MaterializeAgentAccountResponse, error) {
	return &bossanovav1.MaterializeAgentAccountResponse{
		Files:         []*bossanovav1.MaterializedFile{{RelativePath: "auth.json", Content: req.GetCredentialBlob(), Mode: 0o600}},
		HomeDirEnvKey: "GROK_HOME",
	}, nil
}
