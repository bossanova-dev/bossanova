package status

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/recurser/bossalib/contract/plugin/claudetranscript"
	"github.com/recurser/bossd/internal/domain"

	"github.com/recurser/bossalib/contract/plugin/statusdetect"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/models"
	"github.com/recurser/bossd/internal/adapter/tmux"
	"github.com/recurser/bossd/internal/agent"
	"github.com/recurser/bossd/internal/db"
	"github.com/recurser/bossd/internal/domain/questionsignal"
	"github.com/rs/zerolog"
	"google.golang.org/grpc/codes"
	grpcstatus "google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/timestamppb"
)

// claudeTranscriptPathForTest mirrors the path resolution that the real
// claude plugin performs. Duplicated here (rather than imported) because
// the daemon-side transcript helper has been deleted in D.7 and importing
// the plugin from a daemon test would create a layering violation.
func claudeTranscriptPathForTest(worktreePath, agentSessionID string) (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	key := strings.NewReplacer("/", "-", ".", "-").Replace(worktreePath)
	return filepath.Join(home, ".claude", "projects", key, agentSessionID+".jsonl"), nil
}

// pathToProjectKey mirrors Claude Code's project-directory encoding: both "/"
// and "." become "-". Inlined here (rather than imported from the deleted
// daemon transcript helper) so the bootstrap+suppression test fixtures can
// continue to write JSONL files at the canonical path.
func pathToProjectKey(path string) string {
	return strings.NewReplacer("/", "-", ".", "-").Replace(path)
}

// claudeLastTurnIsUserForTest re-implements the JSONL tail-reading the real
// claude plugin uses, scoped to test fixtures. Same semantics as the
// migrated lastTurnIsUser: returns true iff the most recent meaningful
// transcript entry is a user text turn.
func claudeLastTurnIsUserForTest(path string) bool {
	const tail = 32 * 1024
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer func() { _ = f.Close() }()
	info, err := f.Stat()
	if err != nil || info.Size() == 0 {
		return false
	}
	var offset int64
	if info.Size() > tail {
		offset = info.Size() - tail
	}
	if _, err := f.Seek(offset, io.SeekStart); err != nil {
		return false
	}
	data, err := io.ReadAll(f)
	if err != nil {
		return false
	}
	if offset > 0 {
		nl := bytes.IndexByte(data, '\n')
		if nl < 0 {
			return false
		}
		data = data[nl+1:]
	}
	lines := bytes.Split(data, []byte{'\n'})
	for i := len(lines) - 1; i >= 0; i-- {
		line := bytes.TrimSpace(lines[i])
		if len(line) == 0 {
			continue
		}
		var entry struct {
			Type    string `json:"type"`
			Message struct {
				Role    string          `json:"role"`
				Content json.RawMessage `json:"content"`
			} `json:"message"`
		}
		if err := json.Unmarshal(line, &entry); err != nil {
			continue
		}
		switch entry.Type {
		case "assistant":
			return false
		case "user":
			if entry.Message.Role != "user" {
				continue
			}
			c := bytes.TrimSpace(entry.Message.Content)
			if len(c) == 0 {
				continue
			}
			switch c[0] {
			case '"':
				var s string
				if err := json.Unmarshal(c, &s); err == nil && strings.TrimSpace(s) != "" {
					return true
				}
			case '[':
				var blocks []struct {
					Type string `json:"type"`
				}
				if err := json.Unmarshal(c, &blocks); err == nil {
					for _, b := range blocks {
						if b.Type == "text" {
							return true
						}
					}
				}
			}
		}
	}
	return false
}

// claudeFakeClient is a per-test stand-in for the real claude AgentRunnerClient.
// It mirrors what bossd-plugin-claude does in production: HasQuestionPrompt
// runs the shared statusdetect regex; LastTurnIsUser walks the JSONL transcript
// at ~/.claude/projects/<project_key>/<agentSessionID>.jsonl. By keeping this
// behaviour in a tiny test fake we avoid coupling tmux_poller_test to the
// claude plugin module while still preserving the existing pane/transcript
// fixtures these tests use.
type claudeFakeClient struct {
	hasPromptCalls atomic.Int64
	workingCalls   atomic.Int64
	lastTurnCalls  atomic.Int64
	title          string
	titleExplicit  bool
	titleCalls     atomic.Int64
	lastTitleReq   *pb.GetChatTitleRequest
	// limited, when true, makes DetectUsageLimit report a usage-cap banner.
	// limitResetAt (when non-zero) is surfaced as the reset_at timestamp.
	limited      bool
	limitResetAt time.Time
	limitCalls   atomic.Int64
}

func (c *claudeFakeClient) GetInfo(context.Context) (*pb.PluginInfo, error) {
	return &pb.PluginInfo{Name: "claude"}, nil
}
func (c *claudeFakeClient) StartAgentRun(context.Context, *pb.StartAgentRunRequest) (*pb.StartAgentRunResponse, error) {
	return &pb.StartAgentRunResponse{}, nil
}
func (c *claudeFakeClient) StopRun(context.Context, *pb.StopAgentRunRequest) (*pb.StopAgentRunResponse, error) {
	return &pb.StopAgentRunResponse{}, nil
}
func (c *claudeFakeClient) IsRunning(context.Context, *pb.IsAgentRunningRequest) (*pb.IsAgentRunningResponse, error) {
	return &pb.IsAgentRunningResponse{}, nil
}
func (c *claudeFakeClient) ExitStatus(context.Context, *pb.AgentExitStatusRequest) (*pb.AgentExitStatusResponse, error) {
	return &pb.AgentExitStatusResponse{}, nil
}
func (c *claudeFakeClient) ConfigureFinalizeHook(context.Context, *pb.ConfigureFinalizeHookRequest) (*pb.ConfigureFinalizeHookResponse, error) {
	return &pb.ConfigureFinalizeHookResponse{}, nil
}
func (c *claudeFakeClient) RemoveAgentRunHook(context.Context, *pb.RemoveAgentRunHookRequest) (*pb.RemoveAgentRunHookResponse, error) {
	return &pb.RemoveAgentRunHookResponse{IsSupported: true}, nil
}
func (c *claudeFakeClient) BuildInteractiveCommand(context.Context, *pb.BuildInteractiveCommandRequest) (*pb.BuildInteractiveCommandResponse, error) {
	return &pb.BuildInteractiveCommandResponse{}, nil
}
func (c *claudeFakeClient) ResolveInteractiveSessionID(context.Context, *pb.ResolveInteractiveSessionIDRequest) (*pb.ResolveInteractiveSessionIDResponse, error) {
	return &pb.ResolveInteractiveSessionIDResponse{}, nil
}
func (c *claudeFakeClient) ListIgnoredDirtyFiles(context.Context, *pb.ListIgnoredDirtyFilesRequest) (*pb.ListIgnoredDirtyFilesResponse, error) {
	return &pb.ListIgnoredDirtyFilesResponse{}, nil
}
func (c *claudeFakeClient) SuggestPRTitle(context.Context, *pb.SuggestPRTitleRequest) (*pb.SuggestPRTitleResponse, error) {
	return &pb.SuggestPRTitleResponse{}, nil
}

func (c *claudeFakeClient) GetChatTitle(_ context.Context, req *pb.GetChatTitleRequest) (*pb.GetChatTitleResponse, error) {
	c.titleCalls.Add(1)
	c.lastTitleReq = &pb.GetChatTitleRequest{
		WorkDir:   req.GetWorkDir(),
		SessionId: req.GetSessionId(),
	}
	return &pb.GetChatTitleResponse{Supported: true, Title: c.title, Explicit: c.titleExplicit}, nil
}
func (c *claudeFakeClient) HasQuestionPrompt(_ context.Context, req *pb.HasQuestionPromptRequest) (*pb.HasQuestionPromptResponse, error) {
	c.hasPromptCalls.Add(1)
	return &pb.HasQuestionPromptResponse{HasPrompt: statusdetect.HasQuestionPrompt(req.GetPaneContent())}, nil
}
func (c *claudeFakeClient) DetectUsageLimit(context.Context, *pb.DetectUsageLimitRequest) (*pb.DetectUsageLimitResponse, error) {
	c.limitCalls.Add(1)
	resp := &pb.DetectUsageLimitResponse{Limited: c.limited}
	if c.limited && !c.limitResetAt.IsZero() {
		resp.ResetAt = timestamppb.New(c.limitResetAt)
	}
	return resp, nil
}
func (c *claudeFakeClient) ProbeRateLimit(context.Context, *pb.ProbeRateLimitRequest) (*pb.ProbeRateLimitResponse, error) {
	return &pb.ProbeRateLimitResponse{}, nil
}
func (c *claudeFakeClient) HasWorkingIndicator(_ context.Context, req *pb.HasWorkingIndicatorRequest) (*pb.HasWorkingIndicatorResponse, error) {
	c.workingCalls.Add(1)
	return &pb.HasWorkingIndicatorResponse{IsWorking: statusdetect.HasWorkingIndicator(req.GetPaneContent())}, nil
}
func (c *claudeFakeClient) LastTurnIsUser(_ context.Context, req *pb.LastTurnIsUserRequest) (*pb.LastTurnIsUserResponse, error) {
	c.lastTurnCalls.Add(1)
	path, err := claudeTranscriptPathForTest(req.GetWorkDir(), req.GetAgentSessionId())
	if err != nil {
		return &pb.LastTurnIsUserResponse{}, nil
	}
	return &pb.LastTurnIsUserResponse{IsUser: claudeLastTurnIsUserForTest(path)}, nil
}
func (c *claudeFakeClient) TranscriptExists(_ context.Context, req *pb.TranscriptExistsRequest) (*pb.TranscriptExistsResponse, error) {
	path, err := claudeTranscriptPathForTest(req.GetWorkDir(), req.GetAgentSessionId())
	if err != nil {
		return &pb.TranscriptExistsResponse{}, nil
	}
	info, err := os.Stat(path)
	if err != nil {
		return &pb.TranscriptExistsResponse{}, nil
	}
	return &pb.TranscriptExistsResponse{Exists: !info.IsDir() && info.Size() > 0}, nil
}
func (c *claudeFakeClient) ReadTranscript(_ context.Context, _ *pb.ReadTranscriptRequest) (*pb.ReadTranscriptResponse, error) {
	return &pb.ReadTranscriptResponse{}, nil
}
func (c *claudeFakeClient) RotationCapability(_ context.Context, _ *pb.RotationCapabilityRequest) (*pb.RotationCapabilityResponse, error) {
	return &pb.RotationCapabilityResponse{}, nil
}
func (c *claudeFakeClient) MaterializeAgentAccount(_ context.Context, _ *pb.MaterializeAgentAccountRequest) (*pb.MaterializeAgentAccountResponse, error) {
	return &pb.MaterializeAgentAccountResponse{}, nil
}

// claudeAgentClients is shorthand for the per-name registry expected by
// NewTmuxStatusPoller. Tests pass this for the common single-agent case.
func claudeAgentClients() *agent.Clients {
	return agent.NewClients(map[string]agent.RunnerClient{"claude": &claudeFakeClient{}})
}

type codexRecordingClient struct {
	claudeFakeClient
	lastTurnReq *pb.LastTurnIsUserRequest
}

func (c *codexRecordingClient) GetInfo(context.Context) (*pb.PluginInfo, error) {
	return &pb.PluginInfo{Name: "codex"}, nil
}

func (c *codexRecordingClient) HasQuestionPrompt(context.Context, *pb.HasQuestionPromptRequest) (*pb.HasQuestionPromptResponse, error) {
	return &pb.HasQuestionPromptResponse{HasPrompt: true}, nil
}

func (c *codexRecordingClient) DetectUsageLimit(context.Context, *pb.DetectUsageLimitRequest) (*pb.DetectUsageLimitResponse, error) {
	return &pb.DetectUsageLimitResponse{}, nil
}

func (c *codexRecordingClient) ProbeRateLimit(context.Context, *pb.ProbeRateLimitRequest) (*pb.ProbeRateLimitResponse, error) {
	return &pb.ProbeRateLimitResponse{}, nil
}

func (c *codexRecordingClient) LastTurnIsUser(_ context.Context, req *pb.LastTurnIsUserRequest) (*pb.LastTurnIsUserResponse, error) {
	c.lastTurnReq = &pb.LastTurnIsUserRequest{
		WorkDir:        req.GetWorkDir(),
		AgentSessionId: req.GetAgentSessionId(),
	}
	return &pb.LastTurnIsUserResponse{}, nil
}

// --- mock AgentChatStore ---

type mockChatStore struct {
	mu    sync.Mutex
	chats map[string]*domain.AgentChat
}

func (m *mockChatStore) Create(_ context.Context, _ db.CreateAgentChatParams) (*domain.AgentChat, error) {
	return nil, nil
}
func (m *mockChatStore) GetByAgentSessionID(_ context.Context, agentSessionID string) (*domain.AgentChat, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	c, ok := m.chats[agentSessionID]
	if !ok {
		return nil, fmt.Errorf("not found")
	}
	return c, nil
}
func (m *mockChatStore) ListBySession(_ context.Context, _ string) ([]*domain.AgentChat, error) {
	return nil, nil
}
func (m *mockChatStore) ListBySessions(_ context.Context, _ []string) (map[string][]*domain.AgentChat, error) {
	return nil, nil
}
func (m *mockChatStore) UpdateTitle(_ context.Context, _, _ string) error { return nil }
func (m *mockChatStore) UpdateTitleByAgentSessionID(_ context.Context, agentSessionID, title string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	c, ok := m.chats[agentSessionID]
	if !ok {
		return fmt.Errorf("not found")
	}
	c.Title = title
	return nil
}
func (m *mockChatStore) UpdateTmuxSessionName(_ context.Context, agentSessionID string, name *string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	c, ok := m.chats[agentSessionID]
	if !ok {
		return fmt.Errorf("not found")
	}
	c.TmuxSessionName = name
	return nil
}
func (m *mockChatStore) SetTmuxSessionNameClearedIf(_ context.Context, agentSessionID, tmuxSessionName string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	c, ok := m.chats[agentSessionID]
	if !ok || c.TmuxSessionName == nil || *c.TmuxSessionName != tmuxSessionName {
		return domain.ErrNotFound
	}
	c.TmuxSessionName = nil
	return nil
}
func (m *mockChatStore) UpdateProviderSessionID(_ context.Context, _ string, _ *string) error {
	return nil
}
func (m *mockChatStore) UpdateAgentAccountIDByAgentSessionID(_ context.Context, _ string, _ *string) error {
	return nil
}
func (m *mockChatStore) MarkStartFailed(_ context.Context, _, _ string) error { return nil }
func (m *mockChatStore) MarkReclaimed(_ context.Context, _, _ string) error   { return nil }
func (m *mockChatStore) UpdateResumedChat(_ context.Context, _ string, _ db.UpdateResumedChatParams) error {
	return nil
}

func (m *mockChatStore) DeleteByAgentSessionID(_ context.Context, _ string) error { return nil }
func (m *mockChatStore) ListWithTmuxSession(_ context.Context) ([]*domain.AgentChat, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var result []*domain.AgentChat
	for _, c := range m.chats {
		if c.TmuxSessionName != nil && *c.TmuxSessionName != "" {
			result = append(result, c)
		}
	}
	return result, nil
}

func (m *mockChatStore) ListRoutableChats(_ context.Context) ([]*domain.AgentChat, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var result []*domain.AgentChat
	for _, c := range m.chats {
		hasTmux := c.TmuxSessionName != nil && *c.TmuxSessionName != ""
		failed := c.StartError != nil && *c.StartError != ""
		if hasTmux || !failed {
			result = append(result, c)
		}
	}
	return result, nil
}

// --- mock SessionStore (only Get is exercised by the poller) ---

type mockSessionStore struct {
	sessions map[string]*models.Session
}

func (m *mockSessionStore) Create(_ context.Context, _ db.CreateSessionParams) (*models.Session, error) {
	return nil, nil
}
func (m *mockSessionStore) Get(_ context.Context, id string) (*models.Session, error) {
	s, ok := m.sessions[id]
	if !ok {
		return nil, fmt.Errorf("session not found: %s", id)
	}
	return s, nil
}
func (m *mockSessionStore) List(_ context.Context, _ string) ([]*models.Session, error) {
	return nil, nil
}
func (m *mockSessionStore) ListActive(_ context.Context, _ string) ([]*models.Session, error) {
	return nil, nil
}
func (m *mockSessionStore) ListActiveWithRepo(_ context.Context, _ string) ([]*db.SessionWithRepo, error) {
	return nil, nil
}
func (m *mockSessionStore) ListWithRepo(_ context.Context, _ string) ([]*db.SessionWithRepo, error) {
	return nil, nil
}
func (m *mockSessionStore) ListByRepoAndPR(_ context.Context, _ string, _ int) ([]*db.SessionWithRepo, error) {
	return nil, nil
}
func (m *mockSessionStore) ListArchived(_ context.Context, _ string) ([]*models.Session, error) {
	return nil, nil
}

// ListTmuxNames is backed by this mock's own session map rather than
// stubbed to nil: the reaper's whitelist is assembled from it, and a nil stub
// would let every whitelist test pass while proving nothing.
func (m *mockSessionStore) ListTmuxNames(_ context.Context) ([]string, error) {
	var names []string
	for _, id := range slices.Sorted(maps.Keys(m.sessions)) {
		s := m.sessions[id]
		if s != nil && s.TmuxSessionName != nil && *s.TmuxSessionName != "" {
			names = append(names, *s.TmuxSessionName)
		}
	}
	return names, nil
}

// SetListRanks satisfies db.SessionStore (BOS-1230). No test in this file
// exercises the manual list rank, so the stub is inert.
func (m *mockSessionStore) SetListRanks(_ context.Context, _ map[string]*int64) (int, error) {
	return 0, nil
}
func (m *mockSessionStore) Update(_ context.Context, _ string, _ db.UpdateSessionParams) (*models.Session, error) {
	return nil, nil
}
func (m *mockSessionStore) MarkArchived(_ context.Context, _ string) error { return nil }
func (m *mockSessionStore) SetResurrectedState(_ context.Context, _ string, _ int) (bool, error) {
	return false, nil
}
func (m *mockSessionStore) SetFailedResurrectRolledBack(_ context.Context, _ string, _ time.Time, _, _ int) (bool, error) {
	return false, nil
}
func (m *mockSessionStore) Delete(_ context.Context, _ string) error { return nil }
func (m *mockSessionStore) MarkOrphansArchived(_ context.Context) (int64, error) {
	return 0, nil
}
func (m *mockSessionStore) ListByState(_ context.Context, _ int) ([]*models.Session, error) {
	return nil, nil
}
func (m *mockSessionStore) ListByStates(_ context.Context, _ []int) ([]*models.Session, error) {
	return nil, nil
}
func (m *mockSessionStore) UpdateStateConditionalFrom(_ context.Context, _ string, _ int, _ []int) (bool, error) {
	return false, nil
}
func (m *mockSessionStore) UpdateStateConditional(_ context.Context, _ string, _, _ int) (bool, error) {
	return false, nil
}
func (m *mockSessionStore) SetTrackerIfUnlinked(context.Context, string, string, string, string) (bool, error) {
	return false, nil
}
func (m *mockSessionStore) UpdateRepairDiagnostics(_ context.Context, _ db.UpdateRepairDiagnosticsParams) error {
	return nil
}

func (m *mockSessionStore) UpdateRepairBlocked(_ context.Context, _ string, _ time.Time, _ string) error {
	return nil
}

func (m *mockSessionStore) SetRepairAlertCleared(_ context.Context, _ string) error {
	return nil
}

// --- mock tmux command factory (list-panes arm: tmux_poller_panes_test.go) ---

