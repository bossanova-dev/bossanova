package main

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/rs/zerolog"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/recurser/bossalib/contract/plugin/agenterr"
	"github.com/recurser/bossalib/contract/plugin/agentruntime"
	"github.com/recurser/bossalib/contract/plugin/agentturns"
	sharedplugin "github.com/recurser/bossalib/contract/plugin/plugin"
	"github.com/recurser/bossalib/contract/plugin/userturn"
	"github.com/recurser/bossalib/contract/plugin/workdirs"
	bossanovav1 "github.com/recurser/bossalib/gen/bossanova/v1"

	"github.com/recurser/bossd-plugin-acp/internal/client"
	"github.com/recurser/bossd-plugin-acp/internal/state"
)

const pluginVersion = "1"

// Server implements AgentRunnerService for one ACP agent. RPCs it leaves out
// have no answer in the protocol.
type Server struct {
	bossanovav1.UnimplementedAgentRunnerServiceServer
	logger zerolog.Logger
	runner *runner
	// refresh reads the model list again, once for each time the plugin starts.
	refresh sync.Once
}

func newServer(logger zerolog.Logger, cfg config, extra ...agentruntime.Option) *Server {
	return &Server{logger: logger, runner: newRunner(logger, cfg, extra...)}
}

func (s *Server) GetInfo(context.Context, *bossanovav1.AgentRunnerServiceGetInfoRequest) (*bossanovav1.AgentRunnerServiceGetInfoResponse, error) {
	name := s.runner.agent.Title()
	text := func(key, label, description string) *bossanovav1.UserSetting {
		return &bossanovav1.UserSetting{Key: key, Label: label, Description: description, Type: bossanovav1.UserSettingType_USER_SETTING_TYPE_STRING}
	}
	return &bossanovav1.AgentRunnerServiceGetInfoResponse{Info: &bossanovav1.PluginInfo{
		Name:         s.runner.agent.Name,
		Version:      pluginVersion,
		Capabilities: []string{"agent_runner"},
		UserSettings: []*bossanovav1.UserSetting{
			{
				Key:          "dangerously_skip_permissions",
				Label:        "Skip permission prompts",
				Description:  "Allow everything " + name + " asks to do. Use only in trusted worktrees.",
				Type:         bossanovav1.UserSettingType_USER_SETTING_TYPE_BOOL,
				DefaultValue: "false",
			},
			text("mode", "Mode", "The mode "+name+" starts in, by the agent's own name for it. Empty uses its own setting."),
			text("model", "Model", "Used when a chat doesn't choose its own model. Empty uses "+name+"'s default."),
			text("effort", "Reasoning effort", "Used when a chat doesn't choose its own effort. Empty uses the model's default."),
		},
	}}, nil
}

// requireTrusted refuses a repository the person has not trusted. The protocol
// has no way to tell an agent to leave the repository's own settings alone.
func (s *Server) requireTrusted(decision bossanovav1.ProjectTrustDecision) error {
	switch decision {
	case bossanovav1.ProjectTrustDecision_PROJECT_TRUST_DECISION_UNSPECIFIED,
		bossanovav1.ProjectTrustDecision_PROJECT_TRUST_DECISION_GRANT:
		return nil
	case bossanovav1.ProjectTrustDecision_PROJECT_TRUST_DECISION_REVOKE,
		bossanovav1.ProjectTrustDecision_PROJECT_TRUST_DECISION_DENY:
		return status.Errorf(codes.FailedPrecondition,
			"%s cannot run an untrusted repository: it may load the repository's own hooks and MCP servers. Trust the repository in its Bossanova settings first", s.runner.agent.Title())
	default:
		return status.Errorf(codes.InvalidArgument, "unknown project trust decision %d", decision)
	}
}

// StartAgentRun detaches the run from the RPC context, which gRPC cancels on
// return and would otherwise SIGTERM the new process.
func (s *Server) StartAgentRun(_ context.Context, req *bossanovav1.StartAgentRunRequest) (*bossanovav1.StartAgentRunResponse, error) {
	if err := s.requireTrusted(req.GetProjectTrust()); err != nil {
		return nil, err
	}
	id, err := s.runner.startRun(context.Background(), req)
	if err != nil {
		return nil, status.Errorf(codes.Internal, "start run: %v", err)
	}
	return &bossanovav1.StartAgentRunResponse{SessionId: id}, nil
}

