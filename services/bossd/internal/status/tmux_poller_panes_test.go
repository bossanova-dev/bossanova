package status

import (
	"context"
	"fmt"
	"maps"
	"os/exec"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/models"
	"github.com/recurser/bossd/internal/adapter/tmux"
	"github.com/recurser/bossd/internal/agent"
	"github.com/recurser/bossd/internal/domain"
	"github.com/rs/zerolog"
)

const skipSlowPollerTest = "skipping slow tmux status poller test in -short; run make test-bossd for coverage"

// listPanesCmd answers `tmux list-panes -a -F ...` from the mock's sessions and
// dead maps in the production row shape (session, window_active, pane_active,
// pane_dead). It returns nil for every other subcommand. The caller holds f.mu.
func (f *mockTmuxFactory) listPanesCmd(ctx context.Context, args []string) *exec.Cmd {
	if len(args) == 0 || args[0] != "list-panes" {
		return nil
	}
	var b strings.Builder
	for _, name := range slices.Sorted(maps.Keys(f.sessions)) {
		if !f.sessions[name] {
			continue
		}
		dead := 0
		if f.dead[name] {
			dead = 1
		}
		fmt.Fprintf(&b, "%s\t1\t1\t%d\n", name, dead)
	}
	cmd := exec.CommandContext(ctx, "cat")
	cmd.Stdin = strings.NewReader(b.String())
	return cmd
}

// countingTmux wraps a command factory and counts invocations per tmux
// subcommand, optionally failing list-panes the way an unreadable tmux would.
type countingTmux struct {
	inner         func(ctx context.Context, name string, args ...string) *exec.Cmd
	failListPanes bool
	// listPanes, when set, is what list-panes prints whatever the mock hosts.
	listPanes *string

	mu    sync.Mutex
	calls map[string]int
}

func (c *countingTmux) factory(ctx context.Context, name string, args ...string) *exec.Cmd {
	c.mu.Lock()
	if c.calls == nil {
		c.calls = map[string]int{}
	}
	if len(args) > 0 {
		c.calls[args[0]]++
	}
	fail := c.failListPanes && len(args) > 0 && args[0] == "list-panes"
	isStale := c.listPanes != nil && len(args) > 0 && args[0] == "list-panes"
	c.mu.Unlock()
	if isStale {
		cmd := exec.CommandContext(ctx, "cat")
		cmd.Stdin = strings.NewReader(*c.listPanes)
		return cmd
	}
	if fail {
		return exec.CommandContext(ctx, "sh", "-c", `printf '%s\n' "protocol error" >&2; exit 1`)
	}
	return c.inner(ctx, name, args...)
}

func (c *countingTmux) count(sub string) int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.calls[sub]
}

type pollFixture struct {
	poller  *TmuxStatusPoller
	tracker *Tracker
	factory *mockTmuxFactory
	tmux    *countingTmux
	client  *claudeFakeClient
}

// newPollFixture wires one claude chat per name in `names` against a mock tmux
// whose sessions all start alive with the given pane content.
func newPollFixture(t *testing.T, content string, names ...string) *pollFixture {
	t.Helper()
	chats := map[string]*domain.AgentChat{}
	factory := &mockTmuxFactory{
		sessions: map[string]bool{},
		captures: map[string]string{},
		dead:     map[string]bool{},
	}
	for _, name := range names {
		tmuxName := "boss-" + name
		chats[name] = &domain.AgentChat{AgentSessionID: name, AgentName: "claude", TmuxSessionName: &tmuxName}
		factory.sessions[tmuxName] = true
		factory.captures[tmuxName] = content
	}
	counter := &countingTmux{inner: factory.factory}
	client := &claudeFakeClient{}
	tracker := NewTracker()
	poller := NewTmuxStatusPoller(tracker, &mockChatStore{chats: chats}, nil,
		tmux.NewClient(tmux.WithCommandFactory(counter.factory)),
		agent.NewClients(map[string]agent.RunnerClient{"claude": client}), zerolog.Nop())
	for _, name := range names {
		poller.RegisterChat(name)
	}
	return &pollFixture{poller: poller, tracker: tracker, factory: factory, tmux: counter, client: client}
}