type mockTmuxFactory struct {
	mu       sync.Mutex
	sessions map[string]bool   // session name -> alive
	captures map[string]string // session name -> pane content
	dead     map[string]bool   // session name -> pane_dead (remain-on-exit zombie)
	killed   map[string]bool   // session name -> kill-session was requested

	// created carries each live session's tmux `session_created` instant for
	// the list-sessions arm. A session in `sessions` with no entry here is
	// reported as created at the Unix epoch, i.e. arbitrarily old.
	created map[string]time.Time
	// env is the session-environment `show-environment` reads back:
	// session name -> key -> value. A missing key answers like real tmux does
	// for an unset variable (non-zero exit AND "unknown variable" on stderr),
	// which is how an unstamped pane is expressed.
	env map[string]map[string]string
	// envUnreadable makes `show-environment` FAIL for a session rather than
	// answer: non-zero exit with a stderr that is not "unknown variable", the
	// shape of a transient tmux failure. It is the only way to express the
	// third ShowEnv outcome (BOS-1281), which an absent `env` entry cannot —
	// that is a settled "unset", and conflating the two is the defect.
	envUnreadable map[string]bool
	// attached is the tmux `session_attached` count reported by list-sessions.
	// A missing entry reports 0, matching an unattached pane.
	attached map[string]int
	// listSessionsStderr, when non-empty, makes list-sessions fail with that
	// stderr and a non-zero exit. Set it to "no server running on ..." for the
	// idle-host case and to anything else for the unreadable-tmux case.
	listSessionsStderr string
}

func (f *mockTmuxFactory) factory(ctx context.Context, name string, args ...string) *exec.Cmd {
	f.mu.Lock()
	defer f.mu.Unlock()
	if cmd := f.listPanesCmd(ctx, args); cmd != nil {
		return cmd
	}

	if len(args) > 0 {
		switch args[0] {
		case "has-session":
			// args = ["has-session", "-t", sessName]
			if len(args) >= 3 {
				sessName := args[2]
				if f.sessions[sessName] {
					return exec.CommandContext(ctx, "true")
				}
				return exec.CommandContext(ctx, "false")
			}
		case "display-message":
			// args = ["display-message", "-p", "-t", sessName, "#{pane_dead}"]
			var sessName string
			for i, a := range args {
				if a == "-t" && i+1 < len(args) {
					sessName = args[i+1]
					break
				}
			}
			if f.dead[sessName] {
				return exec.CommandContext(ctx, "printf", "%s", "1\n")
			}
			return exec.CommandContext(ctx, "printf", "%s", "0\n")
		case "kill-session":
			// args = ["kill-session", "-t", sessName]
			if len(args) >= 3 {
				sessName := args[2]
				if f.killed == nil {
					f.killed = map[string]bool{}
				}
				f.killed[sessName] = true
				// The pane is gone: a later liveness probe reports it absent.
				delete(f.sessions, sessName)
			}
			return exec.CommandContext(ctx, "true")
		case "capture-pane":
			// Find session name after "-t" flag (supports additional flags like -S -1000).
			var sessName string
			for i, a := range args {
				if a == "-t" && i+1 < len(args) {
					sessName = args[i+1]
					break
				}
			}
			if sessName != "" {
				if content, ok := f.captures[sessName]; ok {
					// Write content to a temp file and cat it, so we get exact content.
					tmpFile, err := os.CreateTemp("", "tmux-capture-*")
					if err != nil {
						return exec.CommandContext(ctx, "false")
					}
					_, _ = tmpFile.WriteString(content)
					_ = tmpFile.Close()
					// Use a shell command that cats the file and cleans up.
					return exec.CommandContext(ctx, "sh", "-c", fmt.Sprintf("cat %q && rm -f %q", tmpFile.Name(), tmpFile.Name()))
				}
			}
			return exec.CommandContext(ctx, "false")
		case "list-sessions":
			// Emit the production format ("#{session_name}\t#{session_created}\t
			// #{session_attached}", created as Unix seconds); the `true`
			// fall-through would parse as "no live sessions" and prove nothing.
			if f.listSessionsStderr != "" {
				return exec.CommandContext(ctx, "sh", "-c",
					`printf '%s\n' "$1" >&2; exit 1`, "sh", f.listSessionsStderr)
			}
			var b strings.Builder
			for _, sessName := range slices.Sorted(maps.Keys(f.sessions)) {
				if !f.sessions[sessName] {
					continue
				}
				fmt.Fprintf(&b, "%s\t%d\t%d\n", sessName, f.created[sessName].Unix(), f.attached[sessName])
			}
			cmd := exec.CommandContext(ctx, "cat")
			cmd.Stdin = strings.NewReader(b.String())
			return cmd
		case "show-environment":
			// args = ["show-environment", "-t", sessName, key]. Real tmux
			// prints "KEY=value" for a set variable and exits non-zero with
			// "unknown variable: KEY" otherwise; an unset key is how this fake
			// expresses an unstamped pane. The stderr matters, not just the exit
			// status: ShowEnv classifies unset vs failed on it (BOS-1281), so a
			// bare `false` here would model an unreadable pane, not an unstamped
			// one — which is what envUnreadable is for.
			if len(args) >= 4 {
				sessName, key := args[2], args[3]
				if f.envUnreadable[sessName] {
					return exec.CommandContext(ctx, "sh", "-c",
						`printf '%s\n' "no server running on /tmp/tmux-501/default" >&2; exit 1`)
				}
				if value, ok := f.env[sessName][key]; ok {
					cmd := exec.CommandContext(ctx, "cat")
					cmd.Stdin = strings.NewReader(key + "=" + value + "\n")
					return cmd
				}
				return exec.CommandContext(ctx, "sh", "-c",
					`printf '%s\n' "unknown variable: $1" >&2; exit 1`, "sh", key)
			}
			return exec.CommandContext(ctx, "false")
		case "-V":
			return exec.CommandContext(ctx, "echo", "tmux 3.4")
		}
	}
	return exec.CommandContext(ctx, "true")
}

func TestTmuxStatusPoller_QuestionDetected(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping slow tmux status poller test in -short; run make test-bossd for coverage")
	}
	tracker := NewTracker()
	tmuxName := "boss-test-chat1"
	agentSessionID := "claude-1"

	chatStore := &mockChatStore{
		chats: map[string]*domain.AgentChat{
			agentSessionID: {AgentSessionID: agentSessionID, AgentName: "claude", TmuxSessionName: &tmuxName},
		},
	}

	factory := &mockTmuxFactory{
		sessions: map[string]bool{tmuxName: true},
		captures: map[string]string{
			tmuxName: "  Allow Claude to run this command?\n\n  ❯ Allow\n    Allow once\n    Deny\n",
		},
	}
	tmuxClient := tmux.NewClient(tmux.WithCommandFactory(factory.factory))

	poller := NewTmuxStatusPoller(tracker, chatStore, nil, tmuxClient, claudeAgentClients(), zerolog.Nop())
	poller.RegisterChat(agentSessionID)
	poller.pollOnce(context.Background())

	entry := tracker.Get(agentSessionID)
	if entry == nil {
		t.Fatal("expected entry after poll")
		return
	}
	if entry.Status != pb.ChatStatus_CHAT_STATUS_QUESTION {
		t.Errorf("expected QUESTION, got %v", entry.Status)
	}
}

func TestTmuxStatusPoller_WorkingDetected(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping slow tmux status poller test in -short; run make test-bossd for coverage")
	}
	tracker := NewTracker()
	tmuxName := "boss-test-chat2"
	agentSessionID := "claude-2"

	chatStore := &mockChatStore{
		chats: map[string]*domain.AgentChat{
			agentSessionID: {AgentSessionID: agentSessionID, AgentName: "claude", TmuxSessionName: &tmuxName},
		},
	}

	factory := &mockTmuxFactory{
		sessions: map[string]bool{tmuxName: true},
		captures: map[string]string{
			tmuxName: "Working on some code changes...",
		},
	}
	tmuxClient := tmux.NewClient(tmux.WithCommandFactory(factory.factory))

	poller := NewTmuxStatusPoller(tracker, chatStore, nil, tmuxClient, claudeAgentClients(), zerolog.Nop())
	poller.RegisterChat(agentSessionID)
	poller.pollOnce(context.Background())

	entry := tracker.Get(agentSessionID)
	if entry == nil {
		t.Fatal("expected entry after poll")
		return
	}
	if entry.Status != pb.ChatStatus_CHAT_STATUS_WORKING {
		t.Errorf("expected WORKING, got %v", entry.Status)
	}
}

func (f *mockTmuxFactory) wasKilled(sessName string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.killed[sessName]
}

type fakeAgentRunStopStore struct {
	mu         sync.Mutex
	stops      []fakeAgentRunStop
	runs       []domain.AgentRun
	telemetry  []fakeAgentRunTelemetry
	listErr    error
	recordErr  error
	recordKeys []string
	onStopRun  func(runID string)
}

type fakeAgentRunStop struct {
	runID          string
	agentSessionID string
	reason         string
	stoppedAt      time.Time
}

type fakeAgentRunTelemetry struct {
	agentSessionID string
	telemetry      domain.AgentRunTelemetry
}

func (f *fakeAgentRunStopStore) MarkStoppedByAgentSessionID(_ context.Context, agentSessionID, reason string, stoppedAt time.Time) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.stops = append(f.stops, fakeAgentRunStop{
		agentSessionID: agentSessionID,
		reason:         reason,
		stoppedAt:      stoppedAt,
	})
	return nil
}

func (f *fakeAgentRunStopStore) MarkStopped(_ context.Context, runID, reason string, stoppedAt time.Time) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	for i, run := range f.runs {
		if run.ID != runID {
			continue
		}
		if run.StoppedAt != nil {
			return domain.ErrNotFound
		}
		f.runs[i].StoppedAt = &stoppedAt
		f.runs[i].StopReason = reason
		f.stops = append(f.stops, fakeAgentRunStop{
			runID:          runID,
			agentSessionID: run.AgentSessionID,
			reason:         reason,
			stoppedAt:      stoppedAt,
		})
		if f.onStopRun != nil {
			f.onStopRun(runID)
		}
		return nil
	}
	return domain.ErrNotFound
}

func (f *fakeAgentRunStopStore) RecordTelemetry(_ context.Context, runID string, telemetry domain.AgentRunTelemetry) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.recordKeys = append(f.recordKeys, runID)
	if f.recordErr != nil {
		return f.recordErr
	}
	var agentSessionID string
	for _, run := range f.runs {
		if run.ID == runID {
			agentSessionID = run.AgentSessionID
			break
		}
	}
	f.telemetry = append(f.telemetry, fakeAgentRunTelemetry{
		agentSessionID: agentSessionID,
		telemetry:      telemetry,
	})
	return nil
}

func (f *fakeAgentRunStopStore) List(_ context.Context, filter domain.AgentRunFilter) ([]domain.AgentRun, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.listErr != nil {
		return nil, f.listErr
	}
	var out []domain.AgentRun
	for _, run := range f.runs {
		if filter.SessionID != "" && run.SessionID != filter.SessionID {
			continue
		}
		out = append(out, run)
	}
	return out, nil
}

// TestTmuxStatusPoller_DeadPaneCapturedAndReaped covers the BOS-477 death path:
// a chat whose pane is pane_dead (remain-on-exit zombie) has its final output
// captured into the tracker, its tmux session reaped, its status set to
// STOPPED, and its agent_runs row closed as stopped — so no zombie survives and the
// agent's own error is preserved.
func TestTmuxStatusPoller_DeadPaneCapturedAndReaped(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping slow tmux status poller test in -short; run make test-bossd for coverage")
	}
	tracker := NewTracker()
	tmuxName := "boss-test-deadchat"
	sessionID := "sess-dead"
	agentSessionID := "claude-dead"

	chatStore := &mockChatStore{
		chats: map[string]*domain.AgentChat{
			agentSessionID: {SessionID: sessionID, AgentSessionID: agentSessionID, AgentName: "claude", TmuxSessionName: &tmuxName},
		},
	}

	// remain-on-exit keeps the session present (has-session true) but pane_dead,
	// with the agent's final error still on the pane.
	factory := &mockTmuxFactory{
		sessions: map[string]bool{tmuxName: true},
		dead:     map[string]bool{tmuxName: true},
		captures: map[string]string{
			tmuxName: "Error: Session ID claude-dead is already in use\n",
		},
	}
	tmuxClient := tmux.NewClient(tmux.WithCommandFactory(factory.factory))
	runs := &fakeAgentRunStopStore{runs: []domain.AgentRun{{
		ID:             "run-dead",
		SessionID:      sessionID,
		AgentSessionID: agentSessionID,
		StartedAt:      time.Now().Add(-time.Minute),
	}}}

	poller := NewTmuxStatusPoller(tracker, chatStore, nil, tmuxClient, claudeAgentClients(), zerolog.Nop())
	poller.SetAgentRunStore(runs)
	poller.RegisterChat(agentSessionID)
	poller.pollOnce(context.Background())

	// The agent's final output is captured verbatim.
	if got := tracker.CapturedOutput(agentSessionID); !strings.Contains(got, "Session ID claude-dead is already in use") {
		t.Fatalf("CapturedOutput = %q, want the agent's final error", got)
	}
	// The dead pane is reaped so no zombie survives.
	if !factory.wasKilled(tmuxName) {
		t.Fatalf("expected the dead pane's tmux session to be killed (reaped)")
	}
	// Status is STOPPED.
	entry := tracker.Get(agentSessionID)
	if entry == nil || entry.Status != pb.ChatStatus_CHAT_STATUS_STOPPED {
		t.Fatalf("expected STOPPED entry after reap, got %v", entry)
	}
	runs.mu.Lock()
	defer runs.mu.Unlock()
	if len(runs.stops) != 1 {
		t.Fatalf("agent run stops = %d, want 1", len(runs.stops))
	}
	if got := runs.stops[0]; got.agentSessionID != agentSessionID || got.reason != db.AgentRunStopStopped || got.stoppedAt.IsZero() {
		t.Fatalf("agent run stop = %#v, want stopped for %s", got, agentSessionID)
	}
}

func TestTmuxStatusPoller_DeadPaneRecordsClaudeTelemetry(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping slow tmux status poller test in -short; run make test-bossd for coverage")
	}
	tmpHome := t.TempDir()
	t.Setenv("HOME", tmpHome)
	tracker := NewTracker()
	tmuxName := "boss-test-deadchat-claude-telemetry"
	sessionID := "sess-claude-telemetry"
	agentSessionID := "claude-telemetry"
	startedAt := time.Date(2026, 8, 26, 1, 0, 0, 0, time.UTC)
	worktreePath := filepath.Join(tmpHome, "repo")
	transcript, err := claudetranscript.Path(worktreePath, agentSessionID)
	if err != nil {
		t.Fatalf("claude transcript path: %v", err)
	}
	if err := os.MkdirAll(filepath.Dir(transcript), 0o700); err != nil {
		t.Fatalf("mkdir transcript dir: %v", err)
	}
	if err := os.WriteFile(transcript, []byte(strings.Join([]string{
		`{"timestamp":"2026-08-25T01:00:00Z","type":"assistant","message":{"role":"assistant","usage":{"output_tokens":99}}}`,
		`{"timestamp":"2026-08-26T01:00:01Z","type":"assistant","message":{"role":"assistant","content":[{"type":"tool_use","name":"Read"}],"usage":{"output_tokens":7}}}`,
	}, "\n")), 0o600); err != nil {
		t.Fatalf("write transcript: %v", err)
	}

	chatStore := &mockChatStore{
		chats: map[string]*domain.AgentChat{
			agentSessionID: {SessionID: sessionID, AgentSessionID: agentSessionID, AgentName: "claude", TmuxSessionName: &tmuxName},
		},
	}
	sessionStore := &mockSessionStore{sessions: map[string]*models.Session{
		sessionID: {ID: sessionID, WorktreePath: worktreePath},
	}}
	factory := &mockTmuxFactory{
		sessions: map[string]bool{tmuxName: true},
		dead:     map[string]bool{tmuxName: true},
		captures: map[string]string{tmuxName: "finished\n"},
	}
	runs := &fakeAgentRunStopStore{runs: []domain.AgentRun{{
		ID:             "run-claude-telemetry",
		SessionID:      sessionID,
		AgentSessionID: agentSessionID,
		StartedAt:      startedAt,
	}}}

	poller := NewTmuxStatusPoller(tracker, chatStore, sessionStore, tmux.NewClient(tmux.WithCommandFactory(factory.factory)), claudeAgentClients(), zerolog.Nop())
	poller.SetAgentRunStore(runs)
	poller.RegisterChat(agentSessionID)
	poller.pollOnce(context.Background())
	poller.pollOnce(context.Background())

	runs.mu.Lock()
	defer runs.mu.Unlock()
	if len(runs.telemetry) != 1 {
		t.Fatalf("telemetry writes = %d, want 1", len(runs.telemetry))
	}
	got := runs.telemetry[0]
	if got.agentSessionID != agentSessionID {
		t.Fatalf("telemetry key = %q, want %q", got.agentSessionID, agentSessionID)
	}
	if got.telemetry.ParentModelCallCount != 1 || got.telemetry.ToolCallCount != 1 {
		t.Fatalf("telemetry counts = parent %d tools %d, want 1/1", got.telemetry.ParentModelCallCount, got.telemetry.ToolCallCount)
	}
	if got.telemetry.OutputTokenCount == nil || *got.telemetry.OutputTokenCount != 7 {
		t.Fatalf("output tokens = %v, want 7", got.telemetry.OutputTokenCount)
	}
}

func TestTmuxStatusPoller_MissingTmuxSessionStopsAgentRun(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping slow tmux status poller test in -short; run make test-bossd for coverage")
	}
	tracker := NewTracker()
	tmuxName := "boss-test-missing-chat"
	sessionID := "sess-missing"
	agentSessionID := "claude-missing"
	chatStore := &mockChatStore{
		chats: map[string]*domain.AgentChat{
			agentSessionID: {SessionID: sessionID, AgentSessionID: agentSessionID, AgentName: "claude", TmuxSessionName: &tmuxName},
		},
	}
	factory := &mockTmuxFactory{sessions: map[string]bool{tmuxName: false}}
	tmuxClient := tmux.NewClient(tmux.WithCommandFactory(factory.factory))
	runs := &fakeAgentRunStopStore{runs: []domain.AgentRun{{
		ID:             "run-missing",
		SessionID:      sessionID,
		AgentSessionID: agentSessionID,
		StartedAt:      time.Now().Add(-time.Minute),
	}}}

	poller := NewTmuxStatusPoller(tracker, chatStore, nil, tmuxClient, claudeAgentClients(), zerolog.Nop())
	poller.SetAgentRunStore(runs)
	poller.RegisterChat(agentSessionID)
	poller.pollOnce(context.Background())

	entry := tracker.Get(agentSessionID)
	if entry == nil || entry.Status != pb.ChatStatus_CHAT_STATUS_STOPPED {
		t.Fatalf("expected STOPPED entry after missing tmux session, got %v", entry)
	}
	runs.mu.Lock()
	defer runs.mu.Unlock()
	if len(runs.stops) != 1 {
		t.Fatalf("agent run stops = %d, want 1", len(runs.stops))
	}
	if got := runs.stops[0]; got.agentSessionID != agentSessionID || got.reason != db.AgentRunStopStopped || got.stoppedAt.IsZero() {
		t.Fatalf("agent run stop = %#v, want stopped for %s", got, agentSessionID)
	}
}

func TestTmuxStatusPoller_StopUsesRunOpenAtObservedPaneDeath(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping slow tmux status poller test in -short; run make test-bossd for coverage")
	}
	tracker := NewTracker()
	tmuxName := "boss-test-dead-race"
	sessionID := "sess-dead-race"
	agentSessionID := "claude-dead-race"
	chatStore := &mockChatStore{
		chats: map[string]*domain.AgentChat{
			agentSessionID: {SessionID: sessionID, AgentSessionID: agentSessionID, AgentName: "claude", TmuxSessionName: &tmuxName},
		},
	}
	factory := &mockTmuxFactory{
		sessions: map[string]bool{tmuxName: true},
		dead:     map[string]bool{tmuxName: true},
		captures: map[string]string{tmuxName: "finished\n"},
	}
	runs := &fakeAgentRunStopStore{runs: []domain.AgentRun{
		{ID: "old-run", SessionID: sessionID, AgentSessionID: agentSessionID, StartedAt: time.Now().Add(-time.Minute)},
		{ID: "new-run", SessionID: sessionID, AgentSessionID: agentSessionID, StartedAt: time.Now().Add(time.Minute)},
	}}

	poller := NewTmuxStatusPoller(tracker, chatStore, nil, tmux.NewClient(tmux.WithCommandFactory(factory.factory)), claudeAgentClients(), zerolog.Nop())
	poller.SetAgentRunStore(runs)
	poller.RegisterChat(agentSessionID)
	poller.pollOnce(context.Background())

	runs.mu.Lock()
	defer runs.mu.Unlock()
	if len(runs.stops) != 1 || runs.stops[0].runID != "old-run" {
		t.Fatalf("stopped runs = %#v, want only old-run", runs.stops)
	}
	for _, run := range runs.runs {
		if run.ID == "new-run" && run.StoppedAt != nil {
			t.Fatalf("new run was stopped: %#v", run)
		}
	}
}

