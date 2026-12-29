package agentrunnertest

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"testing/fstest"
	"time"

	"github.com/recurser/bossalib/contract/plugin/worktreefiles"
	v1 "github.com/recurser/bossalib/gen/bossanova/v1"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/timestamppb"
)

// guard-id: agent-runner-conformance

// referenceCore deliberately inherits HasWorkingIndicator so removing the
// referenceRunner implementation exercises the generated Unimplemented fallback.
type referenceCore struct {
	v1.UnimplementedAgentRunnerServiceServer
}

func (*referenceCore) GetInfo(_ context.Context, _ *v1.AgentRunnerServiceGetInfoRequest) (*v1.AgentRunnerServiceGetInfoResponse, error) {
	return &v1.AgentRunnerServiceGetInfoResponse{Info: &v1.PluginInfo{Name: "reference", Version: "1", Capabilities: []string{"agent_runner"}}}, nil
}
func (*referenceCore) PreflightHeadlessRun(_ context.Context, _ *v1.PreflightHeadlessRunRequest) (*v1.PreflightHeadlessRunResponse, error) {
	return &v1.PreflightHeadlessRunResponse{}, nil
}
func (*referenceCore) StartAgentRun(_ context.Context, _ *v1.StartAgentRunRequest) (*v1.StartAgentRunResponse, error) {
	return &v1.StartAgentRunResponse{SessionId: "provider-session"}, nil
}
func (*referenceCore) StopRun(_ context.Context, _ *v1.StopAgentRunRequest) (*v1.StopAgentRunResponse, error) {
	return &v1.StopAgentRunResponse{}, nil
}
func (*referenceCore) IsRunning(_ context.Context, _ *v1.IsAgentRunningRequest) (*v1.IsAgentRunningResponse, error) {
	return &v1.IsAgentRunningResponse{}, nil
}
func (*referenceCore) ExitStatus(_ context.Context, _ *v1.AgentExitStatusRequest) (*v1.AgentExitStatusResponse, error) {
	return &v1.AgentExitStatusResponse{IsComplete: true}, nil
}
func (*referenceCore) ConfigureFinalizeHook(_ context.Context, _ *v1.ConfigureFinalizeHookRequest) (*v1.ConfigureFinalizeHookResponse, error) {
	return &v1.ConfigureFinalizeHookResponse{}, nil
}
func (*referenceCore) RemoveAgentRunHook(_ context.Context, _ *v1.RemoveAgentRunHookRequest) (*v1.RemoveAgentRunHookResponse, error) {
	return &v1.RemoveAgentRunHookResponse{}, nil
}
func (*referenceCore) BuildInteractiveCommand(_ context.Context, _ *v1.BuildInteractiveCommandRequest) (*v1.BuildInteractiveCommandResponse, error) {
	return &v1.BuildInteractiveCommandResponse{Argv: []string{"reference-agent"}}, nil
}
func (*referenceCore) ResolveInteractiveSessionID(_ context.Context, _ *v1.ResolveInteractiveSessionIDRequest) (*v1.ResolveInteractiveSessionIDResponse, error) {
	return &v1.ResolveInteractiveSessionIDResponse{}, nil
}
func (*referenceCore) ListIgnoredDirtyFiles(_ context.Context, _ *v1.ListIgnoredDirtyFilesRequest) (*v1.ListIgnoredDirtyFilesResponse, error) {
	return &v1.ListIgnoredDirtyFilesResponse{}, nil
}
func (*referenceCore) GetChatTitle(_ context.Context, _ *v1.GetChatTitleRequest) (*v1.GetChatTitleResponse, error) {
	return &v1.GetChatTitleResponse{}, nil
}
func (*referenceCore) SuggestPRTitle(_ context.Context, _ *v1.SuggestPRTitleRequest) (*v1.SuggestPRTitleResponse, error) {
	return &v1.SuggestPRTitleResponse{}, nil
}
func (*referenceCore) HasQuestionPrompt(_ context.Context, _ *v1.HasQuestionPromptRequest) (*v1.HasQuestionPromptResponse, error) {
	return &v1.HasQuestionPromptResponse{}, nil
}
func (*referenceCore) LastTurnIsUser(_ context.Context, _ *v1.LastTurnIsUserRequest) (*v1.LastTurnIsUserResponse, error) {
	return &v1.LastTurnIsUserResponse{}, nil
}
func (*referenceCore) DetectUsageLimit(_ context.Context, _ *v1.DetectUsageLimitRequest) (*v1.DetectUsageLimitResponse, error) {
	return &v1.DetectUsageLimitResponse{}, nil
}
func (*referenceCore) ProbeRateLimit(_ context.Context, _ *v1.ProbeRateLimitRequest) (*v1.ProbeRateLimitResponse, error) {
	return &v1.ProbeRateLimitResponse{Status: &v1.RateLimitStatus{Status: v1.RateLimitPlanStatus_RATE_LIMIT_PLAN_STATUS_UNSUPPORTED}}, nil
}
func (*referenceCore) TranscriptExists(_ context.Context, _ *v1.TranscriptExistsRequest) (*v1.TranscriptExistsResponse, error) {
	return &v1.TranscriptExistsResponse{}, nil
}
func (*referenceCore) ReadTranscript(_ context.Context, _ *v1.ReadTranscriptRequest) (*v1.ReadTranscriptResponse, error) {
	return &v1.ReadTranscriptResponse{}, nil
}
func (*referenceCore) ProbeProgressLiveness(_ context.Context, _ *v1.ProbeProgressLivenessRequest) (*v1.ProbeProgressLivenessResponse, error) {
	return &v1.ProbeProgressLivenessResponse{Phase: v1.AgentProgressPhase_AGENT_PROGRESS_PHASE_UNKNOWN}, nil
}
func (*referenceCore) RotationCapability(_ context.Context, _ *v1.RotationCapabilityRequest) (*v1.RotationCapabilityResponse, error) {
	return &v1.RotationCapabilityResponse{}, nil
}
func (*referenceCore) MaterializeAgentAccount(_ context.Context, _ *v1.MaterializeAgentAccountRequest) (*v1.MaterializeAgentAccountResponse, error) {
	return &v1.MaterializeAgentAccountResponse{}, nil
}
func (*referenceCore) DescribeMCPSurface(_ context.Context, _ *v1.DescribeMCPSurfaceRequest) (*v1.DescribeMCPSurfaceResponse, error) {
	return &v1.DescribeMCPSurfaceResponse{}, nil
}
func (*referenceCore) ListModels(_ context.Context, _ *v1.ListModelsRequest) (*v1.ListModelsResponse, error) {
	return &v1.ListModelsResponse{Models: []*v1.AgentModel{
		{Id: "", DisplayName: "Default", IsDefault: true},
		{Id: "reference-model", SupportedEfforts: []string{"low", "high"}, DefaultEffort: "high"},
	}}, nil
}

