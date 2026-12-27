package plugin

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/recurser/bossalib/contract/plugin/claudetranscript"
	"github.com/recurser/bossd/internal/adapter/dotenv"

	"github.com/recurser/bossd/internal/domain"

	bossanovav1 "github.com/recurser/bossalib/gen/bossanova/v1"
	bossalog "github.com/recurser/bossalib/kit/log"
	"github.com/recurser/bossalib/kit/vcs"
	"github.com/recurser/bossalib/machine"
	"github.com/recurser/bossalib/models"
	"github.com/recurser/bossd/internal/adapter/proofenv"
	"github.com/recurser/bossd/internal/agent"
	"github.com/recurser/bossd/internal/db"
	"github.com/recurser/bossd/internal/session"
	"github.com/recurser/bossd/internal/status"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	grpcstatus "google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/timestamppb"
)

// mockVCSProvider is a minimal mock for vcs.Provider used in host_service tests.
type mockVCSProvider struct {
	openPRs      []vcs.PRSummary
	checkResults []vcs.CheckResult
	prStatus     *vcs.PRStatus
	err          error
}

var _ vcs.Provider = (*mockVCSProvider)(nil)

func (m *mockVCSProvider) ListOpenPRs(_ context.Context, _ string) ([]vcs.PRSummary, error) {
	if m.err != nil {
		return nil, m.err
	}
	return m.openPRs, nil
}

func (m *mockVCSProvider) GetCheckResults(_ context.Context, _ string, _ int) ([]vcs.CheckResult, error) {
	if m.err != nil {
		return nil, m.err
	}
	return m.checkResults, nil
}

func (m *mockVCSProvider) GetPRStatus(_ context.Context, _ string, _ int) (*vcs.PRStatus, error) {
	if m.err != nil {
		return nil, m.err
	}
	return m.prStatus, nil
}

func (m *mockVCSProvider) CreateDraftPR(_ context.Context, _ vcs.CreatePROpts) (*vcs.PRInfo, error) {
	return nil, nil
}
func (m *mockVCSProvider) GetFailedCheckLogs(_ context.Context, _ string, _ string) (string, error) {
	return "", nil
}
func (m *mockVCSProvider) MarkReadyForReview(_ context.Context, _ string, _ int) error { return nil }
func (m *mockVCSProvider) GetReviewComments(_ context.Context, _ string, _ int) ([]vcs.ReviewComment, error) {
	return nil, nil
}
func (m *mockVCSProvider) ListClosedPRs(_ context.Context, _ string) ([]vcs.PRSummary, error) {
	if m.err != nil {
		return nil, m.err
	}
	return nil, nil
}
func (m *mockVCSProvider) SearchPRsByTitleTag(_ context.Context, _, _ string) ([]vcs.PRSummary, error) {
	if m.err != nil {
		return nil, m.err
	}
	return nil, nil
}
func (m *mockVCSProvider) MergePR(_ context.Context, _ string, _ int, _ vcs.MergePROpts) error {
	return nil
}
func (m *mockVCSProvider) UpdatePRTitle(_ context.Context, _ string, _ int, _ string) error {
	return nil
}
func (m *mockVCSProvider) GetPRMergeCommit(_ context.Context, _ string, _ int) (string, error) {
	return "", nil
}
func (m *mockVCSProvider) GetAllowedMergeStrategies(_ context.Context, _ string) ([]string, error) {
	return []string{"merge", "squash", "rebase"}, nil
}

type fakeRunTelemetryStore struct {
	mu               sync.Mutex
	started          []domain.AgentRun
	stopped          []string
	ops              []string
	telemetry        domain.AgentRunTelemetry
	runID            string
	err              error
	startCtxCanceled bool
}

func (f *fakeRunTelemetryStore) Create(ctx context.Context, run domain.AgentRun) (domain.AgentRun, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.startCtxCanceled = ctx.Err() != nil
	if run.ID == "" {
		run.ID = "run-1"
	}
	f.started = append(f.started, run)
	f.ops = append(f.ops, "start:"+run.AgentSessionID)
	return run, nil
}

func (f *fakeRunTelemetryStore) MarkStoppedByAgentSessionID(_ context.Context, agentSessionID, _ string, _ time.Time) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.stopped = append(f.stopped, agentSessionID)
	f.ops = append(f.ops, "stop:"+agentSessionID)
	return nil
}

func (f *fakeRunTelemetryStore) MarkStopped(_ context.Context, runID, _ string, _ time.Time) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.stopped = append(f.stopped, runID)
	return nil
}

func (f *fakeRunTelemetryStore) RecordTelemetry(_ context.Context, runID string, telemetry domain.AgentRunTelemetry) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.runID = runID
	f.telemetry = telemetry
	return f.err
}

func (f *fakeRunTelemetryStore) RecordTelemetryByAgentSessionID(_ context.Context, agentSessionID string, telemetry domain.AgentRunTelemetry) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.runID = "agent:" + agentSessionID
	f.telemetry = telemetry
	return nil
}

func (f *fakeRunTelemetryStore) MarkOpenStopped(context.Context, time.Time, []string) (int64, error) {
	return 0, nil
}

func (f *fakeRunTelemetryStore) List(context.Context, domain.AgentRunFilter) ([]domain.AgentRun, error) {
	return nil, nil
}

func (f *fakeRunTelemetryStore) CreateBackfilled(context.Context, domain.AgentRunBackfillParams) (domain.AgentRunBackfillSummary, error) {
	return domain.AgentRunBackfillSummary{}, nil
}

func TestRecordAgentRunStartDetachesCallerCancellation(t *testing.T) {
	store := &fakeRunTelemetryStore{}
	srv := newTestHostServiceServer(&mockVCSProvider{})
	srv.SetAgentRunStore(store)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	runID := srv.recordAgentRunStart(ctx, &models.Session{
		ID:              "sess-1",
		AgentName:       "codex",
		EffectiveModel:  "gpt-5",
		EffectiveEffort: "high",
	}, "agent-1", time.Date(2026, 8, 26, 1, 0, 0, 0, time.UTC))
	if runID == "" {
		t.Fatal("recordAgentRunStart returned empty run id")
	}
	store.mu.Lock()
	started := append([]domain.AgentRun(nil), store.started...)
	canceled := store.startCtxCanceled
	store.mu.Unlock()
	if canceled {
		t.Fatal("recordAgentRunStart passed canceled context to store")
	}
	if len(started) != 1 || started[0].AgentSessionID != "agent-1" {
		t.Fatalf("started = %#v, want one row for agent-1", started)
	}
}

func TestRecordAgentRunStartClosesStaleOpenRowBeforeStart(t *testing.T) {
	store := &fakeRunTelemetryStore{}
	srv := newTestHostServiceServer(&mockVCSProvider{})
	srv.SetAgentRunStore(store)

	runID := srv.recordAgentRunStart(t.Context(), &models.Session{
		ID:        "sess-1",
		AgentName: "codex",
		Model:     "gpt-5",
	}, "agent-stale", time.Date(2026, 8, 26, 1, 0, 0, 0, time.UTC))
	if runID == "" {
		t.Fatal("recordAgentRunStart returned empty run id")
	}

	store.mu.Lock()
	ops := append([]string(nil), store.ops...)
	store.mu.Unlock()
	want := []string{"stop:agent-stale", "start:agent-stale"}
	if strings.Join(ops, ",") != strings.Join(want, ",") {
		t.Fatalf("agent run ops = %v, want %v", ops, want)
	}
}

func TestHostServiceListOpenPRs(t *testing.T) {
	mock := &mockVCSProvider{
		openPRs: []vcs.PRSummary{
			{Number: 1, Title: "PR One", HeadBranch: "feat/one", State: vcs.PRStateOpen, Author: "alice", HeadSHA: "abc123", CommitAuthors: []vcs.CommitAuthor{{Login: "alice", Email: "alice@example.com"}}, CommitAuthorsComplete: true, IsConflicted: true},
			{Number: 2, Title: "PR Two", HeadBranch: "feat/two", State: vcs.PRStateOpen, Author: "bob"},
		},
	}
	srv := newTestHostServiceServer(mock)

	resp, err := srv.ListOpenPRs(context.Background(), &bossanovav1.ListOpenPRsRequest{
		RepoOriginUrl: "https://github.com/foo/bar",
	})
	if err != nil {
		t.Fatalf("ListOpenPRs: %v", err)
	}
	prs := resp.GetPrs()
	if len(prs) != 2 {
		t.Fatalf("expected 2 PRs, got %d", len(prs))
	}
	if prs[0].GetNumber() != 1 || prs[0].GetTitle() != "PR One" {
		t.Errorf("PR[0] = #%d %q, want #1 %q", prs[0].GetNumber(), prs[0].GetTitle(), "PR One")
	}
	if prs[0].GetAuthor() != "alice" {
		t.Errorf("PR[0].Author = %q, want %q", prs[0].GetAuthor(), "alice")
	}
	if !prs[0].GetIsConflicted() || prs[1].GetIsConflicted() {
		t.Fatal("conclusive conflict not preserved")
	}
	if prs[0].GetHeadSha() != "abc123" || !prs[0].GetHasAllCommitAuthors() || len(prs[0].GetCommitAuthors()) != 1 {
		t.Fatalf("authorship not preserved: %v", prs[0])
	}
	if author := prs[0].GetCommitAuthors()[0]; author.GetLogin() != "alice" || author.GetEmail() != "alice@example.com" {
		t.Errorf("commit author = %v", author)
	}

	if prs[1].GetState() != bossanovav1.PRState_PR_STATE_OPEN {
		t.Errorf("PR[1].State = %v, want OPEN", prs[1].GetState())
	}
}

func TestHostServiceGetCheckResults(t *testing.T) {
	success := vcs.CheckConclusionSuccess
	mock := &mockVCSProvider{
		checkResults: []vcs.CheckResult{
			{ID: "check-1", Name: "CI", Status: vcs.CheckStatusCompleted, Conclusion: &success},
			{ID: "check-2", Name: "Lint", Status: vcs.CheckStatusInProgress},
		},
	}
	srv := newTestHostServiceServer(mock)

	resp, err := srv.GetCheckResults(context.Background(), &bossanovav1.GetCheckResultsRequest{
		RepoOriginUrl: "https://github.com/foo/bar",
		PrNumber:      42,
	})
	if err != nil {
		t.Fatalf("GetCheckResults: %v", err)
	}
	checks := resp.GetChecks()
	if len(checks) != 2 {
		t.Fatalf("expected 2 checks, got %d", len(checks))
	}
	if checks[0].GetName() != "CI" {
		t.Errorf("checks[0].Name = %q, want %q", checks[0].GetName(), "CI")
	}
	if checks[0].GetStatus() != bossanovav1.CheckStatus_CHECK_STATUS_COMPLETED {
		t.Errorf("checks[0].Status = %v, want COMPLETED", checks[0].GetStatus())
	}
	if checks[0].Conclusion == nil || *checks[0].Conclusion != bossanovav1.CheckConclusion_CHECK_CONCLUSION_SUCCESS {
		t.Error("checks[0].Conclusion should be SUCCESS")
	}
	if checks[1].GetStatus() != bossanovav1.CheckStatus_CHECK_STATUS_IN_PROGRESS {
		t.Errorf("checks[1].Status = %v, want IN_PROGRESS", checks[1].GetStatus())
	}
	if checks[1].Conclusion != nil {
		t.Error("checks[1].Conclusion should be nil")
	}
}

func TestHostServiceGetPRStatus(t *testing.T) {
	mergeable := true
	mock := &mockVCSProvider{
		prStatus: &vcs.PRStatus{
			State:      vcs.PRStateOpen,
			Mergeable:  &mergeable,
			Title:      "My PR",
			HeadBranch: "feat/thing",
			BaseBranch: "main",
		},
	}
	srv := newTestHostServiceServer(mock)

	resp, err := srv.GetPRStatus(context.Background(), &bossanovav1.GetPRStatusRequest{
		RepoOriginUrl: "https://github.com/foo/bar",
		PrNumber:      42,
	})
	if err != nil {
		t.Fatalf("GetPRStatus: %v", err)
	}
	status := resp.GetStatus()
	if status.GetState() != bossanovav1.PRState_PR_STATE_OPEN {
		t.Errorf("State = %v, want OPEN", status.GetState())
	}
	if status.GetTitle() != "My PR" {
		t.Errorf("Title = %q, want %q", status.GetTitle(), "My PR")
	}
	if status.GetHeadBranch() != "feat/thing" {
		t.Errorf("HeadBranch = %q, want %q", status.GetHeadBranch(), "feat/thing")
	}
	if status.Mergeable == nil || !*status.Mergeable {
		t.Error("Mergeable should be true")
	}
}

// fakeSessionStore is a minimal db.SessionStore stub for tests that only
// need Get(id). All other methods panic so a regression that starts using
// them shows up immediately rather than silently returning zero values.
type fakeSessionStore struct {
	db.SessionStore
	sessions                map[string]*models.Session
	updateRepairDiagnostics *db.UpdateRepairDiagnosticsParams
	updateRepairBlocked     *updateRepairBlockedCall
}

// updateRepairBlockedCall records the arguments to a UpdateRepairBlocked call
// so tests can assert the blocked lane was taken.
type updateRepairBlockedCall struct {
	sessionID string
	at        time.Time
	reason    string
}

func (f *fakeSessionStore) Get(_ context.Context, id string) (*models.Session, error) {
	if s, ok := f.sessions[id]; ok {
		return s, nil
	}
	return nil, errors.New("session not found")
}

func (f *fakeSessionStore) UpdateRepairDiagnostics(_ context.Context, params db.UpdateRepairDiagnosticsParams) error {
	f.updateRepairDiagnostics = &params
	if s, ok := f.sessions[params.SessionID]; ok {
		if params.ReviewFingerprint != nil {
			s.LastRepairReviewFingerprint = *params.ReviewFingerprint
		}
		s.LastRepairBaseSHA = params.BaseSHA
	}
	return nil
}

func (f *fakeSessionStore) UpdateRepairBlocked(_ context.Context, sessionID string, at time.Time, reason string) error {
	f.updateRepairBlocked = &updateRepairBlockedCall{sessionID: sessionID, at: at, reason: reason}
	if s, ok := f.sessions[sessionID]; ok {
		s.LastRepairBlockedReason = reason
		t := at
		s.LastRepairBlockedAt = &t
	}
	return nil
}

func (f *fakeSessionStore) SetRepairAlertCleared(_ context.Context, sessionID string) error {
	if s, ok := f.sessions[sessionID]; ok {
		s.LastRepairBlockedReason = ""
		s.LastRepairBlockedAt = nil
		s.LastRepairAttemptCount = 0
		s.LastRepairRunnerError = ""
		s.LastRepairExitError = ""
	}
	return nil
}

// fakeAgentClient records StartAgentRun calls and lets tests script IsRunning /
// ExitStatus responses per session ID. Mirrors agent.RunnerClient just
// enough for the host RPC tests; the methods we don't exercise return zero
// values.
type fakeAgentClient struct {
	mu        sync.Mutex
	startResp string
	startErr  error
	startCall struct {
		workDir                  string
		plan                     string
		logPath                  string
		model                    string
		effort                   string
		extraEnv                 map[string]string
		projectTrust             bossanovav1.ProjectTrustDecision
		shouldTrustProjectConfig bool
	}
	running        map[string]bool
	exitErrors     map[string]string
	completed      map[string]bool
	resolveResp    *bossanovav1.ResolveInteractiveSessionIDResponse
	resolveErr     error
	resolveReqs    []*bossanovav1.ResolveInteractiveSessionIDRequest
	removeHookReqs []*bossanovav1.RemoveAgentRunHookRequest
	// resolveAwaitCtx makes a resolution consume its entire budget: it blocks
	// until the caller's discovery context expires before answering. Models the
	// whole-corpus legacy rollout scan that BOS-844 re-budgeted — the only shape
	// that can prove the persist no longer shares the discovery deadline.
	resolveAwaitCtx bool
	// resolveErrAfterCtx, when set alongside resolveAwaitCtx, is returned once
	// the budget is spent (what the real codex plugin does: DeadlineExceeded).
	resolveErrAfterCtx error
}

var _ agent.RunnerClient = (*fakeAgentClient)(nil)

func newFakeAgentClient() *fakeAgentClient {
	return &fakeAgentClient{
		running:    make(map[string]bool),
		exitErrors: make(map[string]string),
		completed:  make(map[string]bool),
	}
}

func (f *fakeAgentClient) GetInfo(_ context.Context) (*bossanovav1.PluginInfo, error) {
	return &bossanovav1.PluginInfo{Name: "claude"}, nil
}

func (f *fakeAgentClient) StartAgentRun(_ context.Context, req *bossanovav1.StartAgentRunRequest) (*bossanovav1.StartAgentRunResponse, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.startCall.workDir = req.GetWorkDir()
	f.startCall.plan = req.GetPlan()
	f.startCall.logPath = req.GetLogPath()
	f.startCall.model = req.GetModel()
	f.startCall.effort = req.GetEffort()
	f.startCall.extraEnv = req.GetExtraEnv()
	f.startCall.projectTrust = req.GetProjectTrust()
	f.startCall.shouldTrustProjectConfig = req.GetShouldTrustProjectConfig()
	if f.startErr != nil {
		return nil, f.startErr
	}
	f.running[f.startResp] = true
	return &bossanovav1.StartAgentRunResponse{SessionId: f.startResp}, nil
}

func (f *fakeAgentClient) StopRun(_ context.Context, _ *bossanovav1.StopAgentRunRequest) (*bossanovav1.StopAgentRunResponse, error) {
	return &bossanovav1.StopAgentRunResponse{}, nil
}

func (f *fakeAgentClient) IsRunning(_ context.Context, req *bossanovav1.IsAgentRunningRequest) (*bossanovav1.IsAgentRunningResponse, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return &bossanovav1.IsAgentRunningResponse{Running: f.running[req.GetSessionId()]}, nil
}

func (f *fakeAgentClient) ExitStatus(_ context.Context, req *bossanovav1.AgentExitStatusRequest) (*bossanovav1.AgentExitStatusResponse, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return &bossanovav1.AgentExitStatusResponse{
		IsComplete: f.completed[req.GetSessionId()],
		ExitError:  f.exitErrors[req.GetSessionId()],
	}, nil
}

func (f *fakeAgentClient) ConfigureFinalizeHook(_ context.Context, _ *bossanovav1.ConfigureFinalizeHookRequest) (*bossanovav1.ConfigureFinalizeHookResponse, error) {
	return &bossanovav1.ConfigureFinalizeHookResponse{}, nil
}
func (f *fakeAgentClient) BuildInteractiveCommand(_ context.Context, _ *bossanovav1.BuildInteractiveCommandRequest) (*bossanovav1.BuildInteractiveCommandResponse, error) {
	return &bossanovav1.BuildInteractiveCommandResponse{}, nil
}
func (f *fakeAgentClient) ResolveInteractiveSessionID(ctx context.Context, req *bossanovav1.ResolveInteractiveSessionIDRequest) (*bossanovav1.ResolveInteractiveSessionIDResponse, error) {
	f.mu.Lock()
	f.resolveReqs = append(f.resolveReqs, req)
	awaitCtx, errAfterCtx := f.resolveAwaitCtx, f.resolveErrAfterCtx
	resolveErr, resolveResp := f.resolveErr, f.resolveResp
	f.mu.Unlock()

	// Released the lock first: the wait below is the whole point of this fake
	// and holding the mutex across it would serialize unrelated callers.
	if awaitCtx {
		<-ctx.Done()
		if errAfterCtx != nil {
			return nil, errAfterCtx
		}
	}
	if resolveErr != nil {
		return nil, resolveErr
	}
	if resolveResp != nil {
		return resolveResp, nil
	}
	return &bossanovav1.ResolveInteractiveSessionIDResponse{}, nil
}
func (f *fakeAgentClient) ListIgnoredDirtyFiles(_ context.Context, _ *bossanovav1.ListIgnoredDirtyFilesRequest) (*bossanovav1.ListIgnoredDirtyFilesResponse, error) {
	return &bossanovav1.ListIgnoredDirtyFilesResponse{}, nil
}
func (f *fakeAgentClient) SuggestPRTitle(context.Context, *bossanovav1.SuggestPRTitleRequest) (*bossanovav1.SuggestPRTitleResponse, error) {
	return &bossanovav1.SuggestPRTitleResponse{}, nil
}

func (f *fakeAgentClient) GetChatTitle(_ context.Context, _ *bossanovav1.GetChatTitleRequest) (*bossanovav1.GetChatTitleResponse, error) {
	return &bossanovav1.GetChatTitleResponse{}, nil
}
func (f *fakeAgentClient) HasQuestionPrompt(_ context.Context, _ *bossanovav1.HasQuestionPromptRequest) (*bossanovav1.HasQuestionPromptResponse, error) {
	return &bossanovav1.HasQuestionPromptResponse{}, nil
}

func (f *fakeAgentClient) DetectUsageLimit(_ context.Context, _ *bossanovav1.DetectUsageLimitRequest) (*bossanovav1.DetectUsageLimitResponse, error) {
	return &bossanovav1.DetectUsageLimitResponse{}, nil
}

func (f *fakeAgentClient) ProbeRateLimit(_ context.Context, _ *bossanovav1.ProbeRateLimitRequest) (*bossanovav1.ProbeRateLimitResponse, error) {
	return &bossanovav1.ProbeRateLimitResponse{}, nil
}

func (f *fakeAgentClient) HasWorkingIndicator(_ context.Context, _ *bossanovav1.HasWorkingIndicatorRequest) (*bossanovav1.HasWorkingIndicatorResponse, error) {
	return &bossanovav1.HasWorkingIndicatorResponse{}, nil
}
func (f *fakeAgentClient) LastTurnIsUser(_ context.Context, _ *bossanovav1.LastTurnIsUserRequest) (*bossanovav1.LastTurnIsUserResponse, error) {
	return &bossanovav1.LastTurnIsUserResponse{}, nil
}
func (f *fakeAgentClient) TranscriptExists(_ context.Context, _ *bossanovav1.TranscriptExistsRequest) (*bossanovav1.TranscriptExistsResponse, error) {
	return &bossanovav1.TranscriptExistsResponse{}, nil
}
func (f *fakeAgentClient) ReadTranscript(_ context.Context, _ *bossanovav1.ReadTranscriptRequest) (*bossanovav1.ReadTranscriptResponse, error) {
	return &bossanovav1.ReadTranscriptResponse{}, nil
}
func (f *fakeAgentClient) RotationCapability(_ context.Context, _ *bossanovav1.RotationCapabilityRequest) (*bossanovav1.RotationCapabilityResponse, error) {
	return &bossanovav1.RotationCapabilityResponse{}, nil
}
func (f *fakeAgentClient) MaterializeAgentAccount(_ context.Context, _ *bossanovav1.MaterializeAgentAccountRequest) (*bossanovav1.MaterializeAgentAccountResponse, error) {
	return &bossanovav1.MaterializeAgentAccountResponse{}, nil
}
func (f *fakeAgentClient) RemoveAgentRunHook(_ context.Context, req *bossanovav1.RemoveAgentRunHookRequest) (*bossanovav1.RemoveAgentRunHookResponse, error) {
	f.mu.Lock()
	f.removeHookReqs = append(f.removeHookReqs, req)
	f.mu.Unlock()
	return &bossanovav1.RemoveAgentRunHookResponse{IsSupported: true}, nil
}

// finish marks a session as no-longer-running with the given exit error.
func (f *fakeAgentClient) finish(sessionID, exitErr string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.running[sessionID] = false
	f.completed[sessionID] = true
	f.exitErrors[sessionID] = exitErr
}

func newRepairTestServer(client agent.RunnerClient, sessions ...*models.Session) *HostServiceServer {

	// Keep the StartAgentRun spawn path (resolveProofEnvFor) hermetic: the default
	// resolver opens the real OS keyring, which on Linux leaks a dbus
	// connection goroutine that TestStopNoGoroutineLeak's goleak check flags.

	store := &fakeSessionStore{sessions: make(map[string]*models.Session)}
	for _, s := range sessions {
		// Default to the "claude" agent for sessions that don't set one
		// explicitly — preserves the historical single-agent assumption
		// so existing tests stay focused on whatever they were already
		// asserting (queueing, exit handling, etc.).
		if s.AgentName == "" {
			s.AgentName = "claude"
		}
		store.sessions[s.ID] = s
	}
	return NewHostServiceServer(Config{
		Provider: &mockVCSProvider{}, Sessions: store,
		AgentClients: agent.NewClients(map[string]agent.RunnerClient{"claude": client}), AgentLogsDir: "/tmp/agent-logs",
		ProofEnv: proofenv.NewNoop(), EnvOverlay: dotenv.OverlayWithRepo,
	})
}

func TestStartAgentRun_HappyPath(t *testing.T) {
	client := newFakeAgentClient()
	client.startResp = "claude-abc"
	srv := newRepairTestServer(client, &models.Session{ID: "sess-1", WorktreePath: "/tmp/wt"})

	resp, err := srv.StartAgentRun(t.Context(), &bossanovav1.StartAgentRunHostRequest{
		SessionId: "sess-1",
		Prompt:    "fix this bug",
	})
	if err != nil {
		t.Fatalf("StartAgentRun: %v", err)
	}
	if resp.GetAgentSessionId() != "claude-abc" {
		t.Fatalf("AgentSessionId = %q, want %q", resp.GetAgentSessionId(), "claude-abc")
	}
	if client.startCall.workDir != "/tmp/wt" {
		t.Errorf("workDir = %q, want /tmp/wt", client.startCall.workDir)
	}
	if client.startCall.plan != "fix this bug" {
		t.Errorf("plan = %q, want fix this bug", client.startCall.plan)
	}
	if client.startCall.logPath == "" {
		t.Error("logPath should be set from agentLogsDir")
	}
	if got := srv.activeRuns["sess-1"]; got.agentSessionID != "claude-abc" {
		t.Errorf("activeRuns[sess-1].agentSessionID = %q, want claude-abc", got.agentSessionID)
	}
	if got := srv.activeRuns["sess-1"]; got.agentName != "claude" {
		t.Errorf("activeRuns[sess-1].agentName = %q, want claude", got.agentName)
	}
}

func TestStartAgentRun_PassesTheSessionModelAndEffort(t *testing.T) {
	client := newFakeAgentClient()
	client.startResp = "claude-abc"
	srv := newRepairTestServer(client, &models.Session{ID: "sess-1", WorktreePath: "/tmp/wt", Model: "sonnet", EffectiveEffort: "low"})

	if _, err := srv.StartAgentRun(t.Context(), &bossanovav1.StartAgentRunHostRequest{SessionId: "sess-1", Prompt: "fix this bug"}); err != nil {
		t.Fatalf("StartAgentRun: %v", err)
	}
	if client.startCall.model != "sonnet" || client.startCall.effort != "low" {
		t.Fatalf("model/effort = %q/%q, want sonnet/low", client.startCall.model, client.startCall.effort)
	}
}

func TestStartAgentRun_RejectsBossRepairPrompt(t *testing.T) {
	client := newFakeAgentClient()
	client.startResp = "claude-abc"
	srv := newRepairTestServer(client, &models.Session{ID: "sess-1", WorktreePath: "/tmp/wt"})

	_, err := srv.StartAgentRun(t.Context(), &bossanovav1.StartAgentRunHostRequest{
		SessionId: "sess-1",
		Prompt:    "/boss-repair",
	})
	if grpcstatus.Code(err) != codes.FailedPrecondition {
		t.Fatalf("code = %v, want FailedPrecondition", grpcstatus.Code(err))
	}
	if !strings.Contains(err.Error(), "StartChatRun") {
		t.Fatalf("error = %q, want StartChatRun guidance", err.Error())
	}
	if client.startCall.plan != "" {
		t.Fatalf("StartAgentRun plan = %q, want no headless repair launch", client.startCall.plan)
	}
}

func TestStartAgentRun_NoClient(t *testing.T) {
	srv := newTestHostServiceServer(&mockVCSProvider{})
	_, err := srv.StartAgentRun(t.Context(), &bossanovav1.StartAgentRunHostRequest{SessionId: "x", Prompt: "p"})
	if grpcstatus.Code(err) != codes.FailedPrecondition {
		t.Fatalf("code = %v, want FailedPrecondition", grpcstatus.Code(err))
	}
}

func TestStartAgentRun_SessionNotFound(t *testing.T) {
	client := newFakeAgentClient()
	client.startResp = "claude-xyz"
	srv := newRepairTestServer(client) // no sessions registered

	_, err := srv.StartAgentRun(t.Context(), &bossanovav1.StartAgentRunHostRequest{
		SessionId: "missing",
		Prompt:    "fix this bug",
	})
	if grpcstatus.Code(err) != codes.NotFound {
		t.Fatalf("code = %v, want NotFound", grpcstatus.Code(err))
	}
}

