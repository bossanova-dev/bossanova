package server

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/recurser/bossd/internal/domain"

	"connectrpc.com/connect"
	"github.com/rs/zerolog"

	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	bossalog "github.com/recurser/bossalib/kit/log"
	"github.com/recurser/bossalib/models"
	"github.com/recurser/bossd/internal/account"
	"github.com/recurser/bossd/internal/accountwiring"
	"github.com/recurser/bossd/internal/adapter/dotenv"
	"github.com/recurser/bossd/internal/adapter/tmux"
	"github.com/recurser/bossd/internal/agent"
	"github.com/recurser/bossd/internal/db"
	"github.com/recurser/bossd/internal/domain/agenttelemetry"
)

// recordChatStoreFake satisfies db.AgentChatStore for RecordChat's needs.
// GetByAgentSessionID returns domain.ErrNotFound unless an existing row is set, so the handler takes
// the Create branch (the path under test). Create stashes the params and
// synthesizes an AgentChat row that mirrors what SQLite would persist —
// crucially preserving the AgentName the handler passed through, since
// that's exactly what we're asserting on.
type recordChatStoreFake struct {
	db.AgentChatStore
	mu       sync.Mutex
	created  *db.CreateAgentChatParams
	existing *domain.AgentChat
}

func (f *recordChatStoreFake) GetByAgentSessionID(_ context.Context, _ string) (*domain.AgentChat, error) {
	if f.existing != nil {
		return f.existing, nil
	}
	return nil, domain.ErrNotFound
}

func (f *recordChatStoreFake) Create(_ context.Context, params db.CreateAgentChatParams) (*domain.AgentChat, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	p := params
	f.created = &p
	return &domain.AgentChat{
		ID:             "chat-1",
		SessionID:      params.SessionID,
		AgentSessionID: params.AgentSessionID,
		AgentName:      params.AgentName,
		Title:          params.Title,
		Model:          params.Model,
		Effort:         params.Effort,
		Role:           params.Role,
	}, nil
}

func newRecordChatTestServer(sess *models.Session) (*Server, *recordChatStoreFake) {
	chats := &recordChatStoreFake{}
	srv := &Server{environmentOverlay: dotenv.OverlayWithRepo,
		agentChats: chats,
		sessions:   &sessionStoreFake{sess: sess},
		// tmux left nil → ensureChatTmuxSession is a no-op, keeping the
		// test focused on the agent-name resolution rules.
	}
	srv.initDeferrers()
	return srv, chats
}

type recordChatAgentClient struct {
	*listAgentsFakeClient
}

func (c *recordChatAgentClient) BuildInteractiveCommand(context.Context, *pb.BuildInteractiveCommandRequest) (*pb.BuildInteractiveCommandResponse, error) {
	return &pb.BuildInteractiveCommandResponse{Argv: []string{"sh", "-c", "true"}}, nil
}

// TestRecordChat_AgentNameOverridePreferred verifies that an explicit
// agent_name on RecordChatRequest takes precedence over the parent
// session's AgentName. Locks in the per-chat agent picker introduced
// for the codex routing work.
func TestRecordChat_AgentNameOverridePreferred(t *testing.T) {
	sess := &models.Session{ID: "s1", AgentName: "claude"}
	srv, chats := newRecordChatTestServer(sess)

	resp, err := srv.RecordChat(context.Background(), connect.NewRequest(&pb.RecordChatRequest{
		SessionId: "s1",
		// A codex chat requires a canonical UUID id.
		AgentSessionId: "0199a3c1-7b2e-7d40-9c55-1a2b3c4d5e60",
		Title:          "hello",
		AgentName:      strPtr("codex"),
	}))
	if err != nil {
		t.Fatalf("RecordChat: %v", err)
	}
	if got := resp.Msg.GetChat().GetAgentName(); got != "codex" {
		t.Fatalf("response chat AgentName = %q, want %q", got, "codex")
	}
	if chats.created == nil {
		t.Fatalf("expected Create to be called")
	}
	if chats.created.AgentName != "codex" {
		t.Fatalf("Create params AgentName = %q, want %q (override should win over session)", chats.created.AgentName, "codex")
	}
}

// TestRecordChat_InheritsSessionAgentWhenUnset preserves the existing
// behavior: when the request omits AgentName, the chat row inherits
// the parent session's AgentName.
func TestRecordChat_InheritsSessionAgentWhenUnset(t *testing.T) {
	sess := &models.Session{ID: "s1", AgentName: "claude"}
	srv, chats := newRecordChatTestServer(sess)

	resp, err := srv.RecordChat(context.Background(), connect.NewRequest(&pb.RecordChatRequest{
		SessionId:      "s1",
		AgentSessionId: "0199a3c1-7b2e-7d40-9c55-1a2b3c4d5e62",
		Title:          "hello",
		// AgentName intentionally unset.
	}))
	if err != nil {
		t.Fatalf("RecordChat: %v", err)
	}
	if got := resp.Msg.GetChat().GetAgentName(); got != "claude" {
		t.Fatalf("response chat AgentName = %q, want %q", got, "claude")
	}
	if chats.created.AgentName != "claude" {
		t.Fatalf("Create params AgentName = %q, want %q (should inherit from session)", chats.created.AgentName, "claude")
	}
}