func (*referenceCore) ReadQuestionMenu(context.Context, *v1.ReadQuestionMenuRequest) (*v1.ReadQuestionMenuResponse, error) {
	return &v1.ReadQuestionMenuResponse{}, nil
}

func (*referenceCore) PlanQuestionAnswer(context.Context, *v1.PlanQuestionAnswerRequest) (*v1.PlanQuestionAnswerResponse, error) {
	return &v1.PlanQuestionAnswerResponse{Reason: "the agent is not waiting on that question"}, nil
}

func (*referenceCore) CheckLogin(context.Context, *v1.CheckLoginRequest) (*v1.CheckLoginResponse, error) {
	return &v1.CheckLoginResponse{Status: v1.AgentLoginStatus_AGENT_LOGIN_STATUS_UNKNOWN}, nil
}

func (*referenceCore) TallyAgentRunUsage(context.Context, *v1.TallyAgentRunUsageRequest) (*v1.TallyAgentRunUsageResponse, error) {
	return &v1.TallyAgentRunUsageResponse{}, nil
}

func (*referenceCore) ListRecentWorkDirs(context.Context, *v1.ListRecentWorkDirsRequest) (*v1.ListRecentWorkDirsResponse, error) {
	return &v1.ListRecentWorkDirsResponse{}, nil
}