func TestTmuxStatusPoller_ClearDeadPaneNameDoesNotClobberWake(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping slow tmux status poller test in -short; run make test-bossd for coverage")
	}
	tracker := NewTracker()
	deadTmuxName := "boss-test-dead-before-wake"
	wakeTmuxName := "boss-test-new-wake"
	sessionID := "sess-wake-race"
	agentSessionID := "claude-wake-race"
	chatStore := &mockChatStore{
		chats: map[string]*domain.AgentChat{
			agentSessionID: {SessionID: sessionID, AgentSessionID: agentSessionID, AgentName: "claude", TmuxSessionName: &deadTmuxName},
		},
	}
	factory := &mockTmuxFactory{
		sessions: map[string]bool{deadTmuxName: true},
		dead:     map[string]bool{deadTmuxName: true},
		captures: map[string]string{deadTmuxName: "finished\n"},
	}
	runs := &fakeAgentRunStopStore{runs: []domain.AgentRun{{
		ID:             "run-wake-race",
		SessionID:      sessionID,
		AgentSessionID: agentSessionID,
		StartedAt:      time.Now().Add(-time.Minute),
	}}}
	runs.onStopRun = func(string) {
		if err := chatStore.UpdateTmuxSessionName(context.Background(), agentSessionID, &wakeTmuxName); err != nil {
			t.Errorf("wake update tmux name: %v", err)
		}
	}

	poller := NewTmuxStatusPoller(tracker, chatStore, nil, tmux.NewClient(tmux.WithCommandFactory(factory.factory)), claudeAgentClients(), zerolog.Nop())
	poller.SetAgentRunStore(runs)
	poller.RegisterChat(agentSessionID)
	poller.pollOnce(context.Background())

	chatStore.mu.Lock()
	defer chatStore.mu.Unlock()
	got := chatStore.chats[agentSessionID].TmuxSessionName
	if got == nil || *got != wakeTmuxName {
		t.Fatalf("tmux_session_name = %v, want wake pane %q preserved", got, wakeTmuxName)
	}
}

func TestTmuxStatusPoller_DeadPaneRecordsCodexProviderTelemetry(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping slow tmux status poller test in -short; run make test-bossd for coverage")
	}
	tmpHome := t.TempDir()
	t.Setenv("HOME", tmpHome)
	t.Setenv("CODEX_HOME", "")
	tracker := NewTracker()
	tmuxName := "boss-test-deadchat-codex-telemetry"
	sessionID := "sess-codex-telemetry"
	agentSessionID := "logical-codex-chat"
	providerSessionID := "provider-codex-rollout"
	worktreePath := filepath.Join(tmpHome, "repo")
	rollout := filepath.Join(tmpHome, ".codex", "sessions", "2026", "08", "26", "rollout-2026-08-26T01-00-00-"+providerSessionID+".jsonl")
	if err := os.MkdirAll(filepath.Dir(rollout), 0o700); err != nil {
		t.Fatalf("mkdir rollout dir: %v", err)
	}
	if err := os.WriteFile(rollout, []byte(strings.Join([]string{
		`{"type":"item.completed","item":{"type":"custom_tool_call","name":"exec_command"}}`,
		`{"type":"item.completed","item":{"type":"custom_tool_call_output"}}`,
		`{"type":"item.completed","item":{"type":"assistant_message","text":"done"}}`,
		`{"type":"turn.completed","usage":{"output_tokens":12,"reasoning_output_tokens":5}}`,
	}, "\n")), 0o600); err != nil {
		t.Fatalf("write rollout: %v", err)
	}
	nextRollout := filepath.Join(tmpHome, ".codex", "sessions", "2026", "08", "26", "rollout-2026-08-26T01-05-00-"+providerSessionID+".jsonl")
	if err := os.WriteFile(nextRollout, []byte(strings.Join([]string{
		`{"type":"item.completed","item":{"type":"custom_tool_call","name":"exec_command"}}`,
		`{"type":"item.completed","item":{"type":"custom_tool_call_output"}}`,
		`{"type":"item.completed","item":{"type":"assistant_message","text":"done again"}}`,
		`{"type":"turn.completed","usage":{"output_tokens":7,"reasoning_output_tokens":3}}`,
	}, "\n")), 0o600); err != nil {
		t.Fatalf("write next rollout: %v", err)
	}

	chatStore := &mockChatStore{
		chats: map[string]*domain.AgentChat{
			agentSessionID: {
				SessionID:         sessionID,
				AgentSessionID:    agentSessionID,
				ProviderSessionID: &providerSessionID,
				AgentName:         "codex",
				TmuxSessionName:   &tmuxName,
			},
		},
	}
	sessionStore := &mockSessionStore{sessions: map[string]*models.Session{
		sessionID: {ID: sessionID, WorktreePath: worktreePath},
	}}
	factory := &mockTmuxFactory{
		sessions: map[string]bool{tmuxName: true},
		dead:     map[string]bool{tmuxName: true},
		captures: map[string]string{tmuxName: "finished\n"},
	}
	runs := &fakeAgentRunStopStore{runs: []domain.AgentRun{{
		ID:             "run-codex-telemetry",
		SessionID:      sessionID,
		AgentSessionID: agentSessionID,
		StartedAt:      time.Date(2026, 8, 26, 1, 0, 0, 0, time.UTC),
	}}}

	poller := NewTmuxStatusPoller(tracker, chatStore, sessionStore, tmux.NewClient(tmux.WithCommandFactory(factory.factory)), nil, zerolog.Nop())
	poller.SetAgentRunStore(runs)
	poller.RegisterChat(agentSessionID)
	poller.pollOnce(context.Background())
	poller.pollOnce(context.Background())

	runs.mu.Lock()
	defer runs.mu.Unlock()
	if len(runs.telemetry) != 1 {
		t.Fatalf("telemetry writes = %d, want 1", len(runs.telemetry))
	}
	got := runs.telemetry[0]
	if got.agentSessionID != agentSessionID {
		t.Fatalf("telemetry key = %q, want logical agent session %q", got.agentSessionID, agentSessionID)
	}
	if got.telemetry.ParentModelCallCount != 4 || got.telemetry.ToolCallCount != 2 {
		t.Fatalf("telemetry counts = parent %d tools %d, want 4/2", got.telemetry.ParentModelCallCount, got.telemetry.ToolCallCount)
	}
	if got.telemetry.OutputTokenCount == nil || *got.telemetry.OutputTokenCount != 19 {
		t.Fatalf("output tokens = %v, want 19", got.telemetry.OutputTokenCount)
	}
	if got.telemetry.ReasoningTokenCount == nil || *got.telemetry.ReasoningTokenCount != 8 {
		t.Fatalf("reasoning tokens = %v, want 8", got.telemetry.ReasoningTokenCount)
	}
}

func TestTmuxStatusPoller_DeadPaneDoesNotStopFutureReplacementRun(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping slow tmux status poller test in -short; run make test-bossd for coverage")
	}
	tracker := NewTracker()
	tmuxName := "boss-test-deadchat-replacement"
	sessionID := "sess-replacement"
	agentSessionID := "logical-chat-replacement"
	chatStore := &mockChatStore{
		chats: map[string]*domain.AgentChat{
			agentSessionID: {SessionID: sessionID, AgentSessionID: agentSessionID, AgentName: "claude", TmuxSessionName: &tmuxName},
		},
	}
	factory := &mockTmuxFactory{
		sessions: map[string]bool{tmuxName: true},
		dead:     map[string]bool{tmuxName: true},
		captures: map[string]string{tmuxName: "old pane exited\n"},
	}
	runs := &fakeAgentRunStopStore{runs: []domain.AgentRun{{
		ID:             "replacement-run",
		SessionID:      sessionID,
		AgentSessionID: agentSessionID,
		StartedAt:      time.Now().Add(time.Hour),
	}}}

	poller := NewTmuxStatusPoller(tracker, chatStore, nil, tmux.NewClient(tmux.WithCommandFactory(factory.factory)), claudeAgentClients(), zerolog.Nop())
	poller.SetAgentRunStore(runs)
	poller.RegisterChat(agentSessionID)
	poller.pollOnce(context.Background())

	runs.mu.Lock()
	defer runs.mu.Unlock()
	if len(runs.stops) != 0 {
		t.Fatalf("agent run stops = %d, want 0 for replacement run started after observation", len(runs.stops))
	}
	if len(runs.telemetry) != 0 {
		t.Fatalf("telemetry writes = %d, want 0 when no observed run was stopped", len(runs.telemetry))
	}
}

func TestTmuxStatusPoller_LimitedDetected(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping slow tmux status poller test in -short; run make test-bossd for coverage")
	}
	tracker := NewTracker()
	tmuxName := "boss-test-limited1"
	agentSessionID := "claude-limited-1"
	reset := time.Now().Add(2 * time.Hour).UTC().Truncate(time.Second)

	chatStore := &mockChatStore{
		chats: map[string]*domain.AgentChat{
			agentSessionID: {AgentSessionID: agentSessionID, AgentName: "claude", TmuxSessionName: &tmuxName},
		},
	}

	factory := &mockTmuxFactory{
		sessions: map[string]bool{tmuxName: true},
		captures: map[string]string{tmuxName: "You've hit your usage limit.\n\n❯ "},
	}
	tmuxClient := tmux.NewClient(tmux.WithCommandFactory(factory.factory))

	fake := &claudeFakeClient{limited: true, limitResetAt: reset}
	clients := agent.NewClients(map[string]agent.RunnerClient{"claude": fake})

	poller := NewTmuxStatusPoller(tracker, chatStore, nil, tmuxClient, clients, zerolog.Nop())
	poller.RegisterChat(agentSessionID)
	poller.pollOnce(context.Background())

	entry := tracker.Get(agentSessionID)
	if entry == nil {
		t.Fatal("expected entry after poll")
		return
	}
	if entry.Status != pb.ChatStatus_CHAT_STATUS_LIMITED {
		t.Errorf("expected LIMITED, got %v", entry.Status)
	}
	if !entry.ResetAt.Equal(reset) {
		t.Errorf("expected ResetAt %v, got %v", reset, entry.ResetAt)
	}
}

func TestTmuxStatusPoller_LimitedRevertsWhenBannerLeaves(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping slow tmux status poller test in -short; run make test-bossd for coverage")
	}
	tracker := NewTracker()
	tmuxName := "boss-test-limited2"
	agentSessionID := "claude-limited-2"

	captures := map[string]string{tmuxName: "You've hit your usage limit.\n\n❯ "}
	factory := &mockTmuxFactory{
		sessions: map[string]bool{tmuxName: true},
		captures: captures,
	}
	tmuxClient := tmux.NewClient(tmux.WithCommandFactory(factory.factory))

	chatStore := &mockChatStore{
		chats: map[string]*domain.AgentChat{
			agentSessionID: {AgentSessionID: agentSessionID, AgentName: "claude", TmuxSessionName: &tmuxName},
		},
	}

	fake := &claudeFakeClient{limited: true, limitResetAt: time.Now().Add(time.Hour)}
	clients := agent.NewClients(map[string]agent.RunnerClient{"claude": fake})

	poller := NewTmuxStatusPoller(tracker, chatStore, nil, tmuxClient, clients, zerolog.Nop())
	poller.RegisterChat(agentSessionID)
	poller.pollOnce(context.Background())

	if entry := tracker.Get(agentSessionID); entry == nil || entry.Status != pb.ChatStatus_CHAT_STATUS_LIMITED {
		t.Fatalf("expected LIMITED on first poll, got %v", entry)
	}

	// Banner redraws away: the pane changes and DetectUsageLimit no longer
	// reports limited. The chat must fall through to WORKING (captureChanged).
	fake.limited = false
	captures[tmuxName] = "Working on the next step...\n"
	poller.pollOnce(context.Background())

	entry := tracker.Get(agentSessionID)
	if entry == nil {
		t.Fatal("expected entry after second poll")
		return
	}
	if entry.Status != pb.ChatStatus_CHAT_STATUS_WORKING {
		t.Errorf("expected WORKING after banner leaves, got %v", entry.Status)
	}
	if !entry.ResetAt.IsZero() {
		t.Errorf("expected zero ResetAt after revert, got %v", entry.ResetAt)
	}
}

func TestTmuxStatusPoller_LimitedMissingClientNeverLimited(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping slow tmux status poller test in -short; run make test-bossd for coverage")
	}
	tracker := NewTracker()
	tmuxName := "boss-test-limited3"
	agentSessionID := "claude-limited-3"

	chatStore := &mockChatStore{
		chats: map[string]*domain.AgentChat{
			agentSessionID: {AgentSessionID: agentSessionID, AgentName: "claude", TmuxSessionName: &tmuxName},
		},
	}
	factory := &mockTmuxFactory{
		sessions: map[string]bool{tmuxName: true},
		captures: map[string]string{tmuxName: "You've hit your usage limit.\n\n❯ "},
	}
	tmuxClient := tmux.NewClient(tmux.WithCommandFactory(factory.factory))

	// No client registered for "claude" — limitState must fail open.
	poller := NewTmuxStatusPoller(tracker, chatStore, nil, tmuxClient, nil, zerolog.Nop())
	poller.RegisterChat(agentSessionID)
	poller.pollOnce(context.Background())

	entry := tracker.Get(agentSessionID)
	if entry == nil {
		t.Fatal("expected entry after poll")
		return
	}
	if entry.Status == pb.ChatStatus_CHAT_STATUS_LIMITED {
		t.Errorf("missing client must never yield LIMITED, got %v", entry.Status)
	}
}

func TestTmuxStatusPoller_Bootstrap_LimitedSeeded(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping slow tmux status poller test in -short; run make test-bossd for coverage")
	}
	tracker := NewTracker()
	tmuxName := "boss-test-limited-boot"
	agentSessionID := "claude-limited-boot"
	reset := time.Now().Add(90 * time.Minute).UTC().Truncate(time.Second)

	chatStore := &mockChatStore{
		chats: map[string]*domain.AgentChat{
			agentSessionID: {AgentSessionID: agentSessionID, AgentName: "claude", TmuxSessionName: &tmuxName},
		},
	}
	factory := &mockTmuxFactory{
		sessions: map[string]bool{tmuxName: true},
		captures: map[string]string{tmuxName: "You've hit your usage limit.\n\n❯ "},
	}
	tmuxClient := tmux.NewClient(tmux.WithCommandFactory(factory.factory))

	fake := &claudeFakeClient{limited: true, limitResetAt: reset}
	clients := agent.NewClients(map[string]agent.RunnerClient{"claude": fake})

	poller := NewTmuxStatusPoller(tracker, chatStore, nil, tmuxClient, clients, zerolog.Nop())
	poller.Bootstrap(context.Background())

	entry := tracker.Get(agentSessionID)
	if entry == nil {
		t.Fatal("expected entry after bootstrap")
		return
	}
	if entry.Status != pb.ChatStatus_CHAT_STATUS_LIMITED {
		t.Errorf("expected LIMITED seeded on bootstrap, got %v", entry.Status)
	}
	if !entry.ResetAt.Equal(reset) {
		t.Errorf("expected ResetAt %v, got %v", reset, entry.ResetAt)
	}
}

func TestTmuxStatusPoller_RegisterChatEmptyPaneSeedsLastOutputAt(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping slow tmux status poller test in -short; run make test-bossd for coverage")
	}
	tracker := NewTracker()
	tmuxName := "boss-test-empty"
	agentSessionID := "claude-empty"

	chatStore := &mockChatStore{
		chats: map[string]*domain.AgentChat{
			agentSessionID: {AgentSessionID: agentSessionID, AgentName: "claude", TmuxSessionName: &tmuxName},
		},
	}

	factory := &mockTmuxFactory{
		sessions: map[string]bool{tmuxName: true},
		captures: map[string]string{tmuxName: ""},
	}
	tmuxClient := tmux.NewClient(tmux.WithCommandFactory(factory.factory))

	poller := NewTmuxStatusPoller(tracker, chatStore, nil, tmuxClient, claudeAgentClients(), zerolog.Nop())
	poller.RegisterChat(agentSessionID)
	poller.pollOnce(context.Background())

	entry := tracker.Get(agentSessionID)
	if entry == nil {
		t.Fatal("expected entry after poll")
		return
	}
	if entry.Status != pb.ChatStatus_CHAT_STATUS_WORKING {
		t.Errorf("expected WORKING, got %v", entry.Status)
	}
	if entry.LastOutputAt.IsZero() {
		t.Fatal("LastOutputAt is zero")
	}

	poller.mu.Lock()
	prev := poller.prevCaptures[agentSessionID]
	poller.mu.Unlock()
	if prev.at.IsZero() {
		t.Fatal("prev capture timestamp is zero")
	}
	if !entry.LastOutputAt.Equal(prev.at) {
		t.Errorf("LastOutputAt = %v, want seeded capture time %v", entry.LastOutputAt, prev.at)
	}
}

func TestTmuxStatusPoller_IdleDetected(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping slow tmux status poller test in -short; run make test-bossd for coverage")
	}
	tracker := NewTracker()
	tmuxName := "boss-test-chat3"
	agentSessionID := "claude-3"
	content := "Some static content"

	chatStore := &mockChatStore{
		chats: map[string]*domain.AgentChat{
			agentSessionID: {AgentSessionID: agentSessionID, AgentName: "claude", TmuxSessionName: &tmuxName},
		},
	}

	factory := &mockTmuxFactory{
		sessions: map[string]bool{tmuxName: true},
		captures: map[string]string{tmuxName: content},
	}
	tmuxClient := tmux.NewClient(tmux.WithCommandFactory(factory.factory))

	poller := NewTmuxStatusPoller(tracker, chatStore, nil, tmuxClient, claudeAgentClients(), zerolog.Nop())

	// Simulate a previous capture that happened >5s ago with same content.
	// The content must match exactly what CapturePane returns (cat outputs
	// the file bytes verbatim, no trailing newline added).
	lastOutputAt := time.Now().Add(-10 * time.Second)
	poller.mu.Lock()
	poller.prevCaptures[agentSessionID] = captureEntry{
		content: content,
		at:      lastOutputAt,
	}
	poller.mu.Unlock()

	poller.pollOnce(context.Background())

	entry := tracker.Get(agentSessionID)
	if entry == nil {
		t.Fatal("expected entry after poll")
		return
	}
	if entry.Status != pb.ChatStatus_CHAT_STATUS_IDLE {
		t.Errorf("expected IDLE, got %v", entry.Status)
	}
	if !entry.LastOutputAt.Equal(lastOutputAt) {
		t.Errorf("LastOutputAt = %v, want previous capture time %v", entry.LastOutputAt, lastOutputAt)
	}
}