func TestRecordChat_RoleDefaultsToOperatorAndHonoursAnExplicitRole(t *testing.T) {
	for _, tc := range []struct {
		name string
		req  pb.ChatRole
		want pb.ChatRole
	}{
		{"unspecified is an operator chat", pb.ChatRole_CHAT_ROLE_UNSPECIFIED, pb.ChatRole_CHAT_ROLE_OPERATOR},
		{"verify is kept", pb.ChatRole_CHAT_ROLE_VERIFY, pb.ChatRole_CHAT_ROLE_VERIFY},
		{"an enum value this binary does not know is an operator chat", pb.ChatRole(99), pb.ChatRole_CHAT_ROLE_OPERATOR},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv, _ := newRecordChatTestServer(&models.Session{ID: "s1", AgentName: "claude"})
			resp, err := srv.RecordChat(context.Background(), connect.NewRequest(&pb.RecordChatRequest{
				SessionId:      "s1",
				AgentSessionId: "0199a3c1-7b2e-7d40-9c55-1a2b3c4d5e70",
				Title:          "verify",
				Role:           tc.req,
			}))
			if err != nil {
				t.Fatalf("RecordChat: %v", err)
			}
			if got := resp.Msg.GetChat().GetRole(); got != tc.want {
				t.Fatalf("chat role = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestRecordChat_VerifyChatDefaultsToSonnet(t *testing.T) {
	t.Setenv("BOSS_SETTINGS_PATH", filepath.Join(t.TempDir(), "settings.json"))
	srv, chats := newRecordChatTestServer(&models.Session{ID: "s1", AgentName: "claude", Model: "opus"})
	if _, err := srv.RecordChat(context.Background(), connect.NewRequest(&pb.RecordChatRequest{
		SessionId:      "s1",
		AgentSessionId: "0199a3c1-7b2e-7d40-9c55-1a2b3c4d5e71",
		Title:          "verify",
		Role:           pb.ChatRole_CHAT_ROLE_VERIFY,
	})); err != nil {
		t.Fatalf("RecordChat: %v", err)
	}
	if got := chats.created.Model; got != "sonnet" {
		t.Errorf("chat model = %q, want sonnet", got)
	}
}

// TestRecordChat_OverrideWinsEvenWhenSessionDiffers exercises the case
// where both the session and the override are non-empty but distinct.
// The override must win — this is the whole point of the field.
func TestRecordChat_OverrideWinsEvenWhenSessionDiffers(t *testing.T) {
	sess := &models.Session{ID: "s1", AgentName: "codex"}
	srv, chats := newRecordChatTestServer(sess)

	resp, err := srv.RecordChat(context.Background(), connect.NewRequest(&pb.RecordChatRequest{
		SessionId:      "s1",
		AgentSessionId: "0199a3c1-7b2e-7d40-9c55-1a2b3c4d5e63",
		Title:          "hello",
		AgentName:      strPtr("claude"),
	}))
	if err != nil {
		t.Fatalf("RecordChat: %v", err)
	}
	if got := resp.Msg.GetChat().GetAgentName(); got != "claude" {
		t.Fatalf("response chat AgentName = %q, want %q (override should win)", got, "claude")
	}
	if chats.created.AgentName != "claude" {
		t.Fatalf("Create params AgentName = %q, want %q", chats.created.AgentName, "claude")
	}
}

func TestRecordChat_TmuxSpawnFailureReturnsInternal(t *testing.T) {
	sess := &models.Session{ID: "s1", RepoID: "r1", WorktreePath: t.TempDir(), AgentName: "claude"}
	srv, _ := newRecordChatTestServer(sess)
	srv.agentClients = agent.NewClients(map[string]agent.RunnerClient{
		"claude": &recordChatAgentClient{listAgentsFakeClient: &listAgentsFakeClient{}},
	})
	srv.chatTmux = tmux.NewClient(tmux.WithCommandFactory(func(ctx context.Context, _ string, args ...string) *exec.Cmd {
		if len(args) > 0 && args[0] == "-V" {
			return exec.CommandContext(ctx, "true")
		}
		return exec.CommandContext(ctx, "false")
	}))

	_, err := srv.RecordChat(context.Background(), connect.NewRequest(&pb.RecordChatRequest{
		SessionId:      "s1",
		AgentSessionId: "0199a3c1-7b2e-7d40-9c55-1a2b3c4d5e64",
		Title:          "hello",
	}))
	if err == nil {
		t.Fatalf("expected tmux spawn error, got nil")
	}
	if got := connect.CodeOf(err); got != connect.CodeInternal {
		t.Fatalf("expected CodeInternal, got %v", got)
	}
}

// newEnsureRollbackTestServer wires a *Server for the ensureChatTmuxSession
// pane-rollback tests (BOS-845). The observable tmux double is installed through
// the wakeHook seam, which (*Server).chatSpawnDeps now applies on the record path
// too; s.tmux still has to be a real client because ensureChatTmuxSession gates
// on s.tmux.Available before any deps exist, so the factory answers `tmux -V`
// and nothing else. resolver is left off the hook when nil — assigning a typed
// nil would make deps.Resolver non-nil and panic on first use. The argv double
// answers for both agents because the resolver-bearing cases run as codex (only
// non-claude agents reach ResolveInteractiveSessionID).
func newEnsureRollbackTestServer(t *testing.T, chats db.AgentChatStore, sess *models.Session, tmuxer *fakeTmuxClient, resolver *fakeInteractiveSessionResolver) *Server {
	t.Helper()
	srv := &Server{environmentOverlay: dotenv.OverlayWithRepo,
		agentChats: dbChatStore{chats},
		logger:     zerolog.Nop(),
		sessions:   &sessionStoreFake{sess: sess},
		chatTmux: tmux.NewClient(tmux.WithCommandFactory(func(ctx context.Context, _ string, args ...string) *exec.Cmd {
			if len(args) > 0 && args[0] == "-V" {
				return exec.CommandContext(ctx, "true")
			}
			return exec.CommandContext(ctx, "false")
		})),
		wakeHook: wakeHook{
			spawner:     tmuxer,
			transcripts: &fakeTranscriptOracle{exists: false},
			argv: &fakeArgvBuilder{
				fresh:   map[string][]string{"claude": {"claude", "--session-id"}, "codex": {"codex"}},
				resume:  map[string][]string{"claude": {"claude", "--resume"}, "codex": {"codex", "resume"}},
				support: pb.AppendSystemPromptSupport_APPEND_SYSTEM_PROMPT_SUPPORT_IN_ARGV,
			},
		},
	}
	if resolver != nil {
		srv.wakeHook.resolver = resolver
	}
	return srv
}

// TestEnsureChatTmuxSession_ChatRowWriteFailureKillsPane is BOS-845's mandated
// case: the pane is live but the write that would let any cleanup path find it
// failed, so the pane must not survive the call.
func TestEnsureChatTmuxSession_ChatRowWriteFailureKillsPane(t *testing.T) {
	sess := &models.Session{ID: "s1", RepoID: "r1", WorktreePath: t.TempDir(), AgentName: "claude"}
	chat := &domain.AgentChat{ID: "c1", SessionID: sess.ID, AgentSessionID: "agent-write-fail", AgentName: "claude"}
	chats := &chatStoreFake{chat: chat, updateNameErr: errors.New("boom")}
	tmuxer := &fakeTmuxClient{available: true}
	srv := newEnsureRollbackTestServer(t, chats, sess, tmuxer, nil)

	err := srv.ensureChatTmuxSession(context.Background(), chat, false)
	if err == nil {
		t.Fatalf("expected the tmux_session_name write failure to propagate, got nil")
	}
	if !strings.Contains(err.Error(), "persist tmux session name") {
		t.Fatalf("error = %v, want it to wrap %q", err, "persist tmux session name")
	}
	wantName := tmux.ChatSessionName(sess.RepoID, chat.AgentSessionID)
	if got := tmuxer.killedSessions(); len(got) != 1 || got[0] != wantName {
		t.Fatalf("KillSession targets = %v, want exactly [%q]", got, wantName)
	}
	if tmuxer.hasSession {
		t.Fatalf("tmux session still live after a failed row write — the pane leaked")
	}
}

// A failed repair start can delete an older failed chat while an operator's
// reopen of it is still launching its pane. The reopen holds the chat it read
// before the delete, so its pane must be rolled back rather than left live
// with no row naming it.
func TestEnsureChatTmuxSession_ChatDeletedDuringReopenKillsPane(t *testing.T) {
	ctx := context.Background()
	database := setupServerTestDB(t)
	repo, err := db.NewRepoStore(database).Create(ctx, db.CreateRepoParams{DisplayName: "reopen", LocalPath: t.TempDir(), OriginURL: "https://github.com/test/reopen", DefaultBaseBranch: "main", WorktreeBaseDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	sess, err := db.NewSessionStore(database).Create(ctx, db.CreateSessionParams{RepoID: repo.ID, Title: "Repair", WorktreePath: t.TempDir(), BranchName: "fix/reopen", AgentName: "claude"})
	if err != nil {
		t.Fatal(err)
	}
	chats := db.NewAgentChatStore(database)
	if _, err := chats.Create(ctx, db.CreateAgentChatParams{SessionID: sess.ID, AgentSessionID: "agent-reopened", Title: "failed repair", Role: domain.AgentChatRoleRepair}); err != nil {
		t.Fatal(err)
	}
	chat, err := chats.GetByAgentSessionID(ctx, "agent-reopened")
	if err != nil {
		t.Fatal(err)
	}
	if err := chats.DeleteByAgentSessionID(ctx, chat.AgentSessionID); err != nil {
		t.Fatal(err)
	}
	tmuxer := &fakeTmuxClient{available: true}
	srv := newEnsureRollbackTestServer(t, chats, sess, tmuxer, nil)

	err = srv.ensureChatTmuxSession(ctx, chat, false)
	if !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("ensureChatTmuxSession = %v, want ErrAgentChatNotFound", err)
	}
	wantName := tmux.ChatSessionName(sess.RepoID, chat.AgentSessionID)
	if got := tmuxer.killedSessions(); len(got) != 1 || got[0] != wantName {
		t.Fatalf("KillSession targets = %v, want exactly [%q]", got, wantName)
	}
	if tmuxer.hasSession {
		t.Fatal("the reopened pane outlived its deleted chat row")
	}
}

// TestEnsureChatTmuxSession_ResolverErrorKeepsPaneAndRecordsChat covers the path
// that produced the originally reported failure: the pane is created, then the
// interactive-session resolver fails (in production, a DeadlineExceeded from the
// codex runner).
//
// This used to be TestEnsureChatTmuxSession_ResolverErrorKillsPane, asserting
// that the pane was torn down. Killing it was the right repair for a spawn that
// FAILED, but the spawn no longer fails here: foreground provider-id discovery
// is an optimization covered by background discovery and attach-time backfill,
// so losing it must not cost the user a working chat. The BOS-845 invariant
// itself — no live chat pane without a recorded name — is unchanged and stays
// pinned by the three row-write cases around this one, which are still reachable.
func TestEnsureChatTmuxSession_ResolverErrorKeepsPaneAndRecordsChat(t *testing.T) {
	sess := &models.Session{ID: "s1", RepoID: "r1", WorktreePath: t.TempDir(), AgentName: "codex"}
	chat := &domain.AgentChat{ID: "c1", SessionID: sess.ID, AgentSessionID: "agent-resolver-fail", AgentName: "codex"}
	chats := &chatStoreFake{chat: chat}
	tmuxer := &fakeTmuxClient{available: true}
	resolveErr := errors.New(`agent "codex" ResolveInteractiveSessionID: rpc error: code = DeadlineExceeded`)
	srv := newEnsureRollbackTestServer(t, chats, sess, tmuxer, &fakeInteractiveSessionResolver{resolveErr: resolveErr})

	if err := srv.ensureChatTmuxSession(context.Background(), chat, false); err != nil {
		t.Fatalf("error = %v, want nil — a failed discovery must not fail chat creation", err)
	}
	if got := tmuxer.killedSessions(); len(got) != 0 {
		t.Fatalf("KillSession targets = %v, want none — the pane is usable and must survive", got)
	}
	if !tmuxer.hasSession {
		t.Fatalf("tmux session torn down after a best-effort discovery failure")
	}
	if chats.updateNameCall != 1 {
		t.Fatalf("tmux_session_name write calls = %d, want 1 — the row must name the live pane", chats.updateNameCall)
	}
	if chats.updateProviderCall != 0 {
		t.Fatalf("UpdateProviderSessionID calls = %d, want 0 — no id was discovered", chats.updateProviderCall)
	}
}

func TestEnsureChatTmuxSessionRecordsInteractiveRunStart(t *testing.T) {
	sess := &models.Session{
		ID:              "s1",
		RepoID:          "r1",
		WorktreePath:    t.TempDir(),
		AgentName:       "claude",
		EffectiveModel:  "session-effective-model",
		EffectiveEffort: "high",
	}
	chat := &domain.AgentChat{
		ID:             "c1",
		SessionID:      sess.ID,
		AgentSessionID: "agent-interactive",
		AgentName:      "codex",
		Model:          "chat-model",
	}
	chats := &chatStoreFake{chat: chat}
	tmuxer := &fakeTmuxClient{available: true}
	runs := &fakeAgentRunStore{}
	srv := newEnsureRollbackTestServer(t, chats, sess, tmuxer, nil)
	srv.agentRuns = runs

	if err := srv.ensureChatTmuxSession(context.Background(), chat, false); err != nil {
		t.Fatalf("ensureChatTmuxSession: %v", err)
	}
	if len(runs.started) != 1 {
		t.Fatalf("agent run starts = %d, want 1", len(runs.started))
	}
	wantOps := []string{"start:agent-interactive"}
	if strings.Join(runs.ops, ",") != strings.Join(wantOps, ",") {
		t.Fatalf("agent run ops = %v, want %v", runs.ops, wantOps)
	}
	got := runs.started[0]
	if got.SessionID != sess.ID || got.AgentSessionID != chat.AgentSessionID || got.AgentName != chat.AgentName {
		t.Fatalf("started run identity = %+v, want session/chat/agent identity", got)
	}
	if got.Model != "chat-model" {
		t.Fatalf("started run model = %q, want chat model", got.Model)
	}
	if got.Effort != "medium" {
		t.Fatalf("started run effort = %q, want medium", got.Effort)
	}
	if got.StartedAt.IsZero() {
		t.Fatal("started run StartedAt is zero")
	}
}

func TestRecordInteractiveAgentRunStartDetachesCallerCancellation(t *testing.T) {
	sess := &models.Session{ID: "s1", AgentName: "codex", Model: "gpt-5"}
	chat := &domain.AgentChat{SessionID: sess.ID, AgentSessionID: "agent-detached", AgentName: "codex"}
	runs := &fakeAgentRunStore{}
	srv := &Server{environmentOverlay: dotenv.OverlayWithRepo, agentRuns: runs, logger: zerolog.Nop()}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	srv.recordInteractiveAgentRunStart(ctx, sess, chat, time.Date(2026, 8, 26, 1, 0, 0, 0, time.UTC))

	if len(runs.started) != 1 {
		t.Fatalf("agent run starts = %d, want 1", len(runs.started))
	}
	for i, err := range runs.ctxErrs {
		if err != nil {
			t.Fatalf("store ctx err[%d] = %v, want nil detached context", i, err)
		}
	}
	for i, deadline := range runs.deadlines {
		if deadline.IsZero() {
			t.Fatalf("store deadline[%d] is zero, want bounded detached context", i)
		}
	}
}

func TestRecordInteractiveAgentRunStartTalliesStaleOpenRunBeforeStop(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("CODEX_HOME", "")
	providerSessionID := "provider-stale-record"
	rollout := filepath.Join(home, ".codex", "sessions", "2026", "08", "26", "rollout-2026-08-26T01-00-00-"+providerSessionID+".jsonl")
	if err := os.MkdirAll(filepath.Dir(rollout), 0o700); err != nil {
		t.Fatalf("mkdir rollout dir: %v", err)
	}
	if err := os.WriteFile(rollout, []byte(strings.Join([]string{
		`{"timestamp":"2026-08-26T00:59:00Z","type":"event_msg","payload":{"type":"token_count","info":{"total_token_usage":{"output_tokens":100,"reasoning_output_tokens":40}}}}`,
		`{"timestamp":"2026-08-26T01:05:00Z","type":"item.completed","item":{"type":"custom_tool_call","name":"spawn_agent"}}`,
		`{"timestamp":"2026-08-26T01:05:01Z","type":"item.completed","item":{"type":"custom_tool_call_output"}}`,
		`{"timestamp":"2026-08-26T01:05:02Z","type":"item.completed","item":{"type":"assistant_message","text":"done"}}`,
		`{"timestamp":"2026-08-26T01:05:03Z","type":"event_msg","payload":{"type":"token_count","info":{"total_token_usage":{"output_tokens":112,"reasoning_output_tokens":45}}}}`,
		`{"timestamp":"2026-08-26T01:11:00Z","type":"item.completed","item":{"type":"assistant_message","text":"replacement"}}`,
		`{"timestamp":"2026-08-26T01:11:01Z","type":"event_msg","payload":{"type":"token_count","info":{"total_token_usage":{"output_tokens":130,"reasoning_output_tokens":55}}}}`,
	}, "\n")), 0o600); err != nil {
		t.Fatalf("write rollout: %v", err)
	}
	if err := os.WriteFile(bossalog.AgentLogFile(t.TempDir(), "agent-stale"), []byte("terminal text\n"), 0o600); err != nil {
		t.Fatalf("write unused log: %v", err)
	}
	started := time.Date(2026, 8, 26, 1, 0, 0, 0, time.UTC)
	sess := &models.Session{ID: "s1", AgentName: "codex", WorktreePath: t.TempDir()}
	chat := &domain.AgentChat{SessionID: sess.ID, AgentSessionID: "agent-stale", ProviderSessionID: &providerSessionID, AgentName: "codex"}
	// The replacement Start must run on a context of its own, not on the stale
	// cleanup's. That is proved by deadlines below, not by letting a short
	// budget expire: a 50ms budget also bounded the rollout tally, which under
	// -race on a loaded runner overran it and skipped the telemetry write.
	const cleanupWork = 5 * time.Millisecond
	runs := &fakeAgentRunStore{runs: []domain.AgentRun{{
		ID:             "old-run",
		SessionID:      sess.ID,
		AgentSessionID: chat.AgentSessionID,
		StartedAt:      started,
	}}, recordTelemetryHook: func(context.Context) {
		time.Sleep(cleanupWork)
	}}
	srv := &Server{environmentOverlay: dotenv.OverlayWithRepo, agentRuns: runs, logger: zerolog.Nop()}

	srv.recordInteractiveAgentRunStart(context.Background(), sess, chat, started.Add(10*time.Minute))

	wantOps := []string{"stoprun:old-run", "start:agent-stale"}
	if strings.Join(runs.ops, ",") != strings.Join(wantOps, ",") {
		t.Fatalf("agent run ops = %v, want %v", runs.ops, wantOps)
	}
	if len(runs.telemetry) != 1 {
		t.Fatalf("telemetry writes = %d, want 1", len(runs.telemetry))
	}
	got := runs.telemetry[0]
	if got.runID != "old-run" {
		t.Fatalf("telemetry runID = %q, want old-run", got.runID)
	}
	if got.telemetry.ParentModelCallCount != 2 || got.telemetry.ToolCallCount != 1 || got.telemetry.DirectSubagentCount != 1 {
		t.Fatalf("telemetry = %#v, want parent/tool/direct counts from stale rollout", got.telemetry)
	}
	if got.telemetry.OutputTokenCount == nil || *got.telemetry.OutputTokenCount != 12 {
		t.Fatalf("output tokens = %v, want stale-window delta 12", got.telemetry.OutputTokenCount)
	}
	if got.telemetry.ReasoningTokenCount == nil || *got.telemetry.ReasoningTokenCount != 5 {
		t.Fatalf("reasoning tokens = %v, want stale-window delta 5", got.telemetry.ReasoningTokenCount)
	}
	if gotErr := runs.ctxErrs[len(runs.ctxErrs)-1]; gotErr != nil {
		t.Fatalf("replacement start ctx err = %v, want fresh context after stale cleanup", gotErr)
	}
	cleanupDeadline, startDeadline := runs.deadlines[0], runs.deadlines[len(runs.deadlines)-1]
	if cleanupDeadline.IsZero() || startDeadline.Sub(cleanupDeadline) < cleanupWork {
		t.Fatalf("replacement start deadline is %v after the cleanup deadline, want at least %v: start must get its own budget, created after the stale cleanup finished", startDeadline.Sub(cleanupDeadline), cleanupWork)
	}
	if _, err := agenttelemetry.CodexTranscriptPath(providerSessionID); err != nil {
		t.Fatalf("CodexTranscriptPath(provider) = %v", err)
	}
}

// TestEnsureChatTmuxSession_ProviderSessionIDWriteFailureKillsPane covers the
// row write a "just fix the tmux_session_name write" patch would miss: it runs
// before the name write, so its failure strands the pane just as thoroughly.
func TestEnsureChatTmuxSession_ProviderSessionIDWriteFailureKillsPane(t *testing.T) {
	sess := &models.Session{ID: "s1", RepoID: "r1", WorktreePath: t.TempDir(), AgentName: "codex"}
	chat := &domain.AgentChat{ID: "c1", SessionID: sess.ID, AgentSessionID: "agent-provider-fail", AgentName: "codex"}
	chats := &chatStoreFake{chat: chat, updateProviderErr: errors.New("boom")}
	tmuxer := &fakeTmuxClient{available: true}
	srv := newEnsureRollbackTestServer(t, chats, sess, tmuxer, &fakeInteractiveSessionResolver{sessionID: "rollout-1"})
	runs := &fakeAgentRunStore{}
	srv.agentRuns = runs

	err := srv.ensureChatTmuxSession(context.Background(), chat, false)
	if err == nil {
		t.Fatalf("expected the provider_session_id write failure to propagate, got nil")
	}
	if !strings.Contains(err.Error(), "persist provider session id") {
		t.Fatalf("error = %v, want it to wrap %q", err, "persist provider session id")
	}
	wantName := tmux.ChatSessionName(sess.RepoID, chat.AgentSessionID)
	if got := tmuxer.killedSessions(); len(got) != 1 || got[0] != wantName {
		t.Fatalf("KillSession targets = %v, want exactly [%q]", got, wantName)
	}
	if tmuxer.hasSession {
		t.Fatalf("tmux session still live after a failed provider id write — the pane leaked")
	}
	if len(runs.started) != 0 || len(runs.stopped) != 0 {
		t.Fatalf("agent run writes = starts %v stops %v, want none before pane metadata persists", runs.started, runs.stopped)
	}
}

// TestEnsureChatTmuxSession_AlreadyLivePaneNotKilledOnWriteFailure is the
// anti-regression guard for the dominant risk: a pane this call did not create
// belongs to an earlier successful claim, so a transient row-write failure must
// never tear it down.
func TestEnsureChatTmuxSession_AlreadyLivePaneNotKilledOnWriteFailure(t *testing.T) {
	sess := &models.Session{ID: "s1", RepoID: "r1", WorktreePath: t.TempDir(), AgentName: "claude"}
	chat := &domain.AgentChat{ID: "c1", SessionID: sess.ID, AgentSessionID: "agent-already-live", AgentName: "claude"}
	chats := &chatStoreFake{chat: chat, updateNameErr: errors.New("boom")}
	tmuxer := &fakeTmuxClient{available: true, hasSession: true}
	srv := newEnsureRollbackTestServer(t, chats, sess, tmuxer, nil)

	err := srv.ensureChatTmuxSession(context.Background(), chat, false)
	if err == nil {
		t.Fatalf("expected the tmux_session_name write failure to propagate, got nil")
	}
	if got := tmuxer.killedSessions(); len(got) != 0 {
		t.Fatalf("KillSession targets = %v, want none for an already-live pane", got)
	}
	if !tmuxer.hasSession {
		t.Fatalf("already-live tmux session was killed by a failed row write")
	}
	if tmuxer.createdN != 0 {
		t.Fatalf("spawns = %d, want 0 for an already-live pane", tmuxer.createdN)
	}
}

func TestEnsureChatTmuxSession_DoesNotBackfillDefaultAccountWhenAlreadyLive(t *testing.T) {
	srv, accts := newAccountServer(t, newFakeCredStore(), nil)
	mustAddClaude(t, srv, "work", []byte("blob"))
	materializer := &fakeMaterializer{supports: true, env: map[string]string{"ANTHROPIC_API_KEY": "sk-default"}}
	srv.resolver = account.NewResolver(
		accountwiring.NewRegistry(accts),
		materializer,
		zerolog.Nop(),
	)
	sess := &models.Session{ID: "s1", RepoID: "r1", WorktreePath: t.TempDir(), AgentName: "claude"}
	sessionStore := &lifecycleSessionStoreFake{session: sess}
	chat := &domain.AgentChat{SessionID: sess.ID, AgentSessionID: "agent-live", AgentName: "claude"}
	srv.sessions = sessionStore
	srv.agentChats = &chatStoreFake{chat: chat}
	var tmuxCalls []string
	srv.chatTmux = tmux.NewClient(tmux.WithCommandFactory(func(ctx context.Context, _ string, args ...string) *exec.Cmd {
		tmuxCalls = append(tmuxCalls, strings.Join(args, " "))
		switch {
		case len(args) > 0 && args[0] == "-V":
			return exec.CommandContext(ctx, "true")
		case len(args) > 0 && args[0] == "has-session":
			return exec.CommandContext(ctx, "true")
		default:
			return exec.CommandContext(ctx, "false")
		}
	}))

	if err := srv.ensureChatTmuxSession(context.Background(), chat, true); err != nil {
		t.Fatalf("ensureChatTmuxSession: %v", err)
	}
	if sessionStore.updateCalls != 0 {
		t.Fatalf("session Update calls = %d, want 0 for already-live chat", sessionStore.updateCalls)
	}
	if materializer.calls != 0 {
		t.Fatalf("materializer calls = %d, want 0 for already-live chat", materializer.calls)
	}
	if sess.AccountID != nil {
		t.Fatalf("session AccountID = %q, want nil legacy binding unchanged", *sess.AccountID)
	}
	for _, call := range tmuxCalls {
		// NewSession runs as `start-server ; source-file -` with the logical
		// new-session on stdin (BOS-1511); either shape is a launch.
		if strings.HasPrefix(call, "new-session ") || tmux.IsNewSessionScript(strings.Fields(call)) {
			t.Fatalf("tmux calls = %v, want no new-session for already-live chat", tmuxCalls)
		}
	}
}

// newResumeBackfillFixture wires the attach-path legacy-backfill cases: a codex
// chat with no provider session id yet, and an already-live pane so
// spawnChatTmux returns OutcomeAlreadyLive without ever reaching the fd-path
// resolver — only the backfill under test calls it. The resolver is a test
// double, so nothing here scans a real codex sessions root.
func newResumeBackfillFixture(t *testing.T, resolver *fakeInteractiveSessionResolver) (*Server, *domain.AgentChat, *chatStoreFake, *fakeTmuxClient) {
	t.Helper()
	sess := &models.Session{ID: "s1", RepoID: "r1", WorktreePath: t.TempDir(), AgentName: "codex"}
	chat := &domain.AgentChat{
		ID:             "c1",
		SessionID:      sess.ID,
		AgentSessionID: "agent-resume-backfill",
		AgentName:      "codex",
		CreatedAt:      time.Now().Add(-time.Minute),
	}
	chats := &chatStoreFake{chat: chat}
	tmuxer := &fakeTmuxClient{available: true, hasSession: true}
	return newEnsureRollbackTestServer(t, chats, sess, tmuxer, resolver), chat, chats, tmuxer
}

// legacyCalls counts the backfill arm of the resolver (allowLegacyBackfill), as
// opposed to the fd-path resolution spawnChatTmux performs.
func legacyCalls(resolver *fakeInteractiveSessionResolver) int {
	n := 0
	for _, call := range resolver.calls {
		if call.allowLegacyBackfill {
			n++
		}
	}
	return n
}

// The reported failure: the attach-path legacy backfill timed out and its error
// took the whole chat attach down with it. It must now warn and continue.
func TestEnsureChatTmuxSession_ResumeBackfillErrorDoesNotFailAttach(t *testing.T) {
	resolver := &fakeInteractiveSessionResolver{legacyResolveErr: context.DeadlineExceeded}
	srv, chat, chats, tmuxer := newResumeBackfillFixture(t, resolver)

	if err := srv.ensureChatTmuxSession(context.Background(), chat, true); err != nil {
		t.Fatalf("ensureChatTmuxSession = %v, want nil — a failed backfill must not fail the attach", err)
	}
	if got := legacyCalls(resolver); got != 1 {
		t.Fatalf("legacy backfill resolutions = %d, want 1", got)
	}
	if got := tmuxer.killedSessions(); len(got) != 0 {
		t.Fatalf("KillSession targets = %v, want none — the already-live pane must survive", got)
	}
	if chat.ProviderSessionID != nil {
		t.Fatalf("provider session id = %q, want nil after a failed backfill", *chat.ProviderSessionID)
	}
	if chats.updateProviderCall != 0 {
		t.Fatalf("UpdateProviderSessionID calls = %d, want 0", chats.updateProviderCall)
	}
	if chats.updateNameCall != 1 {
		t.Fatalf("tmux_session_name write calls = %d, want 1 — the attach must still complete", chats.updateNameCall)
	}
}

// Warn-and-continue must not cost the happy path: a backfill that resolves still
// persists the id it found.
func TestEnsureChatTmuxSession_ResumeBackfillPersistsProviderSessionID(t *testing.T) {
	resolver := &fakeInteractiveSessionResolver{legacySessionID: "codex-legacy-1"}
	srv, chat, chats, _ := newResumeBackfillFixture(t, resolver)

	if err := srv.ensureChatTmuxSession(context.Background(), chat, true); err != nil {
		t.Fatalf("ensureChatTmuxSession: %v", err)
	}
	if chat.ProviderSessionID == nil || *chat.ProviderSessionID != "codex-legacy-1" {
		t.Fatalf("provider session id = %v, want codex-legacy-1", chat.ProviderSessionID)
	}
	if chats.updateProviderCall != 1 {
		t.Fatalf("UpdateProviderSessionID calls = %d, want 1", chats.updateProviderCall)
	}
}

// The backfill runs on a detached context, so cancelling the caller's request
// context mid-resolution must leave the backfill's own context live.
func TestEnsureChatTmuxSession_ResumeBackfillSurvivesRequestCancellation(t *testing.T) {
	resolver := &fakeInteractiveSessionResolver{legacySessionID: "codex-legacy-2"}
	srv, chat, chats, _ := newResumeBackfillFixture(t, resolver)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	// Cancel from inside the resolution rather than before the call: an
	// already-dead ctx would short-circuit s.tmux.Available and never reach the
	// backfill at all, making the assertion vacuous.
	resolver.cancelOnLegacyCall = cancel

	if err := srv.ensureChatTmuxSession(ctx, chat, true); err != nil {
		t.Fatalf("ensureChatTmuxSession: %v", err)
	}
	if !resolver.legacyCtxSeen {
		t.Fatal("legacy backfill never ran — the cancellation assertion would be vacuous")
	}
	if resolver.legacyCtxErr != nil {
		t.Fatalf("backfill context error = %v, want nil — it must not inherit the request's cancellation", resolver.legacyCtxErr)
	}
	if chats.updateProviderCall != 1 {
		t.Fatalf("UpdateProviderSessionID calls = %d, want 1", chats.updateProviderCall)
	}
}

// The backfill context is bounded by its own package-level budget, not by the
// caller's deadline and not by the 2s foreground fd budget.
func TestEnsureChatTmuxSession_ResumeBackfillUsesItsOwnBudget(t *testing.T) {
	old := providerSessionIDLegacyBackfillTimeout
	const budget = 37 * time.Minute
	providerSessionIDLegacyBackfillTimeout = budget
	defer func() { providerSessionIDLegacyBackfillTimeout = old }()
	ctx, cancel := context.WithDeadline(context.Background(), time.Now().Add(time.Minute))
	defer cancel()

	resolver := &fakeInteractiveSessionResolver{legacySessionID: "codex-legacy-3"}
	srv, chat, _, _ := newResumeBackfillFixture(t, resolver)

	before := time.Now()
	if err := srv.ensureChatTmuxSession(ctx, chat, true); err != nil {
		t.Fatalf("ensureChatTmuxSession: %v", err)
	}
	assertLegacyBackfillBudget(t, resolver, before, time.Now(), budget)
}

// A scan that finds an id at the very end of its budget must still persist it.
// The scan context is spent by construction here (the budget is shrunk to 1ns
// and the resolver still answers), so the persist can only succeed if it runs on
// its own detached context — reverting that split makes updateProviderCtxErr
// read DeadlineExceeded and the write get dropped, which the warn-and-continue
// branch above would otherwise swallow in silence.
func TestEnsureChatTmuxSession_ResumeBackfillPersistsWhenScanConsumesItsBudget(t *testing.T) {
	old := providerSessionIDLegacyBackfillTimeout
	providerSessionIDLegacyBackfillTimeout = time.Nanosecond
	defer func() { providerSessionIDLegacyBackfillTimeout = old }()

	resolver := &fakeInteractiveSessionResolver{legacySessionID: "codex-legacy-late", awaitLegacyCtx: true}
	srv, chat, chats, _ := newResumeBackfillFixture(t, resolver)

	if err := srv.ensureChatTmuxSession(context.Background(), chat, true); err != nil {
		t.Fatalf("ensureChatTmuxSession: %v", err)
	}
	if !errors.Is(resolver.legacyCtxErr, context.DeadlineExceeded) {
		t.Fatalf("scan context error = %v, want DeadlineExceeded (the budget must be spent for this test to mean anything)", resolver.legacyCtxErr)
	}
	if chats.updateProviderCall != 1 {
		t.Fatalf("UpdateProviderSessionID calls = %d, want 1 (a late-but-successful scan must still persist)", chats.updateProviderCall)
	}
	if chats.updateProviderCtxErr != nil {
		t.Fatalf("persist context error = %v, want nil (the write must not inherit the spent scan budget)", chats.updateProviderCtxErr)
	}
	if chats.updateProvider == nil || *chats.updateProvider != "codex-legacy-late" {
		t.Fatalf("persisted provider id = %v, want codex-legacy-late", chats.updateProvider)
	}
}

// The legacy backfill belongs to the resume path only; a fresh chat must not pay
// for a whole-corpus scan.
func TestEnsureChatTmuxSession_NonResumeSkipsLegacyBackfill(t *testing.T) {
	resolver := &fakeInteractiveSessionResolver{legacySessionID: "codex-legacy-4"}
	srv, chat, _, _ := newResumeBackfillFixture(t, resolver)

	if err := srv.ensureChatTmuxSession(context.Background(), chat, false); err != nil {
		t.Fatalf("ensureChatTmuxSession: %v", err)
	}
	if got := legacyCalls(resolver); got != 0 {
		t.Fatalf("legacy backfill resolutions = %d, want 0 on the non-resume path", got)
	}
	if chat.ProviderSessionID != nil {
		t.Fatalf("provider session id = %q, want nil", *chat.ProviderSessionID)
	}
}

func TestEnsureChatTmuxSession_CodexReattachPreservesUnresolvedChat(t *testing.T) {
	resolver := &fakeInteractiveSessionResolver{legacyAmbiguous: true, legacyReason: "multiple matching codex-tui rollouts found"}
	srv, chat, chats, tmuxer := newResumeBackfillFixture(t, resolver)
	tmuxer.hasSession = false
	err := srv.ensureChatTmuxSession(context.Background(), chat, true)
	if err == nil || !strings.Contains(err.Error(), "cannot resume Codex") {
		t.Fatalf("want resume refusal after ambiguous discovery, got %v", err)
	}
	if tmuxer.createdN != 0 || chats.updateProviderCall != 0 || chats.updateNameCall != 0 {
		t.Fatalf("reattach replaced unresolved chat: panes=%d providerWrites=%d paneWrites=%d", tmuxer.createdN, chats.updateProviderCall, chats.updateNameCall)
	}
	if len(tmuxer.killedSessions()) != 0 {
		t.Fatal("failed resume killed a pane")
	}
}

func TestEnsureChatTmuxSession_CodexReattachUsesRecoveredHistory(t *testing.T) {
	resolver := &fakeInteractiveSessionResolver{legacySessionID: "recovered-codex-history"}
	srv, chat, _, tmuxer := newResumeBackfillFixture(t, resolver)
	tmuxer.hasSession = false
	srv.wakeHook.transcripts = &fakeTranscriptOracle{existsFor: map[string]bool{"recovered-codex-history": true}}
	builder := &fakeArgvBuilder{resume: map[string][]string{"codex": {"codex", "resume"}}}
	srv.wakeHook.argv = builder
	if err := srv.ensureChatTmuxSession(context.Background(), chat, true); err != nil {
		t.Fatal(err)
	}
	if len(builder.calls) != 1 || !builder.calls[0].resume || builder.calls[0].agentSessionID != "recovered-codex-history" {
		t.Fatalf("did not resume recovered conversation: %+v", builder.calls)
	}
}

// TestRecordInteractiveAgentRunStartResetsModelAcrossAgents is the run-record
// half of BOS-1281. Both session fallbacks (EffectiveModel, then Model) were
// taken raw, so a codex chat with no model of its own was recorded against the
// claude session's model id — wrong in the telemetry and in the cost join that
// reads it.
func TestRecordInteractiveAgentRunStartResetsModelAcrossAgents(t *testing.T) {
	started := time.Date(2026, 8, 26, 1, 0, 0, 0, time.UTC)
	sess := &models.Session{ID: "s1", AgentName: "claude", Model: "claude-opus-4", EffectiveModel: "claude-opus-4"}

	t.Run("a cross-agent chat records no model", func(t *testing.T) {
		runs := &fakeAgentRunStore{}
		srv := &Server{environmentOverlay: dotenv.OverlayWithRepo, agentRuns: runs, logger: zerolog.Nop()}
		chat := &domain.AgentChat{SessionID: sess.ID, AgentSessionID: "agent-cross", AgentName: "codex"}

		srv.recordInteractiveAgentRunStart(context.Background(), sess, chat, started)

		if len(runs.started) != 1 {
			t.Fatalf("agent run starts = %d, want 1", len(runs.started))
		}
		if got := runs.started[0].Model; got != "" {
			t.Fatalf("recorded model = %q, want empty: a codex run must not be credited a claude model id", got)
		}
	})

	// The other direction, so the reset cannot become "always empty".
	t.Run("a same-agent chat still inherits the session model", func(t *testing.T) {
		runs := &fakeAgentRunStore{}
		srv := &Server{environmentOverlay: dotenv.OverlayWithRepo, agentRuns: runs, logger: zerolog.Nop()}
		chat := &domain.AgentChat{SessionID: sess.ID, AgentSessionID: "agent-same", AgentName: "claude"}

		srv.recordInteractiveAgentRunStart(context.Background(), sess, chat, started)

		if len(runs.started) != 1 {
			t.Fatalf("agent run starts = %d, want 1", len(runs.started))
		}
		if got := runs.started[0].Model; got != "claude-opus-4" {
			t.Fatalf("recorded model = %q, want the session's claude-opus-4", got)
		}
	})
}

// TestRecordChat_RejectsGlobShapedAgentSessionID: an agent_session_id ends up
// in transcript lookups, so glob metacharacters and path separators are refused
// for every agent before a row is created.
func TestRecordChat_RejectsGlobShapedAgentSessionID(t *testing.T) {
	for _, id := range []string{"*", "a?b", "[0-9a-f]*", "a/b", `a\b`, "../x"} {
		t.Run(id, func(t *testing.T) {
			srv, chats := newRecordChatTestServer(&models.Session{ID: "s1", AgentName: "claude"})
			_, err := srv.RecordChat(context.Background(), connect.NewRequest(&pb.RecordChatRequest{
				SessionId:      "s1",
				AgentSessionId: id,
			}))
			if connect.CodeOf(err) != connect.CodeInvalidArgument {
				t.Fatalf("RecordChat(%q) code = %v (err %v), want InvalidArgument", id, connect.CodeOf(err), err)
			}
			if chats.created != nil {
				t.Fatalf("RecordChat(%q) created a row", id)
			}
		})
	}
}

// TestRecordChat_FileTranscriptAgentsRequireCanonicalUUID: the Codex plugin resolves the
// transcript from this id, so a Codex chat only accepts a canonical lowercase
// UUID — whether Codex comes from the override or the session's agent.
func TestRecordChat_FileTranscriptAgentsRequireCanonicalUUID(t *testing.T) {
	const valid = "0199a3c1-7b2e-7d40-9c55-1a2b3c4d5e6f"
	for _, tc := range []struct {
		name     string
		override *string
		sessAgt  string
	}{
		{"override", strPtr("codex"), "claude"},
		{"inherited", nil, "codex"},
		{"claude override", strPtr("claude"), "codex"},
		{"claude inherited", nil, "claude"},
		{"claude default", nil, ""},
		{"antigravity inherited", nil, "antigravity"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, id := range []string{"*", "agent-1", "0199A3C1-7B2E-7D40-9C55-1A2B3C4D5E6F", "{" + valid + "}", valid + "x"} {
				srv, chats := newRecordChatTestServer(&models.Session{ID: "s1", AgentName: tc.sessAgt})
				_, err := srv.RecordChat(context.Background(), connect.NewRequest(&pb.RecordChatRequest{
					SessionId:      "s1",
					AgentSessionId: id,
					AgentName:      tc.override,
				}))
				if connect.CodeOf(err) != connect.CodeInvalidArgument {
					t.Fatalf("RecordChat(%q) code = %v (err %v), want InvalidArgument", id, connect.CodeOf(err), err)
				}
				if chats.created != nil {
					t.Fatalf("RecordChat(%q) created a row", id)
				}
			}

			srv, chats := newRecordChatTestServer(&models.Session{ID: "s1", AgentName: tc.sessAgt})
			if _, err := srv.RecordChat(context.Background(), connect.NewRequest(&pb.RecordChatRequest{
				SessionId:      "s1",
				AgentSessionId: valid,
				AgentName:      tc.override,
			})); err != nil {
				t.Fatalf("RecordChat(canonical UUID): %v", err)
			}
			if chats.created == nil || chats.created.AgentSessionID != valid {
				t.Fatalf("canonical UUID not recorded: %+v", chats.created)
			}
		})
	}
}

func TestRecordChat_ExistingFileTranscriptChatRejectsInvalidUUID(t *testing.T) {
	for _, agentName := range []string{"claude", "codex", ""} {
		t.Run(agentName, func(t *testing.T) {
			srv, chats := newRecordChatTestServer(&models.Session{ID: "s1", AgentName: agentName})
			chats.existing = &domain.AgentChat{SessionID: "s1", AgentSessionID: "x", AgentName: agentName}
			_, err := srv.RecordChat(context.Background(), connect.NewRequest(&pb.RecordChatRequest{SessionId: "s1", AgentSessionId: "x"}))
			if connect.CodeOf(err) != connect.CodeInvalidArgument {
				t.Fatalf("RecordChat legacy id code = %v, err %v", connect.CodeOf(err), err)
			}
			if chats.created != nil {
				t.Fatal("invalid legacy id created a row")
			}
		})
	}
}

func TestRecordChat_OpenCodeDoesNotRequireUUID(t *testing.T) {
	srv, chats := newRecordChatTestServer(&models.Session{ID: "s1", AgentName: "opencode"})
	_, err := srv.RecordChat(context.Background(), connect.NewRequest(&pb.RecordChatRequest{SessionId: "s1", AgentSessionId: "ses_example"}))
	if err != nil {
		t.Fatal(err)
	}
	if chats.created == nil || chats.created.AgentSessionID != "ses_example" {
		t.Fatalf("OpenCode id not recorded: %+v", chats.created)
	}
}

// A resume of a chat with no row and no saved conversation (one deleted after
// the caller listed it) must not record a row or start a brand-new agent under
// the old id: that is how selecting a session launched the operator into a new
// chat. A lost chat whose conversation survives can still be recorded again.
func TestRecordChat_ResumeNeedsARowOrASavedConversation(t *testing.T) {
	const id = "0258e22a-dff1-4a9c-81c2-731f25767b03"
	for _, tc := range []struct {
		name       string
		transcript bool
		wantCode   connect.Code
	}{
		{name: "deleted chat", wantCode: connect.CodeNotFound},
		{name: "lost chat with a saved conversation", transcript: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv, chats := newRecordChatTestServer(&models.Session{ID: "s1", AgentName: "claude", WorktreePath: "/work"})
			oracle := &fakeTranscriptOracle{exists: tc.transcript}
			srv.wakeHook.transcripts = oracle
			_, err := srv.RecordChat(context.Background(), connect.NewRequest(&pb.RecordChatRequest{
				SessionId: "s1", AgentSessionId: id, Title: "New chat", Resume: true,
			}))
			if tc.wantCode != 0 {
				if connect.CodeOf(err) != tc.wantCode {
					t.Fatalf("RecordChat err = %v, want code %v", err, tc.wantCode)
				}
				if chats.created != nil {
					t.Fatalf("recorded a new chat %+v for a resume of a deleted chat", *chats.created)
				}
			} else {
				if err != nil {
					t.Fatalf("RecordChat: %v", err)
				}
				if chats.created == nil {
					t.Fatal("a lost chat with a saved conversation was not recorded")
				}
			}
			if want := []transcriptCall{{agentName: "claude", workDir: "/work", agentSessionID: id}}; !slices.Equal(oracle.calls, want) {
				t.Fatalf("transcript probes = %+v, want %+v", oracle.calls, want)
			}
		})
	}
}

func TestRecordChat_NewChatSkipsTheTranscriptProbe(t *testing.T) {
	srv, chats := newRecordChatTestServer(&models.Session{ID: "s1", AgentName: "claude", WorktreePath: "/work"})
	oracle := &fakeTranscriptOracle{}
	srv.wakeHook.transcripts = oracle
	if _, err := srv.RecordChat(context.Background(), connect.NewRequest(&pb.RecordChatRequest{
		SessionId: "s1", AgentSessionId: "29463df3-4d75-43ff-9997-20628bbc3f0b", Title: "New chat",
	})); err != nil {
		t.Fatalf("RecordChat: %v", err)
	}
	if chats.created == nil {
		t.Fatal("a new chat was not recorded")
	}
	if len(oracle.calls) != 0 {
		t.Fatalf("a new chat probed for a transcript: %+v", oracle.calls)
	}
}

// agentTranscriptOracle has a saved conversation only for one agent's id.
type agentTranscriptOracle struct {
	agentName, agentSessionID string
}

func (o agentTranscriptOracle) TranscriptExists(_ context.Context, agentName, _, agentSessionID string) bool {
	return agentName == o.agentName && agentSessionID == o.agentSessionID
}

// The documented way to resurrect a lost codex chat records its rollout id
// with resume set. A codex conversation is found only by the codex lookup, so
// the probe must ask the agent the chat is recorded under, whether the
// request names it or the session's agent supplies it.
func TestRecordChat_ResumeOfACodexRolloutProbesCodex(t *testing.T) {
	const rollout = "019a2b3c-4d5e-7f60-8a9b-0c1d2e3f4a5b"
	for _, tc := range []struct {
		name         string
		sessionAgent string
		requestAgent *string
	}{
		{name: "agent named on the request", sessionAgent: "claude", requestAgent: strPtr("codex")},
		{name: "the session's agent", sessionAgent: "codex"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv, chats := newRecordChatTestServer(&models.Session{ID: "s1", AgentName: tc.sessionAgent, WorktreePath: "/work"})
			srv.wakeHook.transcripts = agentTranscriptOracle{agentName: "codex", agentSessionID: rollout}
			if _, err := srv.RecordChat(context.Background(), connect.NewRequest(&pb.RecordChatRequest{
				SessionId: "s1", AgentSessionId: rollout, AgentName: tc.requestAgent, Title: "Lost chat", Resume: true,
			})); err != nil {
				t.Fatalf("RecordChat: %v; want the codex rollout resumed", err)
			}
			if chats.created == nil || chats.created.AgentName != "codex" {
				t.Fatalf("recorded %+v, want the rollout recorded as a codex chat", chats.created)
			}
		})
	}
}

// livePaneTmux reports exactly one tmux session alive.
type livePaneTmux struct {
	*fakeTmuxClient
	live string
}

func (l livePaneTmux) HasSession(_ context.Context, name string) bool { return name == l.live }

// A chat whose row is gone while its pane still runs (DeleteChat logs a failed
// kill and deletes the row anyway) is re-adopted by a resume of its id, even
// with no saved conversation yet; another chat's live pane does not count.
func TestRecordChat_ResumeReadoptsALivePaneWithNoRow(t *testing.T) {
	const id = "0258e22a-dff1-4a9c-81c2-731f25767b03"
	for _, tc := range []struct {
		name     string
		paneOf   string
		wantCode connect.Code
	}{
		{name: "its own pane is live", paneOf: id},
		{name: "only another chat's pane is live", paneOf: "6f1c2d3e-4b5a-4c6d-8e7f-9a0b1c2d3e4f", wantCode: connect.CodeNotFound},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			database := setupServerTestDB(t)
			repo, err := db.NewRepoStore(database).Create(ctx, db.CreateRepoParams{DisplayName: "pane", LocalPath: t.TempDir(), OriginURL: "https://github.com/test/pane", DefaultBaseBranch: "main", WorktreeBaseDir: t.TempDir()})
			if err != nil {
				t.Fatal(err)
			}
			sess, err := db.NewSessionStore(database).Create(ctx, db.CreateSessionParams{RepoID: repo.ID, Title: "Pane", WorktreePath: t.TempDir(), BranchName: "fix/pane", AgentName: "claude"})
			if err != nil {
				t.Fatal(err)
			}
			chats := db.NewAgentChatStore(database)
			livePane := tmux.ChatSessionName(repo.ID, tc.paneOf)
			tmuxer := &fakeTmuxClient{available: true}
			srv := newEnsureRollbackTestServer(t, chats, sess, tmuxer, nil)
			srv.wakeHook.spawner = livePaneTmux{fakeTmuxClient: tmuxer, live: livePane}
			srv.initDeferrers()

			resp, err := srv.RecordChat(ctx, connect.NewRequest(&pb.RecordChatRequest{
				SessionId: sess.ID, AgentSessionId: id, Title: "Pane", Resume: true,
			}))
			if tc.wantCode != 0 {
				if connect.CodeOf(err) != tc.wantCode {
					t.Fatalf("RecordChat err = %v, want code %v", err, tc.wantCode)
				}
				if _, getErr := chats.GetByAgentSessionID(ctx, id); getErr == nil {
					t.Fatal("recorded a row for a chat with no pane and no conversation")
				}
				return
			}
			if err != nil {
				t.Fatalf("RecordChat: %v; want the live pane re-adopted", err)
			}
			if got := resp.Msg.GetChat().GetTmuxSessionName(); got != livePane {
				t.Fatalf("tmux session = %q, want the live pane %q", got, livePane)
			}
			if tmuxer.createdN != 0 {
				t.Fatalf("spawned %d new panes, want the live one re-adopted", tmuxer.createdN)
			}
		})
	}
}