func (*referenceCore) ExportConversation(context.Context, *v1.ExportConversationRequest) (*v1.ExportConversationResponse, error) {
	return &v1.ExportConversationResponse{}, nil
}

func (*referenceCore) ImportConversation(context.Context, *v1.ImportConversationRequest) (*v1.ImportConversationResponse, error) {
	return &v1.ImportConversationResponse{}, nil
}

type referenceRunner struct{ referenceCore }

type staleAnswerRunner struct{ referenceRunner }

func (*staleAnswerRunner) PlanQuestionAnswer(context.Context, *v1.PlanQuestionAnswerRequest) (*v1.PlanQuestionAnswerResponse, error) {
	return &v1.PlanQuestionAnswerResponse{IsQuestionPending: true, Inputs: []*v1.PaneInput{{Input: &v1.PaneInput_Key{Key: "1"}}}}, nil
}

func (*referenceRunner) HasWorkingIndicator(context.Context, *v1.HasWorkingIndicatorRequest) (*v1.HasWorkingIndicatorResponse, error) {
	return &v1.HasWorkingIndicatorResponse{}, nil
}

type brokenWorkingRunner struct{ referenceRunner }

func (*brokenWorkingRunner) HasWorkingIndicator(context.Context, *v1.HasWorkingIndicatorRequest) (*v1.HasWorkingIndicatorResponse, error) {
	return &v1.HasWorkingIndicatorResponse{IsWorking: true}, nil
}

type missingStatusRunner struct{ referenceRunner }

type twoDefaultModelsRunner struct{ referenceRunner }

func (*twoDefaultModelsRunner) ListModels(context.Context, *v1.ListModelsRequest) (*v1.ListModelsResponse, error) {
	return &v1.ListModelsResponse{Models: []*v1.AgentModel{{Id: "a", IsDefault: true}, {Id: "b", IsDefault: true}}}, nil
}

type unsupportedDefaultEffortRunner struct{ referenceRunner }

func (*unsupportedDefaultEffortRunner) ListModels(context.Context, *v1.ListModelsRequest) (*v1.ListModelsResponse, error) {
	return &v1.ListModelsResponse{Models: []*v1.AgentModel{{Id: "a", SupportedEfforts: []string{"low"}, DefaultEffort: "high"}}}, nil
}

type blankModelIDRunner struct{ referenceRunner }

func (*blankModelIDRunner) ListModels(context.Context, *v1.ListModelsRequest) (*v1.ListModelsResponse, error) {
	return &v1.ListModelsResponse{Models: []*v1.AgentModel{{Id: "a", IsDefault: true}, {Id: ""}}}, nil
}

func (*missingStatusRunner) ProbeRateLimit(context.Context, *v1.ProbeRateLimitRequest) (*v1.ProbeRateLimitResponse, error) {
	return &v1.ProbeRateLimitResponse{}, nil
}

type rejectPolicyRunner struct{ referenceRunner }

func (*rejectPolicyRunner) BuildInteractiveCommand(_ context.Context, req *v1.BuildInteractiveCommandRequest) (*v1.BuildInteractiveCommandResponse, error) {
	if req.GetUnattendedPermissionPolicy() != nil {
		return nil, status.Error(codes.InvalidArgument, "policy unsupported")
	}
	return &v1.BuildInteractiveCommandResponse{Argv: []string{"reference-agent"}}, nil
}

type emptyPolicyArgvRunner struct{ referenceRunner }

func (*emptyPolicyArgvRunner) BuildInteractiveCommand(_ context.Context, req *v1.BuildInteractiveCommandRequest) (*v1.BuildInteractiveCommandResponse, error) {
	if req.GetUnattendedPermissionPolicy() != nil {
		return &v1.BuildInteractiveCommandResponse{}, nil
	}
	return &v1.BuildInteractiveCommandResponse{Argv: []string{"reference-agent"}}, nil
}