// TestTmuxStatusPoller_WorkingIndicatorKeepsWorking is the BOS-152 regression:
// a chat whose pane is UNCHANGED and aged past IdleThreshold, but whose content
// carries an "N shells still running" marker, must be reported WORKING, not
// IDLE. Without the working-indicator override this pane would flip to IDLE
// even though a background shell keeps the agent busy. It also proves the
// HasWorkingIndicator RPC is consulted in the would-be-idle branch.
func TestTmuxStatusPoller_WorkingIndicatorKeepsWorking(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping slow tmux status poller test in -short; run make test-bossd for coverage")
	}
	tracker := NewTracker()
	tmuxName := "boss-test-working-marker"
	agentSessionID := "claude-working-marker"
	content := "✻ Cooked for 48s · 2 shells still running"

	chatStore := &mockChatStore{
		chats: map[string]*domain.AgentChat{
			agentSessionID: {AgentSessionID: agentSessionID, AgentName: "claude", TmuxSessionName: &tmuxName},
		},
	}

	factory := &mockTmuxFactory{
		sessions: map[string]bool{tmuxName: true},
		captures: map[string]string{tmuxName: content},
	}
	tmuxClient := tmux.NewClient(tmux.WithCommandFactory(factory.factory))

	client := &claudeFakeClient{}
	poller := NewTmuxStatusPoller(tracker, chatStore, nil, tmuxClient,
		agent.NewClients(map[string]agent.RunnerClient{"claude": client}), zerolog.Nop())

	// Previous capture with identical content >IdleThreshold ago: the pane is
	// static and would otherwise be classified IDLE.
	poller.mu.Lock()
	poller.prevCaptures[agentSessionID] = captureEntry{content: content, at: time.Now().Add(-10 * time.Second)}
	poller.mu.Unlock()

	poller.pollOnce(context.Background())

	entry := tracker.Get(agentSessionID)
	if entry == nil {
		t.Fatal("expected entry after poll")
		return
	}
	if entry.Status != pb.ChatStatus_CHAT_STATUS_WORKING {
		t.Errorf("expected WORKING (background shell running), got %v", entry.Status)
	}
	if client.workingCalls.Load() == 0 {
		t.Error("expected HasWorkingIndicator to be consulted in the would-be-idle branch")
	}
}

// TestTmuxStatusPoller_Bootstrap_WorkingIndicatorSeedsWorking mirrors the
// pollOnce regression for daemon-restart recovery: a session restored while a
// background shell is running must seed WORKING, not IDLE.
func TestTmuxStatusPoller_Bootstrap_WorkingIndicatorSeedsWorking(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping slow tmux status poller test in -short; run make test-bossd for coverage")
	}
	tracker := NewTracker()
	tmuxName := "boss-boot-working-marker"
	agentSessionID := "claude-boot-working-marker"

	chatStore := &mockChatStore{
		chats: map[string]*domain.AgentChat{
			agentSessionID: {AgentSessionID: agentSessionID, AgentName: "claude", TmuxSessionName: &tmuxName},
		},
	}

	factory := &mockTmuxFactory{
		sessions: map[string]bool{tmuxName: true},
		captures: map[string]string{tmuxName: "✻ Cooked for 12s · 1 shell still running"},
	}
	tmuxClient := tmux.NewClient(tmux.WithCommandFactory(factory.factory))

	poller := NewTmuxStatusPoller(tracker, chatStore, nil, tmuxClient, claudeAgentClients(), zerolog.Nop())
	poller.Bootstrap(context.Background())

	entry := tracker.Get(agentSessionID)
	if entry == nil {
		t.Fatal("expected entry after bootstrap")
		return
	}
	if entry.Status != pb.ChatStatus_CHAT_STATUS_WORKING {
		t.Errorf("expected WORKING (restored mid-background-shell), got %v", entry.Status)
	}
}

// TestTmuxStatusPoller_RefreshesPlaceholderChatTitle is the regression test
// for codex chats stuck at the "New chat" placeholder. The poller must
// dispatch GetChatTitle to the chat's AgentRunner plugin (not the
// Claude-only filesystem helper) and persist the extracted title back to
// the chat store so the web UI — which reads chat.title directly from the
// database — can render a real chat name. The session ID sent to the
// plugin must be the provider session ID (codex's rollout key), not the
// daemon-internal AgentSessionID.
func TestTmuxStatusPoller_RefreshesPlaceholderChatTitle(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping slow tmux status poller test in -short; run make test-bossd for coverage")
	}
	tracker := NewTracker()
	tmuxName := "boss-test-title"
	agentSessionID := "codex-local"
	providerSessionID := "codex-provider"
	worktreePath := "/tmp/title-worktree"

	chatStore := &mockChatStore{
		chats: map[string]*domain.AgentChat{
			agentSessionID: {
				SessionID:         "sess-1",
				AgentSessionID:    agentSessionID,
				ProviderSessionID: &providerSessionID,
				AgentName:         "codex",
				Title:             "New chat",
				TmuxSessionName:   &tmuxName,
			},
		},
	}
	sessionStore := &mockSessionStore{
		sessions: map[string]*models.Session{
			"sess-1": {ID: "sess-1", WorktreePath: worktreePath},
		},
	}
	factory := &mockTmuxFactory{
		sessions: map[string]bool{tmuxName: true},
		captures: map[string]string{tmuxName: "Working on descriptive title..."},
	}
	client := &claudeFakeClient{title: "Fix Codex chat names"}
	poller := NewTmuxStatusPoller(
		tracker,
		chatStore,
		sessionStore,
		tmux.NewClient(tmux.WithCommandFactory(factory.factory)),
		agent.NewClients(map[string]agent.RunnerClient{"codex": client}),
		zerolog.Nop(),
	)

	poller.pollOnce(context.Background())

	if got := chatStore.chats[agentSessionID].Title; got != "Fix Codex chat names" {
		t.Fatalf("chat title = %q, want extracted title", got)
	}
	if client.titleCalls.Load() != 1 {
		t.Fatalf("GetChatTitle calls = %d, want 1", client.titleCalls.Load())
	}
	if client.lastTitleReq.GetWorkDir() != worktreePath {
		t.Fatalf("GetChatTitle work_dir = %q, want %q", client.lastTitleReq.GetWorkDir(), worktreePath)
	}
	if client.lastTitleReq.GetSessionId() != providerSessionID {
		t.Fatalf("GetChatTitle session_id = %q, want provider id", client.lastTitleReq.GetSessionId())
	}
}

func TestRefreshChatTitle(t *testing.T) {
	tests := []struct {
		name           string
		currentTitle   string
		pluginTitle    string
		pluginExplicit bool
		wantTitle      string
		wantCalls      int64
	}{
		{
			name:         "placeholder backfilled by non-explicit title",
			currentTitle: "New chat",
			pluginTitle:  "First user prompt",
			wantTitle:    "First user prompt",
			wantCalls:    1,
		},
		{
			name:           "explicit rename overwrites non-placeholder title",
			currentTitle:   "Manual investigation",
			pluginTitle:    "the new name",
			pluginExplicit: true,
			wantTitle:      "the new name",
			wantCalls:      1,
		},
		{
			// A second native Codex `/rename` must land even though the first
			// one already replaced the placeholder (BOS-611).
			name:           "explicit Codex rename replaces an earlier Codex rename",
			currentTitle:   "Rename Test",
			pluginTitle:    "Non-epic orchestrator",
			pluginExplicit: true,
			wantTitle:      "Non-epic orchestrator",
			wantCalls:      1,
		},
		{
			// The accepted trade-off (BOS-839). `explicit` short-circuits the
			// placeholder guard above: refreshChatTitle only consults
			// shouldRefreshChatTitle when !resp.GetExplicit(), so an explicit
			// hook write always wins — including a *stale* one. A flaky
			// `/rename` hook that fires late can therefore land an older
			// explicit title on top of a rename the user just made, and the
			// user's newer name loses.
			//
			// This is known and accepted, not a defect. Pinning user renames
			// against the hook would need a precedence column on the chat row
			// (a per-title source plus timestamp to compare against); that was
			// considered and deliberately rejected in favour of the simpler
			// last-explicit-write-wins rule, which is correct for every
			// non-flaky ordering. Do not "fix" this row — it encodes the
			// intended behaviour, and changing it is a schema decision rather
			// than a bug fix.
			name:           "late explicit hook write wins over a user rename (accepted)",
			currentTitle:   "Manual investigation",
			pluginTitle:    "an older name",
			pluginExplicit: true,
			wantTitle:      "an older name",
			wantCalls:      1,
		},
		{
			name:         "non-explicit title does not clobber non-placeholder title",
			currentTitle: "Manual investigation",
			pluginTitle:  "First user prompt",
			wantTitle:    "Manual investigation",
			wantCalls:    1,
		},
		{
			name:         "empty title preserves placeholder",
			currentTitle: "New chat",
			pluginTitle:  "",
			wantTitle:    "New chat",
			wantCalls:    1,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			agentSessionID := "agent-session"
			chatStore := &mockChatStore{
				chats: map[string]*domain.AgentChat{
					agentSessionID: {
						SessionID:      "sess-1",
						AgentSessionID: agentSessionID,
						AgentName:      "claude",
						Title:          tt.currentTitle,
					},
				},
			}
			sessionStore := &mockSessionStore{
				sessions: map[string]*models.Session{
					"sess-1": {ID: "sess-1", WorktreePath: "/tmp/title-worktree"},
				},
			}
			client := &claudeFakeClient{title: tt.pluginTitle, titleExplicit: tt.pluginExplicit}
			poller := NewTmuxStatusPoller(
				NewTracker(),
				chatStore,
				sessionStore,
				nil,
				agent.NewClients(map[string]agent.RunnerClient{"claude": client}),
				zerolog.Nop(),
			)

			poller.refreshChatTitle(context.Background(), chatStore.chats[agentSessionID])

			if got := chatStore.chats[agentSessionID].Title; got != tt.wantTitle {
				t.Fatalf("chat title = %q, want %q", got, tt.wantTitle)
			}
			if got := client.titleCalls.Load(); got != tt.wantCalls {
				t.Fatalf("GetChatTitle calls = %d, want %d", got, tt.wantCalls)
			}
		})
	}
}

// TestTmuxStatusPoller_DoesNotOverwriteCustomChatTitle ensures first-message
// title heuristics cannot overwrite a real title. The plugin is still asked so
// explicit agent rename lines can be discovered later.
func TestTmuxStatusPoller_DoesNotOverwriteCustomChatTitle(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping slow tmux status poller test in -short; run make test-bossd for coverage")
	}
	tracker := NewTracker()
	tmuxName := "boss-test-title-custom"
	agentSessionID := "codex-custom"

	chatStore := &mockChatStore{
		chats: map[string]*domain.AgentChat{
			agentSessionID: {
				SessionID:       "sess-1",
				AgentSessionID:  agentSessionID,
				AgentName:       "codex",
				Title:           "Manual investigation",
				TmuxSessionName: &tmuxName,
			},
		},
	}
	sessionStore := &mockSessionStore{
		sessions: map[string]*models.Session{
			"sess-1": {ID: "sess-1", WorktreePath: "/tmp/title-worktree"},
		},
	}
	factory := &mockTmuxFactory{
		sessions: map[string]bool{tmuxName: true},
		captures: map[string]string{tmuxName: "Working on descriptive title..."},
	}
	client := &claudeFakeClient{title: "Extracted title"}
	poller := NewTmuxStatusPoller(
		tracker,
		chatStore,
		sessionStore,
		tmux.NewClient(tmux.WithCommandFactory(factory.factory)),
		agent.NewClients(map[string]agent.RunnerClient{"codex": client}),
		zerolog.Nop(),
	)

	poller.pollOnce(context.Background())

	if got := chatStore.chats[agentSessionID].Title; got != "Manual investigation" {
		t.Fatalf("chat title = %q, want custom title preserved", got)
	}
	if client.titleCalls.Load() != 1 {
		t.Fatalf("GetChatTitle calls = %d, want 1", client.titleCalls.Load())
	}
}

// TestTmuxStatusPoller_LeavesTitleWhenPluginReturnsEmpty guards against
// wiping a placeholder before the user has typed their first message:
// codex's chatTitle returns "" until the rollout file contains a real
// user_message envelope, and overwriting "New chat" with "" would be a
// regression.
func TestTmuxStatusPoller_LeavesTitleWhenPluginReturnsEmpty(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping slow tmux status poller test in -short; run make test-bossd for coverage")
	}
	tracker := NewTracker()
	tmuxName := "boss-test-title-empty"
	agentSessionID := "codex-empty"

	chatStore := &mockChatStore{
		chats: map[string]*domain.AgentChat{
			agentSessionID: {
				SessionID:       "sess-1",
				AgentSessionID:  agentSessionID,
				AgentName:       "codex",
				Title:           "New chat",
				TmuxSessionName: &tmuxName,
			},
		},
	}
	sessionStore := &mockSessionStore{
		sessions: map[string]*models.Session{
			"sess-1": {ID: "sess-1", WorktreePath: "/tmp/title-worktree"},
		},
	}
	factory := &mockTmuxFactory{
		sessions: map[string]bool{tmuxName: true},
		captures: map[string]string{tmuxName: "Pre-prompt..."},
	}
	client := &claudeFakeClient{title: ""}
	poller := NewTmuxStatusPoller(
		tracker,
		chatStore,
		sessionStore,
		tmux.NewClient(tmux.WithCommandFactory(factory.factory)),
		agent.NewClients(map[string]agent.RunnerClient{"codex": client}),
		zerolog.Nop(),
	)

	poller.pollOnce(context.Background())

	if got := chatStore.chats[agentSessionID].Title; got != "New chat" {
		t.Fatalf("chat title = %q, want placeholder preserved when plugin returns empty", got)
	}
	if client.titleCalls.Load() != 1 {
		t.Fatalf("GetChatTitle calls = %d, want 1", client.titleCalls.Load())
	}
}

func TestShouldRefreshChatTitle(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping slow tmux status poller test in -short; run make test-bossd for coverage")
	}
	tests := []struct {
		title string
		want  bool
	}{
		{"", true},
		{"   ", true},
		{"New chat", true},
		{"new chat", true},
		{"  New Chat  ", true},
		{"NEW CHAT", true},
		{"Fix Codex chat names", false},
		{"Working on something", false},
		{"new chat extended", false},
	}
	for _, tt := range tests {
		t.Run(tt.title, func(t *testing.T) {
			if got := shouldRefreshChatTitle(tt.title); got != tt.want {
				t.Errorf("shouldRefreshChatTitle(%q) = %v, want %v", tt.title, got, tt.want)
			}
		})
	}
}

func TestTmuxStatusPoller_DeadSessionCleanup(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping slow tmux status poller test in -short; run make test-bossd for coverage")
	}
	tracker := NewTracker()
	agentSessionID := "claude-dead"
	tmuxName := "boss-test-dead"

	chatStore := &mockChatStore{
		chats: map[string]*domain.AgentChat{
			agentSessionID: {AgentSessionID: agentSessionID, AgentName: "claude", TmuxSessionName: &tmuxName},
		},
	}

	// Tmux session is NOT alive.
	factory := &mockTmuxFactory{
		sessions: map[string]bool{},
		captures: map[string]string{},
	}
	tmuxClient := tmux.NewClient(tmux.WithCommandFactory(factory.factory))

	poller := NewTmuxStatusPoller(tracker, chatStore, nil, tmuxClient, claudeAgentClients(), zerolog.Nop())
	poller.RegisterChat(agentSessionID)
	poller.pollOnce(context.Background())

	// Chat should have been cleaned up from prevCaptures.
	poller.mu.Lock()
	_, exists := poller.prevCaptures[agentSessionID]
	poller.mu.Unlock()
	if exists {
		t.Error("expected dead chat to be cleaned up from prevCaptures")
	}
}

func TestTmuxStatusPoller_DeadSessionStopsTracker(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping slow tmux status poller test in -short; run make test-bossd for coverage")
	}
	tracker := NewTracker()
	agentSessionID := "claude-dead-working"
	tmuxName := "boss-test-dead-working"

	// Seed the exact stale-UI shape: a previous poll marked the chat working,
	// then the tmux session disappeared before the next display recompute.
	tracker.Update(agentSessionID, pb.ChatStatus_CHAT_STATUS_WORKING, time.Now())
	var updates atomic.Int32
	tracker.SetOnUpdate(func(string) { updates.Add(1) })

	chatStore := &mockChatStore{
		chats: map[string]*domain.AgentChat{
			agentSessionID: {AgentSessionID: agentSessionID, AgentName: "claude", TmuxSessionName: &tmuxName},
		},
	}

	factory := &mockTmuxFactory{
		sessions: map[string]bool{},
		captures: map[string]string{},
	}
	tmuxClient := tmux.NewClient(tmux.WithCommandFactory(factory.factory))

	poller := NewTmuxStatusPoller(tracker, chatStore, nil, tmuxClient, claudeAgentClients(), zerolog.Nop())
	poller.RegisterChat(agentSessionID)
	poller.pollOnce(context.Background())

	entry := tracker.Get(agentSessionID)
	if entry == nil {
		t.Fatal("expected stopped tracker entry after dead tmux session")
		return
	}
	if entry.Status != pb.ChatStatus_CHAT_STATUS_STOPPED {
		t.Errorf("tracker status = %v, want STOPPED", entry.Status)
	}
	if got := updates.Load(); got != 1 {
		t.Errorf("status-update hook calls = %d, want 1", got)
	}
}

// TestTmuxStatusPoller_RediscoversDroppedChat proves the poller is self-healing:
// a chat present in the DB with a live tmux session must be polled even when it
// is absent from prevCaptures. This guards the regression where a transient
// GetByAgentSessionID or HasSession failure would permanently exclude a chat
// from polling until daemon restart, leaving the UI showing IDLE while the pane
// actually displayed a question prompt.
func TestTmuxStatusPoller_RediscoversDroppedChat(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping slow tmux status poller test in -short; run make test-bossd for coverage")
	}
	tracker := NewTracker()
	tmuxName := "boss-test-rediscover"
	agentSessionID := "claude-rediscover"

	chatStore := &mockChatStore{
		chats: map[string]*domain.AgentChat{
			// AgentName is required: the poller routes HasQuestionPrompt
			// per-agent via the agentClients map keyed by name. Without
			// it the chat is rediscovered but classified WORKING (the
			// fallback when no agent client can answer).
			agentSessionID: {AgentSessionID: agentSessionID, AgentName: "claude", TmuxSessionName: &tmuxName},
		},
	}

	factory := &mockTmuxFactory{
		sessions: map[string]bool{tmuxName: true},
		captures: map[string]string{
			tmuxName: "  Allow Claude to run this command?\n\n  ❯ Allow\n    Allow once\n    Deny\n",
		},
	}
	tmuxClient := tmux.NewClient(tmux.WithCommandFactory(factory.factory))

	poller := NewTmuxStatusPoller(tracker, chatStore, nil, tmuxClient, claudeAgentClients(), zerolog.Nop())

	// Deliberately do NOT call RegisterChat or Bootstrap. prevCaptures is empty
	// — the same state the poller ends up in if a transient error caused the
	// chat to be dropped from prevCaptures and never re-added.
	poller.pollOnce(context.Background())

	entry := tracker.Get(agentSessionID)
	if entry == nil {
		t.Fatal("expected entry after rediscovery poll, got nil — chat was not rediscovered from DB")
		return
	}
	if entry.Status != pb.ChatStatus_CHAT_STATUS_QUESTION {
		t.Errorf("expected QUESTION after rediscovery, got %v", entry.Status)
	}
}

func TestTmuxStatusPoller_RegisterUnregister(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping slow tmux status poller test in -short; run make test-bossd for coverage")
	}
	tracker := NewTracker()
	tmuxClient := tmux.NewClient()
	poller := NewTmuxStatusPoller(tracker, &mockChatStore{chats: map[string]*domain.AgentChat{}}, nil, tmuxClient, claudeAgentClients(), zerolog.Nop())

	poller.RegisterChat("c1")
	poller.mu.Lock()
	if _, ok := poller.prevCaptures["c1"]; !ok {
		t.Error("expected c1 in prevCaptures after register")
	}
	poller.mu.Unlock()

	poller.UnregisterChat("c1")
	poller.mu.Lock()
	if _, ok := poller.prevCaptures["c1"]; ok {
		t.Error("expected c1 removed from prevCaptures after unregister")
	}
	poller.mu.Unlock()
}