func TestStartAgentRun_AlreadyActive(t *testing.T) {
	client := newFakeAgentClient()
	client.startResp = "claude-1"
	srv := newRepairTestServer(client, &models.Session{ID: "sess-1", WorktreePath: "/tmp/wt"})

	if _, err := srv.StartAgentRun(t.Context(), &bossanovav1.StartAgentRunHostRequest{
		SessionId: "sess-1", Prompt: "p",
	}); err != nil {
		t.Fatalf("first StartAgentRun: %v", err)
	}

	// Second call while the first is still IsRunning must return AlreadyExists.
	_, err := srv.StartAgentRun(t.Context(), &bossanovav1.StartAgentRunHostRequest{
		SessionId: "sess-1", Prompt: "p",
	})
	if grpcstatus.Code(err) != codes.AlreadyExists {
		t.Fatalf("code = %v, want AlreadyExists", grpcstatus.Code(err))
	}
}

func TestStartAgentRun_StaleEntryReplaced(t *testing.T) {
	client := newFakeAgentClient()
	client.startResp = "claude-1"
	srv := newRepairTestServer(client, &models.Session{ID: "sess-1", WorktreePath: "/tmp/wt"})

	if _, err := srv.StartAgentRun(t.Context(), &bossanovav1.StartAgentRunHostRequest{
		SessionId: "sess-1", Prompt: "p",
	}); err != nil {
		t.Fatalf("first StartAgentRun: %v", err)
	}
	client.finish("claude-1", "")
	client.startResp = "claude-2"

	resp, err := srv.StartAgentRun(t.Context(), &bossanovav1.StartAgentRunHostRequest{
		SessionId: "sess-1", Prompt: "p",
	})
	if err != nil {
		t.Fatalf("second StartAgentRun after first finished: %v", err)
	}
	if resp.GetAgentSessionId() != "claude-2" {
		t.Errorf("AgentSessionId = %q, want claude-2", resp.GetAgentSessionId())
	}
}

func TestWaitAgentRun_CleanExit(t *testing.T) {
	client := newFakeAgentClient()
	client.finish("claude-x", "")
	srv := newRepairTestServer(client)
	// Seed the reverse-index so WaitAgentRun can route by agent_session_id
	// alone — production seeds this from StartAgentRun, but these unit
	// tests exercise WaitAgentRun in isolation.
	srv.agentSessionByID["claude-x"] = "claude"

	resp, err := srv.WaitAgentRun(t.Context(), &bossanovav1.WaitAgentRunHostRequest{AgentSessionId: "claude-x"})
	if err != nil {
		t.Fatalf("WaitAgentRun: %v", err)
	}
	if resp.GetExitError() != "" {
		t.Errorf("ExitError = %q, want empty", resp.GetExitError())
	}
}

func TestWaitAgentRun_NonZeroExit(t *testing.T) {
	client := newFakeAgentClient()
	client.finish("claude-x", "exit status 1")
	srv := newRepairTestServer(client)
	srv.agentSessionByID["claude-x"] = "claude"

	resp, err := srv.WaitAgentRun(t.Context(), &bossanovav1.WaitAgentRunHostRequest{AgentSessionId: "claude-x"})
	if err != nil {
		t.Fatalf("WaitAgentRun: %v", err)
	}
	if resp.GetExitError() != "exit status 1" {
		t.Errorf("ExitError = %q, want %q", resp.GetExitError(), "exit status 1")
	}
}

func TestWaitAgentRun_ContextCancel(t *testing.T) {
	client := newFakeAgentClient()
	client.running["claude-x"] = true // never completes
	srv := newRepairTestServer(client)
	srv.agentSessionByID["claude-x"] = "claude"

	ctx, cancel := context.WithCancel(t.Context())
	go func() {
		time.Sleep(50 * time.Millisecond)
		cancel()
	}()
	_, err := srv.WaitAgentRun(ctx, &bossanovav1.WaitAgentRunHostRequest{AgentSessionId: "claude-x"})
	if grpcstatus.Code(err) != codes.Canceled {
		t.Fatalf("code = %v, want Canceled", grpcstatus.Code(err))
	}
}

// TestStartAgentRun_RoutesByAgentName verifies that when multiple agent
// clients are registered, StartAgentRun forwards to the one whose name
// matches the session's AgentName. The other clients must remain
// untouched — that's the per-session routing the multi-agent migration
// is selling.
func TestStartAgentRun_RoutesByAgentName(t *testing.T) {
	claudeClient := newFakeAgentClient()
	claudeClient.startResp = "claude-1"
	openCodeClient := newFakeAgentClient()
	openCodeClient.startResp = "opencode-1"

	srv := newTestHostServiceServer(&mockVCSProvider{})
	srv.SetProofEnvResolver(proofenv.NewNoop()) // hermetic: no real keyring on the spawn path
	store := &fakeSessionStore{sessions: map[string]*models.Session{
		"sess-opencode": {ID: "sess-opencode", WorktreePath: "/tmp/wt", AgentName: "opencode"},
	}}
	srv.sessionStore = store
	srv.agentClients = agent.NewClients(map[string]agent.RunnerClient{
		"claude":   claudeClient,
		"opencode": openCodeClient,
	})
	srv.agentLogsDir = "/tmp/agent-logs"

	resp, err := srv.StartAgentRun(t.Context(), &bossanovav1.StartAgentRunHostRequest{
		SessionId: "sess-opencode",
		Prompt:    "/repair",
	})
	if err != nil {
		t.Fatalf("StartAgentRun: %v", err)
	}
	if resp.GetAgentSessionId() != "opencode-1" {
		t.Errorf("AgentSessionId = %q, want opencode-1", resp.GetAgentSessionId())
	}
	if openCodeClient.startCall.workDir == "" {
		t.Error("expected opencode StartAgentRun to be called")
	}
	if claudeClient.startCall.workDir != "" {
		t.Error("did not expect claude StartAgentRun to be called")
	}
	if got := srv.agentSessionByID["opencode-1"]; got != "opencode" {
		t.Errorf("reverse index = %q, want opencode", got)
	}
}

// TestStartAgentRun_UnknownAgent verifies that StartAgentRun returns a
// FailedPrecondition error when the session's AgentName has no entry in
// the registry. Defense in depth against drift between persisted
// agent_name and the loaded plugin set.
func TestStartAgentRun_UnknownAgent(t *testing.T) {
	client := newFakeAgentClient()
	srv := newTestHostServiceServer(&mockVCSProvider{})
	store := &fakeSessionStore{sessions: map[string]*models.Session{
		"sess-1": {ID: "sess-1", WorktreePath: "/tmp/wt", AgentName: "ghost"},
	}}
	srv.sessionStore = store
	srv.agentClients = agent.NewClients(map[string]agent.RunnerClient{"claude": client})
	srv.agentLogsDir = "/tmp/agent-logs"

	_, err := srv.StartAgentRun(t.Context(), &bossanovav1.StartAgentRunHostRequest{
		SessionId: "sess-1", Prompt: "p",
	})
	if grpcstatus.Code(err) != codes.FailedPrecondition {
		t.Fatalf("code = %v, want FailedPrecondition", grpcstatus.Code(err))
	}
}

// fakeRepoStore is a minimal db.RepoStore stub that serves a fixed list of
// repos from List() and Get(). All other methods panic to surface unexpected
// usage.
type fakeRepoStore struct {
	db.RepoStore
	repos []*models.Repo
}

func (f *fakeRepoStore) List(_ context.Context) ([]*models.Repo, error) {
	return f.repos, nil
}

func (f *fakeRepoStore) Get(_ context.Context, id string) (*models.Repo, error) {
	for _, r := range f.repos {
		if r.ID == id {
			return r, nil
		}
	}
	return nil, domain.ErrNotFound
}

// TestStartAgentRun_ProofEnvOnlyForTrustedRepo checks repair secret and project trust.
func TestStartAgentRun_ProofEnvOnlyForTrustedRepo(t *testing.T) {
	for _, trusted := range []bool{false, true} {
		t.Run(fmt.Sprintf("trusted=%v", trusted), func(t *testing.T) {
			client := newFakeAgentClient()
			client.startResp = "claude-1"
			srv := newTestHostServiceServer(&mockVCSProvider{})
			srv.SetProofEnvResolver(proofenv.StaticResolver{Env: map[string]string{
				proofenv.EnvAnthropicAPIKey:    "secret-anthropic",
				proofenv.EnvCloudflareAPIToken: "secret-cf",
			}})
			srv.sessionStore = &fakeSessionStore{sessions: map[string]*models.Session{
				"sess-1": {ID: "sess-1", RepoID: "repo-1", WorktreePath: t.TempDir(), AgentName: "claude"},
			}}
			srv.repoStore = &fakeRepoStore{repos: []*models.Repo{{ID: "repo-1", IsTrusted: trusted}}}
			srv.agentClients = agent.NewClients(map[string]agent.RunnerClient{"claude": client})
			srv.agentLogsDir = t.TempDir()

			if _, err := srv.StartAgentRun(t.Context(), &bossanovav1.StartAgentRunHostRequest{
				SessionId: "sess-1", Prompt: "/repair",
			}); err != nil {
				t.Fatalf("StartAgentRun: %v", err)
			}
			wantTrust := bossanovav1.ProjectTrustDecision_PROJECT_TRUST_DECISION_REVOKE
			if trusted {
				wantTrust = bossanovav1.ProjectTrustDecision_PROJECT_TRUST_DECISION_GRANT
			}
			if got := client.startCall.projectTrust; got != wantTrust {
				t.Errorf("repair run project trust = %v, want %v", got, wantTrust)
			}
			if got := client.startCall.shouldTrustProjectConfig; got != trusted {
				t.Errorf("repair run project config trust = %v, want %v", got, trusted)
			}
			env := client.startCall.extraEnv
			for _, key := range proofenv.UploadKeys() {
				if value, ok := env[key]; !ok || value != "" {
					t.Errorf("upload key %s not pinned empty", key)
				}
			}
			if trusted {
				for key, want := range map[string]string{
					proofenv.EnvAnthropicAPIKey:    "secret-anthropic",
					proofenv.EnvCloudflareAPIToken: "",
				} {
					if got := env[key]; got != want {
						t.Errorf("trusted: ExtraEnv %s = %q, want %q", key, got, want)
					}
				}
				return
			}
			for _, key := range proofenv.Keys() {
				if got, ok := env[key]; !ok || got != "" {
					t.Errorf("untrusted: ExtraEnv %s = %q (present %v), want pinned to empty", key, got, ok)
				}
			}
		})
	}
}

// fakeSessionStoreWithListActive extends fakeSessionStore with ListActive so
// that ListSessions tests can control which sessions are returned per repo.
type fakeSessionStoreWithListActive struct {
	fakeSessionStore
	// sessionsByRepo maps repoID → sessions returned by ListActive.
	sessionsByRepo map[string][]*models.Session
}

func (f *fakeSessionStoreWithListActive) ListActive(_ context.Context, repoID string) ([]*models.Session, error) {
	return f.sessionsByRepo[repoID], nil
}

// fakeAgentChatStore is a minimal db.AgentChatStore stub that returns a
// pre-configured list of chats for a given session ID.
type fakeAgentChatStore struct {
	db.AgentChatStore
	chatsBySession map[string][]*domain.AgentChat
	chatsByAgent   map[string]*domain.AgentChat
	updatedTmux    []string
	// updateProviderCalls / updateProviderCtxErr record the provider-id persist
	// so a test can prove it no longer runs on the (possibly exhausted)
	// discovery context (BOS-844). ctxErr is sampled at call time; a live
	// context reads nil, an inherited spent one reads DeadlineExceeded.
	updateProviderCalls  int
	updateProviderCtxErr error
}

func (f *fakeAgentChatStore) ListBySession(_ context.Context, sessionID string) ([]*domain.AgentChat, error) {
	return f.chatsBySession[sessionID], nil
}

func (f *fakeAgentChatStore) GetByAgentSessionID(_ context.Context, agentSessionID string) (*domain.AgentChat, error) {
	return f.chatsByAgent[agentSessionID], nil
}

func (f *fakeAgentChatStore) UpdateProviderSessionID(ctx context.Context, agentSessionID string, providerSessionID *string) error {
	f.updateProviderCalls++
	f.updateProviderCtxErr = ctx.Err()
	if chat := f.chatsByAgent[agentSessionID]; chat != nil {
		chat.ProviderSessionID = providerSessionID
	}
	return nil
}

func TestListSessions_PopulatesPRMetadata(t *testing.T) {
	repoID := "repo-1"
	sessID := "sess-1"
	repoOriginURL := "https://github.com/owner/repo"
	prNumber := 42

	srv := newTestHostServiceServer(&mockVCSProvider{})
	srv.repoStore = &fakeRepoStore{
		repos: []*models.Repo{{ID: repoID, DisplayName: "Test Repo", OriginURL: repoOriginURL}},
	}
	srv.sessionStore = &fakeSessionStoreWithListActive{
		sessionsByRepo: map[string][]*models.Session{
			repoID: {{ID: sessID, RepoID: repoID, Title: "my session", PRNumber: &prNumber}},
		},
	}
	srv.displayTracker = status.NewDisplayTracker()
	srv.agentChats = &fakeAgentChatStore{}

	resp, err := srv.ListSessions(t.Context(), &bossanovav1.HostServiceListSessionsRequest{})
	if err != nil {
		t.Fatalf("ListSessions: %v", err)
	}
	sessions := resp.GetSessions()
	if len(sessions) != 1 {
		t.Fatalf("expected 1 session, got %d", len(sessions))
	}
	s := sessions[0]
	if got := s.GetRepoOriginUrl(); got != repoOriginURL {
		t.Fatalf("RepoOriginUrl=%q, want %q", got, repoOriginURL)
	}
	if s.PrNumber == nil {
		t.Fatal("PrNumber=nil, want 42")
	}
	if got := s.GetPrNumber(); got != int32(prNumber) {
		t.Fatalf("PrNumber=%d, want %d", got, prNumber)
	}
}

// TestListSessions_HidesARestoredStatusUntilALivePoll covers a PR red when the
// daemon stopped and green by the time it restarted. Until the first live poll
// reads it, the repair sweep must see no status, not the red it restored, or
// it starts a repair on a green PR. The live poll's status is served as ever.
func TestListSessions_HidesARestoredStatusUntilALivePoll(t *testing.T) {
	repoID := "repo-1"
	prNumber := 42
	srv := newTestHostServiceServer(&mockVCSProvider{})
	srv.repoStore = &fakeRepoStore{repos: []*models.Repo{{ID: repoID}}}
	srv.sessionStore = &fakeSessionStoreWithListActive{
		sessionsByRepo: map[string][]*models.Session{repoID: {{ID: "s", RepoID: repoID, PRNumber: &prNumber}}},
	}
	srv.displayTracker = status.NewDisplayTracker()
	srv.agentChats = &fakeAgentChatStore{}
	served := func() *bossanovav1.Session {
		resp, err := srv.ListSessions(t.Context(), &bossanovav1.HostServiceListSessionsRequest{})
		if err != nil {
			t.Fatalf("ListSessions: %v", err)
		}
		if len(resp.GetSessions()) != 1 {
			t.Fatalf("expected 1 session, got %d", len(resp.GetSessions()))
		}
		return resp.GetSessions()[0]
	}

	srv.displayTracker.Restore("s", vcs.DisplayInfo{Status: vcs.DisplayStatusFailing, HasFailures: true, HeadSHA: "red"}, time.Now().Add(-time.Hour))
	if s := served(); s.GetDisplayStatus() != bossanovav1.DisplayStatus_DISPLAY_STATUS_UNSPECIFIED || s.GetDisplayHasFailures() || s.GetPrDisplayHeadSha() != "" {
		t.Fatalf("a restored red served to plugins as %v failures=%v head=%q, want no status", s.GetDisplayStatus(), s.GetDisplayHasFailures(), s.GetPrDisplayHeadSha())
	}

	srv.displayTracker.Set("s", vcs.DisplayInfo{Status: vcs.DisplayStatusFailing, HasFailures: true, HeadSHA: "red"})
	if s := served(); s.GetDisplayStatus() != bossanovav1.DisplayStatus_DISPLAY_STATUS_FAILING || !s.GetDisplayHasFailures() || s.GetPrDisplayHeadSha() != "red" {
		t.Fatalf("a live red served to plugins as %v failures=%v head=%q", s.GetDisplayStatus(), s.GetDisplayHasFailures(), s.GetPrDisplayHeadSha())
	}
}

// TestSetRepairStatus_LeaseEnforcement verifies the single-repairer invariant
// (BOS-234): the first dispatcher takes the lease and its session reads
// repair_active=true; a second, different dispatcher is refused with a clean
// FailedPrecondition while the lease is held; the holder can re-acquire
// (re-entrant); and clearing IsRepairing releases the lease so another
// dispatcher can take over.
func TestSetRepairStatus_LeaseEnforcement(t *testing.T) {
	srv := newTestHostServiceServer(&mockVCSProvider{})
	srv.displayTracker = status.NewDisplayTracker()
	srv.repairLease = status.NewRepairLeaseManager()

	const sessID = "sess-1"
	ctx := t.Context()

	// First dispatcher acquires the lease.
	if _, err := srv.SetRepairStatus(ctx, &bossanovav1.SetRepairStatusRequest{
		SessionId: sessID, IsRepairing: true, DispatcherId: "plugin-A",
	}); err != nil {
		t.Fatalf("first SetRepairStatus: %v", err)
	}
	if !srv.repairLease.Active(sessID) {
		t.Fatal("lease should be active after first acquire")
	}

	// A second, different dispatcher is refused cleanly.
	_, err := srv.SetRepairStatus(ctx, &bossanovav1.SetRepairStatusRequest{
		SessionId: sessID, IsRepairing: true, DispatcherId: "driver-B",
	})
	if grpcstatus.Code(err) != codes.FailedPrecondition {
		t.Fatalf("second dispatcher: got code %v (err %v), want FailedPrecondition", grpcstatus.Code(err), err)
	}
	if got := srv.repairLease.HolderOf(sessID); got != "plugin-A" {
		t.Fatalf("holder after refusal = %q, want plugin-A", got)
	}

	// The holder may re-acquire across passes (re-entrant).
	if _, err := srv.SetRepairStatus(ctx, &bossanovav1.SetRepairStatusRequest{
		SessionId: sessID, IsRepairing: true, DispatcherId: "plugin-A",
	}); err != nil {
		t.Fatalf("re-acquire by holder: %v", err)
	}

	// Releasing (IsRepairing=false) frees the lease for the next dispatcher.
	if _, err := srv.SetRepairStatus(ctx, &bossanovav1.SetRepairStatusRequest{
		SessionId: sessID, IsRepairing: false, DispatcherId: "plugin-A",
	}); err != nil {
		t.Fatalf("release: %v", err)
	}
	if srv.repairLease.Active(sessID) {
		t.Fatal("lease should be inactive after release")
	}
	if _, err := srv.SetRepairStatus(ctx, &bossanovav1.SetRepairStatusRequest{
		SessionId: sessID, IsRepairing: true, DispatcherId: "driver-B",
	}); err != nil {
		t.Fatalf("takeover after release: %v", err)
	}
}

// TestSetRepairStatus_NoLeaseManager verifies SetRepairStatus still toggles the
// advisory display flag when no lease manager is wired (nil-safe legacy path).
func TestSetRepairStatus_NoLeaseManager(t *testing.T) {
	srv := newTestHostServiceServer(&mockVCSProvider{})
	srv.displayTracker = status.NewDisplayTracker()
	// repairLease intentionally left nil.

	if _, err := srv.SetRepairStatus(t.Context(), &bossanovav1.SetRepairStatusRequest{
		SessionId: "sess-1", IsRepairing: true, DispatcherId: "plugin-A",
	}); err != nil {
		t.Fatalf("SetRepairStatus without lease manager: %v", err)
	}
	if e := srv.displayTracker.Get("sess-1"); e == nil || !e.IsRepairing {
		t.Fatal("display flag should be set even without a lease manager")
	}
}

// TestListSessions_PopulatesLastChatActivityAt verifies that ListSessions sets
// LastChatActivityAt to the maximum LastOutputAt across all live chat tracker
// entries for a session, and that HasActiveChat remains true.
func TestListSessions_PopulatesLastChatActivityAt(t *testing.T) {
	olderTime := time.Now().Add(-30 * time.Second)
	newerTime := time.Now().Add(-5 * time.Second)

	repoID := "repo-1"
	sessID := "sess-1"

	// Build the real Tracker and seed two live entries (both within
	// StaleThreshold via Update, which stamps ReceivedAt = time.Now()).
	tracker := status.NewTracker()
	tracker.Update("chat-old", bossanovav1.ChatStatus_CHAT_STATUS_IDLE, olderTime)
	tracker.Update("chat-new", bossanovav1.ChatStatus_CHAT_STATUS_IDLE, newerTime)

	srv := newTestHostServiceServer(&mockVCSProvider{})
	srv.repoStore = &fakeRepoStore{
		repos: []*models.Repo{{ID: repoID, DisplayName: "Test Repo"}},
	}
	srv.sessionStore = &fakeSessionStoreWithListActive{
		sessionsByRepo: map[string][]*models.Session{
			repoID: {{ID: sessID, RepoID: repoID, Title: "my session", LastRepairReviewFingerprint: "review-fp-1"}},
		},
	}
	srv.displayTracker = status.NewDisplayTracker()
	srv.agentChats = &fakeAgentChatStore{
		chatsBySession: map[string][]*domain.AgentChat{
			sessID: {
				// Order matters: newer-first ensures a buggy "last-wins"
				// implementation would fail (it would keep the older value).
				{AgentSessionID: "chat-new"},
				{AgentSessionID: "chat-old"},
			},
		},
	}
	srv.chatTracker = tracker

	resp, err := srv.ListSessions(t.Context(), &bossanovav1.HostServiceListSessionsRequest{})
	if err != nil {
		t.Fatalf("ListSessions: %v", err)
	}
	sessions := resp.GetSessions()
	if len(sessions) != 1 {
		t.Fatalf("expected 1 session, got %d", len(sessions))
	}
	s := sessions[0]
	if !s.GetHasActiveChat() {
		t.Error("HasActiveChat should be true")
	}
	if s.GetLastChatActivityAt() == nil {
		t.Fatal("LastChatActivityAt should be populated")
	}
	if got := s.GetLastRepairReviewFingerprint(); got != "review-fp-1" {
		t.Fatalf("LastRepairReviewFingerprint=%q, want review-fp-1", got)
	}
	gotTime := s.GetLastChatActivityAt().AsTime()
	// 1ms tolerance for any rounding through timestamppb.
	if gotTime.Sub(newerTime).Abs() > time.Millisecond {
		t.Errorf("LastChatActivityAt = %v, want %v (the newer time)", gotTime, newerTime)
	}
}

func TestRecordRepairOutcomePersistsReviewFingerprint(t *testing.T) {
	repoID := "repo-1"
	store := &fakeSessionStore{sessions: map[string]*models.Session{
		"sess-1": {ID: "sess-1", RepoID: repoID},
	}}
	sessionStore := &fakeSessionStoreWithListActive{
		fakeSessionStore: *store,
		sessionsByRepo: map[string][]*models.Session{
			repoID: {store.sessions["sess-1"]},
		},
	}

	srv := newTestHostServiceServer(&mockVCSProvider{})
	srv.repoStore = &fakeRepoStore{
		repos: []*models.Repo{{ID: repoID, DisplayName: "Test Repo"}},
	}
	srv.sessionStore = sessionStore
	srv.displayTracker = status.NewDisplayTracker()
	srv.agentChats = &fakeAgentChatStore{}

	reviewFingerprint := "review-fp-2"
	_, err := srv.RecordRepairOutcome(t.Context(), &bossanovav1.RecordRepairOutcomeRequest{
		SessionId:         "sess-1",
		StartedAtUnix:     1779238800,
		HeadSha:           "abc123",
		DisplayStatus:     bossanovav1.DisplayStatus_DISPLAY_STATUS_REJECTED,
		ReviewFingerprint: &reviewFingerprint,
	})
	if err != nil {
		t.Fatalf("RecordRepairOutcome: %v", err)
	}
	if sessionStore.updateRepairDiagnostics == nil {
		t.Fatal("UpdateRepairDiagnostics was not called")
	}
	if got := sessionStore.updateRepairDiagnostics.ReviewFingerprint; got == nil || *got != "review-fp-2" {
		t.Fatalf("ReviewFingerprint=%v, want review-fp-2", got)
	}

	listResp, err := srv.ListSessions(t.Context(), &bossanovav1.HostServiceListSessionsRequest{})
	if err != nil {
		t.Fatalf("ListSessions: %v", err)
	}
	if got := listResp.GetSessions()[0].GetLastRepairReviewFingerprint(); got != "review-fp-2" {
		t.Fatalf("LastRepairReviewFingerprint=%q, want review-fp-2", got)
	}
}

// TestRecordRepairOutcomeBlockedReasonRoutesToBlockedLane verifies that a
// non-empty blocked_reason routes the outcome into the blocked lane —
// UpdateRepairBlocked is called and UpdateRepairDiagnostics is NOT, so the
// consecutive-failure counter is left untouched (BOS-153).
func TestRecordRepairOutcomeBlockedReasonRoutesToBlockedLane(t *testing.T) {
	store := &fakeSessionStore{sessions: map[string]*models.Session{
		"sess-1": {ID: "sess-1", RepoID: "repo-1"},
	}}

	srv := newTestHostServiceServer(&mockVCSProvider{})
	srv.sessionStore = store

	_, err := srv.RecordRepairOutcome(t.Context(), &bossanovav1.RecordRepairOutcomeRequest{
		SessionId:     "sess-1",
		StartedAtUnix: 1779238800,
		BlockedReason: "  displace blocked: chat working  ",
	})
	if err != nil {
		t.Fatalf("RecordRepairOutcome: %v", err)
	}
	if store.updateRepairBlocked == nil {
		t.Fatal("UpdateRepairBlocked was not called")
	}
	if got := store.updateRepairBlocked.reason; got != "displace blocked: chat working" {
		t.Fatalf("blocked reason=%q, want trimmed %q", got, "displace blocked: chat working")
	}
	if !store.updateRepairBlocked.at.Equal(time.Unix(1779238800, 0)) {
		t.Fatalf("blocked at=%v, want %v", store.updateRepairBlocked.at, time.Unix(1779238800, 0))
	}
	if store.updateRepairDiagnostics != nil {
		t.Fatal("UpdateRepairDiagnostics must NOT be called for a blocked outcome")
	}
}

// TestListSessions_LeavesLastChatActivityNilWhenNoLiveChat verifies that when a
// session has no chats registered against it, ListSessions leaves
// LastChatActivityAt nil and HasActiveChat false.
func TestListSessions_LeavesLastChatActivityNilWhenNoLiveChat(t *testing.T) {
	repoID := "repo-1"
	sessID := "sess-1"

	srv := newTestHostServiceServer(&mockVCSProvider{})
	srv.repoStore = &fakeRepoStore{
		repos: []*models.Repo{{ID: repoID, DisplayName: "Test Repo"}},
	}
	srv.sessionStore = &fakeSessionStoreWithListActive{
		sessionsByRepo: map[string][]*models.Session{
			repoID: {{ID: sessID, RepoID: repoID, Title: "my session"}},
		},
	}
	srv.displayTracker = status.NewDisplayTracker()
	// No chats registered for this session.
	srv.agentChats = &fakeAgentChatStore{
		chatsBySession: map[string][]*domain.AgentChat{},
	}
	srv.chatTracker = status.NewTracker()

	resp, err := srv.ListSessions(t.Context(), &bossanovav1.HostServiceListSessionsRequest{})
	if err != nil {
		t.Fatalf("ListSessions: %v", err)
	}
	sessions := resp.GetSessions()
	if len(sessions) != 1 {
		t.Fatalf("expected 1 session, got %d", len(sessions))
	}
	s := sessions[0]
	if s.GetHasActiveChat() {
		t.Error("HasActiveChat should be false when no chats exist")
	}
	if s.GetLastChatActivityAt() != nil {
		t.Errorf("LastChatActivityAt should be nil, got %v", s.GetLastChatActivityAt())
	}
}