type loggedOutNoRemedyRunner struct{ referenceRunner }

func (*loggedOutNoRemedyRunner) CheckLogin(context.Context, *v1.CheckLoginRequest) (*v1.CheckLoginResponse, error) {
	return &v1.CheckLoginResponse{Status: v1.AgentLoginStatus_AGENT_LOGIN_STATUS_LOGGED_OUT}, nil
}

type unspecifiedLoginRunner struct{ referenceRunner }

func (*unspecifiedLoginRunner) CheckLogin(context.Context, *v1.CheckLoginRequest) (*v1.CheckLoginResponse, error) {
	return &v1.CheckLoginResponse{Status: v1.AgentLoginStatus_AGENT_LOGIN_STATUS_UNSPECIFIED}, nil
}

type loggedInWithRemedyRunner struct{ referenceRunner }

func (*loggedInWithRemedyRunner) CheckLogin(context.Context, *v1.CheckLoginRequest) (*v1.CheckLoginResponse, error) {
	return &v1.CheckLoginResponse{Status: v1.AgentLoginStatus_AGENT_LOGIN_STATUS_LOGGED_IN, Remedy: "should be empty"}, nil
}

type knownUsageRunner struct{ referenceRunner }

func (*knownUsageRunner) TallyAgentRunUsage(context.Context, *v1.TallyAgentRunUsageRequest) (*v1.TallyAgentRunUsageResponse, error) {
	return &v1.TallyAgentRunUsageResponse{IsKnown: true}, nil
}

type workDirsRunner struct {
	referenceRunner
	dirs []*v1.RecentWorkDir
}

func (s *workDirsRunner) ListRecentWorkDirs(context.Context, *v1.ListRecentWorkDirsRequest) (*v1.ListRecentWorkDirsResponse, error) {
	return &v1.ListRecentWorkDirsResponse{WorkDirs: s.dirs}, nil
}

func recentWorkDirs(paths ...string) []*v1.RecentWorkDir {
	at := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	out := make([]*v1.RecentWorkDir, 0, len(paths))
	for i, p := range paths {
		out = append(out, &v1.RecentWorkDir{Path: p, LastUsedAt: timestamppb.New(at.Add(-time.Duration(i) * time.Minute)), SessionCount: 1})
	}
	return out
}

func outOfOrderWorkDirs() []*v1.RecentWorkDir {
	dirs := recentWorkDirs("/newer", "/older")
	slices.Reverse(dirs)
	return dirs
}

func testEnv(t *testing.T) Env {
	t.Helper()
	return Env{WorkDir: t.TempDir(), LogPath: filepath.Join(t.TempDir(), "agent.log"), UnknownSessionID: "never-started"}
}