func TestTmuxStatusPoller_Bootstrap_IdleByDefault(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping slow tmux status poller test in -short; run make test-bossd for coverage")
	}
	tracker := NewTracker()
	tmuxName := "boss-boot-idle"
	agentSessionID := "claude-boot-idle"

	chatStore := &mockChatStore{
		chats: map[string]*domain.AgentChat{
			agentSessionID: {AgentSessionID: agentSessionID, AgentName: "claude", TmuxSessionName: &tmuxName},
		},
	}

	factory := &mockTmuxFactory{
		sessions: map[string]bool{tmuxName: true},
		captures: map[string]string{
			tmuxName: "Some ordinary output from Claude",
		},
	}
	tmuxClient := tmux.NewClient(tmux.WithCommandFactory(factory.factory))

	poller := NewTmuxStatusPoller(tracker, chatStore, nil, tmuxClient, claudeAgentClients(), zerolog.Nop())
	poller.Bootstrap(context.Background())

	entry := tracker.Get(agentSessionID)
	if entry == nil {
		t.Fatal("expected entry after bootstrap")
		return
	}
	if entry.Status != pb.ChatStatus_CHAT_STATUS_IDLE {
		t.Errorf("expected IDLE, got %v", entry.Status)
	}

	// Bootstrap has not observed any genuine agent output — it only captured
	// pre-existing (possibly stale) pane content on restart. LastOutputAt must
	// therefore be seeded in the past (>= IdleThreshold ago), NOT `now`, so a
	// stalled pane that survived the restart does not read as freshly active via
	// last_agent_activity_at. (ReceivedAt stays fresh — that is the heartbeat.)
	if entry.LastOutputAt.IsZero() {
		t.Fatal("expected a seeded LastOutputAt after bootstrap")
	}
	if age := time.Since(entry.LastOutputAt); age < IdleThreshold {
		t.Errorf("bootstrap LastOutputAt is only %v old, want >= IdleThreshold (%v) in the past", age, IdleThreshold)
	}

	// Should also be registered in prevCaptures.
	poller.mu.Lock()
	_, exists := poller.prevCaptures[agentSessionID]
	poller.mu.Unlock()
	if !exists {
		t.Error("expected chat to be in prevCaptures after bootstrap")
	}
}

func TestTmuxStatusPoller_Bootstrap_QuestionDetected(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping slow tmux status poller test in -short; run make test-bossd for coverage")
	}
	tracker := NewTracker()
	tmuxName := "boss-boot-question"
	agentSessionID := "claude-boot-question"

	chatStore := &mockChatStore{
		chats: map[string]*domain.AgentChat{
			agentSessionID: {AgentSessionID: agentSessionID, AgentName: "claude", TmuxSessionName: &tmuxName},
		},
	}

	factory := &mockTmuxFactory{
		sessions: map[string]bool{tmuxName: true},
		captures: map[string]string{
			tmuxName: "  Allow Claude to run this command?\n\n  ❯ Allow\n    Allow once\n    Deny\n",
		},
	}
	tmuxClient := tmux.NewClient(tmux.WithCommandFactory(factory.factory))

	poller := NewTmuxStatusPoller(tracker, chatStore, nil, tmuxClient, claudeAgentClients(), zerolog.Nop())
	poller.Bootstrap(context.Background())

	entry := tracker.Get(agentSessionID)
	if entry == nil {
		t.Fatal("expected entry after bootstrap")
		return
	}
	if entry.Status != pb.ChatStatus_CHAT_STATUS_QUESTION {
		t.Errorf("expected QUESTION, got %v", entry.Status)
	}
}

// TestTmuxStatusPoller_Bootstrap_QuestionSuppressedReportsWorking proves that
// Bootstrap mirrors pollOnce's explicit WORKING branch for suppressed questions:
// when a tmux pane shows a question prompt but the transcript shows the user
// has already answered, Bootstrap must report WORKING (not IDLE) so the UI
// doesn't flash IDLE before the first poll corrects it.
func TestTmuxStatusPoller_Bootstrap_QuestionSuppressedReportsWorking(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping slow tmux status poller test in -short; run make test-bossd for coverage")
	}
	tmuxName := "boss-boot-suppress"
	agentSessionID := "claude-boot-suppress"
	sessionID := "sess-boot-suppress"
	worktreePath := "/tmp/boss-boot-suppress-wt"

	home := t.TempDir()
	t.Setenv("HOME", home)

	projectDir := home + "/.claude/projects/" + pathToProjectKey(worktreePath)
	if err := os.MkdirAll(projectDir, 0o700); err != nil {
		t.Fatalf("mkdir project: %v", err)
	}
	transcript := projectDir + "/" + agentSessionID + ".jsonl"
	userAnsweredFixture := `{"type":"assistant","message":{"role":"assistant","content":[{"type":"text","text":"proceed?"}]}}
{"type":"user","message":{"role":"user","content":"yes"}}
`
	if err := os.WriteFile(transcript, []byte(userAnsweredFixture), 0o600); err != nil {
		t.Fatalf("write transcript: %v", err)
	}

	chatStore := &mockChatStore{
		chats: map[string]*domain.AgentChat{
			agentSessionID: {AgentSessionID: agentSessionID, AgentName: "claude", SessionID: sessionID, TmuxSessionName: &tmuxName},
		},
	}
	sessionStore := &mockSessionStore{
		sessions: map[string]*models.Session{
			sessionID: {ID: sessionID, WorktreePath: worktreePath},
		},
	}

	factory := &mockTmuxFactory{
		sessions: map[string]bool{tmuxName: true},
		captures: map[string]string{
			tmuxName: "  Allow Claude to run this command?\n\n  ❯ Allow\n    Allow once\n    Deny\n",
		},
	}
	tmuxClient := tmux.NewClient(tmux.WithCommandFactory(factory.factory))

	tracker := NewTracker()
	poller := NewTmuxStatusPoller(tracker, chatStore, sessionStore, tmuxClient, claudeAgentClients(), zerolog.Nop())
	poller.Bootstrap(context.Background())

	entry := tracker.Get(agentSessionID)
	if entry == nil {
		t.Fatal("expected entry after bootstrap")
		return
	}
	if entry.Status != pb.ChatStatus_CHAT_STATUS_WORKING {
		t.Errorf("expected WORKING (question suppressed, user already answered), got %v", entry.Status)
	}
}

func TestTmuxStatusPoller_LastTurnIsUserUsesProviderSessionID(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping slow tmux status poller test in -short; run make test-bossd for coverage")
	}
	tmuxName := "boss-provider-status"
	providerSessionID := "codex-real-id"
	sessionID := "sess-provider-status"
	worktreePath := "/tmp/boss-provider-status-wt"

	chat := &domain.AgentChat{
		AgentSessionID:    "boss-chat-id",
		ProviderSessionID: &providerSessionID,
		AgentName:         "codex",
		SessionID:         sessionID,
		TmuxSessionName:   &tmuxName,
	}
	sessionStore := &mockSessionStore{sessions: map[string]*models.Session{
		sessionID: {ID: sessionID, WorktreePath: worktreePath},
	}}
	client := &codexRecordingClient{}
	poller := NewTmuxStatusPoller(NewTracker(), nil, sessionStore, nil, agent.NewClients(map[string]agent.RunnerClient{
		"codex": client,
	}), zerolog.Nop())

	paneShowsQuestion, _ := poller.questionState(context.Background(), chat, "codex question")
	if !paneShowsQuestion {
		t.Fatal("expected pane question prompt")
	}
	if client.lastTurnReq == nil {
		t.Fatal("expected LastTurnIsUser request")
	}
	if got := client.lastTurnReq.GetAgentSessionId(); got != "codex-real-id" {
		t.Fatalf("LastTurnIsUser AgentSessionId = %q, want codex-real-id", got)
	}
	if got := client.lastTurnReq.GetWorkDir(); got != worktreePath {
		t.Fatalf("LastTurnIsUser WorkDir = %q, want %q", got, worktreePath)
	}
}

func TestTmuxStatusPoller_Bootstrap_DeadSessionSkipped(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping slow tmux status poller test in -short; run make test-bossd for coverage")
	}
	tracker := NewTracker()
	tmuxName := "boss-boot-dead"
	agentSessionID := "claude-boot-dead"

	chatStore := &mockChatStore{
		chats: map[string]*domain.AgentChat{
			agentSessionID: {AgentSessionID: agentSessionID, AgentName: "claude", TmuxSessionName: &tmuxName},
		},
	}

	// Tmux session is NOT alive.
	factory := &mockTmuxFactory{
		sessions: map[string]bool{},
		captures: map[string]string{},
	}
	tmuxClient := tmux.NewClient(tmux.WithCommandFactory(factory.factory))

	poller := NewTmuxStatusPoller(tracker, chatStore, nil, tmuxClient, claudeAgentClients(), zerolog.Nop())
	poller.Bootstrap(context.Background())

	entry := tracker.Get(agentSessionID)
	if entry != nil {
		t.Errorf("expected no entry for dead session, got %v", entry.Status)
	}

	poller.mu.Lock()
	_, exists := poller.prevCaptures[agentSessionID]
	poller.mu.Unlock()
	if exists {
		t.Error("expected dead session to not be in prevCaptures")
	}
}

func TestTmuxStatusPoller_Bootstrap_NoChatsTmux(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping slow tmux status poller test in -short; run make test-bossd for coverage")
	}
	tracker := NewTracker()

	chatStore := &mockChatStore{
		chats: map[string]*domain.AgentChat{},
	}

	factory := &mockTmuxFactory{
		sessions: map[string]bool{},
		captures: map[string]string{},
	}
	tmuxClient := tmux.NewClient(tmux.WithCommandFactory(factory.factory))

	poller := NewTmuxStatusPoller(tracker, chatStore, nil, tmuxClient, claudeAgentClients(), zerolog.Nop())
	poller.Bootstrap(context.Background())

	// Should be a no-op — no entries in tracker or prevCaptures.
	poller.mu.Lock()
	captureCount := len(poller.prevCaptures)
	poller.mu.Unlock()
	if captureCount != 0 {
		t.Errorf("expected 0 captures, got %d", captureCount)
	}
}

// TestTmuxStatusPoller_QuestionSuppressedWhenUserAnswered proves the
// transcript-aware check: when HasQuestionPrompt matches the pane but the
// JSONL transcript's last meaningful turn is a user message, status is
// downgraded out of QUESTION and falls through to normal working detection.
func TestTmuxStatusPoller_QuestionSuppressedWhenUserAnswered(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping slow tmux status poller test in -short; run make test-bossd for coverage")
	}
	tmuxName := "boss-test-suppress"
	agentSessionID := "claude-suppress"
	sessionID := "sess-suppress"
	worktreePath := "/tmp/boss-test-suppress-wt"

	// Redirect os.UserHomeDir() to a per-test HOME so transcriptPath()
	// resolves under t.TempDir() rather than the real ~/.claude.
	home := t.TempDir()
	t.Setenv("HOME", home)

	// Write the JSONL fixture at the path Claude Code would use.
	projectDir := home + "/.claude/projects/" + pathToProjectKey(worktreePath)
	if err := os.MkdirAll(projectDir, 0o700); err != nil {
		t.Fatalf("mkdir project: %v", err)
	}
	transcript := projectDir + "/" + agentSessionID + ".jsonl"
	userAnsweredFixture := `{"type":"assistant","message":{"role":"assistant","content":[{"type":"text","text":"proceed?"}]}}
{"type":"user","message":{"role":"user","content":"yes"}}
`
	assistantQuestionFixture := `{"type":"user","message":{"role":"user","content":"start"}}
{"type":"assistant","message":{"role":"assistant","content":[{"type":"text","text":"proceed?"}]}}
`

	chatStore := &mockChatStore{
		chats: map[string]*domain.AgentChat{
			agentSessionID: {AgentSessionID: agentSessionID, AgentName: "claude", SessionID: sessionID, TmuxSessionName: &tmuxName},
		},
	}
	sessionStore := &mockSessionStore{
		sessions: map[string]*models.Session{
			sessionID: {ID: sessionID, WorktreePath: worktreePath},
		},
	}

	questionPane := "  Allow Claude to run this command?\n\n  ❯ Allow\n    Allow once\n    Deny\n"
	factory := &mockTmuxFactory{
		sessions: map[string]bool{tmuxName: true},
		captures: map[string]string{tmuxName: questionPane},
	}
	tmuxClient := tmux.NewClient(tmux.WithCommandFactory(factory.factory))

	// Case A: user has answered — transcript shows user last. Expect WORKING.
	if err := os.WriteFile(transcript, []byte(userAnsweredFixture), 0o600); err != nil {
		t.Fatalf("write transcript: %v", err)
	}
	tracker := NewTracker()
	poller := NewTmuxStatusPoller(tracker, chatStore, sessionStore, tmuxClient, claudeAgentClients(), zerolog.Nop())
	poller.RegisterChat(agentSessionID)
	poller.pollOnce(context.Background())

	if entry := tracker.Get(agentSessionID); entry == nil {
		t.Fatal("expected entry after poll")
	} else if entry.Status != pb.ChatStatus_CHAT_STATUS_WORKING {
		t.Errorf("expected WORKING (question suppressed, user just answered), got %v", entry.Status)
	}

	// Case B: assistant still pending — transcript shows assistant last. Expect QUESTION.
	if err := os.WriteFile(transcript, []byte(assistantQuestionFixture), 0o600); err != nil {
		t.Fatalf("write transcript: %v", err)
	}
	tracker2 := NewTracker()
	poller2 := NewTmuxStatusPoller(tracker2, chatStore, sessionStore, tmuxClient, claudeAgentClients(), zerolog.Nop())
	poller2.RegisterChat(agentSessionID)
	poller2.pollOnce(context.Background())

	if entry := tracker2.Get(agentSessionID); entry == nil {
		t.Fatal("expected entry after poll")
	} else if entry.Status != pb.ChatStatus_CHAT_STATUS_QUESTION {
		t.Errorf("expected QUESTION (assistant last), got %v", entry.Status)
	}

	// Case C (regression guard): question has been showing long enough that
	// prev.at is older than IdleThreshold, THEN the user answers. Without the
	// explicit WORKING branch for suppressed questions, the unchanged content
	// plus stale timestamp would drop us straight to IDLE.
	if err := os.WriteFile(transcript, []byte(userAnsweredFixture), 0o600); err != nil {
		t.Fatalf("write transcript: %v", err)
	}
	tracker3 := NewTracker()
	poller3 := NewTmuxStatusPoller(tracker3, chatStore, sessionStore, tmuxClient, claudeAgentClients(), zerolog.Nop())
	// Seed prevCaptures with the *same* question pane content but an old
	// timestamp — mirrors the "question was showing for a while" scenario.
	poller3.mu.Lock()
	poller3.prevCaptures[agentSessionID] = captureEntry{
		content: questionPane,
		at:      time.Now().Add(-2 * IdleThreshold),
	}
	poller3.mu.Unlock()
	poller3.pollOnce(context.Background())

	if entry := tracker3.Get(agentSessionID); entry == nil {
		t.Fatal("expected entry after poll")
	} else if entry.Status != pb.ChatStatus_CHAT_STATUS_WORKING {
		t.Errorf("expected WORKING after suppression with stale prev (not IDLE), got %v", entry.Status)
	}
}

// TestTmuxStatusPoller_StructuredSignalYieldsQuestion — a fresh pending record
// in the question-signal store drives QUESTION even though the pane content
// would NOT trip the regex detector (structured signal is primary, BOS-485).
func TestTmuxStatusPoller_StructuredSignalYieldsQuestion(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping slow tmux status poller test in -short; run make test-bossd for coverage")
	}
	tracker := NewTracker()
	tmuxName := "boss-test-structured"
	agentSessionID := "claude-structured"

	chatStore := &mockChatStore{
		chats: map[string]*domain.AgentChat{
			agentSessionID: {AgentSessionID: agentSessionID, AgentName: "claude", TmuxSessionName: &tmuxName},
		},
	}
	// Benign pane: the regex detector would NOT report a question here.
	fake := &claudeFakeClient{}
	if statusdetect.HasQuestionPrompt([]byte("just some normal output\n")) {
		t.Fatal("precondition failed: benign pane must not trip the question regex")
	}
	factory := &mockTmuxFactory{
		sessions: map[string]bool{tmuxName: true},
		captures: map[string]string{tmuxName: "just some normal output\n"},
	}
	tmuxClient := tmux.NewClient(tmux.WithCommandFactory(factory.factory))

	store := questionsignal.NewStore(time.Minute)
	store.SetPending(agentSessionID, "claude-notification")

	// sessions=nil so questionState surfaces the structured signal unsuppressed.
	poller := NewTmuxStatusPoller(tracker, chatStore, nil, tmuxClient,
		agent.NewClients(map[string]agent.RunnerClient{"claude": fake}), zerolog.Nop())
	poller.SetQuestionSignals(store)
	poller.RegisterChat(agentSessionID)
	poller.pollOnce(context.Background())

	if entry := tracker.Get(agentSessionID); entry == nil {
		t.Fatal("expected entry after poll")
	} else if entry.Status != pb.ChatStatus_CHAT_STATUS_QUESTION {
		t.Errorf("expected QUESTION from structured signal, got %v", entry.Status)
	}
	// Structured signal is primary: the regex detector must NOT have been the
	// decider (it wasn't consulted at all when a record is present).
	if got := fake.hasPromptCalls.Load(); got != 0 {
		t.Errorf("HasQuestionPrompt called %d times; structured signal should short-circuit the regex path", got)
	}
}

// Headless chats deliberately stay outside the tmux poller. Their question
// signals are read by Lifecycle.watchHeadlessRunStatus instead, so broadening
// the poller later cannot silently become the only headless read path.
func TestTmuxStatusPoller_TmuxlessChatWithSignalIsNotPolled(t *testing.T) {
	const agentSessionID = "headless-question"
	tracker := NewTracker()
	chatStore := &mockChatStore{chats: map[string]*domain.AgentChat{
		agentSessionID: {AgentSessionID: agentSessionID, AgentName: "opencode"},
	}}
	store := questionsignal.NewStore(time.Minute)
	store.SetPending(agentSessionID, "test")
	poller := NewTmuxStatusPoller(tracker, chatStore, nil, nil, nil, zerolog.Nop())
	poller.SetQuestionSignals(store)

	poller.pollOnce(context.Background())

	if entry := tracker.Get(agentSessionID); entry != nil {
		t.Errorf("tmux-less chat was unexpectedly polled: %+v", entry)
	}
	if !store.HasPending(agentSessionID) {
		t.Error("tmux poller unexpectedly cleared headless question signal")
	}
}

// TestTmuxStatusPoller_RegexFallbackWithStoreButNoSignal — with a store wired
// but NO pending record, questionState uses the regex path exactly as before:
// a question pane → QUESTION, and HasQuestionPrompt IS consulted.
func TestTmuxStatusPoller_RegexFallbackWithStoreButNoSignal(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping slow tmux status poller test in -short; run make test-bossd for coverage")
	}
	tracker := NewTracker()
	tmuxName := "boss-test-fallback"
	agentSessionID := "claude-fallback"

	chatStore := &mockChatStore{
		chats: map[string]*domain.AgentChat{
			agentSessionID: {AgentSessionID: agentSessionID, AgentName: "claude", TmuxSessionName: &tmuxName},
		},
	}
	fake := &claudeFakeClient{}
	factory := &mockTmuxFactory{
		sessions: map[string]bool{tmuxName: true},
		captures: map[string]string{tmuxName: "  Allow Claude to run this command?\n\n  ❯ Allow\n    Allow once\n    Deny\n"},
	}
	tmuxClient := tmux.NewClient(tmux.WithCommandFactory(factory.factory))

	store := questionsignal.NewStore(time.Minute) // empty — no record for this chat
	poller := NewTmuxStatusPoller(tracker, chatStore, nil, tmuxClient,
		agent.NewClients(map[string]agent.RunnerClient{"claude": fake}), zerolog.Nop())
	poller.SetQuestionSignals(store)
	poller.RegisterChat(agentSessionID)
	poller.pollOnce(context.Background())

	if entry := tracker.Get(agentSessionID); entry == nil {
		t.Fatal("expected entry after poll")
	} else if entry.Status != pb.ChatStatus_CHAT_STATUS_QUESTION {
		t.Errorf("expected QUESTION via regex fallback, got %v", entry.Status)
	}
	if got := fake.hasPromptCalls.Load(); got == 0 {
		t.Error("HasQuestionPrompt should be consulted when no structured record is present")
	}
}