// TestListSessions_IgnoresFailedStartChatsForActiveCheck verifies that an
// agent_chats row whose StartError is non-empty is excluded from the
// HasActiveChat / LastChatActivityAt computation, even when the chat
// tracker still has a fresh entry for that agent_session_id.
//
// Regression: a pre-fix repair attempt left an orphan tmux pane alive.
// The post-fix code preserves the failed-start agent_chats row (good),
// but the row's AgentSessionID was still being looked up in the chat
// tracker — and the tmux poller kept that entry warm because the pane
// hadn't been killed. Result: HasActiveChat=true forever, repair idle
// gate defers every sweep, session never auto-repairs.
func TestListSessions_IgnoresFailedStartChatsForActiveCheck(t *testing.T) {
	repoID := "repo-1"
	sessID := "sess-1"
	failedAgentSessionID := "chat-failed-start"

	// Fresh tracker entry for the failed chat's agent_session_id — this
	// simulates an orphan tmux pane that the tmux_poller is still
	// stamping heartbeats against.
	tracker := status.NewTracker()
	tracker.Update(failedAgentSessionID, bossanovav1.ChatStatus_CHAT_STATUS_IDLE, time.Now())

	startErr := "send plan failed: ready marker not seen in pane"

	srv := newTestHostServiceServer(&mockVCSProvider{})
	srv.repoStore = &fakeRepoStore{
		repos: []*models.Repo{{ID: repoID, DisplayName: "Test Repo"}},
	}
	srv.sessionStore = &fakeSessionStoreWithListActive{
		sessionsByRepo: map[string][]*models.Session{
			repoID: {{ID: sessID, RepoID: repoID, Title: "my session"}},
		},
	}
	srv.displayTracker = status.NewDisplayTracker()
	srv.agentChats = &fakeAgentChatStore{
		chatsBySession: map[string][]*domain.AgentChat{
			sessID: {
				{AgentSessionID: failedAgentSessionID, StartError: &startErr},
			},
		},
	}
	srv.chatTracker = tracker

	resp, err := srv.ListSessions(t.Context(), &bossanovav1.HostServiceListSessionsRequest{})
	if err != nil {
		t.Fatalf("ListSessions: %v", err)
	}
	sessions := resp.GetSessions()
	if len(sessions) != 1 {
		t.Fatalf("expected 1 session, got %d", len(sessions))
	}
	s := sessions[0]
	if s.GetHasActiveChat() {
		t.Error("HasActiveChat should be false when the only chat has StartError set")
	}
	if s.GetLastChatActivityAt() != nil {
		t.Errorf("LastChatActivityAt should be nil for failed-start chats, got %v", s.GetLastChatActivityAt())
	}
}

// TestListSessions_IgnoresStaleRepairChatsForActiveCheck verifies that a
// repair-owned tmux chat the tracker deems displaceable (idle past the repair
// window) does not make the parent session look user-active. StartChatRun and
// ReclaimRepairChat own repair-chat concurrency; ListSessions' HasActiveChat
// field is the user-idle gate that decides whether repair may start.
//
// BOS-153: displaceability comes solely from the sampled chat tracker; no
// pipe-pane log file is created here at all, proving the deleted log-mtime
// staleness has no bearing on this computation.
func TestListSessions_IgnoresStaleRepairChatsForActiveCheck(t *testing.T) {
	repoID := "repo-1"
	sessID := "sess-1"
	repairAgentSessionID := "chat-repair-stale"
	tmuxName := "boss-repair-stale"

	tracker := status.NewTracker()
	// Tracker says the repair chat has produced no visible output for 31m —
	// well past repairDisplaceMinIdle — so it is displaceable and must not
	// count as an active chat.
	tracker.Update(repairAgentSessionID, bossanovav1.ChatStatus_CHAT_STATUS_IDLE, time.Now().Add(-31*time.Minute))

	srv := newTestHostServiceServer(&mockVCSProvider{})
	srv.repoStore = &fakeRepoStore{
		repos: []*models.Repo{{ID: repoID, DisplayName: "Test Repo"}},
	}
	srv.sessionStore = &fakeSessionStoreWithListActive{
		sessionsByRepo: map[string][]*models.Session{
			repoID: {{ID: sessID, RepoID: repoID, Title: "my session"}},
		},
	}
	srv.displayTracker = status.NewDisplayTracker()
	srv.agentChats = &fakeAgentChatStore{
		chatsBySession: map[string][]*domain.AgentChat{
			sessID: {
				{AgentSessionID: repairAgentSessionID, Title: "Repair: my session", Role: domain.AgentChatRoleRepair, TmuxSessionName: &tmuxName},
			},
		},
	}
	srv.chatTracker = tracker

	resp, err := srv.ListSessions(t.Context(), &bossanovav1.HostServiceListSessionsRequest{})
	if err != nil {
		t.Fatalf("ListSessions: %v", err)
	}
	sessions := resp.GetSessions()
	if len(sessions) != 1 {
		t.Fatalf("expected 1 session, got %d", len(sessions))
	}
	s := sessions[0]
	if s.GetHasActiveChat() {
		t.Error("HasActiveChat should be false when the only active chat is a repair chat")
	}
	if s.GetLastChatActivityAt() != nil {
		t.Errorf("LastChatActivityAt should be nil for stale repair chats, got %v", s.GetLastChatActivityAt())
	}
}

func TestHostServiceProviderErrorPropagates(t *testing.T) {
	mock := &mockVCSProvider{
		err: errors.New("GitHub API rate limit exceeded"),
	}
	srv := newTestHostServiceServer(mock)
	ctx := context.Background()

	_, err := srv.ListOpenPRs(ctx, &bossanovav1.ListOpenPRsRequest{RepoOriginUrl: "https://github.com/foo/bar"})
	if err == nil {
		t.Fatal("expected error from ListOpenPRs")
	}

	_, err = srv.GetCheckResults(ctx, &bossanovav1.GetCheckResultsRequest{RepoOriginUrl: "https://github.com/foo/bar", PrNumber: 1})
	if err == nil {
		t.Fatal("expected error from GetCheckResults")
	}

	_, err = srv.GetPRStatus(ctx, &bossanovav1.GetPRStatusRequest{RepoOriginUrl: "https://github.com/foo/bar", PrNumber: 1})
	if err == nil {
		t.Fatal("expected error from GetPRStatus")
	}
}

// --- CompleteAgentRun (Task 3) ---

// newRunCompleteServer builds a HostServiceServer wired with a real
// DisplayTracker so CompleteAgentRun's SetRepairing(false) path is
// observable by the test.
func newRunCompleteServer() *HostServiceServer {
	srv := newTestHostServiceServer(&mockVCSProvider{})
	srv.displayTracker = status.NewDisplayTracker()
	return srv
}

func TestCompleteAgentRun_HappyPath(t *testing.T) {
	srv := newRunCompleteServer()
	srv.displayTracker.SetRepairing("sess-1", true)
	ch := srv.registerRun("sess-1", "agent-1", "tok-1")

	sessionID, err := srv.CompleteAgentRun(t.Context(), "agent-1", "tok-1", "")
	if err != nil {
		t.Fatalf("CompleteAgentRun: %v", err)
	}
	if sessionID != "sess-1" {
		t.Errorf("sessionID = %q, want sess-1", sessionID)
	}
	select {
	case res := <-ch:
		if res.exitError != "" {
			t.Errorf("exitError = %q, want empty", res.exitError)
		}
	case <-time.After(time.Second):
		t.Fatal("completion channel did not receive a value")
	}
	// Channel entry cleared on first signal so a duplicate POST won't
	// double-signal. Token + reverse-session entries intentionally survive
	// (WaitChatRun owns their cleanup) so duplicate POSTs still authenticate
	// and short-circuit to 200.
	srv.runMu.Lock()
	_, hasComp := srv.runCompletion["agent-1"]
	_, hasTok := srv.runHookTokens["agent-1"]
	_, hasSess := srv.runSessionByID["agent-1"]
	srv.runMu.Unlock()
	if hasComp {
		t.Error("runCompletion[agent-1] should be cleared after first signal")
	}
	if !hasTok {
		t.Error("runHookTokens[agent-1] should survive — WaitChatRun owns cleanup")
	}
	if !hasSess {
		t.Error("runSessionByID[agent-1] should survive — WaitChatRun owns cleanup")
	}
	// IsRepairing flag cleared.
	if entry := srv.displayTracker.Get("sess-1"); entry != nil && entry.IsRepairing {
		t.Error("IsRepairing should be cleared after CompleteAgentRun")
	}
}

func TestCompleteAgentRun_PropagatesExitError(t *testing.T) {
	srv := newRunCompleteServer()
	ch := srv.registerRun("sess-1", "agent-1", "tok-1")

	const exitMsg = "claude crashed: signal: killed"
	if _, err := srv.CompleteAgentRun(t.Context(), "agent-1", "tok-1", exitMsg); err != nil {
		t.Fatalf("CompleteAgentRun: %v", err)
	}
	select {
	case res := <-ch:
		if res.exitError != exitMsg {
			t.Errorf("exitError = %q, want %q", res.exitError, exitMsg)
		}
	case <-time.After(time.Second):
		t.Fatal("completion channel did not receive a value")
	}
}

func TestCompleteAgentRun_AuthMismatch(t *testing.T) {
	srv := newRunCompleteServer()
	ch := srv.registerRun("sess-1", "agent-1", "right-token")

	sessionID, err := srv.CompleteAgentRun(t.Context(), "agent-1", "wrong-token", "")
	if !errors.Is(err, ErrAuthMismatch) {
		t.Fatalf("err = %v, want ErrAuthMismatch", err)
	}
	if sessionID != "sess-1" {
		t.Errorf("sessionID = %q, want sess-1 (caller may want to log it)", sessionID)
	}
	// Channel still empty — auth failure must not signal.
	select {
	case <-ch:
		t.Error("completion channel signalled despite auth mismatch")
	case <-time.After(50 * time.Millisecond):
	}
	// Run state still present so a retried POST with the right token works.
	srv.runMu.Lock()
	_, hasTok := srv.runHookTokens["agent-1"]
	srv.runMu.Unlock()
	if !hasTok {
		t.Error("run state cleared on auth mismatch; should remain so retries can succeed")
	}
}

func TestCompleteAgentRun_UnknownAgentSession(t *testing.T) {
	srv := newRunCompleteServer()
	sessionID, err := srv.CompleteAgentRun(t.Context(), "unknown", "tok", "")
	if !errors.Is(err, ErrAgentRunNotFound) {
		t.Fatalf("err = %v, want ErrAgentRunNotFound", err)
	}
	if sessionID != "" {
		t.Errorf("sessionID = %q, want empty for unknown id", sessionID)
	}
}

func TestCompleteAgentRun_DuplicatePOSTIdempotent(t *testing.T) {
	srv := newRunCompleteServer()
	ch := srv.registerRun("sess-1", "agent-1", "tok-1")

	// First POST signals the channel.
	sessionID, err := srv.CompleteAgentRun(t.Context(), "agent-1", "tok-1", "first")
	if err != nil {
		t.Fatalf("first CompleteAgentRun: %v", err)
	}
	if sessionID != "sess-1" {
		t.Fatalf("first CompleteAgentRun: sessionID=%q, want sess-1", sessionID)
	}
	// Second POST: token + reverse-session entries still present, channel
	// entry was cleared on the first call. Spec says duplicate POSTs are
	// idempotent and return 200 → err=nil, sessionID populated.
	sessionID2, err2 := srv.CompleteAgentRun(t.Context(), "agent-1", "tok-1", "second")
	if err2 != nil {
		t.Fatalf("second CompleteAgentRun: %v (expected nil — duplicate POST is idempotent per spec)", err2)
	}
	if sessionID2 != "sess-1" {
		t.Errorf("second CompleteAgentRun sessionID=%q, want sess-1", sessionID2)
	}
	// Channel received exactly the first signal.
	select {
	case res := <-ch:
		if res.exitError != "first" {
			t.Errorf("exitError = %q, want %q (only the first POST should have signalled)", res.exitError, "first")
		}
	case <-time.After(time.Second):
		t.Fatal("first POST did not signal channel")
	}
	// No second value — duplicate POST must not double-signal.
	select {
	case res, ok := <-ch:
		if ok {
			t.Errorf("unexpected second value on channel: %+v", res)
		}
	case <-time.After(50 * time.Millisecond):
		// Channel is empty (and not closed), which is the spec'd behavior.
	}
}

// TestValidateRunToken covers the non-mutating token check used by the
// /hooks/question/{agent_session_id} receiver. Unlike CompleteAgentRun it
// must never signal completion or mutate run state — it only reports whether
// the supplied bearer matches the recorded per-run token.
func TestValidateRunToken(t *testing.T) {
	srv := newRunCompleteServer()
	ch := srv.registerRun("sess-1", "agent-1", "right-token")

	if err := srv.ValidateRunToken(t.Context(), "agent-1", "right-token"); err != nil {
		t.Fatalf("ValidateRunToken(right) = %v, want nil", err)
	}
	if err := srv.ValidateRunToken(t.Context(), "agent-1", "wrong-token"); !errors.Is(err, ErrAuthMismatch) {
		t.Fatalf("ValidateRunToken(wrong) = %v, want ErrAuthMismatch", err)
	}
	if err := srv.ValidateRunToken(t.Context(), "unknown", "tok"); !errors.Is(err, ErrAgentRunNotFound) {
		t.Fatalf("ValidateRunToken(unknown) = %v, want ErrAgentRunNotFound", err)
	}

	// Validation must not have signalled the run's completion channel or torn
	// down its state — a subsequent real completion still works.
	select {
	case <-ch:
		t.Fatal("ValidateRunToken signalled the completion channel; it must be side-effect free")
	case <-time.After(50 * time.Millisecond):
	}
	srv.runMu.Lock()
	_, hasTok := srv.runHookTokens["agent-1"]
	srv.runMu.Unlock()
	if !hasTok {
		t.Error("ValidateRunToken must not clear run state")
	}
}

// TestHeadlessRunHookToken_ValidatesAndReleases covers the BOS-486 headless
// registry: a token handed to a headless run through its ExtraEnv authenticates
// via ValidateRunToken, a mismatch is still ErrAuthMismatch, and releasing the
// run returns it to ErrAgentRunNotFound (the 200 idempotent-no-op branch in the
// receiver) so the registry can't grow for the daemon's lifetime.
func TestHeadlessRunHookToken_ValidatesAndReleases(t *testing.T) {
	srv := newRunCompleteServer()
	srv.RegisterHeadlessRunHookToken("ses_opencode_1", "headless-token")

	if err := srv.ValidateRunToken(t.Context(), "ses_opencode_1", "headless-token"); err != nil {
		t.Fatalf("ValidateRunToken(right) = %v, want nil", err)
	}
	if err := srv.ValidateRunToken(t.Context(), "ses_opencode_1", "nope"); !errors.Is(err, ErrAuthMismatch) {
		t.Fatalf("ValidateRunToken(wrong) = %v, want ErrAuthMismatch", err)
	}

	srv.ReleaseHeadlessRunHookToken("ses_opencode_1")
	if err := srv.ValidateRunToken(t.Context(), "ses_opencode_1", "headless-token"); !errors.Is(err, ErrAgentRunNotFound) {
		t.Fatalf("ValidateRunToken after release = %v, want ErrAgentRunNotFound", err)
	}
	// Idempotent: releasing twice, or releasing an id that was never armed, is
	// a silent no-op (the completion path calls it unconditionally).
	srv.ReleaseHeadlessRunHookToken("ses_opencode_1")
	srv.ReleaseHeadlessRunHookToken("never-armed")
	srv.RegisterHeadlessRunHookToken("", "tok")
	srv.RegisterHeadlessRunHookToken("id", "")
	srv.runMu.Lock()
	n := len(srv.headlessHookTokens)
	srv.runMu.Unlock()
	if n != 0 {
		t.Errorf("headlessHookTokens holds %d entries, want 0", n)
	}
}

// TestHeadlessRunHookToken_DoesNotDisturbChatRunState is the no-regression
// guard for claude and codex: arming (or releasing) a headless question-hook
// token must not touch StartChatRun's runHookTokens tombstone, so
// /hooks/agent-run-complete keeps its exact 404/401/signal behaviour. The two
// registries are separate maps precisely so this holds.
func TestHeadlessRunHookToken_DoesNotDisturbChatRunState(t *testing.T) {
	srv := newRunCompleteServer()
	ch := srv.registerRun("sess-1", "agent-1", "chat-token")

	// A headless arm/release cycle on the SAME id must leave the chat run's
	// token — and therefore CompleteAgentRun — untouched.
	srv.RegisterHeadlessRunHookToken("agent-1", "headless-token")
	srv.ReleaseHeadlessRunHookToken("agent-1")

	if err := srv.ValidateRunToken(t.Context(), "agent-1", "chat-token"); err != nil {
		t.Fatalf("chat token no longer validates after a headless arm/release: %v", err)
	}
	sessionID, err := srv.CompleteAgentRun(t.Context(), "agent-1", "chat-token", "")
	if err != nil {
		t.Fatalf("CompleteAgentRun = %v, want nil", err)
	}
	if sessionID != "sess-1" {
		t.Errorf("sessionID = %q, want sess-1", sessionID)
	}
	select {
	case <-ch:
	case <-time.After(time.Second):
		t.Error("completion channel was never signalled")
	}
	// The chat registry wins on lookup order, so a headless entry can never
	// shadow it while both exist.
	srv.RegisterHeadlessRunHookToken("agent-1", "headless-token")
	if err := srv.ValidateRunToken(t.Context(), "agent-1", "headless-token"); !errors.Is(err, ErrAuthMismatch) {
		t.Errorf("ValidateRunToken = %v; the chat-run token must take precedence", err)
	}
}

// TestCompleteAgentRun_DuplicatePOSTWrongTokenAfterSignal a wrong-Bearer
// POST that arrives after the legitimate completion still returns
// ErrAuthMismatch (HTTP 401). The token entry must survive past the first
// successful signal so spoofed retries can't masquerade as 404s.
func TestCompleteAgentRun_DuplicatePOSTWrongTokenAfterSignal(t *testing.T) {
	srv := newRunCompleteServer()
	srv.registerRun("sess-1", "agent-1", "right-token")

	if _, err := srv.CompleteAgentRun(t.Context(), "agent-1", "right-token", ""); err != nil {
		t.Fatalf("first CompleteAgentRun: %v", err)
	}
	sessionID, err := srv.CompleteAgentRun(t.Context(), "agent-1", "wrong-token", "")
	if !errors.Is(err, ErrAuthMismatch) {
		t.Fatalf("err = %v, want ErrAuthMismatch (token entry survived first signal)", err)
	}
	if sessionID != "sess-1" {
		t.Errorf("sessionID = %q, want sess-1", sessionID)
	}
}

func TestRecordRunTelemetryMapsInvalidChildCounts(t *testing.T) {
	srv := newTestHostServiceServer(&mockVCSProvider{})
	srv.SetAgentRunStore(&fakeRunTelemetryStore{err: errors.New("record agent run telemetry: child_model_call_count cannot be negative")})

	_, err := srv.RecordRunTelemetry(t.Context(), &bossanovav1.RecordRunTelemetryRequest{
		AgentRunId: "run-1",
		Children: []*bossanovav1.AgentRunChildTelemetry{{
			StartedAt:      timestamppb.New(time.Now()),
			ModelCallCount: -1,
		}},
	})
	if grpcstatus.Code(err) != codes.InvalidArgument {
		t.Fatalf("RecordRunTelemetry err = %v (%s), want InvalidArgument", err, grpcstatus.Code(err))
	}
}

func TestRecordRunTelemetryMapsInvalidChildSpan(t *testing.T) {
	srv := newTestHostServiceServer(&mockVCSProvider{})
	srv.SetAgentRunStore(&fakeRunTelemetryStore{err: errors.New("record agent run telemetry: child stopped_at cannot be before started_at")})

	_, err := srv.RecordRunTelemetry(t.Context(), &bossanovav1.RecordRunTelemetryRequest{
		AgentRunId: "run-1",
		Children: []*bossanovav1.AgentRunChildTelemetry{{
			AgentSessionId: "child-1",
			StartedAt:      timestamppb.New(time.Date(2026, 8, 26, 1, 0, 0, 0, time.UTC)),
			StoppedAt:      timestamppb.New(time.Date(2026, 8, 26, 0, 59, 0, 0, time.UTC)),
		}},
	})
	if grpcstatus.Code(err) != codes.InvalidArgument {
		t.Fatalf("RecordRunTelemetry err = %v (%s), want InvalidArgument", err, grpcstatus.Code(err))
	}
}

func TestRecordRunTelemetryRejectsChildMissingStartedAt(t *testing.T) {
	runs := &fakeRunTelemetryStore{}
	srv := newTestHostServiceServer(&mockVCSProvider{})
	srv.SetAgentRunStore(runs)

	_, err := srv.RecordRunTelemetry(t.Context(), &bossanovav1.RecordRunTelemetryRequest{
		AgentRunId: "run-1",
		Children: []*bossanovav1.AgentRunChildTelemetry{{
			AgentSessionId: "child-1",
		}},
	})
	if grpcstatus.Code(err) != codes.InvalidArgument {
		t.Fatalf("RecordRunTelemetry err = %v (%s), want InvalidArgument", err, grpcstatus.Code(err))
	}
	if runs.runID != "" {
		t.Fatalf("telemetry run ID = %q, want no write", runs.runID)
	}
}

// TestCompleteAgentRun_ClearsActiveRunsWhenMatchingSession verifies that
// CompleteAgentRun also clears the activeRuns entry for the originating
// boss session when the agent_session_id matches the recorded one. Task 4
// will populate activeRuns from StartChatRun; this test stages it by hand
// to lock in the cleanup contract now.
func TestCompleteAgentRun_ClearsActiveRunsWhenMatchingSession(t *testing.T) {
	srv := newRunCompleteServer()
	srv.activeRuns["sess-1"] = activeRun{agentName: "claude", agentSessionID: "agent-1"}
	srv.agentSessionByID["agent-1"] = "claude"
	srv.registerRun("sess-1", "agent-1", "tok-1")

	if _, err := srv.CompleteAgentRun(t.Context(), "agent-1", "tok-1", ""); err != nil {
		t.Fatalf("CompleteAgentRun: %v", err)
	}
	srv.runMu.Lock()
	_, hasActive := srv.activeRuns["sess-1"]
	_, hasReverse := srv.agentSessionByID["agent-1"]
	srv.runMu.Unlock()
	if hasActive {
		t.Error("activeRuns[sess-1] should be cleared when its agent_session_id matches")
	}
	if hasReverse {
		t.Error("agentSessionByID[agent-1] should be cleared after completion")
	}
}

// TestCompleteAgentRun_LeavesActiveRunsWhenSessionRecordsDifferentAgent
// verifies that if a *new* repair already replaced the activeRuns entry
// with a different agent_session_id (e.g. previous run was stale, sweep
// fired again), an in-flight POST for the *old* id doesn't tear the new
// run's state down by accident.
func TestCompleteAgentRun_LeavesActiveRunsWhenSessionRecordsDifferentAgent(t *testing.T) {
	srv := newRunCompleteServer()
	srv.activeRuns["sess-1"] = activeRun{agentName: "claude", agentSessionID: "agent-2"}
	srv.agentSessionByID["agent-2"] = "claude"
	srv.registerRun("sess-1", "agent-1", "tok-1") // old run

	if _, err := srv.CompleteAgentRun(t.Context(), "agent-1", "tok-1", ""); err != nil {
		t.Fatalf("CompleteAgentRun: %v", err)
	}
	srv.runMu.Lock()
	cur, hasActive := srv.activeRuns["sess-1"]
	_, hasNewReverse := srv.agentSessionByID["agent-2"]
	srv.runMu.Unlock()
	if !hasActive || cur.agentSessionID != "agent-2" {
		t.Errorf("activeRuns[sess-1] = %+v, want agent_session_id=agent-2 untouched", cur)
	}
	if !hasNewReverse {
		t.Error("agentSessionByID[agent-2] (new run) should remain")
	}
}

// TestSignalRunCompleteSignalsChannelWithoutAuth verifies that
// SignalRunComplete (the in-process completion path used by the poll
// fallback for hookless agents) fires the run-completion channel and
// performs the same activeRuns/displayTracker cleanup as CompleteAgentRun
// — without any bearer-token check.
func TestSignalRunCompleteSignalsChannelWithoutAuth(t *testing.T) {
	srv := newRunCompleteServer()
	srv.displayTracker.SetRepairing("session-1", true)

	const agentSessionID = "abc"
	ch := srv.registerRun("session-1", agentSessionID, "ignored-because-internal")
	srv.runMu.Lock()
	srv.activeRuns["session-1"] = activeRun{agentName: "codex", agentSessionID: agentSessionID}
	srv.agentSessionByID[agentSessionID] = "codex"
	srv.runMu.Unlock()

	srv.SignalRunComplete("session-1", agentSessionID, "exit-1")

	select {
	case res := <-ch:
		if res.exitError != "exit-1" {
			t.Errorf("exitError = %q", res.exitError)
		}
	case <-time.After(100 * time.Millisecond):
		t.Fatal("channel never signaled")
	}

	// runCompletion entry cleared (token + reverse-session intentionally
	// survive — WaitChatRun owns their cleanup).
	srv.runMu.Lock()
	_, hasComp := srv.runCompletion[agentSessionID]
	_, hasActive := srv.activeRuns["session-1"]
	_, hasReverse := srv.agentSessionByID[agentSessionID]
	_, hasTok := srv.runHookTokens[agentSessionID]
	_, hasSess := srv.runSessionByID[agentSessionID]
	srv.runMu.Unlock()
	if hasComp {
		t.Error("runCompletion[abc] should be cleared after SignalRunComplete")
	}
	if hasActive {
		t.Error("activeRuns[session-1] should be cleared when its agent_session_id matches")
	}
	if hasReverse {
		t.Error("agentSessionByID[abc] should be cleared on completion")
	}
	if !hasTok {
		t.Error("runHookTokens[abc] should survive — WaitChatRun owns cleanup")
	}
	if !hasSess {
		t.Error("runSessionByID[abc] should survive — WaitChatRun owns cleanup")
	}
	if entry := srv.displayTracker.Get("session-1"); entry != nil && entry.IsRepairing {
		t.Error("IsRepairing should be cleared after SignalRunComplete")
	}
}

// TestSignalRunCompleteIdempotentForUnknownID verifies that signalling an
// already-cleaned-up id is a silent no-op (no panic, no double-signal).
func TestSignalRunCompleteIdempotentForUnknownID(t *testing.T) {
	srv := newRunCompleteServer()
	srv.SignalRunComplete("session-1", "never-registered", "")
	srv.SignalRunComplete("session-1", "never-registered", "again")
}

// TestSignalRunCompleteParksEarlyCompletionForPendingChatRun reproduces the
// race the hookless completion poll can lose: it observes the agent exit and
// signals completion before StartChatRun has registered the run. With the
// session marked pending, the result must be parked and then delivered to the
// channel the subsequent registration installs — not dropped, which would
// strand WaitChatRun until its deadline.
func TestSignalRunCompleteParksEarlyCompletionForPendingChatRun(t *testing.T) {
	srv := newRunCompleteServer()

	const (
		sessionID      = "session-1"
		agentSessionID = "agent-early"
	)

	// StartChatRun marks the session pending before it spawns (and arms the
	// poll). Simulate the poll firing in the gap before registration.
	srv.markPendingChatRun(sessionID)
	srv.SignalRunComplete(sessionID, agentSessionID, "early-exit")

	// Registration lands after the signal; it must drain the parked result.
	ch := srv.registerRunWithCompletionMode(sessionID, agentSessionID, "tok", chatRunCompletionExplicit, "", time.Now())

	select {
	case res := <-ch:
		if res.exitError != "early-exit" {
			t.Errorf("exitError = %q, want %q", res.exitError, "early-exit")
		}
	case <-time.After(100 * time.Millisecond):
		t.Fatal("early completion was not delivered to the registered channel")
	}

	srv.runMu.Lock()
	_, stillPending := srv.pendingChatRuns[sessionID]
	_, stillParked := srv.earlyChatCompletions[sessionID]
	srv.runMu.Unlock()
	if stillPending {
		t.Error("pendingChatRuns[session-1] should be cleared after registration")
	}
	if stillParked {
		t.Error("earlyChatCompletions[session-1] should be drained after registration")
	}
}

// TestSignalRunCompleteDropsEarlyCompletionWithoutPendingMarker verifies the
// leak guard: cron / finalize / bootstrap runs never mark the session pending,
// so an early SignalRunComplete for an unregistered run must leave nothing
// behind in earlyChatCompletions.
func TestSignalRunCompleteDropsEarlyCompletionWithoutPendingMarker(t *testing.T) {
	srv := newRunCompleteServer()

	srv.SignalRunComplete("cron-session", "agent-cron", "exit")

	srv.runMu.Lock()
	_, parked := srv.earlyChatCompletions["cron-session"]
	n := len(srv.earlyChatCompletions)
	srv.runMu.Unlock()
	if parked || n != 0 {
		t.Errorf("earlyChatCompletions should stay empty without a pending marker, got %d entries", n)
	}
}

// TestClearPendingChatRunDiscardsUndrainedEarlyCompletion verifies the
// deferred cleanup in StartChatRun: if a spawn fails (or takes the
// AlreadyExists path) after an early completion was parked, clearing the
// pending marker also discards the orphaned result so it can't leak or be
// misattributed to a later run on the same session.
func TestClearPendingChatRunDiscardsUndrainedEarlyCompletion(t *testing.T) {
	srv := newRunCompleteServer()

	srv.markPendingChatRun("session-1")
	srv.SignalRunComplete("session-1", "agent-orphan", "exit")
	srv.clearPendingChatRun("session-1")

	srv.runMu.Lock()
	_, pending := srv.pendingChatRuns["session-1"]
	_, parked := srv.earlyChatCompletions["session-1"]
	srv.runMu.Unlock()
	if pending {
		t.Error("pendingChatRuns[session-1] should be cleared")
	}
	if parked {
		t.Error("earlyChatCompletions[session-1] should be discarded on clear")
	}
}