func TestCheckFailsOnSeededViolations(t *testing.T) {
	cases := []struct {
		name        string
		server      v1.AgentRunnerServiceServer
		unsupported []string
		method      string
	}{
		{name: "conforming reference", server: &referenceRunner{}},
		{name: "removed supported RPC", server: &referenceCore{}, method: "HasWorkingIndicator"},
		{name: "broken supported RPC", server: &brokenWorkingRunner{}, method: "HasWorkingIndicator"},
		{name: "falsely declared unsupported", server: &referenceRunner{}, unsupported: []string{v1.AgentRunnerService_HasWorkingIndicator_FullMethodName}, method: "HasWorkingIndicator"},
		{name: "unknown unsupported name", server: &referenceRunner{}, unsupported: []string{fullMethod("DoesNotExist")}, method: fullMethod("DoesNotExist")},
		{name: "missing rate limit status", server: &missingStatusRunner{}, method: "ProbeRateLimit"},
		{name: "two default models", server: &twoDefaultModelsRunner{}, method: "ListModels"},
		{name: "default effort not supported", server: &unsupportedDefaultEffortRunner{}, method: "ListModels"},
		{name: "blank non-default model id", server: &blankModelIDRunner{}, method: "ListModels"},
		{name: "plans keys for a question nobody asked", server: &staleAnswerRunner{}, method: "PlanQuestionAnswer"},
		{name: "falsely declared models unsupported", server: &referenceRunner{}, unsupported: []string{v1.AgentRunnerService_ListModels_FullMethodName}, method: "ListModels"},
		{name: "rejects unattended permission policy", server: &rejectPolicyRunner{}, method: "BuildInteractiveCommand"},
		{name: "empty argv with unattended permission policy", server: &emptyPolicyArgvRunner{}, method: "BuildInteractiveCommand"},
		{name: "logged out without remedy", server: &loggedOutNoRemedyRunner{}, method: "CheckLogin"},
		{name: "unspecified login status", server: &unspecifiedLoginRunner{}, method: "CheckLogin"},
		{name: "logged in with non-empty remedy", server: &loggedInWithRemedyRunner{}, method: "CheckLogin"},
		{name: "unknown session reports known usage", server: &knownUsageRunner{}, method: "TallyAgentRunUsage"},
		{name: "conforming work dirs", server: &workDirsRunner{dirs: recentWorkDirs("/a", "/b")}},
		{name: "relative work dir", server: &workDirsRunner{dirs: recentWorkDirs("relative/dir")}, method: "ListRecentWorkDirs"},
		{name: "duplicate work dirs", server: &workDirsRunner{dirs: recentWorkDirs("/a", "/a")}, method: "ListRecentWorkDirs"},
		{name: "out-of-order work dirs", server: &workDirsRunner{dirs: outOfOrderWorkDirs()}, method: "ListRecentWorkDirs"},
		{name: "over-cap work dirs", server: &workDirsRunner{dirs: recentWorkDirs("/a", "/b", "/c", "/d", "/e", "/f")}, method: "ListRecentWorkDirs"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			runner := Runner{Name: tc.name, Client: Serve(t, tc.server), Unsupported: tc.unsupported}
			violations := Check(t.Context(), runner, testEnv(t))
			if tc.method == "" {
				if len(violations) != 0 {
					t.Fatalf("reference runner failed: %+v", violations)
				}
				return
			}
			if !slices.ContainsFunc(violations, func(v Violation) bool { return v.Method == tc.method }) {
				t.Fatalf("seeded %s violation absent: %+v", tc.method, violations)
			}
		})
	}
}

func TestEveryRPCHasAContract(t *testing.T) {
	descriptor := v1.AgentRunnerService_ServiceDesc
	names := make(map[string]bool, len(contracts))
	for _, row := range contracts {
		if names[row.name] {
			t.Errorf("duplicate contract: %s", row.name)
		}
		names[row.name] = true
	}
	for _, method := range descriptor.Methods {
		if !names[method.MethodName] {
			t.Errorf("RPC %s has no contract", method.MethodName)
		}
		delete(names, method.MethodName)
	}
	for _, stream := range descriptor.Streams {
		if !names[stream.StreamName] {
			t.Errorf("streaming RPC %s has no contract", stream.StreamName)
		}
		delete(names, stream.StreamName)
	}
	for name := range names {
		t.Errorf("contract %s is not an RPC", name)
	}
}

func TestCheckDeclaredUnsupported(t *testing.T) {
	runner := Runner{Name: "intentional gap", Client: Serve(t, &referenceCore{}), Unsupported: []string{v1.AgentRunnerService_HasWorkingIndicator_FullMethodName}}
	if violations := Check(t.Context(), runner, testEnv(t)); len(violations) != 0 {
		t.Fatalf("declared generated fallback failed: %+v", violations)
	}
}

func TestRun(t *testing.T) { Run(t, Runner{Name: "reference", Client: Serve(t, &referenceRunner{})}) }

// writingRunner drops file into the work directory when a run starts, and
// declares ignored as its own.
type writingRunner struct {
	referenceRunner
	file    string
	ignored []string
}