func (s *Server) StopRun(_ context.Context, req *bossanovav1.StopAgentRunRequest) (*bossanovav1.StopAgentRunResponse, error) {
	if err := s.runner.Stop(s.runner.runKey(req.GetSessionId())); err != nil {
		return nil, status.Errorf(codes.NotFound, "stop run: %v", err)
	}
	return &bossanovav1.StopAgentRunResponse{}, nil
}

func (s *Server) IsRunning(_ context.Context, req *bossanovav1.IsAgentRunningRequest) (*bossanovav1.IsAgentRunningResponse, error) {
	return &bossanovav1.IsAgentRunningResponse{Running: s.runner.IsRunning(s.runner.runKey(req.GetSessionId()))}, nil
}

func (s *Server) ExitStatus(_ context.Context, req *bossanovav1.AgentExitStatusRequest) (*bossanovav1.AgentExitStatusResponse, error) {
	if s.runner.IsRunning(s.runner.runKey(req.GetSessionId())) {
		return &bossanovav1.AgentExitStatusResponse{IsComplete: false}, nil
	}
	resp := &bossanovav1.AgentExitStatusResponse{IsComplete: true}
	err := s.runner.exitError(req.GetSessionId())
	if err == nil {
		return resp, nil
	}
	resp.ExitError = err.Error()
	var limit agenterr.ErrUsageLimited
	if errors.As(err, &limit) {
		kind := agenterr.KindUsageExhausted.String()
		resp.FailureClass = &kind
		if !limit.ResetAt.IsZero() {
			resp.ResetAt = timestamppb.New(limit.ResetAt)
		}
	}
	return resp, nil
}

// ConfigureFinalizeHook arms the client to tell bossd when a turn ends with
// nothing left to do.
func (s *Server) ConfigureFinalizeHook(_ context.Context, req *bossanovav1.ConfigureFinalizeHookRequest) (*bossanovav1.ConfigureFinalizeHookResponse, error) {
	path := "finalize/" + req.GetSessionId()
	if id := req.GetAgentSessionId(); id != "" {
		path = "agent-run-complete/" + id
	}
	err := s.runner.dir.SaveHook(req.GetWorkDir(), state.Hook{
		URL:    fmt.Sprintf("http://127.0.0.1:%d/hooks/%s", req.GetHookPort(), path),
		Token:  req.GetHookToken(),
		ChatID: req.GetAgentSessionId(),
	})
	if err != nil {
		return nil, status.Errorf(codes.Internal, "save hook: %v", err)
	}
	return &bossanovav1.ConfigureFinalizeHookResponse{IsSupported: true}, nil
}

func (s *Server) RemoveAgentRunHook(_ context.Context, req *bossanovav1.RemoveAgentRunHookRequest) (*bossanovav1.RemoveAgentRunHookResponse, error) {
	if err := s.runner.dir.RemoveHook(req.GetWorkDir(), req.GetAgentSessionId()); err != nil {
		return nil, status.Errorf(codes.Internal, "remove hook: %v", err)
	}
	return &bossanovav1.RemoveAgentRunHookResponse{IsSupported: true}, nil
}

func (s *Server) BuildInteractiveCommand(_ context.Context, req *bossanovav1.BuildInteractiveCommandRequest) (*bossanovav1.BuildInteractiveCommandResponse, error) {
	if err := s.requireTrusted(req.GetProjectTrust()); err != nil {
		return nil, err
	}
	return s.runner.buildInteractiveCommand(req)
}

// ResolveInteractiveSessionID answers with the id bossd chose, which names the
// chat's own records.
func (s *Server) ResolveInteractiveSessionID(_ context.Context, req *bossanovav1.ResolveInteractiveSessionIDRequest) (*bossanovav1.ResolveInteractiveSessionIDResponse, error) {
	chat, ok := s.runner.dir.Chat(req.GetRequestedSessionId())
	if !ok || !agentruntime.NonEmptyFile(chat.TranscriptPath()) {
		return &bossanovav1.ResolveInteractiveSessionIDResponse{Reason: "the agent has not started this chat yet"}, nil
	}
	return &bossanovav1.ResolveInteractiveSessionIDResponse{Found: true, SessionId: chat.ID, TranscriptPath: chat.TranscriptPath()}, nil
}