// setWaitChatRunDeadline is a test-only helper that overrides the default
// 30m WaitChatRun deadline. Lives in *_test.go (rather than host_service.go)
// so the production binary doesn't expose a knob whose only legitimate
// caller is the deadline test below. A zero or negative duration is
// silently ignored — the existing deadline stays in place.
func (s *HostServiceServer) setWaitChatRunDeadline(d time.Duration) {
	if d <= 0 {
		return
	}
	s.waitChatRunDeadline = d
}

func (s *HostServiceServer) registerChatRunForTest(agentSessionID string, mode chatRunCompletionMode) {
	s.runMu.Lock()
	defer s.runMu.Unlock()
	s.runCompletion[agentSessionID] = activeChatRun{
		done:           make(chan completionResult, 1),
		completionMode: mode,
	}
}

// --- StartChatRun / WaitChatRun (Task 4) ---

// fakeChatLifecycle is a programmable ChatLifecycle for the StartChatRun
// tests. It records the last call (so tests can assert prompt/title/token
// were forwarded) and returns whatever startResp / startErr was scripted.
type fakeChatLifecycle struct {
	mu         sync.Mutex
	startCalls int
	killCalls  int
	lastReq    struct {
		sessionID string
		input     session.ChatInput
		title     string
		hookOpts  session.HookOpts
	}
	lastKill struct {
		sessionID      string
		agentSessionID string
	}
	startResp             string
	startErr              error
	killErr               error
	reclaimRepairChatFunc func(ctx context.Context, sessionID, agentSessionID, reason string) (session.ReclaimRepairChatResult, error)
	reclaimRepairChatReqs []struct {
		sessionID      string
		agentSessionID string
		reason         string
	}
	replaceBlockingChatForRepairFunc func(ctx context.Context, sessionID, agentSessionID, reason string) (session.ReclaimRepairChatResult, error)
	replaceBlockingChatForRepairReqs []struct {
		sessionID      string
		agentSessionID string
		reason         string
	}
	// startFunc, when non-nil, takes precedence over startResp/startErr.
	// Used by the AlreadyExists test to have the lifecycle return the
	// existing agent_session_id alongside a typed gRPC error.
	startFunc func(ctx context.Context, sessionID string, input session.ChatInput, title string, hookOpts session.HookOpts) (string, error)
}

func (f *fakeChatLifecycle) StartTmuxChat(ctx context.Context, sessionID string, input session.ChatInput, title string, hookOpts session.HookOpts) (string, error) {
	f.mu.Lock()
	f.startCalls++
	f.lastReq.sessionID = sessionID
	f.lastReq.input = input
	f.lastReq.title = title
	f.lastReq.hookOpts = hookOpts
	fn := f.startFunc
	resp, err := f.startResp, f.startErr
	f.mu.Unlock()
	if fn != nil {
		return fn(ctx, sessionID, input, title, hookOpts)
	}
	return resp, err
}

func (f *fakeChatLifecycle) KillChatTmuxSession(_ context.Context, sessionID, agentSessionID string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.killCalls++
	f.lastKill.sessionID = sessionID
	f.lastKill.agentSessionID = agentSessionID
	return f.killErr
}

func (f *fakeChatLifecycle) ReclaimRepairChat(ctx context.Context, sessionID, agentSessionID, reason string) (session.ReclaimRepairChatResult, error) {
	f.mu.Lock()
	f.reclaimRepairChatReqs = append(f.reclaimRepairChatReqs, struct {
		sessionID      string
		agentSessionID string
		reason         string
	}{sessionID: sessionID, agentSessionID: agentSessionID, reason: reason})
	fn := f.reclaimRepairChatFunc
	f.mu.Unlock()

	if fn != nil {
		return fn(ctx, sessionID, agentSessionID, reason)
	}
	return session.ReclaimRepairChatResult{}, nil
}

func (f *fakeChatLifecycle) InServiceSpawnTarget(_ context.Context, sess *models.Session) (*models.Session, *domain.AgentChat, error) {
	return sess, nil, nil
}

func (f *fakeChatLifecycle) ReplaceBlockingChatForRepair(ctx context.Context, sessionID, agentSessionID, reason string) (session.ReclaimRepairChatResult, error) {
	f.mu.Lock()
	f.replaceBlockingChatForRepairReqs = append(f.replaceBlockingChatForRepairReqs, struct {
		sessionID      string
		agentSessionID string
		reason         string
	}{sessionID: sessionID, agentSessionID: agentSessionID, reason: reason})
	fn := f.replaceBlockingChatForRepairFunc
	f.mu.Unlock()

	if fn != nil {
		return fn(ctx, sessionID, agentSessionID, reason)
	}
	return session.ReclaimRepairChatResult{}, nil
}

func (*dbWritingChatLifecycle) ReplaceBlockingChatForRepair(context.Context, string, string, string) (session.ReclaimRepairChatResult, error) {
	return session.ReclaimRepairChatResult{}, nil
}

func (*dbWritingChatLifecycle) InServiceSpawnTarget(_ context.Context, sess *models.Session) (*models.Session, *domain.AgentChat, error) {
	return sess, nil, nil
}

func TestHostServiceReclaimRepairChat_DelegatesToLifecycle(t *testing.T) {
	srv := newTestHostServiceServer(&mockVCSProvider{})
	lc := &fakeChatLifecycle{}
	lc.reclaimRepairChatFunc = func(_ context.Context, sessionID, agentSessionID, reason string) (session.ReclaimRepairChatResult, error) {
		if sessionID != "s1" {
			t.Fatalf("sessionID = %q, want s1", sessionID)
		}
		if agentSessionID != "agent-1" {
			t.Fatalf("agentSessionID = %q, want agent-1", agentSessionID)
		}
		if reason != "stale repair chat" {
			t.Fatalf("reason = %q, want stale repair chat", reason)
		}
		return session.ReclaimRepairChatResult{Reclaimed: true, TmuxSessionName: "boss-repair-1"}, nil
	}
	srv.SetLifecycle(lc)
	// The reclaim handler now gates on tracker evidence before delegating;
	// a STOPPED (dead-pane) entry is displaceable, so the lifecycle runs.
	srv.chatTracker = status.NewTracker()
	srv.chatTracker.Update("agent-1", bossanovav1.ChatStatus_CHAT_STATUS_STOPPED, time.Now())

	resp, err := srv.ReclaimRepairChat(t.Context(), &bossanovav1.ReclaimRepairChatHostRequest{
		SessionId:      "s1",
		AgentSessionId: "agent-1",
		Reason:         "stale repair chat",
	})
	if err != nil {
		t.Fatalf("ReclaimRepairChat: %v", err)
	}
	if !resp.GetReclaimed() {
		t.Fatal("expected Reclaimed=true")
	}
	if resp.GetTmuxSessionName() != "boss-repair-1" {
		t.Fatalf("TmuxSessionName = %q, want boss-repair-1", resp.GetTmuxSessionName())
	}
}

func TestHostServiceReclaimRepairChat_RefusesActiveRunState(t *testing.T) {
	lc := &fakeChatLifecycle{}
	lc.reclaimRepairChatFunc = func(context.Context, string, string, string) (session.ReclaimRepairChatResult, error) {
		t.Fatal("lifecycle reclaim called for active daemon-owned run")
		return session.ReclaimRepairChatResult{}, nil
	}
	srv := newChatRunTestServer(lc, &models.Session{ID: "sess-1", AgentName: "claude", WorktreePath: "/tmp/wt"})
	client := srv.agentClients.Client("claude").(*fakeAgentClient)
	client.running["agent-active-1"] = true

	srv.runMu.Lock()
	srv.activeRuns["sess-1"] = activeRun{agentName: "claude", agentSessionID: "agent-active-1"}
	srv.agentSessionByID["agent-active-1"] = "claude"
	srv.runMu.Unlock()

	_, err := srv.ReclaimRepairChat(t.Context(), &bossanovav1.ReclaimRepairChatHostRequest{
		SessionId:      "sess-1",
		AgentSessionId: "agent-active-1",
		Reason:         "must not kill active repair",
	})
	if err == nil {
		t.Fatal("expected active-run reclaim refusal")
	}
	if got := grpcstatus.Code(err); got != codes.FailedPrecondition {
		t.Fatalf("code = %s, want FailedPrecondition", got)
	}
	if len(lc.reclaimRepairChatReqs) != 0 {
		t.Fatalf("lifecycle reclaim calls = %d, want 0", len(lc.reclaimRepairChatReqs))
	}
}

func TestHostServiceReclaimRepairChat_RefusesDaemonOwnedInteractiveRun(t *testing.T) {
	lc := &fakeChatLifecycle{}
	lc.reclaimRepairChatFunc = func(context.Context, string, string, string) (session.ReclaimRepairChatResult, error) {
		t.Fatal("lifecycle reclaim called for daemon-owned interactive run")
		return session.ReclaimRepairChatResult{}, nil
	}
	srv := newChatRunTestServer(lc, &models.Session{ID: "sess-1", AgentName: "claude", WorktreePath: "/tmp/wt"})

	srv.runMu.Lock()
	srv.activeRuns["sess-1"] = activeRun{agentName: "claude", agentSessionID: "agent-interactive-1"}
	srv.agentSessionByID["agent-interactive-1"] = "claude"
	srv.runMu.Unlock()

	_, err := srv.ReclaimRepairChat(t.Context(), &bossanovav1.ReclaimRepairChatHostRequest{
		SessionId:      "sess-1",
		AgentSessionId: "agent-interactive-1",
		Reason:         "must not reclaim owned interactive repair",
	})
	if err == nil {
		t.Fatal("expected daemon-owned interactive reclaim refusal")
	}
	if got := grpcstatus.Code(err); got != codes.FailedPrecondition {
		t.Fatalf("code = %s, want FailedPrecondition", got)
	}
	if len(lc.reclaimRepairChatReqs) != 0 {
		t.Fatalf("lifecycle reclaim calls = %d, want 0", len(lc.reclaimRepairChatReqs))
	}
}

func TestHostServiceReclaimRepairChat_RefusesNonRepairChat(t *testing.T) {
	srv := newTestHostServiceServer(&mockVCSProvider{})
	lc := &fakeChatLifecycle{}
	lc.reclaimRepairChatFunc = func(context.Context, string, string, string) (session.ReclaimRepairChatResult, error) {
		return session.ReclaimRepairChatResult{}, session.ErrRepairChatNotReclaimable
	}
	srv.SetLifecycle(lc)
	// Pass the tracker gate (STOPPED = displaceable) so the refusal under
	// test comes from the lifecycle's title guard, not the displaceable check.
	srv.chatTracker = status.NewTracker()
	srv.chatTracker.Update("agent-1", bossanovav1.ChatStatus_CHAT_STATUS_STOPPED, time.Now())

	_, err := srv.ReclaimRepairChat(t.Context(), &bossanovav1.ReclaimRepairChatHostRequest{
		SessionId:      "s1",
		AgentSessionId: "agent-1",
		Reason:         "manual chat",
	})
	if err == nil {
		t.Fatal("expected error")
	}
	if got := grpcstatus.Code(err); got != codes.FailedPrecondition {
		t.Fatalf("code = %s, want FailedPrecondition", got)
	}
}

// TestReplaceBlockingChatForRepair_TrackerGated pins the BOS-153 rewiring:
// replaceBlockingChatForRepair decides displaceability purely from the chat
// tracker (never a pipe-pane log mtime) and only then calls the lifecycle.
func TestReplaceBlockingChatForRepair_TrackerGated(t *testing.T) {
	now := time.Now()
	cases := []struct {
		name         string
		status       bossanovav1.ChatStatus
		hasEntry     bool
		lastOutputAt time.Time
		observed     time.Time
		wantRefused  bool
		wantCalls    int
	}{
		{
			// No tracker evidence → fail closed; lifecycle never runs.
			name:        "replace_refuses_when_tracker_cold",
			hasEntry:    false,
			observed:    now.Add(-30 * time.Minute),
			wantRefused: true,
			wantCalls:   0,
		},
		{
			// CRITICAL REGRESSION (the BOS-153 wedge): the tracker says IDLE
			// aged 30m and NO pane-log file is created at all, yet the chat is
			// displaced. Proves the deleted log-mtime staleness has zero
			// influence — the sole authority is the sampled tracker.
			name:         "replace_allows_idle_chat_with_fresh_pane_log",
			status:       bossanovav1.ChatStatus_CHAT_STATUS_IDLE,
			hasEntry:     true,
			lastOutputAt: now.Add(-30 * time.Minute),
			observed:     now.Add(-30 * time.Minute),
			wantRefused:  false,
			wantCalls:    1,
		},
		{
			// CRITICAL REGRESSION: a WORKING agent is never displaced,
			// regardless of any other evidence.
			name:         "replace_refuses_working_chat",
			status:       bossanovav1.ChatStatus_CHAT_STATUS_WORKING,
			hasEntry:     true,
			lastOutputAt: now.Add(-30 * time.Minute),
			observed:     now.Add(-30 * time.Minute),
			wantRefused:  true,
			wantCalls:    0,
		},
		{
			// Repair-owned chat stuck at a QUESTION past 15m → displaceable
			// (no human will ever answer an unattended repair's question).
			name:         "replace_repair_title_question_timeout",
			status:       bossanovav1.ChatStatus_CHAT_STATUS_QUESTION,
			hasEntry:     true,
			lastOutputAt: now.Add(-20 * time.Minute),
			observed:     now.Add(-20 * time.Minute),
			wantRefused:  false,
			wantCalls:    1,
		},
		{
			// BOS-347: a NON-repair chat parked at a QUESTION past the 15m
			// window is a dead run on a repairable session — displaceable,
			// same policy as repair-titled chats. (The observed-snapshot
			// check still protects anyone actively answering.)
			name:         "replace_nonrepair_title_question_timeout",
			status:       bossanovav1.ChatStatus_CHAT_STATUS_QUESTION,
			hasEntry:     true,
			lastOutputAt: now.Add(-20 * time.Hour),
			observed:     now.Add(-20 * time.Hour),
			wantRefused:  false,
			wantCalls:    1,
		},
		{
			// Under the 15m window a QUESTION chat is still protected,
			// regardless of title.
			name:         "replace_question_under_window_refused",
			status:       bossanovav1.ChatStatus_CHAT_STATUS_QUESTION,
			hasEntry:     true,
			lastOutputAt: now.Add(-5 * time.Minute),
			observed:     now.Add(-5 * time.Minute),
			wantRefused:  true,
			wantCalls:    0,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			lc := &fakeChatLifecycle{}
			srv := newTestHostServiceServer(&mockVCSProvider{})
			srv.SetLifecycle(lc)
			srv.chatTracker = status.NewTracker()
			if tc.hasEntry {
				srv.chatTracker.Update("agent-blocking", tc.status, tc.lastOutputAt)
			}

			err := srv.replaceBlockingChatForRepair(t.Context(), "sess-1", "agent-blocking",
				"auto-repair replacing idle chat", timestamppb.New(tc.observed))

			if tc.wantRefused {
				if grpcstatus.Code(err) != codes.FailedPrecondition {
					t.Fatalf("code = %v, want FailedPrecondition (err=%v)", grpcstatus.Code(err), err)
				}
			} else if err != nil {
				t.Fatalf("replaceBlockingChatForRepair: unexpected error %v", err)
			}
			if got := len(lc.replaceBlockingChatForRepairReqs); got != tc.wantCalls {
				t.Fatalf("lifecycle ReplaceBlockingChatForRepair calls = %d, want %d", got, tc.wantCalls)
			}
		})
	}
}

// TestReclaimRepairChat_TrackerGated_AllowsStopped pins the reclaim RPC's
// BOS-153 gate: a STOPPED (dead-pane) tracker entry is displaceable, so the
// handler delegates to the lifecycle reclaim.
func TestReclaimRepairChat_TrackerGated_AllowsStopped(t *testing.T) {
	lc := &fakeChatLifecycle{}
	srv := newTestHostServiceServer(&mockVCSProvider{})
	srv.SetLifecycle(lc)
	srv.chatTracker = status.NewTracker()
	srv.chatTracker.Update("agent-stopped", bossanovav1.ChatStatus_CHAT_STATUS_STOPPED, time.Now())

	if _, err := srv.ReclaimRepairChat(t.Context(), &bossanovav1.ReclaimRepairChatHostRequest{
		SessionId:      "sess-1",
		AgentSessionId: "agent-stopped",
		Reason:         "reclaim stopped chat",
	}); err != nil {
		t.Fatalf("ReclaimRepairChat: %v", err)
	}
	if len(lc.reclaimRepairChatReqs) != 1 {
		t.Fatalf("lifecycle reclaim calls = %d, want 1", len(lc.reclaimRepairChatReqs))
	}
}

// newChatRunTestServer builds a HostServiceServer wired with a fake
// ChatLifecycle and a session store, plus the agent registries
// StartChatRun's preconditions look at. Mirrors newRepairTestServer's
// shape so tests stay readable.
func newChatRunTestServer(lc *fakeChatLifecycle, sessions ...*models.Session) *HostServiceServer {
	srv := newTestHostServiceServer(&mockVCSProvider{})
	store := &fakeSessionStore{sessions: make(map[string]*models.Session)}
	for _, s := range sessions {
		if s.AgentName == "" {
			s.AgentName = "claude"
		}
		store.sessions[s.ID] = s
	}
	srv.sessionStore = store
	// agentClients is required for StartChatRun's precondition check; the
	// fake has no methods that get called from StartChatRun directly, but
	// the existence check must pass.
	srv.agentClients = agent.NewClients(map[string]agent.RunnerClient{"claude": newFakeAgentClient()})
	srv.agentLogsDir = "/tmp/agent-logs"
	srv.lifecycle = lc
	srv.displayTracker = status.NewDisplayTracker()
	srv.chatTracker = status.NewTracker()
	return srv
}

func TestStartChatRun_HappyPath(t *testing.T) {
	var startReturningAt time.Time
	lc := &fakeChatLifecycle{startFunc: func(context.Context, string, session.ChatInput, string, session.HookOpts) (string, error) {
		time.Sleep(20 * time.Millisecond)
		startReturningAt = time.Now()
		return "agent-abc", nil
	}}
	srv := newChatRunTestServer(lc, &models.Session{ID: "sess-1", WorktreePath: "/tmp/wt"})
	runs := &fakeRunTelemetryStore{}
	srv.SetAgentRunStore(runs)

	resp, err := srv.StartChatRun(t.Context(), &bossanovav1.StartChatRunHostRequest{
		SessionId: "sess-1",
		Prompt:    "/boss-repair",
		Title:     "Repair: sess-1",
	})
	if err != nil {
		t.Fatalf("StartChatRun: %v", err)
	}
	if resp.GetAgentSessionId() != "agent-abc" {
		t.Fatalf("AgentSessionId = %q, want agent-abc", resp.GetAgentSessionId())
	}

	if lc.startCalls != 1 {
		t.Errorf("StartTmuxChat call count = %d, want 1", lc.startCalls)
	}
	if lc.lastReq.sessionID != "sess-1" || lc.lastReq.input.Prompt != "/boss-repair" || lc.lastReq.title != "Repair: sess-1" {
		t.Errorf("StartTmuxChat req = %+v, want sess-1 / /boss-repair / Repair: sess-1", lc.lastReq)
	}
	if lc.lastReq.hookOpts.Token == "" {
		t.Error("expected non-empty HookOpts.Token forwarded to StartTmuxChat")
	}
	if len(runs.started) != 1 {
		t.Fatalf("started runs = %d, want 1", len(runs.started))
	}
	if runs.started[0].StartedAt.After(startReturningAt) {
		t.Fatalf("recorded start = %s, want no later than StartTmuxChat return %s", runs.started[0].StartedAt, startReturningAt)
	}

	// All five run-state maps were populated under the agent_session_id.
	srv.runMu.Lock()
	defer srv.runMu.Unlock()
	if got := srv.activeRuns["sess-1"]; got.agentSessionID != "agent-abc" {
		t.Errorf("activeRuns[sess-1].agentSessionID = %q, want agent-abc", got.agentSessionID)
	}
	if got := srv.agentSessionByID["agent-abc"]; got != "claude" {
		t.Errorf("agentSessionByID[agent-abc] = %q, want claude", got)
	}
	if _, ok := srv.runCompletion["agent-abc"]; !ok {
		t.Error("runCompletion[agent-abc] should be present")
	}
	if got := srv.runHookTokens["agent-abc"]; got == "" {
		t.Error("runHookTokens[agent-abc] should be populated")
	}
	if got := srv.runHookTokens["agent-abc"]; got != lc.lastReq.hookOpts.Token {
		t.Errorf("runHookTokens[agent-abc] = %q, want token forwarded to StartTmuxChat (%q)", got, lc.lastReq.hookOpts.Token)
	}
	if got := srv.runSessionByID["agent-abc"]; got != "sess-1" {
		t.Errorf("runSessionByID[agent-abc] = %q, want sess-1", got)
	}
}

func TestStartChatRunRecordsRoutedChatAgentRun(t *testing.T) {
	lc := &fakeChatLifecycle{startResp: "agent-abc"}
	runs := &fakeRunTelemetryStore{}
	srv := newChatRunTestServer(lc, &models.Session{
		ID:              "sess-1",
		AgentName:       "codex",
		EffectiveModel:  "gpt-5",
		EffectiveEffort: "high",
		WorktreePath:    "/tmp/wt",
	})
	srv.agentClients.Set("codex", newFakeAgentClient())
	srv.agentChats = &fakeAgentChatStore{
		chatsByAgent: map[string]*domain.AgentChat{
			"agent-abc": {
				SessionID:      "sess-1",
				AgentSessionID: "agent-abc",
				AgentName:      "claude",
				Model:          "claude-sonnet-4-5",
			},
		},
	}
	srv.SetAgentRunStore(runs)

	resp, err := srv.StartChatRun(t.Context(), &bossanovav1.StartChatRunHostRequest{
		SessionId:            "sess-1",
		Command:              "/boss-repair",
		Title:                "Repair: sess-1",
		ResumeAgentSessionId: "agent-abc",
	})
	if err != nil {
		t.Fatalf("StartChatRun: %v", err)
	}
	if resp.GetAgentRunId() == "" {
		t.Fatal("AgentRunId should be returned")
	}

	runs.mu.Lock()
	started := append([]domain.AgentRun(nil), runs.started...)
	runs.mu.Unlock()
	if len(started) != 1 {
		t.Fatalf("started rows = %d, want 1", len(started))
	}
	run := started[0]
	if run.AgentName != "claude" {
		t.Fatalf("AgentName = %q, want claude", run.AgentName)
	}
	if run.Model != "claude-sonnet-4-5" {
		t.Fatalf("Model = %q, want claude-sonnet-4-5", run.Model)
	}
	if run.Effort != session.EffectiveEffortForAgent("codex", "high", "claude") {
		t.Fatalf("Effort = %q, want routed chat effort", run.Effort)
	}
	srv.runMu.Lock()
	active := srv.activeRuns["sess-1"]
	byID := srv.agentSessionByID["agent-abc"]
	srv.runMu.Unlock()
	if active.agentName != "claude" {
		t.Fatalf("activeRuns agentName = %q, want claude", active.agentName)
	}
	if byID != "claude" {
		t.Fatalf("agentSessionByID = %q, want claude", byID)
	}
}