func (s *writingRunner) StartAgentRun(_ context.Context, req *v1.StartAgentRunRequest) (*v1.StartAgentRunResponse, error) {
	if s.file != "" && req.GetWorkDir() != "" {
		path := filepath.Join(req.GetWorkDir(), s.file)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			return nil, err
		}
		if err := os.WriteFile(path, []byte("x"), 0o600); err != nil {
			return nil, err
		}
	}
	return &v1.StartAgentRunResponse{SessionId: "provider-session"}, nil
}

func (s *writingRunner) ListIgnoredDirtyFiles(context.Context, *v1.ListIgnoredDirtyFilesRequest) (*v1.ListIgnoredDirtyFilesResponse, error) {
	return &v1.ListIgnoredDirtyFilesResponse{Paths: s.ignored}, nil
}

// A plugin cannot start writing a file the unsaved-work check does not know:
// it must declare the file, and the declaration must be a known one.
func TestCheckFailsOnAWriterTheUnsavedWorkCheckDoesNotKnow(t *testing.T) {
	for _, tc := range []struct {
		name   string
		runner *writingRunner
		method string
	}{
		{"known and declared", &writingRunner{file: worktreefiles.OpencodeQuestionHook, ignored: []string{worktreefiles.OpencodeQuestionHook}}, ""},
		{"written but not declared", &writingRunner{file: ".agent/new-hook"}, "StartAgentRun"},
		{"declared but unknown", &writingRunner{ignored: []string{".agent/new-hook"}}, "ListIgnoredDirtyFiles"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			violations := Check(t.Context(), Runner{Name: tc.name, Client: Serve(t, tc.runner)}, testEnv(t))
			if tc.method == "" {
				if len(violations) != 0 {
					t.Fatalf("violations = %+v", violations)
				}
				return
			}
			if !slices.ContainsFunc(violations, func(v Violation) bool { return v.Method == tc.method }) {
				t.Fatalf("seeded %s violation absent: %+v", tc.method, violations)
			}
		})
	}
}

type cancellationRunner struct {
	referenceRunner
	contexts chan context.Context
}

func (s *cancellationRunner) GetInfo(ctx context.Context, _ *v1.AgentRunnerServiceGetInfoRequest) (*v1.AgentRunnerServiceGetInfoResponse, error) {
	s.contexts <- ctx
	return &v1.AgentRunnerServiceGetInfoResponse{}, nil
}

func TestServeCancelsRPCContextAfterReturn(t *testing.T) {
	server := &cancellationRunner{contexts: make(chan context.Context, 1)}
	client := Serve(t, server)
	if _, err := client.GetInfo(t.Context(), &v1.AgentRunnerServiceGetInfoRequest{}); err != nil {
		t.Fatal(err)
	}
	ctx := <-server.contexts
	select {
	case <-ctx.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("server RPC context was not cancelled after return")
	}
}

// failingDir lists one directory in its parent but fails to open it.
type failingDir struct {
	fstest.MapFS
	path string
	err  error
}

func (f failingDir) ReadDir(name string) ([]fs.DirEntry, error) {
	if name == f.path {
		return nil, &fs.PathError{Op: "open", Path: name, Err: f.err}
	}
	return f.MapFS.ReadDir(name)
}

func TestListFilesSkipsADirectoryRemovedMidWalk(t *testing.T) {
	work := fstest.MapFS{".agent/plugins/hook.js": {}, "README.md": {}}
	files, err := listFiles(failingDir{MapFS: work, path: ".agent/plugins", err: fs.ErrNotExist})
	if err != nil {
		t.Fatalf("a removed directory failed the listing: %v", err)
	}
	if len(files) != 1 || !files["README.md"] {
		t.Fatalf("files = %v, want only README.md", files)
	}
	if _, err := listFiles(failingDir{MapFS: work, path: ".agent/plugins", err: fs.ErrPermission}); !errors.Is(err, fs.ErrPermission) {
		t.Fatalf("unreadable directory: err = %v, want permission denied", err)
	}
	if _, err := filesIn(filepath.Join(t.TempDir(), "missing")); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("missing work directory: err = %v, want not found", err)
	}
}