func TestPollOnce_OneListPanesReplacesPerChatLivenessProbes(t *testing.T) {
	if testing.Short() {
		t.Skip(skipSlowPollerTest)
	}
	fx := newPollFixture(t, "Working on code...", "a", "b", "c")
	fx.poller.pollOnce(context.Background())

	if got := fx.tmux.count("list-panes"); got != 1 {
		t.Errorf("list-panes calls = %d, want 1", got)
	}
	if h, d := fx.tmux.count("has-session"), fx.tmux.count("display-message"); h != 0 || d != 0 {
		t.Errorf("per-chat probes ran: has-session=%d display-message=%d", h, d)
	}
	for _, name := range []string{"a", "b", "c"} {
		if e := fx.tracker.Get(name); e == nil || e.Status != pb.ChatStatus_CHAT_STATUS_WORKING {
			t.Errorf("chat %s entry = %+v, want WORKING", name, e)
		}
	}
}

func TestPollOnce_MissingAndDeadSessionsFromSnapshot(t *testing.T) {
	if testing.Short() {
		t.Skip(skipSlowPollerTest)
	}
	for _, failListPanes := range []bool{false, true} {
		t.Run(fmt.Sprintf("listPanesFails=%v", failListPanes), func(t *testing.T) {
			fx := newPollFixture(t, "Working on code...", "live", "gone", "zombie")
			fx.tmux.failListPanes = failListPanes
			fx.factory.sessions["boss-gone"] = false
			fx.factory.dead["boss-zombie"] = true
			fx.poller.pollOnce(context.Background())

			want := map[string]pb.ChatStatus{
				"live":   pb.ChatStatus_CHAT_STATUS_WORKING,
				"gone":   pb.ChatStatus_CHAT_STATUS_STOPPED,
				"zombie": pb.ChatStatus_CHAT_STATUS_STOPPED,
			}
			for name, status := range want {
				if e := fx.tracker.Get(name); e == nil || e.Status != status {
					t.Errorf("chat %s entry = %+v, want %v", name, e, status)
				}
			}
			if !fx.factory.wasKilled("boss-zombie") {
				t.Error("dead pane was not reaped")
			}
			if fx.factory.wasKilled("boss-live") || fx.factory.wasKilled("boss-gone") {
				t.Error("a live or missing session was killed")
			}
			if failListPanes && fx.tmux.count("has-session") == 0 {
				t.Error("failed list-panes did not fall back to per-session probes")
			}
		})
	}
}

// An account switch closes a chat's pane and opens one of the same name, so a
// tick can read the gap between them. The chat must keep its pane name: without
// it no later tick would look at the chat again.
func TestPollOnce_KeepsAChatWhosePaneIsBeingReplaced_DaemonLifecycle_AC557201(t *testing.T) {
	if testing.Short() {
		t.Skip(skipSlowPollerTest)
	}
	for name, gap := range map[string]string{
		"missing": "",
		"exited":  "boss-a\t1\t1\t1\n",
	} {
		t.Run(name, func(t *testing.T) {
			fx := newPollFixture(t, "Working on code...", "a")
			fx.tmux.listPanes = &gap
			fx.poller.pollOnce(context.Background())
			if fx.factory.wasKilled("boss-a") {
				t.Error("the replacement pane was killed")
			}

			fx.tmux.listPanes = nil
			fx.poller.pollOnce(context.Background())
			if e := fx.tracker.Get("a"); e == nil || e.Status != pb.ChatStatus_CHAT_STATUS_WORKING {
				t.Errorf("chat entry = %+v, want WORKING", e)
			}
		})
	}
}