func TestWaitChatRunRecordsTelemetryFromTmuxLog(t *testing.T) {
	lc := &fakeChatLifecycle{startResp: "agent-abc"}
	srv := newChatRunTestServer(lc, &models.Session{ID: "sess-1", WorktreePath: "/tmp/wt"})
	srv.agentLogsDir = t.TempDir()
	runs := &fakeRunTelemetryStore{}
	srv.SetAgentRunStore(runs)

	resp, err := srv.StartChatRun(t.Context(), &bossanovav1.StartChatRunHostRequest{
		SessionId: "sess-1",
		Prompt:    "/boss-repair",
		Title:     "Repair: sess-1",
	})
	if err != nil {
		t.Fatalf("StartChatRun: %v", err)
	}
	logPath := bossalog.AgentLogFile(srv.agentLogsDir, resp.GetAgentSessionId())
	if err := os.WriteFile(logPath, []byte(`{"timestamp":"2026-08-26T01:00:00Z","type":"assistant","message":{"role":"assistant","usage":{"output_tokens":10}}}`+"\n"), 0o600); err != nil {
		t.Fatalf("write log: %v", err)
	}
	childDir := filepath.Join(srv.agentLogsDir, resp.GetAgentSessionId(), "subagents")
	if err := os.MkdirAll(childDir, 0o700); err != nil {
		t.Fatalf("mkdir child dir: %v", err)
	}
	if err := os.WriteFile(filepath.Join(childDir, "child.jsonl"), []byte(`{"timestamp":"2026-08-26T01:01:00Z","type":"assistant","message":{"role":"assistant","usage":{"output_tokens":7}}}`+"\n"), 0o600); err != nil {
		t.Fatalf("write child log: %v", err)
	}
	if err := os.WriteFile(filepath.Join(childDir, "child.meta.json"), []byte(`{"parentAgentId":"agent-abc","spawnDepth":1}`), 0o600); err != nil {
		t.Fatalf("write child meta: %v", err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	waitErr := make(chan error, 1)
	go func() {
		_, err := srv.WaitChatRun(ctx, &bossanovav1.WaitChatRunHostRequest{AgentSessionId: resp.GetAgentSessionId()})
		waitErr <- err
	}()
	time.Sleep(10 * time.Millisecond)
	if _, err := srv.CompleteAgentRun(t.Context(), resp.GetAgentSessionId(), lc.lastReq.hookOpts.Token, ""); err != nil {
		t.Fatalf("CompleteAgentRun: %v", err)
	}
	if err := <-waitErr; err != nil {
		t.Fatalf("WaitChatRun: %v", err)
	}

	if runs.runID != resp.GetAgentRunId() {
		t.Fatalf("telemetry runID = %q, want %q", runs.runID, resp.GetAgentRunId())
	}
	if runs.telemetry.ParentModelCallCount != 1 || runs.telemetry.ChildModelCallCount != 1 || runs.telemetry.DirectSubagentCount != 1 {
		t.Fatalf("telemetry = %#v, want parent/child/direct counts", runs.telemetry)
	}
	if len(runs.telemetry.Children) != 1 || runs.telemetry.Children[0].AgentSessionID != "child" {
		t.Fatalf("children = %#v, want child sidecar", runs.telemetry.Children)
	}
}

func TestWaitChatRunRecordsTelemetryFromClaudeTranscriptDirectory(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	worktreePath := filepath.Join(home, "wt")
	lc := &fakeChatLifecycle{startResp: "agent-abc"}
	srv := newChatRunTestServer(lc, &models.Session{ID: "sess-1", WorktreePath: worktreePath})
	srv.agentLogsDir = t.TempDir()
	runs := &fakeRunTelemetryStore{}
	srv.SetAgentRunStore(runs)

	resp, err := srv.StartChatRun(t.Context(), &bossanovav1.StartChatRunHostRequest{
		SessionId: "sess-1",
		Prompt:    "/boss-repair",
		Title:     "Repair: sess-1",
	})
	if err != nil {
		t.Fatalf("StartChatRun: %v", err)
	}
	currentParentAt := time.Now().Add(time.Second).UTC().Format(time.RFC3339Nano)
	currentChildAt := time.Now().Add(2 * time.Second).UTC().Format(time.RFC3339Nano)
	oldParentAt := time.Now().Add(-24 * time.Hour).UTC().Format(time.RFC3339Nano)
	if err := os.WriteFile(bossalog.AgentLogFile(srv.agentLogsDir, resp.GetAgentSessionId()), []byte(`raw tmux output is not structured telemetry`+"\n"), 0o600); err != nil {
		t.Fatalf("write daemon log: %v", err)
	}
	transcript, err := claudetranscript.Path(worktreePath, resp.GetAgentSessionId())
	if err != nil {
		t.Fatalf("claudetranscript.Path: %v", err)
	}
	childDir := filepath.Join(filepath.Dir(transcript), resp.GetAgentSessionId(), "subagents")
	if err := os.MkdirAll(childDir, 0o700); err != nil {
		t.Fatalf("mkdir child dir: %v", err)
	}
	if err := os.WriteFile(transcript, []byte(strings.Join([]string{
		`{"timestamp":` + strconv.Quote(oldParentAt) + `,"type":"assistant","message":{"role":"assistant","usage":{"output_tokens":99}}}`,
		`{"timestamp":` + strconv.Quote(currentParentAt) + `,"type":"assistant","message":{"role":"assistant","usage":{"output_tokens":10}}}`,
	}, "\n")), 0o600); err != nil {
		t.Fatalf("write transcript: %v", err)
	}
	if err := os.WriteFile(filepath.Join(childDir, "child.jsonl"), []byte(`{"timestamp":`+strconv.Quote(currentChildAt)+`,"type":"assistant","message":{"role":"assistant","usage":{"output_tokens":7}}}`+"\n"), 0o600); err != nil {
		t.Fatalf("write child log: %v", err)
	}
	if err := os.WriteFile(filepath.Join(childDir, "child.meta.json"), []byte(`{"parentAgentId":"agent-abc","spawnDepth":1}`), 0o600); err != nil {
		t.Fatalf("write child meta: %v", err)
	}

	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	waitErr := make(chan error, 1)
	go func() {
		_, err := srv.WaitChatRun(ctx, &bossanovav1.WaitChatRunHostRequest{AgentSessionId: resp.GetAgentSessionId()})
		waitErr <- err
	}()
	time.Sleep(10 * time.Millisecond)
	if _, err := srv.CompleteAgentRun(t.Context(), resp.GetAgentSessionId(), lc.lastReq.hookOpts.Token, ""); err != nil {
		t.Fatalf("CompleteAgentRun: %v", err)
	}
	if err := <-waitErr; err != nil {
		t.Fatalf("WaitChatRun: %v", err)
	}
	if runs.telemetry.ChildModelCallCount != 1 || len(runs.telemetry.Children) != 1 {
		t.Fatalf("telemetry = %#v, want child sidecar from transcript directory", runs.telemetry)
	}
	if runs.telemetry.OutputTokenCount == nil || *runs.telemetry.OutputTokenCount != 17 {
		t.Fatalf("output tokens = %v, want 17 from live log plus child sidecar", runs.telemetry.OutputTokenCount)
	}
}

func TestWaitChatRunRecordsCodexTelemetryFromProviderRollouts(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("CODEX_HOME", "")
	lc := &fakeChatLifecycle{startResp: "logical-codex"}
	srv := newChatRunTestServer(lc, &models.Session{
		ID:           "sess-1",
		AgentName:    "codex",
		WorktreePath: filepath.Join(home, "wt"),
	})
	srv.agentClients.Set("codex", newFakeAgentClient())
	srv.agentLogsDir = t.TempDir()
	runs := &fakeRunTelemetryStore{}
	srv.SetAgentRunStore(runs)

	resp, err := srv.StartChatRun(t.Context(), &bossanovav1.StartChatRunHostRequest{
		SessionId: "sess-1",
		Prompt:    "/boss-repair",
		Title:     "Repair: sess-1",
	})
	if err != nil {
		t.Fatalf("StartChatRun: %v", err)
	}
	providerSessionID := "provider-codex"
	srv.agentChats = &fakeAgentChatStore{chatsByAgent: map[string]*domain.AgentChat{
		resp.GetAgentSessionId(): {
			SessionID:         "sess-1",
			AgentSessionID:    resp.GetAgentSessionId(),
			ProviderSessionID: &providerSessionID,
			AgentName:         "codex",
			TmuxSessionName:   nil,
			StartError:        nil,
			AccountID:         nil,
			Model:             "gpt-5",
		},
	}}
	if err := os.WriteFile(bossalog.AgentLogFile(srv.agentLogsDir, resp.GetAgentSessionId()), []byte("raw terminal output\n"), 0o600); err != nil {
		t.Fatalf("write daemon log: %v", err)
	}
	rolloutDir := filepath.Join(home, ".codex", "sessions", "2026", "08", "26")
	if err := os.MkdirAll(rolloutDir, 0o700); err != nil {
		t.Fatalf("mkdir rollout dir: %v", err)
	}
	oldAt := time.Now().Add(-time.Hour).UTC().Format(time.RFC3339Nano)
	currentAt := time.Now().Add(time.Second).UTC().Format(time.RFC3339Nano)
	if err := os.WriteFile(filepath.Join(rolloutDir, "rollout-2026-08-26T00-00-00-"+providerSessionID+".jsonl"), []byte(strings.Join([]string{
		`{"timestamp":` + strconv.Quote(oldAt) + `,"type":"item.completed","item":{"type":"assistant_message","text":"old"}}`,
		`{"timestamp":` + strconv.Quote(oldAt) + `,"type":"turn.completed","usage":{"output_tokens":99,"reasoning_output_tokens":44}}`,
	}, "\n")), 0o600); err != nil {
		t.Fatalf("write old rollout: %v", err)
	}
	if err := os.WriteFile(filepath.Join(rolloutDir, "rollout-2026-08-26T01-00-00-"+providerSessionID+".jsonl"), []byte(strings.Join([]string{
		`{"timestamp":` + strconv.Quote(currentAt) + `,"type":"item.completed","item":{"type":"custom_tool_call","name":"exec_command"}}`,
		`{"timestamp":` + strconv.Quote(currentAt) + `,"type":"item.completed","item":{"type":"custom_tool_call_output"}}`,
		`{"timestamp":` + strconv.Quote(currentAt) + `,"type":"item.completed","item":{"type":"assistant_message","text":"done"}}`,
		`{"timestamp":` + strconv.Quote(currentAt) + `,"type":"turn.completed","usage":{"output_tokens":12,"reasoning_output_tokens":5}}`,
	}, "\n")), 0o600); err != nil {
		t.Fatalf("write current rollout: %v", err)
	}

	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	waitErr := make(chan error, 1)
	go func() {
		_, err := srv.WaitChatRun(ctx, &bossanovav1.WaitChatRunHostRequest{AgentSessionId: resp.GetAgentSessionId()})
		waitErr <- err
	}()
	time.Sleep(10 * time.Millisecond)
	if _, err := srv.CompleteAgentRun(t.Context(), resp.GetAgentSessionId(), lc.lastReq.hookOpts.Token, ""); err != nil {
		t.Fatalf("CompleteAgentRun: %v", err)
	}
	if err := <-waitErr; err != nil {
		t.Fatalf("WaitChatRun: %v", err)
	}
	if runs.runID != resp.GetAgentRunId() {
		t.Fatalf("telemetry runID = %q, want %q", runs.runID, resp.GetAgentRunId())
	}
	if runs.telemetry.ParentModelCallCount != 2 || runs.telemetry.ToolCallCount != 1 {
		t.Fatalf("telemetry counts = parent %d tools %d, want current rollout 2/1", runs.telemetry.ParentModelCallCount, runs.telemetry.ToolCallCount)
	}
	if runs.telemetry.OutputTokenCount == nil || *runs.telemetry.OutputTokenCount != 12 {
		t.Fatalf("output tokens = %v, want 12", runs.telemetry.OutputTokenCount)
	}
}

// TestStartChatRun_MarksLaunchAutonomous pins what this RPC is now responsible
// for. Every launch through it is autonomous — a plugin, with no human at the
// pane — so it declares that intent and StartTmuxChat picks the capability
// profile. It must NOT pick the profile itself: the only agent name reachable
// here is the session's persisted one, which is the wrong name whenever the
// chat carries its own, exactly the resume path the repair plugin always takes.
// Naming the profile here would re-key the policy on the session and reinstate
// the divergence in both directions.
func TestStartChatRun_MarksLaunchAutonomous(t *testing.T) {
	lc := &fakeChatLifecycle{startResp: "agent-codex"}
	srv := newChatRunTestServer(lc, &models.Session{ID: "sess-1", AgentName: "codex", WorktreePath: "/tmp/wt"})
	srv.agentClients.Set("codex", newFakeAgentClient())

	if _, err := srv.StartChatRun(t.Context(), &bossanovav1.StartChatRunHostRequest{
		SessionId: "sess-1",
		Prompt:    "/boss-repair",
		Title:     "Repair: sess-1",
	}); err != nil {
		t.Fatalf("StartChatRun: %v", err)
	}

	if !lc.lastReq.hookOpts.AutonomousRun {
		t.Error("AutonomousRun = false, want true — every launch through this RPC runs with no human watching")
	}
	if got := lc.lastReq.hookOpts.HeadlessCapabilityProfile; got != bossanovav1.HeadlessCapabilityProfile_HEADLESS_CAPABILITY_PROFILE_UNSPECIFIED {
		t.Errorf("HeadlessCapabilityProfile = %s, want unspecified — the profile is StartTmuxChat's to choose", got)
	}
}

// TestStartChatRun_MarksClaudeLaunchAutonomous is the companion for a session
// whose persisted agent is claude. The declaration is agent-independent: this
// RPC says only "no human is watching", never "this agent needs a profile", so
// the claude case must carry the identical flag and the identical unspecified
// profile. A flag that varied by session agent name would be the old policy
// under a new field.
func TestStartChatRun_MarksClaudeLaunchAutonomous(t *testing.T) {
	lc := &fakeChatLifecycle{startResp: "agent-claude"}
	srv := newChatRunTestServer(lc, &models.Session{ID: "sess-1", AgentName: "claude", WorktreePath: "/tmp/wt"})

	if _, err := srv.StartChatRun(t.Context(), &bossanovav1.StartChatRunHostRequest{
		SessionId: "sess-1",
		Prompt:    "/boss-repair",
		Title:     "Repair: sess-1",
	}); err != nil {
		t.Fatalf("StartChatRun: %v", err)
	}

	if !lc.lastReq.hookOpts.AutonomousRun {
		t.Error("AutonomousRun = false, want true for a claude session too — the declaration is agent-independent")
	}
	if got := lc.lastReq.hookOpts.HeadlessCapabilityProfile; got != bossanovav1.HeadlessCapabilityProfile_HEADLESS_CAPABILITY_PROFILE_UNSPECIFIED {
		t.Errorf("HeadlessCapabilityProfile = %s, want unspecified", got)
	}
}

func TestStartChatRun_CommandPath(t *testing.T) {
	lc := &fakeChatLifecycle{startResp: "agent-abc"}
	srv := newChatRunTestServer(lc, &models.Session{ID: "sess-1", WorktreePath: "/tmp/wt"})

	_, err := srv.StartChatRun(t.Context(), &bossanovav1.StartChatRunHostRequest{
		SessionId: "sess-1",
		Command:   "boss-repair",
		Title:     "Repair: sess-1",
	})
	if err != nil {
		t.Fatalf("StartChatRun: %v", err)
	}

	if lc.lastReq.input.Command != "boss-repair" || lc.lastReq.input.Prompt != "" {
		t.Fatalf("StartTmuxChat input = %+v, want command boss-repair", lc.lastReq.input)
	}
	if lc.lastReq.input.Role != domain.AgentChatRoleRepair {
		t.Fatalf("role = %q, want repair: a repair plugin that names no role is still the repair plugin", lc.lastReq.input.Role)
	}
}

func TestStartChatRun_ForwardsRequestedRole(t *testing.T) {
	lc := &fakeChatLifecycle{startResp: "agent-abc"}
	srv := newChatRunTestServer(lc, &models.Session{ID: "sess-1", WorktreePath: "/tmp/wt"})
	if _, err := srv.StartChatRun(t.Context(), &bossanovav1.StartChatRunHostRequest{
		SessionId: "sess-1",
		Prompt:    "check the build",
		Title:     "Anything",
		Role:      bossanovav1.ChatRole_CHAT_ROLE_VERIFY,
	}); err != nil {
		t.Fatalf("StartChatRun: %v", err)
	}
	if lc.lastReq.input.Role != domain.AgentChatRoleVerify {
		t.Fatalf("role = %q, want verify", lc.lastReq.input.Role)
	}
}

// TestStartChatRun_SetsSubmitDeliveryIntent proves StartChatRun stamps an
// explicit DeliverySubmit intent on the ChatInput. This RPC serves autonomous
// automation (the repair plugin's boss-repair command MUST execute), so the
// payload must be submitted-and-verified rather than merely prefilled.
func TestStartChatRun_SetsSubmitDeliveryIntent(t *testing.T) {
	lc := &fakeChatLifecycle{startResp: "agent-abc"}
	srv := newChatRunTestServer(lc, &models.Session{ID: "sess-1", WorktreePath: "/tmp/wt"})

	if _, err := srv.StartChatRun(t.Context(), &bossanovav1.StartChatRunHostRequest{
		SessionId: "sess-1",
		Command:   "boss-repair",
		Title:     "Repair: sess-1",
	}); err != nil {
		t.Fatalf("StartChatRun: %v", err)
	}
	if lc.lastReq.input.Delivery != session.DeliverySubmit {
		t.Fatalf("Delivery = %v, want DeliverySubmit", lc.lastReq.input.Delivery)
	}
}

func TestStartChatRun_EmptySessionID(t *testing.T) {
	lc := &fakeChatLifecycle{startResp: "agent-x"}
	srv := newChatRunTestServer(lc)

	_, err := srv.StartChatRun(t.Context(), &bossanovav1.StartChatRunHostRequest{
		Prompt: "p",
		Title:  "T",
	})
	if grpcstatus.Code(err) != codes.InvalidArgument {
		t.Fatalf("code = %v, want InvalidArgument", grpcstatus.Code(err))
	}
}

func TestStartChatRun_EmptyPrompt(t *testing.T) {
	lc := &fakeChatLifecycle{startResp: "agent-x"}
	srv := newChatRunTestServer(lc, &models.Session{ID: "sess-1", WorktreePath: "/tmp/wt"})

	_, err := srv.StartChatRun(t.Context(), &bossanovav1.StartChatRunHostRequest{
		SessionId: "sess-1",
		Title:     "T",
	})
	if grpcstatus.Code(err) != codes.InvalidArgument {
		t.Fatalf("code = %v, want InvalidArgument", grpcstatus.Code(err))
	}
}

func TestStartChatRun_PromptAndCommand(t *testing.T) {
	lc := &fakeChatLifecycle{startResp: "agent-x"}
	srv := newChatRunTestServer(lc, &models.Session{ID: "sess-1", WorktreePath: "/tmp/wt"})

	_, err := srv.StartChatRun(t.Context(), &bossanovav1.StartChatRunHostRequest{
		SessionId: "sess-1",
		Prompt:    "please inspect this branch",
		Command:   "boss-repair",
		Title:     "T",
	})
	if grpcstatus.Code(err) != codes.InvalidArgument {
		t.Fatalf("code = %v, want InvalidArgument", grpcstatus.Code(err))
	}
}

func TestStartChatRun_EmptyTitle(t *testing.T) {
	lc := &fakeChatLifecycle{startResp: "agent-x"}
	srv := newChatRunTestServer(lc, &models.Session{ID: "sess-1", WorktreePath: "/tmp/wt"})

	_, err := srv.StartChatRun(t.Context(), &bossanovav1.StartChatRunHostRequest{
		SessionId: "sess-1",
		Prompt:    "p",
	})
	if grpcstatus.Code(err) != codes.InvalidArgument {
		t.Fatalf("code = %v, want InvalidArgument", grpcstatus.Code(err))
	}
}

func TestStartChatRun_SessionNotFound(t *testing.T) {
	lc := &fakeChatLifecycle{startResp: "agent-x"}
	srv := newChatRunTestServer(lc) // no sessions registered

	_, err := srv.StartChatRun(t.Context(), &bossanovav1.StartChatRunHostRequest{
		SessionId: "missing",
		Prompt:    "p",
		Title:     "T",
	})
	if grpcstatus.Code(err) != codes.NotFound {
		t.Fatalf("code = %v, want NotFound", grpcstatus.Code(err))
	}
}

func TestStartChatRun_NoAgentLogsDir(t *testing.T) {
	lc := &fakeChatLifecycle{startResp: "agent-x"}
	srv := newChatRunTestServer(lc, &models.Session{ID: "sess-1", WorktreePath: "/tmp/wt"})
	srv.agentLogsDir = ""

	_, err := srv.StartChatRun(t.Context(), &bossanovav1.StartChatRunHostRequest{
		SessionId: "sess-1",
		Prompt:    "p",
		Title:     "T",
	})
	if grpcstatus.Code(err) != codes.FailedPrecondition {
		t.Fatalf("code = %v, want FailedPrecondition", grpcstatus.Code(err))
	}
}

func TestStartChatRun_NoAgentClients(t *testing.T) {
	lc := &fakeChatLifecycle{startResp: "agent-x"}
	srv := newChatRunTestServer(lc, &models.Session{ID: "sess-1", WorktreePath: "/tmp/wt"})
	srv.agentClients = agent.NewClients(map[string]agent.RunnerClient{}) // empty

	_, err := srv.StartChatRun(t.Context(), &bossanovav1.StartChatRunHostRequest{
		SessionId: "sess-1",
		Prompt:    "p",
		Title:     "T",
	})
	if grpcstatus.Code(err) != codes.FailedPrecondition {
		t.Fatalf("code = %v, want FailedPrecondition", grpcstatus.Code(err))
	}
}

func TestStartChatRun_UnknownAgentForSession(t *testing.T) {
	lc := &fakeChatLifecycle{startResp: "agent-x"}
	srv := newChatRunTestServer(lc, &models.Session{ID: "sess-1", WorktreePath: "/tmp/wt", AgentName: "ghost"})

	_, err := srv.StartChatRun(t.Context(), &bossanovav1.StartChatRunHostRequest{
		SessionId: "sess-1",
		Prompt:    "p",
		Title:     "T",
	})
	if grpcstatus.Code(err) != codes.FailedPrecondition {
		t.Fatalf("code = %v, want FailedPrecondition", grpcstatus.Code(err))
	}
}

func TestStartChatRun_NoLifecycle(t *testing.T) {
	srv := newTestHostServiceServer(&mockVCSProvider{})
	srv.sessionStore = &fakeSessionStore{sessions: map[string]*models.Session{
		"sess-1": {ID: "sess-1", WorktreePath: "/tmp/wt", AgentName: "claude"},
	}}
	srv.agentClients = agent.NewClients(map[string]agent.RunnerClient{"claude": newFakeAgentClient()})
	srv.agentLogsDir = "/tmp/agent-logs"
	// Deliberately don't call SetLifecycle.

	_, err := srv.StartChatRun(t.Context(), &bossanovav1.StartChatRunHostRequest{
		SessionId: "sess-1",
		Prompt:    "p",
		Title:     "T",
	})
	if grpcstatus.Code(err) != codes.FailedPrecondition {
		t.Fatalf("code = %v, want FailedPrecondition", grpcstatus.Code(err))
	}
}

// TestStartChatRun_ConcurrentSecondReturnsAlreadyExists pins the
// activeRuns precondition: a second StartChatRun for the same session,
// while the first run is still alive, gets AlreadyExists from the daemon.
//
// We simulate "still alive" by hand-wiring activeRuns + IsRunning via the
// fakeAgentClient.running map that the precondition check consults.
func TestStartChatRun_ConcurrentSecondReturnsAlreadyExists(t *testing.T) {
	lc := &fakeChatLifecycle{startResp: "agent-1"}
	srv := newChatRunTestServer(lc, &models.Session{ID: "sess-1", WorktreePath: "/tmp/wt"})

	if _, err := srv.StartChatRun(t.Context(), &bossanovav1.StartChatRunHostRequest{
		SessionId: "sess-1", Prompt: "p", Title: "T",
	}); err != nil {
		t.Fatalf("first StartChatRun: %v", err)
	}

	// Make IsRunning report the first run as still active so the
	// activeRuns precondition fires AlreadyExists.
	srv.agentClients.Client("claude").(*fakeAgentClient).mu.Lock()
	srv.agentClients.Client("claude").(*fakeAgentClient).running["agent-1"] = true
	srv.agentClients.Client("claude").(*fakeAgentClient).mu.Unlock()

	_, err := srv.StartChatRun(t.Context(), &bossanovav1.StartChatRunHostRequest{
		SessionId: "sess-1", Prompt: "p", Title: "T",
	})
	if grpcstatus.Code(err) != codes.AlreadyExists {
		t.Fatalf("code = %v, want AlreadyExists", grpcstatus.Code(err))
	}
}

func TestHostServiceStartChatRun_ReplacesActiveRunGuardForRepair(t *testing.T) {
	const reason = "auto-repair replacing idle chat after 6m0s of silence; threshold 5m0s"

	lc := &fakeChatLifecycle{}
	lc.startFunc = func(_ context.Context, _ string, _ session.ChatInput, _ string, _ session.HookOpts) (string, error) {
		if lc.startCalls == 1 {
			return "agent-blocking", nil
		}
		return "agent-repair", nil
	}
	srv := newChatRunTestServer(lc, &models.Session{ID: "sess-1", WorktreePath: "/tmp/wt"})

	if _, err := srv.StartChatRun(t.Context(), &bossanovav1.StartChatRunHostRequest{
		SessionId: "sess-1", Command: "/boss-repair", Title: "Repair: old",
	}); err != nil {
		t.Fatalf("first StartChatRun: %v", err)
	}
	srv.runMu.Lock()
	oldDone := srv.runCompletion["agent-blocking"].done
	srv.runMu.Unlock()
	srv.agentClients.Client("claude").(*fakeAgentClient).mu.Lock()
	srv.agentClients.Client("claude").(*fakeAgentClient).running["agent-blocking"] = true
	srv.agentClients.Client("claude").(*fakeAgentClient).mu.Unlock()
	observed := time.Now().Add(-6 * time.Minute)
	srv.chatTracker.Update("agent-blocking", bossanovav1.ChatStatus_CHAT_STATUS_IDLE, observed)

	resp, err := srv.StartChatRun(t.Context(), &bossanovav1.StartChatRunHostRequest{
		SessionId:             "sess-1",
		Command:               "/boss-repair",
		Title:                 "Repair: Improve conflict detection",
		ReplaceExistingChat:   true,
		ReplaceExistingReason: reason,
		ReplaceExistingObservedLastChatActivityAt: timestamppb.New(observed),
	})
	if err != nil {
		t.Fatalf("StartChatRun: %v", err)
	}
	if resp.GetAgentSessionId() != "agent-repair" {
		t.Fatalf("AgentSessionId = %q, want agent-repair", resp.GetAgentSessionId())
	}
	if lc.startCalls != 2 {
		t.Fatalf("StartTmuxChat calls = %d, want 2", lc.startCalls)
	}
	if len(lc.replaceBlockingChatForRepairReqs) != 1 {
		t.Fatalf("ReplaceBlockingChatForRepair calls = %d, want 1", len(lc.replaceBlockingChatForRepairReqs))
	}
	got := lc.replaceBlockingChatForRepairReqs[0]
	if got.sessionID != "sess-1" || got.agentSessionID != "agent-blocking" || got.reason != reason {
		t.Fatalf("ReplaceBlockingChatForRepair req = %+v, want sess-1 / agent-blocking / %q", got, reason)
	}

	srv.runMu.Lock()
	active := srv.activeRuns["sess-1"]
	_, oldCompletion := srv.runCompletion["agent-blocking"]
	_, oldToken := srv.runHookTokens["agent-blocking"]
	_, oldSession := srv.runSessionByID["agent-blocking"]
	srv.runMu.Unlock()
	if active.agentSessionID != "agent-repair" {
		t.Fatalf("activeRuns[sess-1] = %+v, want agent-repair", active)
	}
	if oldCompletion || oldToken || oldSession {
		t.Fatalf("old run state still present: completion=%v token=%v session=%v", oldCompletion, oldToken, oldSession)
	}
	select {
	case res := <-oldDone:
		if res.exitError != "chat run replaced by newer repair attempt" {
			t.Fatalf("old run exitError = %q, want replacement notice", res.exitError)
		}
	default:
		t.Fatal("old run completion channel was not signaled before cleanup")
	}
}

func TestHostServiceStartChatRun_RejectsNonRepairReplaceExistingChat(t *testing.T) {
	const reason = "auto-repair replacing idle chat after 6m0s of silence; threshold 5m0s"

	lc := &fakeChatLifecycle{}
	lc.startFunc = func(_ context.Context, _ string, _ session.ChatInput, _ string, _ session.HookOpts) (string, error) {
		if lc.startCalls == 1 {
			return "agent-blocking", nil
		}
		return "agent-repair", nil
	}
	srv := newChatRunTestServer(lc, &models.Session{ID: "sess-1", WorktreePath: "/tmp/wt"})

	if _, err := srv.StartChatRun(t.Context(), &bossanovav1.StartChatRunHostRequest{
		SessionId: "sess-1", Command: "/boss-repair", Title: "Repair: old",
	}); err != nil {
		t.Fatalf("first StartChatRun: %v", err)
	}
	srv.agentClients.Client("claude").(*fakeAgentClient).mu.Lock()
	srv.agentClients.Client("claude").(*fakeAgentClient).running["agent-blocking"] = true
	srv.agentClients.Client("claude").(*fakeAgentClient).mu.Unlock()

	_, err := srv.StartChatRun(t.Context(), &bossanovav1.StartChatRunHostRequest{
		SessionId:             "sess-1",
		Command:               "boss-run",
		Title:                 "Run: Improve conflict detection",
		ReplaceExistingChat:   true,
		ReplaceExistingReason: reason,
	})
	if grpcstatus.Code(err) != codes.InvalidArgument {
		t.Fatalf("StartChatRun code = %v, want InvalidArgument (err=%v)", grpcstatus.Code(err), err)
	}
	if lc.startCalls != 1 {
		t.Fatalf("StartTmuxChat calls = %d, want 1", lc.startCalls)
	}
	if len(lc.replaceBlockingChatForRepairReqs) != 0 {
		t.Fatalf("ReplaceBlockingChatForRepair calls = %d, want 0", len(lc.replaceBlockingChatForRepairReqs))
	}
}

func TestHostServiceStartChatRun_ActiveRunReplacementDoesNotReplaceAgainOnLifecycleAlreadyExists(t *testing.T) {
	const reason = "auto-repair replacing idle chat after 6m0s of silence; threshold 5m0s"

	lc := &fakeChatLifecycle{}
	lc.startFunc = func(_ context.Context, _ string, _ session.ChatInput, _ string, _ session.HookOpts) (string, error) {
		if lc.startCalls == 1 {
			return "agent-blocking", nil
		}
		return "agent-lifecycle", grpcstatus.Error(codes.AlreadyExists, "tmux chat already active")
	}
	srv := newChatRunTestServer(lc, &models.Session{ID: "sess-1", WorktreePath: "/tmp/wt"})

	if _, err := srv.StartChatRun(t.Context(), &bossanovav1.StartChatRunHostRequest{
		SessionId: "sess-1", Command: "/boss-repair", Title: "Repair: old",
	}); err != nil {
		t.Fatalf("first StartChatRun: %v", err)
	}
	srv.agentClients.Client("claude").(*fakeAgentClient).mu.Lock()
	srv.agentClients.Client("claude").(*fakeAgentClient).running["agent-blocking"] = true
	srv.agentClients.Client("claude").(*fakeAgentClient).mu.Unlock()
	observed := time.Now().Add(-6 * time.Minute)
	srv.chatTracker.Update("agent-blocking", bossanovav1.ChatStatus_CHAT_STATUS_IDLE, observed)

	resp, err := srv.StartChatRun(t.Context(), &bossanovav1.StartChatRunHostRequest{
		SessionId:             "sess-1",
		Command:               "/boss-repair",
		Title:                 "Repair: Improve conflict detection",
		ReplaceExistingChat:   true,
		ReplaceExistingReason: reason,
		ReplaceExistingObservedLastChatActivityAt: timestamppb.New(observed),
	})
	if grpcstatus.Code(err) != codes.AlreadyExists {
		t.Fatalf("code = %v, want AlreadyExists", grpcstatus.Code(err))
	}
	if resp == nil || resp.GetAgentSessionId() != "agent-lifecycle" {
		t.Fatalf("AgentSessionId = %v, want agent-lifecycle echoed alongside AlreadyExists", resp)
	}
	if len(lc.replaceBlockingChatForRepairReqs) != 1 {
		t.Fatalf("ReplaceBlockingChatForRepair calls = %d, want 1", len(lc.replaceBlockingChatForRepairReqs))
	}
	if lc.replaceBlockingChatForRepairReqs[0].agentSessionID != "agent-blocking" {
		t.Fatalf("ReplaceBlockingChatForRepair req = %+v, want agent-blocking only", lc.replaceBlockingChatForRepairReqs[0])
	}
}

// TestStartChatRun_LifecycleAlreadyExistsPropagated verifies that when
// Lifecycle.StartTmuxChat itself returns AlreadyExists (eg. tmux from a
// previous daemon session is still alive), the host RPC echoes the
// existing agent_session_id in the response AND encodes it into the
// gRPC error message so cross-process callers (whose response body is
// dropped when err != nil) can still parse it back out.
//
// In-process callers see the response body directly. Cross-process
// callers see only the status — see TestStartChatRun_AlreadyExistsAcrossWire
// below for the wire-level guarantee.
func TestStartChatRun_LifecycleAlreadyExistsPropagated(t *testing.T) {
	const existing = "agent-existing-1234"
	lc := &fakeChatLifecycle{
		startFunc: func(_ context.Context, _ string, _ session.ChatInput, _ string, _ session.HookOpts) (string, error) {
			return existing, grpcstatus.Errorf(codes.AlreadyExists, "tmux chat already active")
		},
	}
	srv := newChatRunTestServer(lc, &models.Session{ID: "sess-1", WorktreePath: "/tmp/wt"})

	resp, err := srv.StartChatRun(t.Context(), &bossanovav1.StartChatRunHostRequest{
		SessionId: "sess-1", Prompt: "p", Title: "T",
	})
	if grpcstatus.Code(err) != codes.AlreadyExists {
		t.Fatalf("code = %v, want AlreadyExists", grpcstatus.Code(err))
	}
	if resp == nil || resp.GetAgentSessionId() != existing {
		t.Errorf("AgentSessionId = %v, want %q echoed alongside AlreadyExists", resp, existing)
	}
	// The error message must also carry the existing id in the documented
	// `agent_session_id=<id>` shape so cross-process callers can read it
	// back from the gRPC status (see TestStartChatRun_AlreadyExistsAcrossWire).
	if msg := grpcstatus.Convert(err).Message(); !strings.Contains(msg, "agent_session_id="+existing) {
		t.Errorf("error message = %q, want to contain agent_session_id=%s", msg, existing)
	}
}

// A repair that resumes the very chat blocking it must still end up with a
// registered run: replacing the blocking chat cleans up that id, which is the
// same id the retried start pre-registered.
func TestHostServiceStartChatRun_ReplaceBlockingSameIDKeepsRegistration(t *testing.T) {
	const reason = "auto-repair replacing idle chat after 6m0s of silence; threshold 5m0s"

	lc := &fakeChatLifecycle{}
	lc.startFunc = func(_ context.Context, _ string, _ session.ChatInput, _ string, _ session.HookOpts) (string, error) {
		if lc.startCalls == 1 {
			return "agent-resume", grpcstatus.Error(codes.AlreadyExists, "tmux chat already active")
		}
		return "agent-resume", nil
	}
	srv := newChatRunTestServer(lc, &models.Session{ID: "sess-1", WorktreePath: "/tmp/wt"})
	observed := time.Now().Add(-6 * time.Minute)
	srv.chatTracker.Update("agent-resume", bossanovav1.ChatStatus_CHAT_STATUS_IDLE, observed)

	resp, err := srv.StartChatRun(t.Context(), &bossanovav1.StartChatRunHostRequest{
		SessionId:             "sess-1",
		Command:               "/boss-repair",
		Title:                 "Repair: Improve conflict detection",
		ResumeAgentSessionId:  "agent-resume",
		ReplaceExistingChat:   true,
		ReplaceExistingReason: reason,
		ReplaceExistingObservedLastChatActivityAt: timestamppb.New(observed),
	})
	if err != nil {
		t.Fatalf("StartChatRun: %v", err)
	}
	if resp.GetAgentSessionId() != "agent-resume" {
		t.Fatalf("AgentSessionId = %q, want agent-resume", resp.GetAgentSessionId())
	}
	srv.runMu.Lock()
	defer srv.runMu.Unlock()
	if _, ok := srv.runCompletion["agent-resume"]; !ok {
		t.Error("runCompletion entry missing after replacing the blocking chat with the same id")
	}
	if _, ok := srv.runHookTokens["agent-resume"]; !ok {
		t.Error("runHookTokens entry missing: the completion hook would be rejected")
	}
	if got := srv.activeRuns["sess-1"].agentSessionID; got != "agent-resume" {
		t.Errorf("activeRuns[sess-1] = %q, want agent-resume", got)
	}
}

func TestHostServiceStartChatRun_ReplacesBlockingChatForRepair(t *testing.T) {
	const reason = "auto-repair replacing idle chat after 6m0s of silence; threshold 5m0s"

	lc := &fakeChatLifecycle{}
	lc.startFunc = func(_ context.Context, _ string, _ session.ChatInput, _ string, _ session.HookOpts) (string, error) {
		if lc.startCalls == 1 {
			return "agent-finalize", grpcstatus.Error(codes.AlreadyExists, "tmux chat already active")
		}
		return "agent-repair", nil
	}
	srv := newChatRunTestServer(lc, &models.Session{ID: "sess-1", WorktreePath: "/tmp/wt"})
	observed := time.Now().Add(-6 * time.Minute)
	srv.chatTracker.Update("agent-finalize", bossanovav1.ChatStatus_CHAT_STATUS_IDLE, observed)

	resp, err := srv.StartChatRun(t.Context(), &bossanovav1.StartChatRunHostRequest{
		SessionId:             "sess-1",
		Command:               "/boss-repair",
		Title:                 "Repair: Improve conflict detection",
		ReplaceExistingChat:   true,
		ReplaceExistingReason: reason,
		ReplaceExistingObservedLastChatActivityAt: timestamppb.New(observed),
	})
	if err != nil {
		t.Fatalf("StartChatRun: %v", err)
	}
	if resp.GetAgentSessionId() != "agent-repair" {
		t.Fatalf("AgentSessionId = %q, want agent-repair", resp.GetAgentSessionId())
	}
	if lc.startCalls != 2 {
		t.Fatalf("StartTmuxChat calls = %d, want 2", lc.startCalls)
	}
	if len(lc.replaceBlockingChatForRepairReqs) != 1 {
		t.Fatalf("ReplaceBlockingChatForRepair calls = %d, want 1", len(lc.replaceBlockingChatForRepairReqs))
	}
	got := lc.replaceBlockingChatForRepairReqs[0]
	if got.sessionID != "sess-1" || got.agentSessionID != "agent-finalize" || got.reason != reason {
		t.Fatalf("ReplaceBlockingChatForRepair req = %+v, want sess-1 / agent-finalize / %q", got, reason)
	}
	if len(lc.reclaimRepairChatReqs) != 0 {
		t.Fatalf("ReclaimRepairChat calls = %d, want 0", len(lc.reclaimRepairChatReqs))
	}
}

func TestHostServiceStartChatRun_RefusesReplacementAfterNewChatActivity(t *testing.T) {
	const reason = "auto-repair replacing idle chat after 6m0s of silence; threshold 5m0s"

	lc := &fakeChatLifecycle{
		startFunc: func(_ context.Context, _ string, _ session.ChatInput, _ string, _ session.HookOpts) (string, error) {
			return "agent-finalize", grpcstatus.Error(codes.AlreadyExists, "tmux chat already active")
		},
	}
	srv := newChatRunTestServer(lc, &models.Session{ID: "sess-1", WorktreePath: "/tmp/wt"})
	observed := time.Now().Add(-6 * time.Minute)
	// The post-snapshot output must be FRESH (younger than repairDisplaceMinIdle)
	// for the refusal to stand — BOS-515 stopped pinning a chat that spoke once
	// since an old snapshot and then went quiet again.
	srv.chatTracker.Update("agent-finalize", bossanovav1.ChatStatus_CHAT_STATUS_IDLE, time.Now().Add(-30*time.Second))

	_, err := srv.StartChatRun(t.Context(), &bossanovav1.StartChatRunHostRequest{
		SessionId:             "sess-1",
		Command:               "/boss-repair",
		Title:                 "Repair: Improve conflict detection",
		ReplaceExistingChat:   true,
		ReplaceExistingReason: reason,
		ReplaceExistingObservedLastChatActivityAt: timestamppb.New(observed),
	})
	if grpcstatus.Code(err) != codes.FailedPrecondition {
		t.Fatalf("code = %v, want FailedPrecondition (err=%v)", grpcstatus.Code(err), err)
	}
	if len(lc.replaceBlockingChatForRepairReqs) != 0 {
		t.Fatalf("ReplaceBlockingChatForRepair calls = %d, want 0", len(lc.replaceBlockingChatForRepairReqs))
	}
}

func TestHostServiceStartChatRun_RefusesReplacementWhenChatNoLongerIdle(t *testing.T) {
	const reason = "auto-repair replacing idle chat after 6m0s of silence; threshold 5m0s"

	lc := &fakeChatLifecycle{
		startFunc: func(_ context.Context, _ string, _ session.ChatInput, _ string, _ session.HookOpts) (string, error) {
			return "agent-finalize", grpcstatus.Error(codes.AlreadyExists, "tmux chat already active")
		},
	}
	srv := newChatRunTestServer(lc, &models.Session{ID: "sess-1", WorktreePath: "/tmp/wt"})
	observed := time.Now().Add(-6 * time.Minute)
	srv.chatTracker.Update("agent-finalize", bossanovav1.ChatStatus_CHAT_STATUS_WORKING, observed)

	_, err := srv.StartChatRun(t.Context(), &bossanovav1.StartChatRunHostRequest{
		SessionId:             "sess-1",
		Command:               "/boss-repair",
		Title:                 "Repair: Improve conflict detection",
		ReplaceExistingChat:   true,
		ReplaceExistingReason: reason,
		ReplaceExistingObservedLastChatActivityAt: timestamppb.New(observed),
	})
	if grpcstatus.Code(err) != codes.FailedPrecondition {
		t.Fatalf("code = %v, want FailedPrecondition (err=%v)", grpcstatus.Code(err), err)
	}
	if len(lc.replaceBlockingChatForRepairReqs) != 0 {
		t.Fatalf("ReplaceBlockingChatForRepair calls = %d, want 0", len(lc.replaceBlockingChatForRepairReqs))
	}
}

func TestHostServiceStartChatRun_ReplacesBlockingChatForRepairFromErrorMessageFallback(t *testing.T) {
	const reason = "auto-repair replacing idle chat after 6m0s of silence; threshold 5m0s"

	lc := &fakeChatLifecycle{}
	lc.startFunc = func(_ context.Context, _ string, _ session.ChatInput, _ string, _ session.HookOpts) (string, error) {
		if lc.startCalls == 1 {
			return "", grpcstatus.Error(codes.AlreadyExists, "tmux chat already active (agent_session_id=agent-finalize)")
		}
		return "agent-repair", nil
	}
	srv := newChatRunTestServer(lc, &models.Session{ID: "sess-1", WorktreePath: "/tmp/wt"})
	observed := time.Now().Add(-6 * time.Minute)
	srv.chatTracker.Update("agent-finalize", bossanovav1.ChatStatus_CHAT_STATUS_IDLE, observed)

	resp, err := srv.StartChatRun(t.Context(), &bossanovav1.StartChatRunHostRequest{
		SessionId:             "sess-1",
		Command:               "/boss-repair",
		Title:                 "Repair: Improve conflict detection",
		ReplaceExistingChat:   true,
		ReplaceExistingReason: reason,
		ReplaceExistingObservedLastChatActivityAt: timestamppb.New(observed),
	})
	if err != nil {
		t.Fatalf("StartChatRun: %v", err)
	}
	if resp.GetAgentSessionId() != "agent-repair" {
		t.Fatalf("AgentSessionId = %q, want agent-repair", resp.GetAgentSessionId())
	}
	if lc.startCalls != 2 {
		t.Fatalf("StartTmuxChat calls = %d, want 2", lc.startCalls)
	}
	if len(lc.replaceBlockingChatForRepairReqs) != 1 {
		t.Fatalf("ReplaceBlockingChatForRepair calls = %d, want 1", len(lc.replaceBlockingChatForRepairReqs))
	}
	got := lc.replaceBlockingChatForRepairReqs[0]
	if got.sessionID != "sess-1" || got.agentSessionID != "agent-finalize" || got.reason != reason {
		t.Fatalf("ReplaceBlockingChatForRepair req = %+v, want sess-1 / agent-finalize / %q", got, reason)
	}
}

func TestHostServiceStartChatRun_ReplaceExistingWithoutAgentSessionIDDoesNotReplace(t *testing.T) {
	lc := &fakeChatLifecycle{
		startFunc: func(_ context.Context, _ string, _ session.ChatInput, _ string, _ session.HookOpts) (string, error) {
			return "", grpcstatus.Error(codes.AlreadyExists, "tmux chat already active")
		},
	}
	srv := newChatRunTestServer(lc, &models.Session{ID: "sess-1", WorktreePath: "/tmp/wt"})

	resp, err := srv.StartChatRun(t.Context(), &bossanovav1.StartChatRunHostRequest{
		SessionId:             "sess-1",
		Command:               "/boss-repair",
		Title:                 "Repair: Improve conflict detection",
		ReplaceExistingChat:   true,
		ReplaceExistingReason: "replace stale repair chat",
		ReplaceExistingObservedLastChatActivityAt: timestamppb.New(time.Now().Add(-6 * time.Minute)),
	})
	if grpcstatus.Code(err) != codes.AlreadyExists {
		t.Fatalf("code = %v, want AlreadyExists", grpcstatus.Code(err))
	}
	if resp != nil {
		t.Fatalf("response = %v, want nil", resp)
	}
	if lc.startCalls != 1 {
		t.Fatalf("StartTmuxChat calls = %d, want 1", lc.startCalls)
	}
	if len(lc.replaceBlockingChatForRepairReqs) != 0 {
		t.Fatalf("ReplaceBlockingChatForRepair calls = %d, want 0", len(lc.replaceBlockingChatForRepairReqs))
	}
}

func TestStartChatRun_RepairLifecycleAlreadyExistsDoesNotKillOrRetry(t *testing.T) {
	const existing = "agent-existing-repair-1234"

	lc := &fakeChatLifecycle{
		startFunc: func(_ context.Context, _ string, _ session.ChatInput, _ string, _ session.HookOpts) (string, error) {
			return existing, grpcstatus.Error(codes.AlreadyExists, "tmux chat already active")
		},
	}
	srv := newChatRunTestServer(lc, &models.Session{ID: "sess-1", WorktreePath: "/tmp/wt"})

	resp, err := srv.StartChatRun(t.Context(), &bossanovav1.StartChatRunHostRequest{
		SessionId: "sess-1",
		Prompt:    "/boss-repair",
		Title:     "$boss-repair",
	})
	if grpcstatus.Code(err) != codes.AlreadyExists {
		t.Fatalf("code = %v, want AlreadyExists", grpcstatus.Code(err))
	}
	if resp == nil || resp.GetAgentSessionId() != existing {
		t.Fatalf("AgentSessionId = %v, want %q echoed alongside AlreadyExists", resp, existing)
	}
	if lc.startCalls != 1 {
		t.Fatalf("StartTmuxChat calls = %d, want 1", lc.startCalls)
	}
	if lc.killCalls != 0 {
		t.Fatalf("KillChatTmuxSession calls = %d, want 0", lc.killCalls)
	}
	if len(lc.replaceBlockingChatForRepairReqs) != 0 {
		t.Fatalf("ReplaceBlockingChatForRepair calls = %d, want 0", len(lc.replaceBlockingChatForRepairReqs))
	}
}

func TestStartChatRun_RepairLifecycleAlreadyExistsAcrossRegistrationGap(t *testing.T) {
	const existing = "agent-starting-repair-1234"

	lc := &fakeChatLifecycle{
		startFunc: func(_ context.Context, _ string, _ session.ChatInput, _ string, _ session.HookOpts) (string, error) {
			return existing, grpcstatus.Error(codes.AlreadyExists, "tmux chat already active")
		},
	}
	srv := newChatRunTestServer(lc, &models.Session{ID: "sess-1", WorktreePath: "/tmp/wt"})

	resp, err := srv.StartChatRun(t.Context(), &bossanovav1.StartChatRunHostRequest{
		SessionId: "sess-1",
		Prompt:    "/boss-repair",
		Title:     "$boss-repair",
	})
	if grpcstatus.Code(err) != codes.AlreadyExists {
		t.Fatalf("code = %v, want AlreadyExists", grpcstatus.Code(err))
	}
	if resp == nil || resp.GetAgentSessionId() != existing {
		t.Fatalf("AgentSessionId = %v, want %q echoed alongside AlreadyExists", resp, existing)
	}
	if lc.startCalls != 1 {
		t.Fatalf("StartTmuxChat calls = %d, want 1", lc.startCalls)
	}
	if lc.killCalls != 0 {
		t.Fatalf("KillChatTmuxSession calls = %d, want 0", lc.killCalls)
	}
}

func TestStartChatRun_NonRepairLifecycleAlreadyExistsDoesNotClearOrRetry(t *testing.T) {
	const existing = "agent-existing-manual-1234"

	lc := &fakeChatLifecycle{
		startFunc: func(_ context.Context, _ string, _ session.ChatInput, _ string, _ session.HookOpts) (string, error) {
			return existing, grpcstatus.Error(codes.AlreadyExists, "tmux chat already active")
		},
	}
	chatStore := &fakeAgentChatStore{}
	srv := newChatRunTestServer(lc, &models.Session{ID: "sess-1", WorktreePath: "/tmp/wt"})
	srv.agentChats = chatStore

	resp, err := srv.StartChatRun(t.Context(), &bossanovav1.StartChatRunHostRequest{
		SessionId: "sess-1",
		Prompt:    "please inspect this branch",
		Title:     "Manual inspection",
	})
	if grpcstatus.Code(err) != codes.AlreadyExists {
		t.Fatalf("code = %v, want AlreadyExists", grpcstatus.Code(err))
	}
	if resp == nil || resp.GetAgentSessionId() != existing {
		t.Fatalf("AgentSessionId = %v, want %q echoed alongside AlreadyExists", resp, existing)
	}
	if lc.startCalls != 1 {
		t.Fatalf("StartTmuxChat calls = %d, want 1", lc.startCalls)
	}
	if lc.killCalls != 0 {
		t.Fatalf("KillChatTmuxSession calls = %d, want 0", lc.killCalls)
	}
	if len(chatStore.updatedTmux) != 0 {
		t.Fatalf("tmux name updates = %d, want 0", len(chatStore.updatedTmux))
	}
}

// TestStartChatRun_AlreadyExistsAcrossWire confirms that the existing
// agent_session_id round-trips through a real gRPC server when the
// lifecycle returns AlreadyExists. The reviewer's concern: gRPC drops
// the response body when err != nil, so the in-process echo doesn't
// reach a cross-process plugin caller. Mitigation: the host RPC encodes
// the existing id into the gRPC error message in a parseable shape
// (`agent_session_id=<id>`).
//
// This test stands up an in-process gRPC server bound to a Unix socket,
// dials it as a real client, and verifies the parseable encoding survives
// the wire round-trip.
func TestStartChatRun_AlreadyExistsAcrossWire(t *testing.T) {
	const existing = "agent-existing-wire-9999"
	lc := &fakeChatLifecycle{
		startFunc: func(_ context.Context, _ string, _ session.ChatInput, _ string, _ session.HookOpts) (string, error) {
			return existing, grpcstatus.Errorf(codes.AlreadyExists, "tmux chat already active")
		},
	}
	srv := newChatRunTestServer(lc, &models.Session{ID: "sess-1", WorktreePath: "/tmp/wt"})

	// Stand up an in-process gRPC server on loopback TCP. Mirrors the
	// way go-plugin's broker dispenses HostService in production — a
	// raw gRPC server that the plugin client dials over its own
	// channel. The transport details don't matter; what matters is that
	// the server-side response body is dropped when err != nil, which
	// happens for any gRPC implementation. (We avoid Unix sockets here
	// because t.TempDir paths on macOS exceed the sun_path limit.)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen tcp: %v", err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	gs := grpc.NewServer()
	srv.Register(gs)
	go func() { _ = gs.Serve(ln) }()
	t.Cleanup(gs.Stop)

	conn, err := grpc.NewClient(
		ln.Addr().String(),
		grpc.WithTransportCredentials(insecure.NewCredentials()),
	)
	if err != nil {
		t.Fatalf("grpc dial: %v", err)
	}
	t.Cleanup(func() { _ = conn.Close() })

	// Use Invoke directly (matches the project pattern: no generated
	// HostServiceClient because we use connect-go, not protoc-gen-go-grpc).
	resp := new(bossanovav1.StartChatRunHostResponse)
	wireErr := conn.Invoke(t.Context(), bossanovav1.HostService_StartChatRun_FullMethodName, &bossanovav1.StartChatRunHostRequest{
		SessionId: "sess-1", Prompt: "p", Title: "T",
	}, resp)
	if grpcstatus.Code(wireErr) != codes.AlreadyExists {
		t.Fatalf("wire code = %v, want AlreadyExists; err = %v", grpcstatus.Code(wireErr), wireErr)
	}
	// gRPC drops the response body when err != nil. The id must therefore
	// be recoverable from the error message — that's the promise the host
	// RPC makes to cross-process callers (Task 5's repair plugin).
	msg := grpcstatus.Convert(wireErr).Message()
	re := regexp.MustCompile(`agent_session_id=([^)]+)`)
	matches := re.FindStringSubmatch(msg)
	if len(matches) != 2 {
		t.Fatalf("error message = %q, want to match %q", msg, re.String())
	}
	if matches[1] != existing {
		t.Errorf("parsed agent_session_id = %q, want %q", matches[1], existing)
	}
}

func TestWaitChatRun_HookSignalsCleanExit(t *testing.T) {
	srv := newRunCompleteServer()
	srv.registerRun("sess-1", "agent-x", "tok")

	// Drive the hook from a goroutine so the wait actually sleeps before
	// the signal arrives (mirrors the production race window).
	go func() {
		time.Sleep(20 * time.Millisecond)
		_, _ = srv.CompleteAgentRun(context.Background(), "agent-x", "tok", "")
	}()

	resp, err := srv.WaitChatRun(t.Context(), &bossanovav1.WaitChatRunHostRequest{AgentSessionId: "agent-x"})
	if err != nil {
		t.Fatalf("WaitChatRun: %v", err)
	}
	if resp.GetExitError() != "" {
		t.Errorf("ExitError = %q, want empty", resp.GetExitError())
	}

	// All maps cleaned up.
	srv.runMu.Lock()
	defer srv.runMu.Unlock()
	if _, ok := srv.runCompletion["agent-x"]; ok {
		t.Error("runCompletion[agent-x] should be cleared after WaitChatRun returns")
	}
	if _, ok := srv.runHookTokens["agent-x"]; ok {
		t.Error("runHookTokens[agent-x] should be cleared after WaitChatRun returns")
	}
	if _, ok := srv.runSessionByID["agent-x"]; ok {
		t.Error("runSessionByID[agent-x] should be cleared after WaitChatRun returns")
	}
}

func TestWaitChatRun_ReturnsProviderSessionID(t *testing.T) {
	srv := newRunCompleteServer()
	providerSessionID := "codex-provider-123"
	srv.agentChats = &fakeAgentChatStore{
		chatsByAgent: map[string]*domain.AgentChat{
			"agent-x": {AgentSessionID: "agent-x", ProviderSessionID: &providerSessionID},
		},
	}
	srv.registerRun("sess-1", "agent-x", "tok")

	go func() {
		time.Sleep(20 * time.Millisecond)
		_, _ = srv.CompleteAgentRun(context.Background(), "agent-x", "tok", "")
	}()

	resp, err := srv.WaitChatRun(t.Context(), &bossanovav1.WaitChatRunHostRequest{AgentSessionId: "agent-x"})
	if err != nil {
		t.Fatalf("WaitChatRun: %v", err)
	}
	if resp.GetProviderSessionId() != providerSessionID {
		t.Fatalf("ProviderSessionId = %q, want %q", resp.GetProviderSessionId(), providerSessionID)
	}
}

func TestWaitChatRun_DiscoversCodexProviderSessionIDBeforeResponse(t *testing.T) {
	// The whole-corpus scan behind this call reads the codex sessions root, so
	// pin CODEX_HOME away from the developer's real ~/.codex (.bazelrc passes
	// HOME through to tests). Also shrink the legacy-backfill budget so this
	// case is bounded by the var under test rather than by its real 30s.
	t.Setenv("CODEX_HOME", t.TempDir())
	shrinkLegacyBackfillBudget(t, 2*time.Second)

	srv := newRunCompleteServer()
	client := newFakeAgentClient()
	client.resolveResp = &bossanovav1.ResolveInteractiveSessionIDResponse{
		Found:     true,
		SessionId: "codex-provider-456",
	}
	srv.agentClients = agent.NewClients(map[string]agent.RunnerClient{"codex": client})
	srv.sessionStore = &fakeSessionStore{
		sessions: map[string]*models.Session{
			"sess-1": {ID: "sess-1", WorktreePath: "/tmp/worktree"},
		},
	}
	chat := &domain.AgentChat{
		SessionID:      "sess-1",
		AgentSessionID: "agent-x",
		AgentName:      "codex",
		CreatedAt:      time.Now().Add(-time.Minute),
	}
	srv.agentChats = &fakeAgentChatStore{
		chatsByAgent: map[string]*domain.AgentChat{"agent-x": chat},
	}
	srv.registerRun("sess-1", "agent-x", "tok")

	go func() {
		time.Sleep(20 * time.Millisecond)
		_, _ = srv.CompleteAgentRun(context.Background(), "agent-x", "tok", "")
	}()

	resp, err := srv.WaitChatRun(t.Context(), &bossanovav1.WaitChatRunHostRequest{AgentSessionId: "agent-x"})
	if err != nil {
		t.Fatalf("WaitChatRun: %v", err)
	}
	if resp.GetProviderSessionId() != "codex-provider-456" {
		t.Fatalf("ProviderSessionId = %q, want codex-provider-456", resp.GetProviderSessionId())
	}
	if chat.ProviderSessionID == nil || *chat.ProviderSessionID != "codex-provider-456" {
		t.Fatalf("persisted provider session id = %v, want codex-provider-456", chat.ProviderSessionID)
	}
	client.mu.Lock()
	defer client.mu.Unlock()
	if len(client.resolveReqs) != 1 {
		t.Fatalf("ResolveInteractiveSessionID calls = %d, want 1", len(client.resolveReqs))
	}
	req := client.resolveReqs[0]
	if req.GetWorkDir() != "/tmp/worktree" {
		t.Fatalf("resolver WorkDir = %q, want /tmp/worktree", req.GetWorkDir())
	}
	if req.GetRequestedSessionId() != "agent-x" {
		t.Fatalf("resolver RequestedSessionId = %q, want agent-x", req.GetRequestedSessionId())
	}
	if !req.GetAllowLegacyBackfill() {
		t.Fatal("resolver AllowLegacyBackfill = false, want true")
	}
	if req.GetChatCreatedAt() == nil {
		t.Fatal("resolver ChatCreatedAt is nil")
	}
}

// newCodexDiscoveryServer wires a run-complete server whose WaitChatRun response
// path performs the codex legacy-backfill discovery, returning the server, the
// chat row, the fake plugin client and the fake chat store so budget-sensitive
// tests can drive and inspect it.
func newCodexDiscoveryServer(t *testing.T) (*HostServiceServer, *domain.AgentChat, *fakeAgentClient, *fakeAgentChatStore) {
	t.Helper()
	// Pin the codex sessions root: the discovery under test reads it, and
	// .bazelrc passes the real HOME through to tests.
	t.Setenv("CODEX_HOME", t.TempDir())

	srv := newRunCompleteServer()
	client := newFakeAgentClient()
	srv.agentClients = agent.NewClients(map[string]agent.RunnerClient{"codex": client})
	srv.sessionStore = &fakeSessionStore{
		sessions: map[string]*models.Session{
			"sess-1": {ID: "sess-1", WorktreePath: "/tmp/worktree"},
		},
	}
	chat := &domain.AgentChat{
		SessionID:      "sess-1",
		AgentSessionID: "agent-x",
		AgentName:      "codex",
		CreatedAt:      time.Now().Add(-time.Minute),
	}
	store := &fakeAgentChatStore{chatsByAgent: map[string]*domain.AgentChat{"agent-x": chat}}
	srv.agentChats = store
	srv.registerRun("sess-1", "agent-x", "tok")
	return srv, chat, client, store
}

// shrinkLegacyBackfillBudget shrinks the package-level legacy-backfill budget for
// the duration of a test and restores it, so budget-sensitive cases never sleep
// against the real 30s value.
func shrinkLegacyBackfillBudget(t *testing.T, d time.Duration) {
	t.Helper()
	old := legacyBackfillProviderIDDiscoveryTimeout
	legacyBackfillProviderIDDiscoveryTimeout = d
	t.Cleanup(func() { legacyBackfillProviderIDDiscoveryTimeout = old })
}

// A legacy backfill that overruns its budget must degrade to an empty provider
// session id — it must not turn into a WaitChatRun error, and it must not
// persist anything.
func TestWaitChatRun_ProviderSessionIDDiscoveryOverrunDoesNotErrorResponse(t *testing.T) {
	srv, chat, client, store := newCodexDiscoveryServer(t)
	shrinkLegacyBackfillBudget(t, 50*time.Millisecond)
	// Consume the whole budget, then fail the way the codex plugin does.
	client.resolveAwaitCtx = true
	client.resolveErrAfterCtx = context.DeadlineExceeded

	go func() {
		time.Sleep(20 * time.Millisecond)
		_, _ = srv.CompleteAgentRun(context.Background(), "agent-x", "tok", "")
	}()

	resp, err := srv.WaitChatRun(t.Context(), &bossanovav1.WaitChatRunHostRequest{AgentSessionId: "agent-x"})
	if err != nil {
		t.Fatalf("WaitChatRun: %v", err)
	}
	if resp.GetProviderSessionId() != "" {
		t.Fatalf("ProviderSessionId = %q, want empty after an overrun discovery", resp.GetProviderSessionId())
	}
	if resp.GetExitError() != "" {
		t.Fatalf("ExitError = %q, want empty", resp.GetExitError())
	}
	if chat.ProviderSessionID != nil {
		t.Fatalf("persisted provider session id = %v, want nil", *chat.ProviderSessionID)
	}
	if store.updateProviderCalls != 0 {
		t.Fatalf("UpdateProviderSessionID calls = %d, want 0", store.updateProviderCalls)
	}
}

// The falsifying case for the persist decoupling: a discovery that answers only
// once its budget is spent must still be written. Before BOS-844 the persist
// reused the discovery context, so this id was found and then thrown away.
func TestWaitChatRun_ProviderSessionIDPersistsWhenDiscoveryConsumesItsBudget(t *testing.T) {
	srv, chat, client, store := newCodexDiscoveryServer(t)
	shrinkLegacyBackfillBudget(t, 50*time.Millisecond)
	// Answer successfully, but only after the discovery budget has expired.
	client.resolveAwaitCtx = true
	client.resolveResp = &bossanovav1.ResolveInteractiveSessionIDResponse{
		Found:     true,
		SessionId: "codex-provider-late",
	}

	go func() {
		time.Sleep(20 * time.Millisecond)
		_, _ = srv.CompleteAgentRun(context.Background(), "agent-x", "tok", "")
	}()

	resp, err := srv.WaitChatRun(t.Context(), &bossanovav1.WaitChatRunHostRequest{AgentSessionId: "agent-x"})
	if err != nil {
		t.Fatalf("WaitChatRun: %v", err)
	}
	if resp.GetProviderSessionId() != "codex-provider-late" {
		t.Fatalf("ProviderSessionId = %q, want codex-provider-late", resp.GetProviderSessionId())
	}
	if store.updateProviderCalls != 1 {
		t.Fatalf("UpdateProviderSessionID calls = %d, want 1", store.updateProviderCalls)
	}
	// The persist must run on a live context, not the exhausted discovery one.
	if store.updateProviderCtxErr != nil {
		t.Fatalf("persist context error = %v, want nil (persist must not reuse the spent discovery context)", store.updateProviderCtxErr)
	}
	if chat.ProviderSessionID == nil || *chat.ProviderSessionID != "codex-provider-late" {
		t.Fatalf("persisted provider session id = %v, want codex-provider-late", chat.ProviderSessionID)
	}
}

func TestWaitChatRun_PropagatesExitError(t *testing.T) {
	srv := newRunCompleteServer()
	srv.registerRun("sess-1", "agent-x", "tok")

	const wantErr = "claude crashed: signal: killed"
	go func() {
		time.Sleep(20 * time.Millisecond)
		_, _ = srv.CompleteAgentRun(context.Background(), "agent-x", "tok", wantErr)
	}()

	resp, err := srv.WaitChatRun(t.Context(), &bossanovav1.WaitChatRunHostRequest{AgentSessionId: "agent-x"})
	if err != nil {
		t.Fatalf("WaitChatRun: %v", err)
	}
	if resp.GetExitError() != wantErr {
		t.Errorf("ExitError = %q, want %q", resp.GetExitError(), wantErr)
	}
}

func TestWaitChatRun_UnknownAgentSessionID(t *testing.T) {
	srv := newRunCompleteServer()

	_, err := srv.WaitChatRun(t.Context(), &bossanovav1.WaitChatRunHostRequest{AgentSessionId: "unknown"})
	if grpcstatus.Code(err) != codes.FailedPrecondition {
		t.Fatalf("code = %v, want FailedPrecondition", grpcstatus.Code(err))
	}
}

func TestWaitChatRun_EmptyAgentSessionID(t *testing.T) {
	srv := newRunCompleteServer()
	_, err := srv.WaitChatRun(t.Context(), &bossanovav1.WaitChatRunHostRequest{})
	if grpcstatus.Code(err) != codes.InvalidArgument {
		t.Fatalf("code = %v, want InvalidArgument", grpcstatus.Code(err))
	}
}

func TestWaitChatRun_HooklessInteractiveRunReturnsExplicitTimeout(t *testing.T) {
	t.Parallel()

	srv := newRunCompleteServer()
	agentSessionID := "codex-chat-1"
	srv.registerChatRunForTest(agentSessionID, chatRunCompletionExplicit)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Millisecond)
	defer cancel()

	resp, err := srv.WaitChatRun(ctx, &bossanovav1.WaitChatRunHostRequest{
		AgentSessionId: agentSessionID,
	})
	if err != nil {
		t.Fatalf("WaitChatRun returned RPC error: %v", err)
	}
	if resp.GetExitError() == "" {
		t.Fatal("expected explicit exit error for hookless interactive run")
	}
	if !strings.Contains(resp.GetExitError(), "interactive chat did not report completion") {
		t.Fatalf("unexpected exit error: %q", resp.GetExitError())
	}
}

// TestWaitChatRun_DeadlineExpires verifies that when no Stop hook arrives, the
// synthetic exit_error fires without marking a potentially-live tmux process
// stopped or removing the hook state a later completion needs.
func TestWaitChatRun_DeadlineExpires(t *testing.T) {
	srv := newRunCompleteServer()
	srv.setWaitChatRunDeadline(50 * time.Millisecond)
	runs := &fakeRunTelemetryStore{}
	srv.SetAgentRunStore(runs)
	srv.activeRuns["sess-1"] = activeRun{agentName: "claude", agentSessionID: "agent-x"}
	srv.agentSessionByID["agent-x"] = "claude"
	srv.registerRun("sess-1", "agent-x", "tok")
	srv.displayTracker.SetRepairing("sess-1", true)

	resp, err := srv.WaitChatRun(t.Context(), &bossanovav1.WaitChatRunHostRequest{AgentSessionId: "agent-x"})
	if err != nil {
		t.Fatalf("WaitChatRun: %v", err)
	}
	if resp.GetExitError() == "" {
		t.Error("ExitError should be non-empty on deadline")
	}
	if len(runs.stopped) != 0 || runs.runID != "" {
		t.Fatalf("deadline recorded stop/telemetry: stopped=%#v runID=%q", runs.stopped, runs.runID)
	}

	srv.runMu.Lock()
	_, hasComp := srv.runCompletion["agent-x"]
	tok := srv.runHookTokens["agent-x"]
	sess := srv.runSessionByID["agent-x"]
	reverse := srv.agentSessionByID["agent-x"]
	active := srv.activeRuns["sess-1"]
	srv.runMu.Unlock()
	if !hasComp || tok != "tok" || sess != "sess-1" || reverse != "claude" || active.agentSessionID != "agent-x" {
		t.Fatalf("deadline state = comp %v tok %q sess %q reverse %q active %#v, want run still registered", hasComp, tok, sess, reverse, active)
	}

	if entry := srv.displayTracker.Get("sess-1"); entry == nil || !entry.IsRepairing {
		t.Error("IsRepairing should remain owned by the live run after WaitChatRun deadline")
	}

	srv.runMu.Lock()
	finalizer := srv.chatRunFinalizers["agent-x"]
	srv.runMu.Unlock()
	if finalizer == nil {
		t.Fatal("deadline should leave a completion finalizer waiting on the run")
	}

	if _, err := srv.CompleteAgentRun(t.Context(), "agent-x", "tok", ""); err != nil {
		t.Fatalf("CompleteAgentRun after deadline: %v", err)
	}
	// The finalizer's done channel is what a retried WaitChatRun returns on;
	// it closes only after cleanupRun, so the registry must be clear by then.
	select {
	case <-finalizer.done:
	case <-time.After(5 * time.Second):
		t.Fatal("delayed completion finalizer did not finish")
	}
	runs.mu.Lock()
	stopped := append([]string(nil), runs.stopped...)
	runs.mu.Unlock()
	if len(stopped) != 1 || stopped[0] != "agent-x" {
		t.Fatalf("delayed completion stopped = %#v, want agent-x", stopped)
	}
	srv.runMu.Lock()
	_, hasComp = srv.runCompletion["agent-x"]
	_, hasTok := srv.runHookTokens["agent-x"]
	_, hasSess := srv.runSessionByID["agent-x"]
	_, hasReverse := srv.agentSessionByID["agent-x"]
	_, hasActive := srv.activeRuns["sess-1"]
	srv.runMu.Unlock()
	if hasComp || hasTok || hasSess || hasReverse || hasActive {
		t.Fatalf("delayed completion cleanup = comp %v tok %v sess %v reverse %v active %v, want cleared", hasComp, hasTok, hasSess, hasReverse, hasActive)
	}
}

func TestWaitChatRun_DeadlineRetryWaitsOnSingleCompletionFinalizer(t *testing.T) {
	srv := newRunCompleteServer()
	srv.setWaitChatRunDeadline(50 * time.Millisecond)
	runs := &fakeRunTelemetryStore{}
	srv.SetAgentRunStore(runs)
	srv.activeRuns["sess-1"] = activeRun{agentName: "claude", agentSessionID: "agent-x"}
	srv.agentSessionByID["agent-x"] = "claude"
	srv.registerRun("sess-1", "agent-x", "tok")

	first, err := srv.WaitChatRun(t.Context(), &bossanovav1.WaitChatRunHostRequest{AgentSessionId: "agent-x"})
	if err != nil {
		t.Fatalf("first WaitChatRun: %v", err)
	}
	if !strings.Contains(first.GetExitError(), "did not signal completion") {
		t.Fatalf("first ExitError = %q, want wait deadline", first.GetExitError())
	}
	srv.setWaitChatRunDeadline(time.Second)

	done := make(chan *bossanovav1.WaitChatRunHostResponse, 1)
	errs := make(chan error, 1)
	go func() {
		resp, err := srv.WaitChatRun(t.Context(), &bossanovav1.WaitChatRunHostRequest{AgentSessionId: "agent-x"})
		if err != nil {
			errs <- err
			return
		}
		done <- resp
	}()
	time.Sleep(20 * time.Millisecond)

	if _, err := srv.CompleteAgentRun(t.Context(), "agent-x", "tok", ""); err != nil {
		t.Fatalf("CompleteAgentRun after deadline: %v", err)
	}

	select {
	case err := <-errs:
		t.Fatalf("retry WaitChatRun: %v", err)
	case resp := <-done:
		if resp.GetExitError() != "" {
			t.Fatalf("retry ExitError = %q, want clean completion", resp.GetExitError())
		}
	case <-time.After(time.Second):
		t.Fatal("retry WaitChatRun did not return after completion")
	}

	runs.mu.Lock()
	stopped := append([]string(nil), runs.stopped...)
	runs.mu.Unlock()
	if len(stopped) != 1 || stopped[0] != "agent-x" {
		t.Fatalf("stopped = %#v, want exactly one stop for agent-x", stopped)
	}
}

func TestWaitChatRun_WatchdogReclaimFailureLeavesRunOpen(t *testing.T) {
	originalPoll := watchdogPollInterval
	watchdogPollInterval = 5 * time.Millisecond
	t.Cleanup(func() { watchdogPollInterval = originalPoll })

	lc := &fakeChatLifecycle{}
	lc.reclaimRepairChatFunc = func(context.Context, string, string, string) (session.ReclaimRepairChatResult, error) {
		return session.ReclaimRepairChatResult{}, errors.New("tmux reclaim failed")
	}
	srv := newRunCompleteServer()
	srv.lifecycle = lc
	srv.setWaitChatRunDeadline(time.Second)
	srv.chatTracker = status.NewTracker()
	runs := &fakeRunTelemetryStore{}
	srv.SetAgentRunStore(runs)
	srv.activeRuns["sess-1"] = activeRun{agentName: "claude", agentSessionID: "agent-x"}
	srv.agentSessionByID["agent-x"] = "claude"
	srv.registerRun("sess-1", "agent-x", "tok")
	srv.chatTracker.Update("agent-x", bossanovav1.ChatStatus_CHAT_STATUS_STOPPED, time.Now().Add(-time.Minute))

	resp, err := srv.WaitChatRun(t.Context(), &bossanovav1.WaitChatRunHostRequest{
		AgentSessionId:       "agent-x",
		IdleFailAfterSeconds: 1,
	})
	if err != nil {
		t.Fatalf("WaitChatRun: %v", err)
	}
	if !strings.Contains(resp.GetExitError(), "pane reclaim failed") {
		t.Fatalf("ExitError = %q, want reclaim failure", resp.GetExitError())
	}
	runs.mu.Lock()
	stoppedBeforeCompletion := len(runs.stopped)
	runs.mu.Unlock()
	if stoppedBeforeCompletion != 0 {
		t.Fatalf("watchdog reclaim failure recorded stop before completion: %d", stoppedBeforeCompletion)
	}

	srv.runMu.Lock()
	_, hasComp := srv.runCompletion["agent-x"]
	_, hasTok := srv.runHookTokens["agent-x"]
	_, hasActive := srv.activeRuns["sess-1"]
	srv.runMu.Unlock()
	if !hasComp || !hasTok || !hasActive {
		t.Fatalf("watchdog reclaim failure cleared live state; comp=%v tok=%v active=%v", hasComp, hasTok, hasActive)
	}
	if _, err := srv.CompleteAgentRun(t.Context(), "agent-x", "tok", ""); err != nil {
		t.Fatalf("CompleteAgentRun after reclaim failure: %v", err)
	}
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		runs.mu.Lock()
		stopped := len(runs.stopped)
		runs.mu.Unlock()
		if stopped == 1 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	runs.mu.Lock()
	stopped := append([]string(nil), runs.stopped...)
	runs.mu.Unlock()
	if len(stopped) != 1 || stopped[0] != "agent-x" {
		t.Fatalf("delayed completion stopped = %#v, want agent-x", stopped)
	}
}

// TestWaitChatRun_ContextCancelled verifies that a caller-cancelled context
// returns the ctx error without discarding state a still-live process needs to
// report its eventual completion.
func TestWaitChatRun_ContextCancelled(t *testing.T) {
	srv := newRunCompleteServer()
	runs := &fakeRunTelemetryStore{}
	srv.SetAgentRunStore(runs)
	srv.activeRuns["sess-1"] = activeRun{agentName: "claude", agentSessionID: "agent-x"}
	srv.agentSessionByID["agent-x"] = "claude"
	srv.registerRun("sess-1", "agent-x", "tok")

	ctx, cancel := context.WithCancel(t.Context())
	go func() {
		time.Sleep(20 * time.Millisecond)
		cancel()
	}()
	_, err := srv.WaitChatRun(ctx, &bossanovav1.WaitChatRunHostRequest{AgentSessionId: "agent-x"})
	if grpcstatus.Code(err) != codes.Canceled {
		t.Fatalf("code = %v, want Canceled", grpcstatus.Code(err))
	}

	srv.runMu.Lock()
	_, hasComp := srv.runCompletion["agent-x"]
	_, hasTok := srv.runHookTokens["agent-x"]
	_, hasActive := srv.activeRuns["sess-1"]
	srv.runMu.Unlock()
	if !hasComp || !hasTok || !hasActive {
		t.Fatalf("ctx cancel cleared live state; comp=%v tok=%v active=%v", hasComp, hasTok, hasActive)
	}
	runs.mu.Lock()
	stoppedBeforeCompletion := len(runs.stopped)
	runs.mu.Unlock()
	if stoppedBeforeCompletion != 0 {
		t.Fatalf("ctx cancel recorded stop before completion: %d", stoppedBeforeCompletion)
	}

	if _, err := srv.CompleteAgentRun(t.Context(), "agent-x", "tok", ""); err != nil {
		t.Fatalf("CompleteAgentRun after cancel: %v", err)
	}
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		runs.mu.Lock()
		stopped := len(runs.stopped)
		runs.mu.Unlock()
		if stopped == 1 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	runs.mu.Lock()
	stopped := append([]string(nil), runs.stopped...)
	runs.mu.Unlock()
	if len(stopped) != 1 || stopped[0] != "agent-x" {
		t.Fatalf("delayed completion stopped = %#v, want agent-x", stopped)
	}
}

func TestWaitChatRun_ContextCancelledStartsSingleCompletionFinalizer(t *testing.T) {
	srv := newRunCompleteServer()
	runs := &fakeRunTelemetryStore{}
	srv.SetAgentRunStore(runs)
	srv.activeRuns["sess-1"] = activeRun{agentName: "claude", agentSessionID: "agent-x"}
	srv.agentSessionByID["agent-x"] = "claude"
	srv.registerRun("sess-1", "agent-x", "tok")

	for i := 0; i < 2; i++ {
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		_, err := srv.WaitChatRun(ctx, &bossanovav1.WaitChatRunHostRequest{AgentSessionId: "agent-x"})
		if grpcstatus.Code(err) != codes.Canceled {
			t.Fatalf("wait %d code = %v, want Canceled", i+1, grpcstatus.Code(err))
		}
	}

	srv.runMu.Lock()
	finalizers := len(srv.chatRunFinalizers)
	srv.runMu.Unlock()
	if finalizers != 1 {
		t.Fatalf("chatRunFinalizers = %d, want 1", finalizers)
	}

	if _, err := srv.CompleteAgentRun(t.Context(), "agent-x", "tok", ""); err != nil {
		t.Fatalf("CompleteAgentRun after cancel: %v", err)
	}
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		runs.mu.Lock()
		stopped := len(runs.stopped)
		runs.mu.Unlock()
		if stopped == 1 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	runs.mu.Lock()
	stopped := append([]string(nil), runs.stopped...)
	runs.mu.Unlock()
	if len(stopped) != 1 || stopped[0] != "agent-x" {
		t.Fatalf("delayed completion stopped = %#v, want agent-x", stopped)
	}
}

// TestWaitChatRun_RemovesRunHookOnCompletion verifies that WaitChatRun fires
// RemoveAgentRunHook even when completion goes through the real CompleteAgentRun
// path, which deletes agentSessionByID before WaitChatRun's done-branch runs.
// The fix resolves the agent client via sess.AgentName (from the session store)
// using runSessionByID, which intentionally survives as a tombstone.
func TestWaitChatRun_RemovesRunHookOnCompletion(t *testing.T) {
	fake := newFakeAgentClient()
	srv := newRepairTestServer(fake, &models.Session{
		ID:           "sess-1",
		AgentName:    "claude",
		WorktreePath: "/tmp/wt-1",
	})

	srv.registerRun("sess-1", "run-1", "tok-1")
	// Mirror what StartChatRun does: record the active run so CompleteAgentRun's
	// matching-session branch (host_service.go:1211) fires and deletes
	// agentSessionByID["run-1"] — the exact condition that exposed the bug.
	srv.runMu.Lock()
	srv.activeRuns["sess-1"] = activeRun{agentName: "claude", agentSessionID: "run-1"}
	srv.agentSessionByID["run-1"] = "claude"
	srv.runMu.Unlock()

	// Drive completion through the real path concurrently: WaitChatRun must
	// start first (grabbing run from runCompletion), then CompleteAgentRun
	// signals the buffered channel and deletes agentSessionByID. The goroutine
	// sleep gives WaitChatRun time to enter its select before the signal fires.
	go func() {
		time.Sleep(20 * time.Millisecond)
		_, _ = srv.CompleteAgentRun(context.Background(), "run-1", "tok-1", "")
	}()

	if _, err := srv.WaitChatRun(t.Context(), &bossanovav1.WaitChatRunHostRequest{AgentSessionId: "run-1"}); err != nil {
		t.Fatalf("WaitChatRun: %v", err)
	}

	// Verify agentSessionByID was deleted by CompleteAgentRun, proving the fix
	// exercised the real bug condition (old helper would have returned early here).
	srv.runMu.Lock()
	_, stillIndexed := srv.agentSessionByID["run-1"]
	srv.runMu.Unlock()
	if stillIndexed {
		t.Fatal("agentSessionByID[run-1] was not deleted by CompleteAgentRun; bug condition not triggered")
	}

	fake.mu.Lock()
	reqs := fake.removeHookReqs
	fake.mu.Unlock()
	if len(reqs) != 1 {
		t.Fatalf("RemoveAgentRunHook called %d times, want 1", len(reqs))
	}
	if got := reqs[0]; got.WorkDir != "/tmp/wt-1" || got.AgentSessionId != "run-1" {
		t.Errorf("remove req = %+v, want {WorkDir:/tmp/wt-1 AgentSessionId:run-1}", got)
	}
}

// TestProviderSessionIDDiscoveryPassesLivePanePID is the host-service half of
// BOS-1298's U4. This lookup sent AllowLegacyBackfill with no PanePid, which is
// exactly the request shape the codex plugin's fd branch declined — so it could
// only ever take the whole-corpus time-window scan, even for a chat whose codex
// process was alive and holding its rollout open.
func TestProviderSessionIDDiscoveryPassesLivePanePID(t *testing.T) {
	shrinkLegacyBackfillBudget(t, 2*time.Second)

	srv, chat, client, _ := newCodexDiscoveryServer(t)
	client.resolveResp = &bossanovav1.ResolveInteractiveSessionIDResponse{
		Found:     true,
		SessionId: "codex-fd-bound",
	}
	paneName := "boss-r1-agent-x"
	chat.TmuxSessionName = &paneName
	srv.SetPanePIDResolver(func(_ context.Context, name string) (int, error) {
		if name != paneName {
			t.Errorf("pane pid looked up for %q, want the chat's own session %q", name, paneName)
		}
		return 4242, nil
	})

	if got := srv.providerSessionIDForAgentSession(context.Background(), "agent-x"); got != "codex-fd-bound" {
		t.Fatalf("provider session id = %q, want codex-fd-bound", got)
	}

	client.mu.Lock()
	defer client.mu.Unlock()
	if len(client.resolveReqs) != 1 {
		t.Fatalf("ResolveInteractiveSessionID calls = %d, want 1", len(client.resolveReqs))
	}
	if got := client.resolveReqs[0].GetPanePid(); got != 4242 {
		t.Fatalf("resolver PanePid = %d, want the chat's live pane 4242 — pane pid 0 is what skips fd resolution", got)
	}
	if !client.resolveReqs[0].GetAllowLegacyBackfill() {
		t.Fatal("resolver AllowLegacyBackfill = false, want true: the time-window scan stays the fallback")
	}
}

// ...and a chat with no recorded pane, or a lookup that fails, still sends pane
// pid 0 and takes the legacy scan, so chats with no live process do not regress.
func TestProviderSessionIDDiscoverySendsZeroPanePIDWithoutALivePane(t *testing.T) {
	for _, tc := range []struct {
		name     string
		paneName *string
		resolver func(context.Context, string) (int, error)
	}{
		{name: "no recorded pane"},
		{
			name:     "tmux cannot report a pid",
			paneName: func() *string { n := "boss-r1-agent-x"; return &n }(),
			resolver: func(context.Context, string) (int, error) { return 0, errors.New("no such session") },
		},
		{name: "no resolver wired", paneName: func() *string { n := "boss-r1-agent-x"; return &n }()},
	} {
		t.Run(tc.name, func(t *testing.T) {
			shrinkLegacyBackfillBudget(t, 2*time.Second)

			srv, chat, client, _ := newCodexDiscoveryServer(t)
			client.resolveResp = &bossanovav1.ResolveInteractiveSessionIDResponse{
				Found:     true,
				SessionId: "codex-legacy-bound",
			}
			chat.TmuxSessionName = tc.paneName
			if tc.resolver != nil {
				srv.SetPanePIDResolver(tc.resolver)
			}

			if got := srv.providerSessionIDForAgentSession(context.Background(), "agent-x"); got != "codex-legacy-bound" {
				t.Fatalf("provider session id = %q, want codex-legacy-bound", got)
			}
			client.mu.Lock()
			defer client.mu.Unlock()
			if len(client.resolveReqs) != 1 {
				t.Fatalf("ResolveInteractiveSessionID calls = %d, want 1", len(client.resolveReqs))
			}
			if got := client.resolveReqs[0].GetPanePid(); got != 0 {
				t.Fatalf("resolver PanePid = %d, want 0 with no live pane", got)
			}
		})
	}
}

// TestEffectiveChatSessionResetsModelAcrossAgents is the host-service half of
// BOS-1281. The chat view mirrored the session's model onto a chat that bound
// none of its own, so a codex chat under a claude session handed a
// provider-scoped claude model id to the codex runner.
func TestEffectiveChatSessionResetsModelAcrossAgents(t *testing.T) {
	srv := &HostServiceServer{agentChats: &fakeAgentChatStore{
		chatsByAgent: map[string]*domain.AgentChat{
			"agent-cross": {SessionID: "sess-1", AgentSessionID: "agent-cross", AgentName: "codex"},
			"agent-same":  {SessionID: "sess-1", AgentSessionID: "agent-same", AgentName: "claude"},
			"agent-own":   {SessionID: "sess-1", AgentSessionID: "agent-own", AgentName: "codex", Model: "gpt-5", Effort: "low"},
		},
	}}
	sess := &models.Session{
		ID:              "sess-1",
		AgentName:       "claude",
		Model:           "claude-opus-4",
		EffectiveModel:  "claude-opus-4",
		EffectiveEffort: "high",
	}

	cross := srv.effectiveChatSessionForAgentSession(context.Background(), sess, "agent-cross")
	if cross.Model != "" || cross.EffectiveModel != "" {
		t.Errorf("cross-agent view model = %q / effective %q, want empty on both",
			cross.Model, cross.EffectiveModel)
	}

	// Both directions, so the reset cannot silently become "always empty".
	same := srv.effectiveChatSessionForAgentSession(context.Background(), sess, "agent-same")
	if same.Model != "claude-opus-4" || same.EffectiveModel != "claude-opus-4" {
		t.Errorf("same-agent view model = %q / effective %q, want the session's claude-opus-4",
			same.Model, same.EffectiveModel)
	}
	own := srv.effectiveChatSessionForAgentSession(context.Background(), sess, "agent-own")
	if own.Model != "gpt-5" || own.EffectiveModel != "gpt-5" {
		t.Errorf("chat-bound view model = %q / effective %q, want the chat's gpt-5",
			own.Model, own.EffectiveModel)
	}
	if own.EffectiveEffort != "low" || same.EffectiveEffort != "high" {
		t.Errorf("effort: chat-bound view %q, same-agent view %q; want the chat's low and the session's high",
			own.EffectiveEffort, same.EffectiveEffort)
	}
	// The original session must not be mutated by any of the three views.
	if sess.Model != "claude-opus-4" || sess.EffectiveModel != "claude-opus-4" {
		t.Errorf("original session mutated: model=%q effective=%q", sess.Model, sess.EffectiveModel)
	}
}

// StartChatRun mints the chat id and registers the run BEFORE StartTmuxChat,
// so a Stop-hook POST from an agent that finishes while the start is still
// returning is accepted rather than 404'd.
func TestStartChatRun_CompletionDuringStartIsAccepted(t *testing.T) {
	var completeErr error
	var mintedID string
	lc := &fakeChatLifecycle{startFunc: func(ctx context.Context, _ string, _ session.ChatInput, _ string, hookOpts session.HookOpts) (string, error) {
		mintedID = hookOpts.AgentSessionID
		return mintedID, nil
	}}
	srv := newChatRunTestServer(lc, &models.Session{ID: "sess-1", WorktreePath: "/tmp/wt"})
	lc.startFunc = func(ctx context.Context, _ string, _ session.ChatInput, _ string, hookOpts session.HookOpts) (string, error) {
		mintedID = hookOpts.AgentSessionID
		_, completeErr = srv.CompleteAgentRun(ctx, mintedID, hookOpts.Token, "")
		return mintedID, nil
	}

	resp, err := srv.StartChatRun(t.Context(), &bossanovav1.StartChatRunHostRequest{
		SessionId: "sess-1", Prompt: "/boss-repair", Title: "Repair: sess-1",
	})
	if err != nil {
		t.Fatalf("StartChatRun: %v", err)
	}
	if mintedID == "" {
		t.Fatal("StartChatRun must mint the agent_session_id and pass it through HookOpts")
	}
	if resp.GetAgentSessionId() != mintedID {
		t.Fatalf("AgentSessionId = %q, want minted %q", resp.GetAgentSessionId(), mintedID)
	}
	if completeErr != nil {
		t.Fatalf("CompleteAgentRun during StartTmuxChat = %v, want accepted", completeErr)
	}
	srv.runMu.Lock()
	defer srv.runMu.Unlock()
	if _, ok := srv.activeRuns["sess-1"]; ok {
		t.Error("a run that already completed must not be recorded as active")
	}
	if got := srv.runSessionByID[mintedID]; got != "sess-1" {
		t.Errorf("runSessionByID[%s] = %q, want sess-1 (the tombstone survives)", mintedID, got)
	}
}

// A failed start leaves no registered run behind.
func TestStartChatRun_FailedStartLeavesNoRegisteredRun(t *testing.T) {
	var mintedID string
	lc := &fakeChatLifecycle{startFunc: func(_ context.Context, _ string, _ session.ChatInput, _ string, hookOpts session.HookOpts) (string, error) {
		mintedID = hookOpts.AgentSessionID
		return "", errors.New("first input not confirmed (receipt-missing)")
	}}
	srv := newChatRunTestServer(lc, &models.Session{ID: "sess-1", WorktreePath: "/tmp/wt"})

	if _, err := srv.StartChatRun(t.Context(), &bossanovav1.StartChatRunHostRequest{
		SessionId: "sess-1", Prompt: "/boss-repair", Title: "Repair: sess-1",
	}); err == nil {
		t.Fatal("StartChatRun: want error")
	}
	if mintedID == "" {
		t.Fatal("expected a minted id")
	}
	srv.runMu.Lock()
	defer srv.runMu.Unlock()
	if _, ok := srv.runCompletion[mintedID]; ok {
		t.Error("runCompletion entry survived a failed start")
	}
	if _, ok := srv.runHookTokens[mintedID]; ok {
		t.Error("runHookTokens entry survived a failed start")
	}
	if _, ok := srv.runSessionByID[mintedID]; ok {
		t.Error("runSessionByID entry survived a failed start")
	}
	if len(srv.activeRuns) != 0 {
		t.Errorf("activeRuns = %v, want empty", srv.activeRuns)
	}
}

// A resume keys the pre-registration on the requested id; when the lifecycle
// resolves a different durable id the registration moves to it.
func TestStartChatRun_ResumeRekeyMovesRegistration(t *testing.T) {
	lc := &fakeChatLifecycle{startFunc: func(_ context.Context, _ string, _ session.ChatInput, _ string, hookOpts session.HookOpts) (string, error) {
		if hookOpts.AgentSessionID != "" {
			return "", errors.New("a resume must not be handed a minted id")
		}
		return "agent-durable", nil
	}}
	srv := newChatRunTestServer(lc, &models.Session{ID: "sess-1", WorktreePath: "/tmp/wt"})

	if _, err := srv.StartChatRun(t.Context(), &bossanovav1.StartChatRunHostRequest{
		SessionId: "sess-1", Prompt: "/boss-repair", Title: "Repair: sess-1", ResumeAgentSessionId: "provider-id",
	}); err != nil {
		t.Fatalf("StartChatRun: %v", err)
	}
	srv.runMu.Lock()
	defer srv.runMu.Unlock()
	if _, ok := srv.runHookTokens["provider-id"]; ok {
		t.Error("the pre-registration under the requested id must be dropped")
	}
	if _, ok := srv.runCompletion["agent-durable"]; !ok {
		t.Error("the run must be registered under the resolved id")
	}
}

func TestStartChatRun_ResumeAlreadyExistsKeepsLiveRegistration(t *testing.T) {
	testFailedResumeKeepsLiveRegistration(t, "agent-other", grpcstatus.Error(codes.AlreadyExists, "tmux chat already active"), codes.AlreadyExists)
}

func TestStartChatRun_ResumeFailedDeliveryKeepsLiveRegistration(t *testing.T) {
	testFailedResumeKeepsLiveRegistration(t, "", errors.New("first input not confirmed"), codes.Internal)
}

func testFailedResumeKeepsLiveRegistration(t *testing.T, blockingID string, startErr error, wantCode codes.Code) {
	t.Helper()
	lc := &fakeChatLifecycle{startResp: blockingID, startErr: startErr}
	srv := newChatRunTestServer(lc, &models.Session{ID: "sess-1", WorktreePath: "/tmp/wt"})
	ch := srv.registerRunWithCompletionMode("sess-1", "agent-live", "live-token", chatRunCompletionExplicit, "", time.Now())

	_, err := srv.StartChatRun(t.Context(), &bossanovav1.StartChatRunHostRequest{
		SessionId: "sess-1", Prompt: "p", Title: "T", ResumeAgentSessionId: "agent-live",
	})
	if grpcstatus.Code(err) != wantCode {
		t.Fatalf("code = %v, want %v", grpcstatus.Code(err), wantCode)
	}
	srv.runMu.Lock()
	token := srv.runHookTokens["agent-live"]
	run := srv.runCompletion["agent-live"]
	sessionID := srv.runSessionByID["agent-live"]
	srv.runMu.Unlock()
	if token != "live-token" || run.done != ch || sessionID != "sess-1" {
		t.Fatalf("live registration changed: token restored=%v, channel restored=%v, session=%q", token == "live-token", run.done == ch, sessionID)
	}
	if _, err := srv.CompleteAgentRun(t.Context(), "agent-live", "live-token", ""); err != nil {
		t.Fatalf("CompleteAgentRun: %v", err)
	}
	select {
	case <-ch:
	default:
		t.Fatal("live waiter did not receive completion")
	}
}

func TestStartChatRun_ResumeHooklessCompletionDuringStartReachesLiveWaiter(t *testing.T) {
	lc := &fakeChatLifecycle{}
	srv := newChatRunTestServer(lc, &models.Session{ID: "sess-1", WorktreePath: "/tmp/wt"})
	ch := srv.registerRunWithCompletionMode("sess-1", "agent-live", "live-token", chatRunCompletionExplicit, "", time.Now())
	lc.startFunc = func(_ context.Context, _ string, _ session.ChatInput, _ string, _ session.HookOpts) (string, error) {
		srv.SignalRunComplete("sess-1", "agent-live", "pane finished")
		return "agent-other", grpcstatus.Error(codes.AlreadyExists, "tmux chat already active")
	}
	_, err := srv.StartChatRun(t.Context(), &bossanovav1.StartChatRunHostRequest{
		SessionId: "sess-1", Prompt: "p", Title: "T", ResumeAgentSessionId: "agent-live",
	})
	if grpcstatus.Code(err) != codes.AlreadyExists {
		t.Fatalf("code = %v, want AlreadyExists", grpcstatus.Code(err))
	}
	select {
	case res := <-ch:
		if res.exitError != "pane finished" {
			t.Fatalf("exitError = %q, want pane finished", res.exitError)
		}
	case <-time.After(time.Second):
		t.Fatal("hookless completion did not reach live waiter")
	}
	srv.runMu.Lock()
	defer srv.runMu.Unlock()
	if _, ok := srv.runCompletion["agent-live"]; ok {
		t.Error("completed run should retain only a tombstone")
	}
	if srv.runHookTokens["agent-live"] != "live-token" || srv.runSessionByID["agent-live"] != "sess-1" {
		t.Error("live tombstone was not restored")
	}
}

func TestHostServiceStartChatRun_ReplaceRefusedKeepsLiveRegistration(t *testing.T) {
	lc := &fakeChatLifecycle{startResp: "agent-live", startErr: grpcstatus.Error(codes.AlreadyExists, "tmux chat already active")}
	srv := newChatRunTestServer(lc, &models.Session{ID: "sess-1", WorktreePath: "/tmp/wt"})
	ch := srv.registerRunWithCompletionMode("sess-1", "agent-live", "live-token", chatRunCompletionExplicit, "", time.Now())
	observed := time.Now().Add(-6 * time.Minute)
	srv.chatTracker.Update("agent-live", bossanovav1.ChatStatus_CHAT_STATUS_IDLE, time.Now())
	_, err := srv.StartChatRun(t.Context(), &bossanovav1.StartChatRunHostRequest{
		SessionId: "sess-1", Command: "/boss-repair", Title: "Repair: sess-1", ResumeAgentSessionId: "agent-live",
		ReplaceExistingChat: true, ReplaceExistingReason: "replace idle chat",
		ReplaceExistingObservedLastChatActivityAt: timestamppb.New(observed),
	})
	if grpcstatus.Code(err) != codes.FailedPrecondition {
		t.Fatalf("code = %v, want FailedPrecondition", grpcstatus.Code(err))
	}
	srv.runMu.Lock()
	defer srv.runMu.Unlock()
	if srv.runHookTokens["agent-live"] != "live-token" || srv.runCompletion["agent-live"].done != ch || srv.runSessionByID["agent-live"] != "sess-1" {
		t.Error("refused replacement changed live registration")
	}
	if lc.startCalls != 1 {
		t.Errorf("StartTmuxChat calls = %d, want 1", lc.startCalls)
	}
}

func TestHostServiceStartChatRun_ReplaceSameIDSignalsLiveWaiter(t *testing.T) {
	lc := &fakeChatLifecycle{}
	lc.startFunc = func(_ context.Context, _ string, _ session.ChatInput, _ string, _ session.HookOpts) (string, error) {
		if lc.startCalls == 1 {
			return "agent-resume", grpcstatus.Error(codes.AlreadyExists, "tmux chat already active")
		}
		return "agent-resume", nil
	}
	srv := newChatRunTestServer(lc, &models.Session{ID: "sess-1", WorktreePath: "/tmp/wt"})
	ch := srv.registerRunWithCompletionMode("sess-1", "agent-resume", "live-token", chatRunCompletionExplicit, "", time.Now())
	observed := time.Now().Add(-6 * time.Minute)
	srv.chatTracker.Update("agent-resume", bossanovav1.ChatStatus_CHAT_STATUS_IDLE, observed)
	_, err := srv.StartChatRun(t.Context(), &bossanovav1.StartChatRunHostRequest{
		SessionId: "sess-1", Command: "/boss-repair", Title: "Repair: sess-1", ResumeAgentSessionId: "agent-resume",
		ReplaceExistingChat: true, ReplaceExistingReason: "replace idle chat",
		ReplaceExistingObservedLastChatActivityAt: timestamppb.New(observed),
	})
	if err != nil {
		t.Fatalf("StartChatRun: %v", err)
	}
	select {
	case res := <-ch:
		if res.exitError != "chat run replaced by newer repair attempt" {
			t.Fatalf("exitError = %q, want replacement notice", res.exitError)
		}
	default:
		t.Fatal("replaced live waiter was not signaled")
	}
	srv.runMu.Lock()
	defer srv.runMu.Unlock()
	if token := srv.runHookTokens["agent-resume"]; token == "" || token == "live-token" {
		t.Error("replacement must use the new token")
	}
	if done := srv.runCompletion["agent-resume"].done; done == nil || done == ch {
		t.Error("replacement must have its own completion channel")
	}
}

// delayedRunChatStore parks the old waiter after it has captured its run,
// before it can finalize or install a background finalizer.
type delayedRunChatStore struct {
	db.AgentChatStore
	entered chan struct{}
	release chan struct{}
	blocked atomic.Bool
}

func (f *delayedRunChatStore) GetByAgentSessionID(context.Context, string) (*domain.AgentChat, error) {
	if f.blocked.CompareAndSwap(false, true) {
		close(f.entered)
		<-f.release
	}
	return nil, nil
}

type replacementRunStore struct {
	db.AgentRunStore
	mu      sync.Mutex
	stopped bool
}

func (f *replacementRunStore) Create(_ context.Context, run domain.AgentRun) (domain.AgentRun, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.stopped = false
	run.ID = "replacement-run"
	return run, nil
}

func (f *replacementRunStore) MarkStoppedByAgentSessionID(context.Context, string, string, time.Time) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.stopped = true
	return nil
}