// TestTmuxStatusPoller_StructuredSignalClearedOnUserAnswer — a pending record
// plus a transcript whose last real turn is the user clears the record and
// reports WORKING (suppressed), mirroring the regex reconcile.
func TestTmuxStatusPoller_StructuredSignalClearedOnUserAnswer(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping slow tmux status poller test in -short; run make test-bossd for coverage")
	}
	tmuxName := "boss-test-structclear"
	agentSessionID := "claude-structclear"
	sessionID := "sess-structclear"
	worktreePath := "/tmp/boss-test-structclear-wt"

	home := t.TempDir()
	t.Setenv("HOME", home)
	projectDir := home + "/.claude/projects/" + pathToProjectKey(worktreePath)
	if err := os.MkdirAll(projectDir, 0o700); err != nil {
		t.Fatalf("mkdir project: %v", err)
	}
	transcript := projectDir + "/" + agentSessionID + ".jsonl"
	userAnsweredFixture := `{"type":"assistant","message":{"role":"assistant","content":[{"type":"text","text":"proceed?"}]}}
{"type":"user","message":{"role":"user","content":"yes"}}
`
	if err := os.WriteFile(transcript, []byte(userAnsweredFixture), 0o600); err != nil {
		t.Fatalf("write transcript: %v", err)
	}

	chatStore := &mockChatStore{
		chats: map[string]*domain.AgentChat{
			agentSessionID: {AgentSessionID: agentSessionID, AgentName: "claude", SessionID: sessionID, TmuxSessionName: &tmuxName},
		},
	}
	sessionStore := &mockSessionStore{
		sessions: map[string]*models.Session{sessionID: {ID: sessionID, WorktreePath: worktreePath}},
	}
	// Benign pane so only the structured record could assert a question.
	factory := &mockTmuxFactory{
		sessions: map[string]bool{tmuxName: true},
		captures: map[string]string{tmuxName: "just some normal output\n"},
	}
	tmuxClient := tmux.NewClient(tmux.WithCommandFactory(factory.factory))

	store := questionsignal.NewStore(time.Minute)
	store.SetPending(agentSessionID, "claude-notification")

	tracker := NewTracker()
	poller := NewTmuxStatusPoller(tracker, chatStore, sessionStore, tmuxClient, claudeAgentClients(), zerolog.Nop())
	poller.SetQuestionSignals(store)
	poller.RegisterChat(agentSessionID)
	poller.pollOnce(context.Background())

	if entry := tracker.Get(agentSessionID); entry == nil {
		t.Fatal("expected entry after poll")
	} else if entry.Status != pb.ChatStatus_CHAT_STATUS_WORKING {
		t.Errorf("expected WORKING (user answered, question suppressed), got %v", entry.Status)
	}
	if _, ok := store.Get(agentSessionID); ok {
		t.Error("pending record should have been cleared once the user answered")
	}
}

// TestTmuxStatusPoller_StaleSignalAgesOut — a pending record older than the
// store TTL no longer asserts a question; the poller falls back to the regex
// path (benign pane → not QUESTION).
func TestTmuxStatusPoller_StaleSignalAgesOut(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping slow tmux status poller test in -short; run make test-bossd for coverage")
	}
	tracker := NewTracker()
	tmuxName := "boss-test-stale"
	agentSessionID := "claude-stale"

	chatStore := &mockChatStore{
		chats: map[string]*domain.AgentChat{
			agentSessionID: {AgentSessionID: agentSessionID, AgentName: "claude", TmuxSessionName: &tmuxName},
		},
	}
	factory := &mockTmuxFactory{
		sessions: map[string]bool{tmuxName: true},
		captures: map[string]string{tmuxName: "just some normal output\n"},
	}
	tmuxClient := tmux.NewClient(tmux.WithCommandFactory(factory.factory))

	// Controllable clock: record is set at t0, then time jumps past the TTL.
	clk := &pollerFakeClock{t: time.Unix(1000, 0)}
	store := questionsignal.NewStoreWithClock(30*time.Second, clk.now)
	store.SetPending(agentSessionID, "claude-notification")
	clk.advance(time.Hour) // well past TTL

	poller := NewTmuxStatusPoller(tracker, chatStore, nil, tmuxClient, claudeAgentClients(), zerolog.Nop())
	poller.SetQuestionSignals(store)
	poller.RegisterChat(agentSessionID)
	poller.pollOnce(context.Background())

	if entry := tracker.Get(agentSessionID); entry == nil {
		t.Fatal("expected entry after poll")
	} else if entry.Status == pb.ChatStatus_CHAT_STATUS_QUESTION {
		t.Error("stale (aged-out) record should not assert QUESTION")
	}
}

// pollerFakeClock is a monotonic test clock for the TTL age-out test.
type pollerFakeClock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *pollerFakeClock) now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *pollerFakeClock) advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(d)
}

// recordingAgentClient is a per-test fake that records every HasQuestionPrompt
// call so the dispatch test can prove pollOnce routes by chat.AgentName.
// Returns the configured response without actually inspecting pane content.
type recordingAgentClient struct {
	name              string
	hasPromptResponse bool
	hasPromptCalls    atomic.Int64
}

func (c *recordingAgentClient) GetInfo(context.Context) (*pb.PluginInfo, error) {
	return &pb.PluginInfo{Name: c.name}, nil
}
func (c *recordingAgentClient) StartAgentRun(context.Context, *pb.StartAgentRunRequest) (*pb.StartAgentRunResponse, error) {
	return &pb.StartAgentRunResponse{}, nil
}
func (c *recordingAgentClient) StopRun(context.Context, *pb.StopAgentRunRequest) (*pb.StopAgentRunResponse, error) {
	return &pb.StopAgentRunResponse{}, nil
}
func (c *recordingAgentClient) IsRunning(context.Context, *pb.IsAgentRunningRequest) (*pb.IsAgentRunningResponse, error) {
	return &pb.IsAgentRunningResponse{}, nil
}
func (c *recordingAgentClient) ExitStatus(context.Context, *pb.AgentExitStatusRequest) (*pb.AgentExitStatusResponse, error) {
	return &pb.AgentExitStatusResponse{}, nil
}
func (c *recordingAgentClient) ConfigureFinalizeHook(context.Context, *pb.ConfigureFinalizeHookRequest) (*pb.ConfigureFinalizeHookResponse, error) {
	return &pb.ConfigureFinalizeHookResponse{}, nil
}
func (c *recordingAgentClient) RemoveAgentRunHook(context.Context, *pb.RemoveAgentRunHookRequest) (*pb.RemoveAgentRunHookResponse, error) {
	return &pb.RemoveAgentRunHookResponse{IsSupported: true}, nil
}
func (c *recordingAgentClient) BuildInteractiveCommand(context.Context, *pb.BuildInteractiveCommandRequest) (*pb.BuildInteractiveCommandResponse, error) {
	return &pb.BuildInteractiveCommandResponse{}, nil
}
func (c *recordingAgentClient) ResolveInteractiveSessionID(context.Context, *pb.ResolveInteractiveSessionIDRequest) (*pb.ResolveInteractiveSessionIDResponse, error) {
	return &pb.ResolveInteractiveSessionIDResponse{}, nil
}
func (c *recordingAgentClient) ListIgnoredDirtyFiles(context.Context, *pb.ListIgnoredDirtyFilesRequest) (*pb.ListIgnoredDirtyFilesResponse, error) {
	return &pb.ListIgnoredDirtyFilesResponse{}, nil
}
func (c *recordingAgentClient) SuggestPRTitle(context.Context, *pb.SuggestPRTitleRequest) (*pb.SuggestPRTitleResponse, error) {
	return &pb.SuggestPRTitleResponse{}, nil
}

func (c *recordingAgentClient) GetChatTitle(context.Context, *pb.GetChatTitleRequest) (*pb.GetChatTitleResponse, error) {
	return &pb.GetChatTitleResponse{}, nil
}
func (c *recordingAgentClient) HasQuestionPrompt(_ context.Context, _ *pb.HasQuestionPromptRequest) (*pb.HasQuestionPromptResponse, error) {
	c.hasPromptCalls.Add(1)
	return &pb.HasQuestionPromptResponse{HasPrompt: c.hasPromptResponse}, nil
}
func (c *recordingAgentClient) DetectUsageLimit(context.Context, *pb.DetectUsageLimitRequest) (*pb.DetectUsageLimitResponse, error) {
	return &pb.DetectUsageLimitResponse{}, nil
}
func (c *recordingAgentClient) ProbeRateLimit(context.Context, *pb.ProbeRateLimitRequest) (*pb.ProbeRateLimitResponse, error) {
	return &pb.ProbeRateLimitResponse{}, nil
}
func (c *recordingAgentClient) HasWorkingIndicator(_ context.Context, _ *pb.HasWorkingIndicatorRequest) (*pb.HasWorkingIndicatorResponse, error) {
	return &pb.HasWorkingIndicatorResponse{}, nil
}
func (c *recordingAgentClient) LastTurnIsUser(context.Context, *pb.LastTurnIsUserRequest) (*pb.LastTurnIsUserResponse, error) {
	return &pb.LastTurnIsUserResponse{}, nil
}
func (c *recordingAgentClient) TranscriptExists(context.Context, *pb.TranscriptExistsRequest) (*pb.TranscriptExistsResponse, error) {
	return &pb.TranscriptExistsResponse{}, nil
}
func (c *recordingAgentClient) ReadTranscript(context.Context, *pb.ReadTranscriptRequest) (*pb.ReadTranscriptResponse, error) {
	return &pb.ReadTranscriptResponse{}, nil
}
func (c *recordingAgentClient) RotationCapability(context.Context, *pb.RotationCapabilityRequest) (*pb.RotationCapabilityResponse, error) {
	return &pb.RotationCapabilityResponse{}, nil
}
func (c *recordingAgentClient) MaterializeAgentAccount(context.Context, *pb.MaterializeAgentAccountRequest) (*pb.MaterializeAgentAccountResponse, error) {
	return &pb.MaterializeAgentAccountResponse{}, nil
}

// TestPollOnceDispatchesQuestionPromptByAgent proves pollOnce routes
// HasQuestionPrompt to the AgentRunnerClient registered under each chat's
// AgentName — the per-agent dispatch that lets the daemon stay agnostic to
// claude/codex pane formats. With two clients in the registry and two chats
// (one per agent), each client's HasQuestionPrompt should fire exactly once.
func TestPollOnceDispatchesQuestionPromptByAgent(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping slow tmux status poller test in -short; run make test-bossd for coverage")
	}
	t.Parallel()

	claudeName := "boss-dispatch-claude"
	codexName := "boss-dispatch-codex"
	claudeAgentSessionID := "claude-dispatch"
	codexAgentSessionID := "codex-dispatch"

	chatStore := &mockChatStore{
		chats: map[string]*domain.AgentChat{
			claudeAgentSessionID: {AgentSessionID: claudeAgentSessionID, AgentName: "claude", TmuxSessionName: &claudeName},
			codexAgentSessionID:  {AgentSessionID: codexAgentSessionID, AgentName: "codex", TmuxSessionName: &codexName},
		},
	}

	factory := &mockTmuxFactory{
		sessions: map[string]bool{claudeName: true, codexName: true},
		captures: map[string]string{
			claudeName: "any pane content — recording client decides",
			codexName:  "any pane content — recording client decides",
		},
	}
	tmuxClient := tmux.NewClient(tmux.WithCommandFactory(factory.factory))

	claudeClient := &recordingAgentClient{name: "claude"}
	codexClient := &recordingAgentClient{name: "codex"}

	clients := agent.NewClients(map[string]agent.RunnerClient{
		"claude": claudeClient,
		"codex":  codexClient,
	})

	tracker := NewTracker()
	poller := NewTmuxStatusPoller(tracker, chatStore, nil, tmuxClient, clients, zerolog.Nop())
	poller.RegisterChat(claudeAgentSessionID)
	poller.RegisterChat(codexAgentSessionID)
	poller.pollOnce(context.Background())

	if got := claudeClient.hasPromptCalls.Load(); got != 1 {
		t.Errorf("claude HasQuestionPrompt calls = %d, want 1", got)
	}
	if got := codexClient.hasPromptCalls.Load(); got != 1 {
		t.Errorf("codex HasQuestionPrompt calls = %d, want 1", got)
	}
}

// TestPollOnceMissingAgentClientFallsThroughToIdle proves a chat referencing
// an unloaded agent name still gets a status update (not a panic, not a
// stuck IDLE-forever loop). The pane is treated as not-a-question, so the
// chat falls through to working/idle detection based on capture diffs.
func TestPollOnceMissingAgentClientFallsThroughToIdle(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping slow tmux status poller test in -short; run make test-bossd for coverage")
	}
	t.Parallel()
	tracker := NewTracker()
	tmuxName := "boss-missing-agent"
	agentSessionID := "ghost-1"

	chatStore := &mockChatStore{
		chats: map[string]*domain.AgentChat{
			agentSessionID: {AgentSessionID: agentSessionID, AgentName: "ghost", TmuxSessionName: &tmuxName},
		},
	}
	factory := &mockTmuxFactory{
		sessions: map[string]bool{tmuxName: true},
		captures: map[string]string{tmuxName: "stable content"},
	}
	tmuxClient := tmux.NewClient(tmux.WithCommandFactory(factory.factory))

	poller := NewTmuxStatusPoller(tracker, chatStore, nil, tmuxClient, claudeAgentClients(), zerolog.Nop())
	poller.RegisterChat(agentSessionID)
	// Seed prev capture so the unchanged-content path triggers IDLE.
	poller.mu.Lock()
	poller.prevCaptures[agentSessionID] = captureEntry{
		content: "stable content",
		at:      time.Now().Add(-2 * IdleThreshold),
	}
	poller.mu.Unlock()

	poller.pollOnce(context.Background())

	entry := tracker.Get(agentSessionID)
	if entry == nil {
		t.Fatal("expected entry after poll")
		return
	}
	if entry.Status != pb.ChatStatus_CHAT_STATUS_IDLE {
		t.Errorf("expected IDLE for chat with missing agent client, got %v", entry.Status)
	}
}

func TestTmuxStatusPoller_AuthFailedDetected(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping slow tmux status poller test in -short; run make test-bossd for coverage")
	}
	tracker := NewTracker()
	tmuxName := "boss-test-authfail"
	agentSessionID := "claude-auth"

	chatStore := &mockChatStore{
		chats: map[string]*domain.AgentChat{
			agentSessionID: {AgentSessionID: agentSessionID, AgentName: "claude", TmuxSessionName: &tmuxName},
		},
	}

	factory := &mockTmuxFactory{
		sessions: map[string]bool{tmuxName: true},
		captures: map[string]string{
			tmuxName: "Invalid API key · Please run /login\n❯ \n",
		},
	}
	tmuxClient := tmux.NewClient(tmux.WithCommandFactory(factory.factory))

	poller := NewTmuxStatusPoller(tracker, chatStore, nil, tmuxClient, claudeAgentClients(), zerolog.Nop())
	poller.RegisterChat(agentSessionID)
	poller.pollOnce(context.Background())
	if tracker.AuthFailed(agentSessionID) {
		t.Fatal("auth-failed marker surfaced after one login-required poll, want debounced")
	}
	poller.pollOnce(context.Background())

	if !tracker.AuthFailed(agentSessionID) {
		t.Error("expected auth-failed marker after two consecutive login-required polls")
	}
}

func TestTmuxStatusPoller_AuthFailedClearedOnNormalOutput(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping slow tmux status poller test in -short; run make test-bossd for coverage")
	}
	tracker := NewTracker()
	tmuxName := "boss-test-authclear"
	agentSessionID := "claude-clear"
	// Pre-seed a stale auth marker; a normal pane must clear it.
	tracker.SetAuthFailed(agentSessionID, true)
	tracker.SetAuthFailed(agentSessionID, true)

	chatStore := &mockChatStore{
		chats: map[string]*domain.AgentChat{
			agentSessionID: {AgentSessionID: agentSessionID, AgentName: "claude", TmuxSessionName: &tmuxName},
		},
	}

	factory := &mockTmuxFactory{
		sessions: map[string]bool{tmuxName: true},
		captures: map[string]string{
			tmuxName: "Working on some code changes...",
		},
	}
	tmuxClient := tmux.NewClient(tmux.WithCommandFactory(factory.factory))

	poller := NewTmuxStatusPoller(tracker, chatStore, nil, tmuxClient, claudeAgentClients(), zerolog.Nop())
	poller.RegisterChat(agentSessionID)
	poller.pollOnce(context.Background())

	if tracker.AuthFailed(agentSessionID) {
		t.Error("expected auth-failed marker cleared after a normal pane")
	}
}

// TestBoundedTail covers the BOS-477 tail bounding: short input is unchanged,
// long input is truncated to <= cap and starts at a whole-line boundary.
func TestBoundedTail(t *testing.T) {
	if got := boundedTail("short line\n", 4096); got != "short line\n" {
		t.Fatalf("short input mutated: %q", got)
	}

	// Build > cap of many short lines; the tail must be <= cap and not begin
	// mid-line (i.e. its first line equals a whole original line).
	var sb strings.Builder
	for i := 0; i < 5000; i++ {
		fmt.Fprintf(&sb, "line-number-%05d\n", i)
	}
	got := boundedTail(sb.String(), 4096)
	if len(got) > 4096 {
		t.Fatalf("boundedTail len = %d, want <= 4096", len(got))
	}
	first := got
	if nl := strings.IndexByte(got, '\n'); nl >= 0 {
		first = got[:nl]
	}
	if !strings.HasPrefix(first, "line-number-") || len(first) != len("line-number-00000") {
		t.Fatalf("tail begins mid-line: first line = %q", first)
	}
}

// TestTmuxStatusPoller_TransientAPIErrorDetected covers the BOS-518 detect path:
// a pane whose turn ended on a 5xx API-error banner must set the marker from the
// same capture the poller already took for status.
func TestTmuxStatusPoller_TransientAPIErrorDetected(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping slow tmux status poller test in -short; run make test-bossd for coverage")
	}
	tracker := NewTracker()
	tmuxName := "boss-test-transient"
	agentSessionID := "claude-transient"

	chatStore := &mockChatStore{
		chats: map[string]*domain.AgentChat{
			agentSessionID: {AgentSessionID: agentSessionID, AgentName: "claude", TmuxSessionName: &tmuxName},
		},
	}

	factory := &mockTmuxFactory{
		sessions: map[string]bool{tmuxName: true},
		captures: map[string]string{
			tmuxName: "⏺ Reading the file...\n\nAPI Error: 502 Bad Gateway\n\n❯ \n",
		},
	}
	tmuxClient := tmux.NewClient(tmux.WithCommandFactory(factory.factory))

	poller := NewTmuxStatusPoller(tracker, chatStore, nil, tmuxClient, claudeAgentClients(), zerolog.Nop())
	poller.RegisterChat(agentSessionID)
	poller.pollOnce(context.Background())

	if !tracker.TransientAPIError(agentSessionID) {
		t.Error("expected transient-API-error marker after polling a 502 banner pane")
	}
}

// TestTmuxStatusPoller_TransientAPIErrorClearedOnNormalOutput proves the marker
// self-clears the moment the pane no longer ends on the banner (e.g. the agent
// retried and moved on), so a stale flag can never trigger an auto-resume.
func TestTmuxStatusPoller_TransientAPIErrorClearedOnNormalOutput(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping slow tmux status poller test in -short; run make test-bossd for coverage")
	}
	tracker := NewTracker()
	tmuxName := "boss-test-transient-clear"
	agentSessionID := "claude-transient-clear"
	// Pre-seed the marker; a healthy pane must clear it.
	tracker.SetTransientAPIError(agentSessionID, true)

	chatStore := &mockChatStore{
		chats: map[string]*domain.AgentChat{
			agentSessionID: {AgentSessionID: agentSessionID, AgentName: "claude", TmuxSessionName: &tmuxName},
		},
	}

	factory := &mockTmuxFactory{
		sessions: map[string]bool{tmuxName: true},
		captures: map[string]string{
			tmuxName: "Working on some code changes...",
		},
	}
	tmuxClient := tmux.NewClient(tmux.WithCommandFactory(factory.factory))

	poller := NewTmuxStatusPoller(tracker, chatStore, nil, tmuxClient, claudeAgentClients(), zerolog.Nop())
	poller.RegisterChat(agentSessionID)
	poller.pollOnce(context.Background())

	if tracker.TransientAPIError(agentSessionID) {
		t.Error("expected transient-API-error marker cleared after a healthy pane")
	}
}