// ListIgnoredDirtyFiles is empty: the plugin writes nothing into a worktree.
func (s *Server) ListIgnoredDirtyFiles(context.Context, *bossanovav1.ListIgnoredDirtyFilesRequest) (*bossanovav1.ListIgnoredDirtyFilesResponse, error) {
	return &bossanovav1.ListIgnoredDirtyFilesResponse{Paths: []string{}}, nil
}

// GetChatTitle is the agent's own title for the chat, or the first thing the
// person said until it has one.
func (s *Server) GetChatTitle(_ context.Context, req *bossanovav1.GetChatTitleRequest) (*bossanovav1.GetChatTitleResponse, error) {
	resp := &bossanovav1.GetChatTitleResponse{Supported: true}
	chat, ok := s.runner.dir.Chat(req.GetSessionId())
	if !ok {
		return resp, nil
	}
	title := chat.Meta().Title
	if title == "" {
		if c, err := readConversation(chat, false, 0); err == nil {
			for _, m := range c.messages {
				if m.GetRole() == "user" {
					title = m.GetText()
					break
				}
			}
		}
	}
	resp.Title = userturn.Title(title)
	return resp, nil
}

// SuggestPRTitle has no opinion for an untrusted repository, because the
// agent would load the repository's own settings.
func (s *Server) SuggestPRTitle(ctx context.Context, req *bossanovav1.SuggestPRTitleRequest) (*bossanovav1.SuggestPRTitleResponse, error) {
	if !req.GetShouldTrustProjectConfig() {
		return &bossanovav1.SuggestPRTitleResponse{Supported: false}, nil
	}
	title, err := s.runner.suggestPRTitle(ctx, req)
	if err != nil {
		s.logger.Warn().Err(err).Msg("ACP SuggestPRTitle failed; daemon will fall back to its deterministic title")
	}
	return &bossanovav1.SuggestPRTitleResponse{Supported: title != "", Title: title}, nil
}

func (s *Server) question(pane []byte) (string, state.Question, bool) {
	code, ok := questionCode(pane)
	if !ok {
		return "", state.Question{}, false
	}
	q, ok := s.runner.dir.Pending(code)
	return code, q, ok
}

func (s *Server) HasQuestionPrompt(_ context.Context, req *bossanovav1.HasQuestionPromptRequest) (*bossanovav1.HasQuestionPromptResponse, error) {
	_, isAsking := questionCode(req.GetPaneContent())
	return &bossanovav1.HasQuestionPromptResponse{HasPrompt: isAsking, BlocksInput: isAsking}, nil
}

func (s *Server) ReadQuestionMenu(_ context.Context, req *bossanovav1.ReadQuestionMenuRequest) (*bossanovav1.ReadQuestionMenuResponse, error) {
	code, q, ok := s.question(req.GetPaneContent())
	if !ok {
		return &bossanovav1.ReadQuestionMenuResponse{}, nil
	}
	return &bossanovav1.ReadQuestionMenuResponse{Question: chatQuestion(code, q)}, nil
}

func (s *Server) PlanQuestionAnswer(_ context.Context, req *bossanovav1.PlanQuestionAnswerRequest) (*bossanovav1.PlanQuestionAnswerResponse, error) {
	code, q, ok := s.question(req.GetPaneContent())
	if !ok || req.GetQuestionId() != questionIDPrefix+code {
		return &bossanovav1.PlanQuestionAnswerResponse{Reason: "the chat has moved past this question"}, nil
	}
	return planAnswer(code, q, req), nil
}

func (s *Server) HasWorkingIndicator(_ context.Context, req *bossanovav1.HasWorkingIndicatorRequest) (*bossanovav1.HasWorkingIndicatorResponse, error) {
	return &bossanovav1.HasWorkingIndicatorResponse{IsWorking: isWorking(req.GetPaneContent())}, nil
}