type pausedCleanupRecomputer struct {
	entered chan struct{}
	release chan struct{}
}

func (r *pausedCleanupRecomputer) Recompute(context.Context, string) error {
	close(r.entered)
	<-r.release
	return nil
}

func TestWaitChatRun_CancelDuringReplacementCleanupDoesNotLeaveStaleFinalizer(t *testing.T) {
	srv := newRunCompleteServer()
	srv.registerRunWithCompletionMode("sess-1", "agent-resume", "old-token", chatRunCompletionExplicit, "", time.Now())
	srv.runMu.Lock()
	oldRun := srv.runCompletion["agent-resume"]
	srv.runMu.Unlock()
	paused := &pausedCleanupRecomputer{entered: make(chan struct{}), release: make(chan struct{})}
	srv.displayTracker.SetRecomputer(paused)
	finished := make(chan struct{})
	go func() {
		defer close(finished)
		srv.signalAndCleanupReplacedRun("agent-resume")
	}()
	var release sync.Once
	defer release.Do(func() { close(paused.release) })
	select {
	case <-paused.entered:
	case <-time.After(5 * time.Second):
		t.Fatal("replacement did not reach post-registry cleanup")
	}
	// A cancelled waiter resumes here after cleanup removed the old registry
	// entries, while the replacement still waits for display recomputation.
	srv.finalizeChatRunWhenDone("agent-resume", oldRun)
	srv.runMu.Lock()
	stale := srv.chatRunFinalizers["agent-resume"]
	srv.runMu.Unlock()
	release.Do(func() { close(paused.release) })
	select {
	case <-finished:
	case <-time.After(5 * time.Second):
		t.Fatal("replacement cleanup did not finish")
	}
	if stale != nil {
		select {
		case <-stale.done:
		case <-time.After(5 * time.Second):
			t.Fatal("displaced finalizer did not finish")
		}
	}
	srv.displayTracker.SetRecomputer(nil)
	srv.registerRunWithCompletionMode("sess-1", "agent-resume", "new-token", chatRunCompletionExplicit, "", time.Now())
	srv.runMu.Lock()
	leaked := srv.chatRunFinalizers["agent-resume"]
	srv.runMu.Unlock()
	if leaked != nil {
		t.Fatal("successor inherited the displaced waiter's finalizer")
	}
	if stale != nil {
		t.Fatal("cancelled waiter installed a finalizer while replacement cleanup was in flight")
	}
}