func TestPollOnce_UnchangedPaneReusesPureVerdicts(t *testing.T) {
	if testing.Short() {
		t.Skip(skipSlowPollerTest)
	}
	ctx := context.Background()
	fx := newPollFixture(t, "Working on code...", "a")
	tmuxName := "boss-a"

	fx.poller.pollOnce(ctx)
	if got := fx.client.limitCalls.Load(); got != 1 {
		t.Fatalf("limit calls after first tick = %d, want 1", got)
	}
	if got := fx.client.hasPromptCalls.Load(); got != 1 {
		t.Fatalf("question calls after first tick = %d, want 1", got)
	}

	// Age the capture past the idle threshold so the working-indicator branch
	// runs; no sleeping, the poller reads the stamp it is given.
	fx.poller.mu.Lock()
	e := fx.poller.prevCaptures["a"]
	e.at = time.Now().Add(-2 * IdleThreshold)
	fx.poller.prevCaptures["a"] = e
	fx.poller.mu.Unlock()

	for range 3 {
		fx.poller.pollOnce(ctx)
	}
	if got := fx.client.limitCalls.Load(); got != 1 {
		t.Errorf("limit calls on unchanged pane = %d, want 1", got)
	}
	if got := fx.client.hasPromptCalls.Load(); got != 1 {
		t.Errorf("question calls on unchanged pane = %d, want 1", got)
	}
	if got := fx.client.workingCalls.Load(); got != 1 {
		t.Errorf("working-indicator calls on unchanged pane = %d, want 1", got)
	}

	fx.factory.mu.Lock()
	fx.factory.captures[tmuxName] = "Working on different code..."
	fx.factory.mu.Unlock()
	fx.poller.pollOnce(ctx)
	if got := fx.client.limitCalls.Load(); got != 2 {
		t.Errorf("limit calls after pane change = %d, want 2", got)
	}
	if got := fx.client.hasPromptCalls.Load(); got != 2 {
		t.Errorf("question calls after pane change = %d, want 2", got)
	}
}

func TestPollOnce_LimitedPaneIsReaskedEveryTick(t *testing.T) {
	if testing.Short() {
		t.Skip(skipSlowPollerTest)
	}
	fx := newPollFixture(t, "limit reached", "a")
	fx.client.limited = true
	fx.client.limitResetAt = time.Now().Add(time.Hour)

	for range 3 {
		fx.poller.pollOnce(context.Background())
	}
	if got := fx.client.limitCalls.Load(); got != 3 {
		t.Errorf("limit calls on unchanged limited pane = %d, want 3 (reset time is wall-clock relative)", got)
	}
	if e := fx.tracker.Get("a"); e == nil || e.Status != pb.ChatStatus_CHAT_STATUS_LIMITED {
		t.Errorf("entry = %+v, want LIMITED", e)
	}
}

// countingSessions counts Get calls so a test can pin one session load per chat
// per tick.
type countingSessions struct {
	mockSessionStore
	mu   sync.Mutex
	gets int
}

func (c *countingSessions) Get(ctx context.Context, id string) (*models.Session, error) {
	c.mu.Lock()
	c.gets++
	c.mu.Unlock()
	return c.mockSessionStore.Get(ctx, id)
}

func TestPollOnce_LoadsEachChatSessionOncePerTick(t *testing.T) {
	if testing.Short() {
		t.Skip(skipSlowPollerTest)
	}
	// A question pane exercises the title refresh and the LastTurnIsUser
	// reconcile, which used to load the session separately.
	fx := newPollFixture(t, "  Allow Claude to run this command?\n\n  ❯ Allow\n    Allow once\n    Deny\n", "a")
	sessions := &countingSessions{mockSessionStore: mockSessionStore{sessions: map[string]*models.Session{
		"s1": {ID: "s1", WorktreePath: t.TempDir()},
	}}}
	chats := fx.poller.chats.(*mockChatStore)
	chats.chats["a"].SessionID = "s1"
	fx.poller.sessions = sessions

	fx.poller.pollOnce(context.Background())

	if sessions.gets != 1 {
		t.Errorf("session loads per tick = %d, want 1", sessions.gets)
	}
	if fx.client.titleCalls.Load() != 1 || fx.client.lastTurnCalls.Load() != 1 {
		t.Errorf("title=%d lastTurn=%d, want both steps to have run", fx.client.titleCalls.Load(), fx.client.lastTurnCalls.Load())
	}
}