// TestTmuxStatusPoller_TransientAPIErrorClearedWhenSessionGone covers the STOPPED
// path: a chat whose tmux session vanished can't be resumed from a banner it is
// no longer showing, so the marker must be cleared alongside the auth marker.
func TestTmuxStatusPoller_TransientAPIErrorClearedWhenSessionGone(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping slow tmux status poller test in -short; run make test-bossd for coverage")
	}
	tracker := NewTracker()
	tmuxName := "boss-test-transient-gone"
	agentSessionID := "claude-transient-gone"
	tracker.SetTransientAPIError(agentSessionID, true)

	chatStore := &mockChatStore{
		chats: map[string]*domain.AgentChat{
			agentSessionID: {AgentSessionID: agentSessionID, AgentName: "claude", TmuxSessionName: &tmuxName},
		},
	}

	factory := &mockTmuxFactory{
		sessions: map[string]bool{},
		captures: map[string]string{},
	}
	tmuxClient := tmux.NewClient(tmux.WithCommandFactory(factory.factory))

	poller := NewTmuxStatusPoller(tracker, chatStore, nil, tmuxClient, claudeAgentClients(), zerolog.Nop())
	poller.RegisterChat(agentSessionID)
	poller.pollOnce(context.Background())

	if tracker.TransientAPIError(agentSessionID) {
		t.Error("expected transient-API-error marker cleared when the tmux session is gone")
	}
}

// --- BOS-667: agent-stalled progress-liveness detection ---
//
// The poller asks the chat's runner "when did this agent last make semantic
// progress, and what is it waiting on?" on the SAME 3 s tick that already
// captures the pane, and marks the chat stalled when the answer is stale for
// its phase. Pane content cannot answer this: an animated spinner is a genuine
// pane change, which is exactly why the observed 33.8-minute silent stall read
// as WORKING throughout.
//
// Two invariants these tests exist to hold:
//
//   - Fail open. known=false, an RPC error, an Unimplemented runner, and a
//     runner that does not carry the RPC at all must ALL raise nothing. A false
//     "your session is dead" banner on a healthy long build is worse than the
//     bug being fixed.
//   - Claimed-working gate. AWAITING_MODEL is emitted both for a model request
//     in flight AND for a genuine user turn the agent has not answered yet —
//     the two are indistinguishable in a single transcript record. A chat a
//     human just typed into therefore sits in AWAITING_MODEL indefinitely, so
//     the phase alone must never raise the marker.

const (
	stallChatID    = "stall-chat"
	stallSessionID = "stall-sess"
	stallTmuxName  = "boss-stall"
	stallWorktree  = "/tmp/stall-worktree"
	stallPane      = "thinking about it"
)

// progressProbeClient is a claude runner fake that also answers the optional
// ProbeProgressLiveness RPC. It can report any phase, known=false, or an error,
// which is the full matrix the poller must handle.
type progressProbeClient struct {
	claudeFakeClient

	mu             sync.Mutex
	phase          pb.AgentProgressPhase
	lastProgressAt time.Time
	known          bool
	err            error

	probeCalls atomic.Int64
	lastReq    atomic.Pointer[pb.ProbeProgressLivenessRequest]
}

func (c *progressProbeClient) ProbeProgressLiveness(_ context.Context, req *pb.ProbeProgressLivenessRequest) (*pb.ProbeProgressLivenessResponse, error) {
	c.probeCalls.Add(1)
	c.lastReq.Store(&pb.ProbeProgressLivenessRequest{
		WorkDir:        req.GetWorkDir(),
		AgentSessionId: req.GetAgentSessionId(),
	})
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.err != nil {
		return nil, c.err
	}
	resp := &pb.ProbeProgressLivenessResponse{Phase: c.phase, IsKnown: c.known}
	if !c.lastProgressAt.IsZero() {
		resp.LastProgressAt = timestamppb.New(c.lastProgressAt)
	}
	return resp, nil
}

// setProgress swaps what the next probe reports, so a test can drive "progress
// resumed" between two ticks of the same poller.
func (c *progressProbeClient) setProgress(phase pb.AgentProgressPhase, at time.Time, known bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.phase, c.lastProgressAt, c.known, c.err = phase, at, known, nil
}

// newStallPoller builds a single-chat poller wired to client. The chat is
// claimed-working on the first tick (a fresh capture always reads as changed
// content, which is the WORKING branch).
func newStallPoller(client agent.RunnerClient) (*Tracker, *TmuxStatusPoller, *mockTmuxFactory) {
	tracker := NewTracker()
	tmuxName := stallTmuxName
	chatStore := &mockChatStore{
		chats: map[string]*domain.AgentChat{
			stallChatID: {
				SessionID:       stallSessionID,
				AgentSessionID:  stallChatID,
				AgentName:       "claude",
				TmuxSessionName: &tmuxName,
			},
		},
	}
	sessionStore := &mockSessionStore{
		sessions: map[string]*models.Session{
			stallSessionID: {ID: stallSessionID, WorktreePath: stallWorktree},
		},
	}
	factory := &mockTmuxFactory{
		sessions: map[string]bool{tmuxName: true},
		captures: map[string]string{tmuxName: stallPane},
	}
	poller := NewTmuxStatusPoller(
		tracker,
		chatStore,
		sessionStore,
		tmux.NewClient(tmux.WithCommandFactory(factory.factory)),
		agent.NewClients(map[string]agent.RunnerClient{"claude": client}),
		zerolog.Nop(),
	)
	return tracker, poller, factory
}

func TestTmuxStatusPoller_ProgressStallPerPhaseThresholds(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping slow tmux status poller test in -short; run make test-bossd for coverage")
	}
	tests := []struct {
		name        string
		phase       pb.AgentProgressPhase
		sinceProgre time.Duration
		wantStalled bool
	}{
		{
			// The observed incident: a trailing tool_result and then 34 minutes
			// of nothing while the pane spinner kept animating.
			name:        "awaiting model past its tight threshold is stalled",
			phase:       pb.AgentProgressPhase_AGENT_PROGRESS_PHASE_AWAITING_MODEL,
			sinceProgre: 34 * time.Minute,
			wantStalled: true,
		},
		{
			name:        "awaiting model inside its tight threshold is not stalled",
			phase:       pb.AgentProgressPhase_AGENT_PROGRESS_PHASE_AWAITING_MODEL,
			sinceProgre: 2 * time.Minute,
			wantStalled: false,
		},
		{
			// A 20-minute `make test-all` writes nothing to the transcript until
			// it returns. Flagging it would be the expensive false positive.
			name:        "executing tool inside its generous threshold is not stalled",
			phase:       pb.AgentProgressPhase_AGENT_PROGRESS_PHASE_EXECUTING_TOOL,
			sinceProgre: 20 * time.Minute,
			wantStalled: false,
		},
		{
			name:        "executing tool past its generous threshold is stalled",
			phase:       pb.AgentProgressPhase_AGENT_PROGRESS_PHASE_EXECUTING_TOOL,
			sinceProgre: 50 * time.Minute,
			wantStalled: true,
		},
		{
			name:        "idle phase is never stalled however old",
			phase:       pb.AgentProgressPhase_AGENT_PROGRESS_PHASE_IDLE,
			sinceProgre: 6 * time.Hour,
			wantStalled: false,
		},
		{
			name:        "unspecified phase is never stalled however old",
			phase:       pb.AgentProgressPhase_AGENT_PROGRESS_PHASE_UNSPECIFIED,
			sinceProgre: 6 * time.Hour,
			wantStalled: false,
		},
		{
			name:        "unknown phase is never stalled however old",
			phase:       pb.AgentProgressPhase_AGENT_PROGRESS_PHASE_UNKNOWN,
			sinceProgre: 6 * time.Hour,
			wantStalled: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client := &progressProbeClient{}
			client.setProgress(tt.phase, time.Now().Add(-tt.sinceProgre), true)
			tracker, poller, _ := newStallPoller(client)

			poller.pollOnce(context.Background())

			if got := tracker.Stalled(stallChatID); got != tt.wantStalled {
				t.Fatalf("Stalled = %v, want %v", got, tt.wantStalled)
			}
			if entry := tracker.Get(stallChatID); entry == nil || entry.Status != pb.ChatStatus_CHAT_STATUS_WORKING {
				t.Fatalf("chat entry = %+v, want status WORKING — the stall marker must not alter the status", entry)
			}
			if client.probeCalls.Load() != 1 {
				t.Fatalf("ProbeProgressLiveness calls = %d, want 1 (one probe per tick)", client.probeCalls.Load())
			}
			if req := client.lastReq.Load(); req.GetWorkDir() != stallWorktree || req.GetAgentSessionId() != stallChatID {
				t.Fatalf("probe request = {%q, %q}, want {%q, %q}", req.GetWorkDir(), req.GetAgentSessionId(), stallWorktree, stallChatID)
			}
		})
	}
}

// TestTmuxStatusPoller_TurnEndingInAPIRequest drives the poller with the
// answer the claude runner gives for the tail every live turn writes after a
// tool result (`tool_result, api-request-blob, api-request`): AWAITING_MODEL,
// dated by the api-request. Before the runner learned that record it answered
// known=false for this tail, and no stall could ever be raised.
func TestTmuxStatusPoller_TurnEndingInAPIRequest(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping slow tmux status poller test in -short; run make test-bossd for coverage")
	}
	tests := []struct {
		name        string
		requestAge  time.Duration
		wantStalled bool
	}{
		{name: "a request the model never answered is stalled", requestAge: 6 * time.Minute, wantStalled: true},
		{name: "a request still inside its round-trip is not stalled", requestAge: 30 * time.Second, wantStalled: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client := &progressProbeClient{}
			client.setProgress(pb.AgentProgressPhase_AGENT_PROGRESS_PHASE_AWAITING_MODEL, time.Now().Add(-tt.requestAge), true)
			tracker, poller, _ := newStallPoller(client)

			poller.pollOnce(context.Background())

			if got := tracker.Stalled(stallChatID); got != tt.wantStalled {
				t.Fatalf("Stalled = %v, want %v", got, tt.wantStalled)
			}
		})
	}
}

// TestTmuxStatusPoller_UnknownProgressFailsOpenAndRaisesNoStall asserts the
// FAIL-OPEN direction: every way the progress signal can be unavailable must
// leave the chat unflagged. The name and the assertion agree deliberately —
// each case wants Stalled == false.
func TestTmuxStatusPoller_UnknownProgressFailsOpenAndRaisesNoStall(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping slow tmux status poller test in -short; run make test-bossd for coverage")
	}
	// Old enough that any threshold would fire if the signal were trusted.
	staleAt := time.Now().Add(-6 * time.Hour)

	tests := []struct {
		name   string
		client func() agent.RunnerClient
	}{
		{
			name: "runner reports known=false",
			client: func() agent.RunnerClient {
				c := &progressProbeClient{}
				c.setProgress(pb.AgentProgressPhase_AGENT_PROGRESS_PHASE_AWAITING_MODEL, staleAt, false)
				return c
			},
		},
		{
			name: "runner returns an error",
			client: func() agent.RunnerClient {
				c := &progressProbeClient{}
				c.setProgress(pb.AgentProgressPhase_AGENT_PROGRESS_PHASE_AWAITING_MODEL, staleAt, true)
				c.mu.Lock()
				c.err = fmt.Errorf("transcript unreadable")
				c.mu.Unlock()
				return c
			},
		},
		{
			name: "runner returns Unimplemented",
			client: func() agent.RunnerClient {
				c := &progressProbeClient{}
				c.setProgress(pb.AgentProgressPhase_AGENT_PROGRESS_PHASE_AWAITING_MODEL, staleAt, true)
				c.mu.Lock()
				c.err = grpcstatus.Error(codes.Unimplemented, "ProbeProgressLiveness not implemented")
				c.mu.Unlock()
				return c
			},
		},
		{
			// A runner binary predating the RPC does not satisfy the optional
			// prober interface at all — the type assertion, not the wire, is
			// what fails here.
			name:   "runner does not carry the RPC",
			client: func() agent.RunnerClient { return &claudeFakeClient{} },
		},
		{
			// known=true with no timestamp is a malformed answer; treat it as
			// no answer rather than as "last progress at the zero time".
			name: "runner reports known but omits the timestamp",
			client: func() agent.RunnerClient {
				c := &progressProbeClient{}
				c.setProgress(pb.AgentProgressPhase_AGENT_PROGRESS_PHASE_AWAITING_MODEL, time.Time{}, true)
				return c
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tracker, poller, _ := newStallPoller(tt.client())

			poller.pollOnce(context.Background())

			if tracker.Stalled(stallChatID) {
				t.Fatal("Stalled = true, want false — an unavailable progress signal must fail open and raise nothing")
			}
		})
	}
}

// TestTmuxStatusPoller_NotClaimedWorkingIsNeverStalled guards the contract fact
// that AWAITING_MODEL is also what a genuinely idle chat reports once a human
// has typed a prompt into it. Without the claimed-working gate every idle chat
// older than five minutes would raise a false "session dead" banner.
func TestTmuxStatusPoller_NotClaimedWorkingIsNeverStalled(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping slow tmux status poller test in -short; run make test-bossd for coverage")
	}
	client := &progressProbeClient{}
	client.setProgress(pb.AgentProgressPhase_AGENT_PROGRESS_PHASE_AWAITING_MODEL, time.Now().Add(-34*time.Minute), true)
	tracker, poller, _ := newStallPoller(client)

	// Seed an unchanged capture older than IdleThreshold so this tick resolves
	// to IDLE rather than WORKING.
	poller.mu.Lock()
	poller.prevCaptures[stallChatID] = captureEntry{content: stallPane, at: time.Now().Add(-IdleThreshold - time.Second)}
	poller.mu.Unlock()

	poller.pollOnce(context.Background())

	if entry := tracker.Get(stallChatID); entry == nil || entry.Status != pb.ChatStatus_CHAT_STATUS_IDLE {
		t.Fatalf("chat entry = %+v, want status IDLE for this fixture", entry)
	}
	if tracker.Stalled(stallChatID) {
		t.Fatal("Stalled = true for an IDLE chat, want false — a stall requires the chat to claim it is working")
	}
}

func TestTmuxStatusPoller_StalledMarkerClearedWhenProgressResumes(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping slow tmux status poller test in -short; run make test-bossd for coverage")
	}
	client := &progressProbeClient{}
	client.setProgress(pb.AgentProgressPhase_AGENT_PROGRESS_PHASE_AWAITING_MODEL, time.Now().Add(-34*time.Minute), true)
	tracker, poller, _ := newStallPoller(client)

	poller.pollOnce(context.Background())
	if !tracker.Stalled(stallChatID) {
		t.Fatal("Stalled = false after a stale AWAITING_MODEL tick, want true")
	}

	// The model answered: the transcript grew, so the next probe reports fresh
	// progress and the marker must drop on the very next tick.
	client.setProgress(pb.AgentProgressPhase_AGENT_PROGRESS_PHASE_EXECUTING_TOOL, time.Now(), true)

	poller.pollOnce(context.Background())
	if tracker.Stalled(stallChatID) {
		t.Fatal("Stalled = true after progress resumed, want false")
	}
}

// TestTmuxStatusPoller_StalledMarkerDebouncedAcrossIdenticalTicks mirrors the
// onAuthChange debounce test: the poller calls SetStalled on every 3 s tick, so
// only the effective-state transitions may reach the reverse stream.
func TestTmuxStatusPoller_StalledMarkerDebouncedAcrossIdenticalTicks(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping slow tmux status poller test in -short; run make test-bossd for coverage")
	}
	client := &progressProbeClient{}
	client.setProgress(pb.AgentProgressPhase_AGENT_PROGRESS_PHASE_AWAITING_MODEL, time.Now().Add(-34*time.Minute), true)
	tracker, poller, _ := newStallPoller(client)

	var fires atomic.Int64
	tracker.SetOnStalledChange(func(string) { fires.Add(1) })

	for range 4 {
		poller.pollOnce(context.Background())
	}
	if got := fires.Load(); got != 1 {
		t.Fatalf("onStalledChange fires across 4 identical stalled ticks = %d, want 1", got)
	}
	if !tracker.Stalled(stallChatID) {
		t.Fatal("Stalled = false, want true")
	}

	client.setProgress(pb.AgentProgressPhase_AGENT_PROGRESS_PHASE_EXECUTING_TOOL, time.Now(), true)
	for range 3 {
		poller.pollOnce(context.Background())
	}
	if got := fires.Load(); got != 2 {
		t.Fatalf("onStalledChange fires after recovery = %d, want 2 (one set, one clear)", got)
	}
}

func TestTmuxStatusPoller_StallThresholdsAreConfigurable(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping slow tmux status poller test in -short; run make test-bossd for coverage")
	}
	client := &progressProbeClient{}
	// Well inside the 5-minute default, so only a tightened threshold can flag it.
	client.setProgress(pb.AgentProgressPhase_AGENT_PROGRESS_PHASE_AWAITING_MODEL, time.Now().Add(-90*time.Second), true)
	tracker, poller, _ := newStallPoller(client)
	poller.SetStallThresholds(time.Minute, 45*time.Minute)

	poller.pollOnce(context.Background())

	if !tracker.Stalled(stallChatID) {
		t.Fatal("Stalled = false under a 1-minute awaiting-model threshold, want true — thresholds are not being applied")
	}
}

// TestTmuxStatusPoller_StalledMarkerClearedWhenTmuxSessionGone covers the
// self-healing path: a chat whose pane died must not keep a stale stall marker
// alive, exactly as the auth and transient-API markers are cleared there.
func TestTmuxStatusPoller_StalledMarkerClearedWhenTmuxSessionGone(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping slow tmux status poller test in -short; run make test-bossd for coverage")
	}
	client := &progressProbeClient{}
	client.setProgress(pb.AgentProgressPhase_AGENT_PROGRESS_PHASE_AWAITING_MODEL, time.Now().Add(-34*time.Minute), true)
	tracker, poller, factory := newStallPoller(client)

	poller.pollOnce(context.Background())
	if !tracker.Stalled(stallChatID) {
		t.Fatal("Stalled = false on the first stale tick, want true")
	}

	factory.mu.Lock()
	factory.sessions[stallTmuxName] = false
	factory.mu.Unlock()

	poller.pollOnce(context.Background())

	if entry := tracker.Get(stallChatID); entry == nil || entry.Status != pb.ChatStatus_CHAT_STATUS_STOPPED {
		t.Fatalf("chat entry = %+v, want status STOPPED", entry)
	}
	if tracker.Stalled(stallChatID) {
		t.Fatal("Stalled = true after the tmux session vanished, want false")
	}
}

// --- BOS-805: spinner-aware liveness ---------------------------------------

// codexNoWorkingIndicatorClient answers HasWorkingIndicator with a flat
// IsWorking=false. It is a WORST-CASE double, not a mirror of the real plugin:
// codex once did return false unconditionally, and this comment used to cite
// that as the reason, but the plugin now owns a real detector
// (plugins/bossd-plugin-codex/working.go).
//
// Pinning the pessimistic answer is what gives the spinner-aware tests below
// their force, and it survived the plugin gaining a detector precisely because
// it never depended on one. If the poller ever routed spinner detection back
// through this RPC, every codex case here would report "no spinner" and fail —
// which is the silently-wrong signal this whole ticket exists to remove. A
// double that tracked the real plugin's answer would stop catching that.
type codexNoWorkingIndicatorClient struct {
	claudeFakeClient
}

func (c *codexNoWorkingIndicatorClient) GetInfo(context.Context) (*pb.PluginInfo, error) {
	return &pb.PluginInfo{Name: "codex"}, nil
}

func (c *codexNoWorkingIndicatorClient) HasQuestionPrompt(context.Context, *pb.HasQuestionPromptRequest) (*pb.HasQuestionPromptResponse, error) {
	return &pb.HasQuestionPromptResponse{}, nil
}

func (c *codexNoWorkingIndicatorClient) HasWorkingIndicator(context.Context, *pb.HasWorkingIndicatorRequest) (*pb.HasWorkingIndicatorResponse, error) {
	return &pb.HasWorkingIndicatorResponse{IsWorking: false}, nil
}