func TestHostServiceStartChatRun_ReplacementSurvivesDelayedWaiter(t *testing.T) {
	for _, cancelled := range []bool{false, true} {
		t.Run(fmt.Sprintf("cancelled=%v", cancelled), func(t *testing.T) {
			lc := &fakeChatLifecycle{}
			lc.startFunc = func(context.Context, string, session.ChatInput, string, session.HookOpts) (string, error) {
				if lc.startCalls == 1 {
					return "agent-resume", grpcstatus.Error(codes.AlreadyExists, "tmux chat already active")
				}
				return "agent-resume", nil
			}
			srv := newChatRunTestServer(lc, &models.Session{ID: "sess-1", WorktreePath: t.TempDir()})
			srv.agentLogsDir = t.TempDir()
			chats := &delayedRunChatStore{entered: make(chan struct{}), release: make(chan struct{})}
			srv.agentChats = chats
			runs := &replacementRunStore{}
			srv.agentRuns = runs
			oldDone := srv.registerRunWithCompletionMode("sess-1", "agent-resume", "live-token", chatRunCompletionExplicit, "", time.Now())
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			if cancelled {
				cancel()
			} else {
				oldDone <- completionResult{}
			}
			waiter := make(chan error, 1)
			go func() {
				_, err := srv.WaitChatRun(ctx, &bossanovav1.WaitChatRunHostRequest{AgentSessionId: "agent-resume"})
				waiter <- err
			}()
			select {
			case <-chats.entered:
			case <-time.After(5 * time.Second):
				close(chats.release)
				t.Fatal("old waiter did not reach provider lookup")
			}
			var release sync.Once
			defer release.Do(func() { close(chats.release) })
			observed := time.Now().Add(-6 * time.Minute)
			srv.chatTracker.Update("agent-resume", bossanovav1.ChatStatus_CHAT_STATUS_IDLE, observed)
			_, err := srv.StartChatRun(t.Context(), &bossanovav1.StartChatRunHostRequest{
				SessionId: "sess-1", Command: "/boss-repair", Title: "Repair: sess-1", ResumeAgentSessionId: "agent-resume",
				ReplaceExistingChat: true, ReplaceExistingReason: "replace idle chat",
				ReplaceExistingObservedLastChatActivityAt: timestamppb.New(observed),
			})
			if err != nil {
				t.Fatalf("StartChatRun: %v", err)
			}
			srv.displayTracker.SetRepairing("sess-1", true)
			fake := srv.agentClients.Client("claude").(*fakeAgentClient)
			fake.mu.Lock()
			hooksBefore := len(fake.removeHookReqs)
			fake.mu.Unlock()
			release.Do(func() { close(chats.release) })
			select {
			case err := <-waiter:
				if err != nil {
					t.Fatalf("WaitChatRun: %v", err)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("old waiter did not return")
			}
			srv.runMu.Lock()
			finalizer := srv.chatRunFinalizers["agent-resume"]
			srv.runMu.Unlock()
			if finalizer != nil {
				select {
				case <-finalizer.done:
				case <-time.After(5 * time.Second):
					t.Fatal("old background finalizer did not finish")
				}
			}
			srv.runMu.Lock()
			token := srv.runHookTokens["agent-resume"]
			current := srv.runCompletion["agent-resume"]
			srv.runMu.Unlock()
			if token == "" || token == "live-token" || current.done == nil || current.done == oldDone {
				t.Error("delayed old waiter destroyed successor registration")
			}
			fake.mu.Lock()
			hooksAfter := len(fake.removeHookReqs)
			fake.mu.Unlock()
			if hooksBefore != 1 || hooksAfter != hooksBefore {
				t.Errorf("hook removals before/after old waiter = %d/%d, want 1/1", hooksBefore, hooksAfter)
			}
			runs.mu.Lock()
			stopped := runs.stopped
			runs.mu.Unlock()
			if stopped {
				t.Error("delayed old waiter stopped successor run")
			}
			if entry := srv.displayTracker.Get("sess-1"); entry == nil || !entry.IsRepairing {
				t.Error("delayed old waiter cleared successor repairing flag")
			}
			if err := srv.ValidateRunToken(t.Context(), "agent-resume", token); err != nil {
				t.Errorf("successor token: %v", err)
			}
		})
	}
}

// newFireSessionEventServer builds a HostServiceServer over a real SQLite
// session store holding one ImplementingPlan session, so FireSessionEvent is
// exercised through the actual Get/Update chain.
func newFireSessionEventServer(t *testing.T, isQuickChat bool) (*HostServiceServer, db.SessionStore, string) {
	t.Helper()
	ctx := t.Context()
	sqlDB := openTestDB(t)
	sessions := db.NewSessionStore(sqlDB)
	repos := db.NewRepoStore(sqlDB)
	repo, err := repos.Create(ctx, db.CreateRepoParams{
		DisplayName:       "test-repo",
		LocalPath:         "/tmp/repo",
		OriginURL:         "https://github.com/test/fire-session-event.git",
		DefaultBaseBranch: "main",
		WorktreeBaseDir:   "/tmp/worktrees",
	})
	if err != nil {
		t.Fatalf("create repo: %v", err)
	}
	params := db.CreateSessionParams{
		RepoID:     repo.ID,
		Title:      "fire session event",
		BaseBranch: "main",
	}
	if !isQuickChat {
		params.WorktreePath = "/tmp/worktrees/fire-session-event"
		params.BranchName = "fire-session-event"
	}
	sess, err := sessions.Create(ctx, params)
	if err != nil {
		t.Fatalf("create session: %v", err)
	}
	state := int(machine.ImplementingPlan)
	if _, err := sessions.Update(ctx, sess.ID, db.UpdateSessionParams{
		State:       &state,
		IsQuickChat: &isQuickChat,
	}); err != nil {
		t.Fatalf("seed session state: %v", err)
	}
	srv := newTestHostServiceServer(&mockVCSProvider{})
	srv.sessionStore = sessions
	return srv, sessions, sess.ID
}

// TestFireSessionEvent_QuickChatPlanCompleteRejected pins BOS-1514: a quick
// chat in ImplementingPlan must not be advanced into the PR pipeline. The host
// answers FailedPrecondition and persists no state change.
func TestFireSessionEvent_QuickChatPlanCompleteRejected(t *testing.T) {
	srv, sessions, id := newFireSessionEventServer(t, true)

	_, err := srv.FireSessionEvent(t.Context(), &bossanovav1.FireSessionEventRequest{
		SessionId: id,
		Event:     bossanovav1.SessionEvent_SESSION_EVENT_PLAN_COMPLETE,
	})
	if got := grpcstatus.Code(err); got != codes.FailedPrecondition {
		t.Fatalf("FireSessionEvent code = %v (err %v), want FailedPrecondition", got, err)
	}

	stored, err := sessions.Get(t.Context(), id)
	if err != nil {
		t.Fatalf("get session: %v", err)
	}
	if stored.State != machine.ImplementingPlan {
		t.Fatalf("stored state = %v, want ImplementingPlan", stored.State)
	}
}

// TestFireSessionEvent_NonQuickChatPlanCompleteAdvances is the control: a
// non-quick session with no PR still advances to PushingBranch.
func TestFireSessionEvent_NonQuickChatPlanCompleteAdvances(t *testing.T) {
	srv, sessions, id := newFireSessionEventServer(t, false)

	resp, err := srv.FireSessionEvent(t.Context(), &bossanovav1.FireSessionEventRequest{
		SessionId: id,
		Event:     bossanovav1.SessionEvent_SESSION_EVENT_PLAN_COMPLETE,
	})
	if err != nil {
		t.Fatalf("FireSessionEvent: %v", err)
	}
	if resp.GetNewState() != machine.PushingBranch.String() {
		t.Fatalf("new state = %q, want %q", resp.GetNewState(), machine.PushingBranch.String())
	}
	stored, err := sessions.Get(t.Context(), id)
	if err != nil {
		t.Fatalf("get session: %v", err)
	}
	if stored.State != machine.PushingBranch {
		t.Fatalf("stored state = %v, want PushingBranch", stored.State)
	}
}

// TestFireSessionEvent_UnblockRefusesATakenTarget pins the plugin-fired half
// of note 1 of the #3192 verifier: Unblock brings a Blocked session back to
// life, so it is refused, naming the holder, while another live session holds
// the session's branch, and goes through once that session is archived.
func TestFireSessionEvent_UnblockRefusesATakenTarget(t *testing.T) {
	srv, sessions, id := newFireSessionEventServer(t, false)
	ctx := t.Context()
	blocked := int(machine.Blocked)
	if _, err := sessions.Update(ctx, id, db.UpdateSessionParams{State: &blocked}); err != nil {
		t.Fatalf("block session: %v", err)
	}
	self, err := sessions.Get(ctx, id)
	if err != nil {
		t.Fatalf("get session: %v", err)
	}
	rival, err := sessions.Create(ctx, db.CreateSessionParams{RepoID: self.RepoID, Title: "Rival", BaseBranch: "main", WorktreePath: "/tmp/worktrees/rival", BranchName: self.BranchName})
	if err != nil {
		t.Fatalf("create rival: %v", err)
	}
	awaiting := int(machine.AwaitingChecks)
	if _, err := sessions.Update(ctx, rival.ID, db.UpdateSessionParams{State: &awaiting}); err != nil {
		t.Fatalf("seed rival state: %v", err)
	}
	unblock := &bossanovav1.FireSessionEventRequest{SessionId: id, Event: bossanovav1.SessionEvent_SESSION_EVENT_UNBLOCK}

	_, err = srv.FireSessionEvent(ctx, unblock)
	if got := grpcstatus.Code(err); got != codes.FailedPrecondition {
		t.Fatalf("FireSessionEvent code = %v (err %v), want FailedPrecondition", got, err)
	}
	if !strings.Contains(err.Error(), rival.ID) {
		t.Fatalf("refusal %v does not name the holder %s", err, rival.ID)
	}
	if stored, err := sessions.Get(ctx, id); err != nil || stored.State != machine.Blocked {
		t.Fatalf("stored = %v (err %v), want Blocked kept", stored, err)
	}

	if err := sessions.MarkArchived(ctx, rival.ID); err != nil {
		t.Fatalf("archive rival: %v", err)
	}
	resp, err := srv.FireSessionEvent(ctx, unblock)
	if err != nil {
		t.Fatalf("FireSessionEvent after the holder was archived: %v", err)
	}
	if resp.GetNewState() != machine.ImplementingPlan.String() {
		t.Fatalf("new state = %q, want %q", resp.GetNewState(), machine.ImplementingPlan.String())
	}
}

func (*fakeSessionStore) SetDismissedAlert(context.Context, string, string, time.Time) error {
	return nil
}

func (m *mockVCSProvider) FindPRCommentsWithMarker(context.Context, string, int, string) ([]vcs.PRComment, error) {
	return nil, nil
}

type branchHeadVCSProvider struct {
	mockVCSProvider
	sha    string
	err    error
	repo   string
	branch string
	cached bool
}

func (p *branchHeadVCSProvider) GetBranchHeadSHA(ctx context.Context, repoPath, branch string) (string, error) {
	p.repo, p.branch, p.cached = repoPath, branch, vcs.CachedReadsAllowed(ctx)
	return p.sha, p.err
}

func TestGetBranchHeadReadsTheLiveBranchTip(t *testing.T) {
	provider := &branchHeadVCSProvider{sha: "base-2"}
	srv := newTestHostServiceServer(provider)

	resp, err := srv.GetBranchHead(t.Context(), &bossanovav1.GetBranchHeadRequest{
		RepoOriginUrl: "https://github.com/owner/repo",
		Branch:        "main",
	})
	if err != nil {
		t.Fatalf("GetBranchHead: %v", err)
	}
	if resp.GetSha() != "base-2" {
		t.Fatalf("sha = %q, want base-2", resp.GetSha())
	}
	if provider.repo != "https://github.com/owner/repo" || provider.branch != "main" {
		t.Fatalf("provider read %q %q, want the requested repo and branch", provider.repo, provider.branch)
	}
	if !provider.cached {
		t.Fatal("branch head read without vcs.WithCachedReads; every sweep would pay a GitHub call per session")
	}
}

func TestGetBranchHeadProviderFailureIsUnavailable(t *testing.T) {
	srv := newTestHostServiceServer(&branchHeadVCSProvider{err: errors.New("gh: HTTP 502")})

	_, err := srv.GetBranchHead(t.Context(), &bossanovav1.GetBranchHeadRequest{
		RepoOriginUrl: "https://github.com/owner/repo",
		Branch:        "main",
	})
	if grpcstatus.Code(err) != codes.Unavailable {
		t.Fatalf("code = %v (%v), want Unavailable", grpcstatus.Code(err), err)
	}
}

func TestGetBranchHeadUnimplementedWithoutReader(t *testing.T) {
	srv := newTestHostServiceServer(&mockVCSProvider{})

	_, err := srv.GetBranchHead(t.Context(), &bossanovav1.GetBranchHeadRequest{
		RepoOriginUrl: "https://github.com/owner/repo",
		Branch:        "main",
	})
	if grpcstatus.Code(err) != codes.Unimplemented {
		t.Fatalf("code = %v, want Unimplemented", grpcstatus.Code(err))
	}
}

func TestRecordRepairOutcomePersistsConflictBaseSHA(t *testing.T) {
	repoID := "repo-1"
	store := &fakeSessionStore{sessions: map[string]*models.Session{
		"sess-1": {ID: "sess-1", RepoID: repoID},
	}}
	sessionStore := &fakeSessionStoreWithListActive{
		fakeSessionStore: *store,
		sessionsByRepo: map[string][]*models.Session{
			repoID: {store.sessions["sess-1"]},
		},
	}

	srv := newTestHostServiceServer(&mockVCSProvider{})
	srv.repoStore = &fakeRepoStore{
		repos: []*models.Repo{{ID: repoID, DisplayName: "Test Repo"}},
	}
	srv.sessionStore = sessionStore
	srv.displayTracker = status.NewDisplayTracker()
	srv.agentChats = &fakeAgentChatStore{}

	_, err := srv.RecordRepairOutcome(t.Context(), &bossanovav1.RecordRepairOutcomeRequest{
		SessionId:     "sess-1",
		StartedAtUnix: 1779238800,
		ExitError:     "exit status 1",
		HeadSha:       "abc123",
		DisplayStatus: bossanovav1.DisplayStatus_DISPLAY_STATUS_CONFLICT,
		BaseSha:       "base-1",
	})
	if err != nil {
		t.Fatalf("RecordRepairOutcome: %v", err)
	}
	if sessionStore.updateRepairDiagnostics == nil || sessionStore.updateRepairDiagnostics.BaseSHA != "base-1" {
		t.Fatalf("UpdateRepairDiagnostics params = %+v, want BaseSHA base-1", sessionStore.updateRepairDiagnostics)
	}

	listResp, err := srv.ListSessions(t.Context(), &bossanovav1.HostServiceListSessionsRequest{})
	if err != nil {
		t.Fatalf("ListSessions: %v", err)
	}
	if got := listResp.GetSessions()[0].GetLastRepairBaseSha(); got != "base-1" {
		t.Fatalf("LastRepairBaseSha=%q, want base-1", got)
	}
}

func TestListSessions_CarriesAutomationEnabled(t *testing.T) {
	srv := newTestHostServiceServer(&mockVCSProvider{})
	srv.repoStore = &fakeRepoStore{repos: []*models.Repo{{ID: "repo"}}}
	srv.sessionStore = &fakeSessionStoreWithListActive{sessionsByRepo: map[string][]*models.Session{
		"repo": {{ID: "unpaused", IsAutomationEnabled: true}, {ID: "paused", IsAutomationEnabled: false}},
	}}
	srv.displayTracker = status.NewDisplayTracker()
	srv.agentChats = &fakeAgentChatStore{}
	resp, err := srv.ListSessions(t.Context(), &bossanovav1.HostServiceListSessionsRequest{})
	if err != nil {
		t.Fatal(err)
	}
	if len(resp.Sessions) != 2 {
		t.Fatalf("sessions = %v", resp.Sessions)
	}
	for _, sess := range resp.Sessions {
		if got, want := sess.GetIsAutomationEnabled(), sess.GetId() == "unpaused"; got != want {
			t.Errorf("session %s automation = %v, want %v", sess.GetId(), got, want)
		}
	}
}