func (s *Server) DetectUsageLimit(_ context.Context, req *bossanovav1.DetectUsageLimitRequest) (*bossanovav1.DetectUsageLimitResponse, error) {
	isLimited, resetsAt := usageLimit(req.GetPaneContent())
	resp := &bossanovav1.DetectUsageLimitResponse{Limited: isLimited}
	if !resetsAt.IsZero() {
		resp.ResetAt = timestamppb.New(resetsAt)
	}
	return resp, nil
}

// LastTurnIsUser is what bossd asks to tell a question still on screen from one
// already answered. This client takes a question down as it is answered, so one
// on screen always waits, even when the agent asked before it said anything.
func (s *Server) LastTurnIsUser(context.Context, *bossanovav1.LastTurnIsUserRequest) (*bossanovav1.LastTurnIsUserResponse, error) {
	return &bossanovav1.LastTurnIsUserResponse{}, nil
}

// records visits a chat's records. A chat with none is not an error.
func (s *Server) records(id string, visit func(state.Record)) error {
	chat, ok := s.runner.dir.Chat(id)
	if !ok {
		return nil
	}
	if err := chat.ReadTranscript(visit); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

func (s *Server) TranscriptExists(_ context.Context, req *bossanovav1.TranscriptExistsRequest) (*bossanovav1.TranscriptExistsResponse, error) {
	chat, ok := s.runner.dir.Chat(req.GetAgentSessionId())
	if !ok || !agentruntime.NonEmptyFile(chat.TranscriptPath()) {
		return &bossanovav1.TranscriptExistsResponse{}, nil
	}
	return agentruntime.TranscriptFound(req, func(text string, from, until time.Time) (time.Time, error) {
		return firstMention(chat, text, from, until)
	})
}

func (s *Server) ReadTranscript(_ context.Context, req *bossanovav1.ReadTranscriptRequest) (*bossanovav1.ReadTranscriptResponse, error) {
	chat, ok := s.runner.dir.Chat(req.GetAgentSessionId())
	if !ok || !agentruntime.NonEmptyFile(chat.TranscriptPath()) {
		return &bossanovav1.ReadTranscriptResponse{}, nil
	}
	revision := agentruntime.FileRevision(chat.TranscriptPath())
	if revision != "" && revision == req.GetKnownRevision() {
		return &bossanovav1.ReadTranscriptResponse{Revision: revision}, nil
	}
	c, err := readConversation(chat, req.GetShouldIncludeActivity(), 0)
	if err != nil {
		return nil, status.Errorf(codes.Internal, "read transcript: %v", err)
	}
	read := agentturns.Answer(c.messages, req)
	return &bossanovav1.ReadTranscriptResponse{
		Messages: read.Messages, FinalAssistantText: c.finalAssistant, Exists: true, LastTurnErrorMessage: c.turnError,
		Revision: revision, HasAgentTurns: read.HasAgentTurns, HasPersonTurns: read.HasPersonTurns,
	}, nil
}

func (s *Server) ProbeProgressLiveness(_ context.Context, req *bossanovav1.ProbeProgressLivenessRequest) (*bossanovav1.ProbeProgressLivenessResponse, error) {
	var p progress
	if err := s.records(req.GetAgentSessionId(), p.add); err != nil || p.at.IsZero() {
		return &bossanovav1.ProbeProgressLivenessResponse{Phase: bossanovav1.AgentProgressPhase_AGENT_PROGRESS_PHASE_UNKNOWN}, nil
	}
	resp := &bossanovav1.ProbeProgressLivenessResponse{LastProgressAt: timestamppb.New(p.at), Phase: p.phase, IsKnown: true}
	if !p.assistantAt.IsZero() {
		resp.LastAssistantMessageAt = timestamppb.New(p.assistantAt)
	}
	return resp, nil
}

func (s *Server) TallyAgentRunUsage(_ context.Context, req *bossanovav1.TallyAgentRunUsageRequest) (*bossanovav1.TallyAgentRunUsageResponse, error) {
	chat, ok := s.runner.dir.Chat(req.GetAgentSessionId())
	if !ok || !agentruntime.NonEmptyFile(chat.TranscriptPath()) {
		return &bossanovav1.TallyAgentRunUsageResponse{}, nil
	}
	u := usage{calls: map[string]struct{}{}}
	if req.GetSince().IsValid() {
		u.since = req.GetSince().AsTime()
	}
	if req.GetUntil().IsValid() {
		u.until = req.GetUntil().AsTime()
	}
	if err := chat.ReadTranscript(u.add); err != nil {
		return nil, status.Errorf(codes.Internal, "tally transcript usage: %v", err)
	}
	resp := &bossanovav1.TallyAgentRunUsageResponse{
		IsKnown: true, ModelCallCount: u.turns, ToolCallCount: int64(len(u.calls)),
		OutputTokenCount: u.output, ReasoningTokenCount: u.reasoning,
	}
	if !u.lastOutputAt.IsZero() {
		resp.LastOutputAt = timestamppb.New(u.lastOutputAt)
	}
	return resp, nil
}

// RotationCapability reports none: an ACP agent keeps its own login.
func (s *Server) RotationCapability(context.Context, *bossanovav1.RotationCapabilityRequest) (*bossanovav1.RotationCapabilityResponse, error) {
	return &bossanovav1.RotationCapabilityResponse{SupportsRotation: false}, nil
}

// ListModels answers with what the agent offered last, which can take many
// seconds to ask again, and brings that up to date behind it.
func (s *Server) ListModels(ctx context.Context, _ *bossanovav1.ListModelsRequest) (*bossanovav1.ListModelsResponse, error) {
	if saved, ok := s.runner.dir.Options(); ok {
		s.refresh.Do(func() {
			go func() {
				ctx, cancel := context.WithTimeout(context.Background(), titleTimeout)
				defer cancel()
				if _, err := s.runner.probe(ctx); err != nil {
					s.logger.Warn().Err(err).Msg("could not refresh ACP model list")
				}
			}()
		})
		return &bossanovav1.ListModelsResponse{Models: s.runner.models(saved)}, nil
	}
	p, err := s.runner.probe(ctx)
	if err != nil {
		return nil, status.Errorf(codes.Unavailable, "read models: %v", err)
	}
	return &bossanovav1.ListModelsResponse{Models: s.runner.models(p.Options)}, nil
}

func (s *Server) CheckLogin(ctx context.Context, _ *bossanovav1.CheckLoginRequest) (*bossanovav1.CheckLoginResponse, error) {
	ctx, cancel := context.WithTimeout(ctx, sharedplugin.AgentLoginProbeTimeout)
	defer cancel()
	p, err := s.runner.probe(ctx)
	if err != nil {
		p.Login = client.LoginUnknown
	}
	switch p.Login {
	case client.SignedIn:
		return &bossanovav1.CheckLoginResponse{Status: bossanovav1.AgentLoginStatus_AGENT_LOGIN_STATUS_LOGGED_IN}, nil
	case client.SignedOut:
		return &bossanovav1.CheckLoginResponse{
			Status: bossanovav1.AgentLoginStatus_AGENT_LOGIN_STATUS_LOGGED_OUT,
			Remedy: "start a " + s.runner.agent.Title() + " chat and choose how to sign in",
		}, nil
	case client.LoginUnknown:
	}
	return &bossanovav1.CheckLoginResponse{Status: bossanovav1.AgentLoginStatus_AGENT_LOGIN_STATUS_UNKNOWN}, nil
}

func (s *Server) ListRecentWorkDirs(ctx context.Context, req *bossanovav1.ListRecentWorkDirsRequest) (*bossanovav1.ListRecentWorkDirsResponse, error) {
	c := workdirs.NewCollector(req.GetExcludedPathPrefixes())
	isTruncated := false
	for _, id := range s.runner.dir.ChatIDs() {
		if ctx.Err() != nil {
			isTruncated = true
			break
		}
		chat, ok := s.runner.dir.Chat(id)
		if !ok {
			continue
		}
		info, err := os.Stat(chat.TranscriptPath())
		if dir := strings.TrimSpace(chat.Meta().WorkDir); err == nil && dir != "" {
			c.Add(dir, info.ModTime(), 1)
		}
	}
	return c.Response(workdirs.Limit(req.GetMaxCount()), isTruncated), nil
}