// spinnerAwareAgentClients registers both agents so a test case can pick either
// grammar by the chat's AgentName.
func spinnerAwareAgentClients() *agent.Clients {
	return agent.NewClients(map[string]agent.RunnerClient{
		"claude": &claudeFakeClient{},
		"codex":  &codexNoWorkingIndicatorClient{},
	})
}

// claudeSpinnerPane renders Claude's live working footer (· separator, U+00B7)
// under a line of agent output.
func claudeSpinnerPane(output, verb, elapsed string) string {
	return output + "\n✻ " + verb + " (" + elapsed + " · esc to interrupt)"
}

// codexSpinnerPane renders codex's live working footer (• separator, U+2022).
func codexSpinnerPane(output, elapsed string) string {
	return output + "\n• Working (" + elapsed + " • esc to interrupt)"
}

// TestTmuxStatusPoller_SubstantiveOutputDiscriminatesSpinnerRedraw is the core
// BOS-805 claim: two captures that differ ONLY in spinner chrome must not
// advance the substantive-output stamp, while any genuine change must. The
// negative cases are the load-bearing half — over-normalizing fails silently by
// making a working chat read as wedged.
func TestTmuxStatusPoller_SubstantiveOutputDiscriminatesSpinnerRedraw(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping slow tmux status poller test in -short; run make test-bossd for coverage")
	}

	tests := []struct {
		name               string
		agentName          string
		first              string
		second             string
		wantAdvance        bool
		wantSpinnerPresent bool
	}{
		{
			name:               "claude elapsed counter only",
			agentName:          "claude",
			first:              claudeSpinnerPane("⏺ Reviewing the diff", "Working", "3s"),
			second:             claudeSpinnerPane("⏺ Reviewing the diff", "Working", "48s"),
			wantAdvance:        false,
			wantSpinnerPresent: true,
		},
		{
			name:               "claude gerund rotates with the counter",
			agentName:          "claude",
			first:              claudeSpinnerPane("⏺ Reviewing the diff", "Thinking…", "3s"),
			second:             claudeSpinnerPane("⏺ Reviewing the diff", "Percolating…", "1m"),
			wantAdvance:        false,
			wantSpinnerPresent: true,
		},
		{
			name:               "codex elapsed counter only",
			agentName:          "codex",
			first:              codexSpinnerPane("• Ran make test", "3s"),
			second:             codexSpinnerPane("• Ran make test", "41s"),
			wantAdvance:        false,
			wantSpinnerPresent: true,
		},
		{
			name:               "claude emits real new output",
			agentName:          "claude",
			first:              claudeSpinnerPane("⏺ Reviewing the diff", "Working", "3s"),
			second:             claudeSpinnerPane("⏺ Reviewing the diff\n⏺ Wrote tracker.go", "Working", "48s"),
			wantAdvance:        true,
			wantSpinnerPresent: true,
		},
		{
			name:               "codex emits real new output",
			agentName:          "codex",
			first:              codexSpinnerPane("• Ran make test", "3s"),
			second:             codexSpinnerPane("• Ran make test\n• Ran make lint", "41s"),
			wantAdvance:        true,
			wantSpinnerPresent: true,
		},
		{
			// Over-normalization negative case: a single character on a line
			// adjacent to the spinner must survive the normalizer.
			name:               "one character changes on the line above the spinner",
			agentName:          "claude",
			first:              claudeSpinnerPane("⏺ Wrote 1 file", "Working", "3s"),
			second:             claudeSpinnerPane("⏺ Wrote 2 file", "Working", "3s"),
			wantAdvance:        true,
			wantSpinnerPresent: true,
		},
		{
			// Same, with the spinner counter ALSO ticking, so the only thing
			// separating this from the first case is the one character.
			name:               "one character changes while the counter also ticks",
			agentName:          "codex",
			first:              codexSpinnerPane("• Ran 1 test", "3s"),
			second:             codexSpinnerPane("• Ran 2 test", "41s"),
			wantAdvance:        true,
			wantSpinnerPresent: true,
		},
		{
			name:               "spinner disappears and the pane settles",
			agentName:          "claude",
			first:              claudeSpinnerPane("⏺ Reviewing the diff", "Working", "3s"),
			second:             "⏺ Reviewing the diff\n⏺ Done",
			wantAdvance:        true,
			wantSpinnerPresent: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tracker := NewTracker()
			tmuxName := "boss-test-spinner-" + tt.agentName
			agentSessionID := "chat-spinner-" + tt.agentName

			captures := map[string]string{tmuxName: tt.first}
			factory := &mockTmuxFactory{
				sessions: map[string]bool{tmuxName: true},
				captures: captures,
			}
			tmuxClient := tmux.NewClient(tmux.WithCommandFactory(factory.factory))
			chatStore := &mockChatStore{
				chats: map[string]*domain.AgentChat{
					agentSessionID: {AgentSessionID: agentSessionID, AgentName: tt.agentName, TmuxSessionName: &tmuxName},
				},
			}

			poller := NewTmuxStatusPoller(tracker, chatStore, nil, tmuxClient, spinnerAwareAgentClients(), zerolog.Nop())
			poller.RegisterChat(agentSessionID)
			poller.pollOnce(context.Background())

			_, firstSubstantive, _ := tracker.Liveness(agentSessionID)
			if firstSubstantive.IsZero() {
				t.Fatal("last substantive output is zero after the first poll")
			}
			firstEntry := tracker.Get(agentSessionID)
			if firstEntry == nil {
				t.Fatal("no tracker entry after the first poll")
			}

			factory.mu.Lock()
			captures[tmuxName] = tt.second
			factory.mu.Unlock()
			poller.pollOnce(context.Background())

			spinnerPresent, secondSubstantive, _ := tracker.Liveness(agentSessionID)
			advanced := secondSubstantive.After(firstSubstantive)
			if advanced != tt.wantAdvance {
				t.Errorf("last substantive output advanced = %v, want %v (first %v, second %v)",
					advanced, tt.wantAdvance, firstSubstantive, secondSubstantive)
			}
			if spinnerPresent != tt.wantSpinnerPresent {
				t.Errorf("spinner present = %v, want %v", spinnerPresent, tt.wantSpinnerPresent)
			}

			// last_output_at keeps its existing value semantics: any raw pane
			// change — spinner redraw included — still advances it.
			secondEntry := tracker.Get(agentSessionID)
			if secondEntry == nil {
				t.Fatal("no tracker entry after the second poll")
			}
			if secondEntry.LastOutputAt.Before(firstEntry.LastOutputAt) {
				t.Errorf("LastOutputAt went backwards: %v then %v", firstEntry.LastOutputAt, secondEntry.LastOutputAt)
			}
			if tt.first != tt.second && !secondEntry.LastOutputAt.After(firstEntry.LastOutputAt) {
				t.Errorf("LastOutputAt did not advance on a raw pane change: %v then %v",
					firstEntry.LastOutputAt, secondEntry.LastOutputAt)
			}
		})
	}
}

// TestTmuxStatusPoller_SameTickRegistrationsAreMarkedSeeded pins the collision
// half: two chats registered in the same tick DO share a timestamp — that is
// unchanged, and existing consumers depend on it — but a consumer can now tell
// the shared value is a seed rather than a real simultaneous observation.
func TestTmuxStatusPoller_SameTickRegistrationsAreMarkedSeeded(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping slow tmux status poller test in -short; run make test-bossd for coverage")
	}
	tracker := NewTracker()
	tmuxA, tmuxB := "boss-test-seed-a", "boss-test-seed-b"
	chatA, chatB := "chat-seed-a", "chat-seed-b"
	pane := claudeSpinnerPane("⏺ Starting up", "Working", "3s")

	captures := map[string]string{tmuxA: pane, tmuxB: pane}
	factory := &mockTmuxFactory{
		sessions: map[string]bool{tmuxA: true, tmuxB: true},
		captures: captures,
	}
	tmuxClient := tmux.NewClient(tmux.WithCommandFactory(factory.factory))
	chatStore := &mockChatStore{
		chats: map[string]*domain.AgentChat{
			chatA: {AgentSessionID: chatA, AgentName: "claude", TmuxSessionName: &tmuxA},
			chatB: {AgentSessionID: chatB, AgentName: "claude", TmuxSessionName: &tmuxB},
		},
	}

	poller := NewTmuxStatusPoller(tracker, chatStore, nil, tmuxClient, spinnerAwareAgentClients(), zerolog.Nop())
	poller.RegisterChat(chatA)
	poller.RegisterChat(chatB)
	poller.pollOnce(context.Background())

	for _, id := range []string{chatA, chatB} {
		_, _, seeded := tracker.Liveness(id)
		if !seeded {
			t.Errorf("%s: last output reads as observed after registration, want seeded", id)
		}
		if entry := tracker.Get(id); entry == nil || entry.LastOutputAt.IsZero() {
			t.Errorf("%s: expected a seeded LastOutputAt, got %+v", id, entry)
		}
	}

	// Only chat A produces genuine output. Its seed flag clears; chat B, whose
	// pane only redrew its spinner, keeps reporting a seeded value.
	factory.mu.Lock()
	captures[tmuxA] = claudeSpinnerPane("⏺ Starting up\n⏺ Read tracker.go", "Working", "6s")
	captures[tmuxB] = claudeSpinnerPane("⏺ Starting up", "Working", "6s")
	factory.mu.Unlock()
	poller.pollOnce(context.Background())

	if _, _, seeded := tracker.Liveness(chatA); seeded {
		t.Error("chat A still reads as seeded after producing real output")
	}
	_, substantiveB, seededB := tracker.Liveness(chatB)
	if !seededB {
		t.Error("chat B's seed flag cleared on a spinner-only redraw, want still seeded")
	}
	_, substantiveA, _ := tracker.Liveness(chatA)
	if !substantiveA.After(substantiveB) {
		t.Errorf("chat A's substantive stamp %v did not overtake chat B's %v", substantiveA, substantiveB)
	}
}

// TestTmuxStatusPoller_BootstrapSeedsAreMarkedSeeded covers the other seeding
// path: a daemon restart stamps every restored chat with the same pastTime.
func TestTmuxStatusPoller_BootstrapSeedsAreMarkedSeeded(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping slow tmux status poller test in -short; run make test-bossd for coverage")
	}
	tracker := NewTracker()
	tmuxName := "boss-test-seed-bootstrap"
	agentSessionID := "chat-seed-bootstrap"

	factory := &mockTmuxFactory{
		sessions: map[string]bool{tmuxName: true},
		captures: map[string]string{tmuxName: claudeSpinnerPane("⏺ Restored", "Working", "3s")},
	}
	tmuxClient := tmux.NewClient(tmux.WithCommandFactory(factory.factory))
	chatStore := &mockChatStore{
		chats: map[string]*domain.AgentChat{
			agentSessionID: {AgentSessionID: agentSessionID, AgentName: "claude", TmuxSessionName: &tmuxName},
		},
	}

	poller := NewTmuxStatusPoller(tracker, chatStore, nil, tmuxClient, spinnerAwareAgentClients(), zerolog.Nop())
	poller.Bootstrap(context.Background())

	spinnerPresent, substantiveAt, seeded := tracker.Liveness(agentSessionID)
	if !seeded {
		t.Error("bootstrap-restored chat does not report a seeded last output")
	}
	if !spinnerPresent {
		t.Error("bootstrap did not record the live spinner on the restored pane")
	}
	entry := tracker.Get(agentSessionID)
	if entry == nil {
		t.Fatal("no tracker entry after bootstrap")
	}
	if !substantiveAt.Equal(entry.LastOutputAt) {
		t.Errorf("bootstrap substantive stamp %v != seeded LastOutputAt %v", substantiveAt, entry.LastOutputAt)
	}
}

// boxedApprovalPane mirrors the canonical capture in
// lib/bossalib/contract/plugin/statusdetect/question_test.go. The module boundary forbids
// importing another package's test fixtures, so this is a deliberate copy.
//
// The QUESTION assertions below catch the shared grammar losing this shape
// entirely, but NOT the copy drifting: see
// assertPollerBoxedApprovalKeepsItsBorders, which is what stops it rotting
// silently.
// assertPollerBoxedApprovalKeepsItsBorders pins that the mirrored capture
// still renders its menu INSIDE the input card.
//
// The copies used to claim they "cannot rot silently" because the assertions
// demand a question/modal verdict. Measured, that is false: replacing every
// "│" in the capture with a space still yields HasQuestionPrompt=true and
// HasModalPrompt=true, because statusdetect's Pattern 1 sees the UNBORDERED
// shape perfectly well. A debordered copy keeps every assertion green while no
// longer exercising the boxed path BOS-1266 exists to cover. The border rune
// immediately before the highlighted selector is the discriminator, so pin it.
func assertPollerBoxedApprovalKeepsItsBorders(t *testing.T) {
	t.Helper()
	if !strings.Contains(boxedApprovalPane, "│ \x1b[7m❯") {
		t.Fatal("the mirrored capture lost the border rune before its selector; the boxed path is untested here")
	}
}

const boxedApprovalPane = "" +
	"⏺ I'll clear the stale build output before the rebuild.\n" +
	"\n" +
	"\x1b[?25l\x1b[2K╭─────────────────────────────────────────────────────────╮\n" +
	"│ \x1b[1mBash command\x1b[0m                                            │\n" +
	"│                                                         │\n" +
	"│   rm -rf \"$BUILD_DIR\"/                                   │\n" +
	"│   Remove stale build artifacts                           │\n" +
	"│                                                         │\n" +
	"│ \x1b[33mDangerous rm operation on possibly-empty variable path\x1b[0m  │\n" +
	"│                                                         │\n" +
	"│ Do you want to proceed?                                  │\n" +
	"│ \x1b[7m❯ 1. Yes\x1b[0m                                             │\n" +
	"│   2. No, and tell Claude what to do differently (esc)     │\n" +
	"╰─────────────────────────────────────────────────────────╯\n" +
	"  Esc to cancel · Tab to amend\n"

// TestTmuxStatusPoller_BoxedApprovalYieldsQuestion is the BOS-1266 propagation
// leg: the detector recognising the boxed approval is worth nothing unless the
// poller turns it into CHAT_STATUS_QUESTION, because that transition is the
// rising edge every downstream alert hangs off.
//
// It drives the REAL grammar, not a hard-coded verdict: claudeFakeClient's
// HasQuestionPrompt delegates to statusdetect, so this fails if the detector
// regresses and equally if the poller stops consulting it.
//
// Case B then pins the other half — the state must CLEAR. A question that
// latches is its own bug: the session row would keep claiming the agent is
// blocked long after the user answered.
func TestTmuxStatusPoller_BoxedApprovalYieldsQuestion(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping slow tmux status poller test in -short; run make test-bossd for coverage")
	}
	tmuxName := "boss-test-boxed-approval"
	agentSessionID := "claude-boxed-approval"
	sessionID := "sess-boxed-approval"
	worktreePath := "/tmp/boss-test-boxed-approval-wt"

	// Redirect os.UserHomeDir() so transcriptPath() resolves under t.TempDir().
	home := t.TempDir()
	t.Setenv("HOME", home)
	projectDir := home + "/.claude/projects/" + pathToProjectKey(worktreePath)
	if err := os.MkdirAll(projectDir, 0o700); err != nil {
		t.Fatalf("mkdir project: %v", err)
	}
	transcript := projectDir + "/" + agentSessionID + ".jsonl"
	assistantPending := `{"type":"user","message":{"role":"user","content":"clean the build dir"}}
{"type":"assistant","message":{"role":"assistant","content":[{"type":"text","text":"proceed?"}]}}
`
	userAnswered := `{"type":"assistant","message":{"role":"assistant","content":[{"type":"text","text":"proceed?"}]}}
{"type":"user","message":{"role":"user","content":"1"}}
`

	chatStore := &mockChatStore{
		chats: map[string]*domain.AgentChat{
			agentSessionID: {AgentSessionID: agentSessionID, AgentName: "claude", SessionID: sessionID, TmuxSessionName: &tmuxName},
		},
	}
	sessionStore := &mockSessionStore{
		sessions: map[string]*models.Session{
			sessionID: {ID: sessionID, WorktreePath: worktreePath},
		},
	}

	// ONE factory, ONE Tracker and ONE poller for every case below, with only
	// the captured pane swapped between polls.
	//
	// Rebuilding them per call would give each case a virgin tracker, and Case B
	// would then show only that an answered transcript does not PRODUCE a
	// question from scratch. A question that LATCHED -- set on a live entry by
	// Case A and never cleared -- is invisible to that shape, and latching is
	// exactly what Case B claims to pin. The cases have to share the entry for
	// the transition to be observable at all.
	factory := &mockTmuxFactory{
		sessions: map[string]bool{tmuxName: true},
		captures: map[string]string{tmuxName: boxedApprovalPane},
	}
	tmuxClient := tmux.NewClient(tmux.WithCommandFactory(factory.factory))
	tracker := NewTracker()
	poller := NewTmuxStatusPoller(tracker, chatStore, sessionStore, tmuxClient, claudeAgentClients(), zerolog.Nop())
	poller.RegisterChat(agentSessionID)

	poll := func(pane string) *Entry {
		t.Helper()
		factory.mu.Lock()
		factory.captures[tmuxName] = pane
		factory.mu.Unlock()
		poller.pollOnce(context.Background())
		entry := tracker.Get(agentSessionID)
		if entry == nil {
			t.Fatal("expected entry after poll")
		}
		return entry
	}

	// Guard against a vacuous pass: if the shared grammar does not call this
	// pane a question, Case A below would be asserting nothing about the
	// poller at all.
	assertPollerBoxedApprovalKeepsItsBorders(t)
	if !statusdetect.HasQuestionPrompt([]byte(boxedApprovalPane)) {
		t.Fatal("the shared detector does not recognise the boxed approval capture; the poller assertions would be vacuous")
	}

	// Case A: the menu is up and the assistant spoke last. The agent is blocked
	// on a human, which is exactly what QUESTION means.
	if err := os.WriteFile(transcript, []byte(assistantPending), 0o600); err != nil {
		t.Fatalf("write transcript: %v", err)
	}
	// Read the status out immediately: tracker.Get hands back the live entry, so
	// a later poll mutates it in place and the value has to be captured here for
	// the transition below to mean anything.
	statusA := poll(boxedApprovalPane).Status
	if statusA != pb.ChatStatus_CHAT_STATUS_QUESTION {
		// Fatal, not Error: Case B asserts a transition OUT of QUESTION, which
		// is vacuous if the entry never entered it.
		t.Fatalf("menu on screen, assistant last: status = %v, want QUESTION", statusA)
	}

	// Case B: the user answered. Existing suppression reconciles the still-drawn
	// menu against the transcript and must clear the question rather than latch.
	// This runs against the SAME poller and the SAME tracker entry Case A just
	// drove to QUESTION, so what is asserted is the QUESTION -> not-QUESTION
	// transition on one entry, not a fresh derivation.
	if err := os.WriteFile(transcript, []byte(userAnswered), 0o600); err != nil {
		t.Fatalf("write transcript: %v", err)
	}
	if statusB := poll(boxedApprovalPane).Status; statusB == pb.ChatStatus_CHAT_STATUS_QUESTION {
		t.Errorf("status stayed %v across the answer; a question that latches keeps the session row claiming the agent is blocked", statusB)
	}

	// Case C: the menu has been answered AND repainted away. Nothing on screen
	// is a question any more, whatever the transcript says.
	if err := os.WriteFile(transcript, []byte(assistantPending), 0o600); err != nil {
		t.Fatalf("write transcript: %v", err)
	}
	answered := "⏺ I'll clear the stale build output before the rebuild.\n" +
		"\n" +
		"⏺ Bash(rm -rf \"$BUILD_DIR\"/)\n" +
		"\n" +
		"╭─────────────────────────────────────────────────────────╮\n" +
		"│ \x1b[7m❯ \x1b[0m                                                       │\n" +
		"╰─────────────────────────────────────────────────────────╯\n"
	if entry := poll(answered); entry.Status == pb.ChatStatus_CHAT_STATUS_QUESTION {
		t.Error("menu gone from the pane but status stayed QUESTION")
	}
}

func (*mockSessionStore) SetDismissedAlert(context.Context, string, string, time.Time) error {
	return nil
}
