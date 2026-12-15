package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/recurser/bossd/internal/domain"

	"connectrpc.com/connect"
	"github.com/rs/zerolog"
	"go.uber.org/goleak"

	"github.com/recurser/bossalib/daemonstate"
	bossanovav1 "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/kit/config"
	"github.com/recurser/bossalib/kit/telemetry"
	server "github.com/recurser/bossd/api/daemon"
	"github.com/recurser/bossd/api/upstream"
	"github.com/recurser/bossd/internal/accountwiring"
	"github.com/recurser/bossd/internal/adapter/tmux"
	"github.com/recurser/bossd/internal/callback"
	"github.com/recurser/bossd/internal/chatupload"
)

type sendChatMessageStub struct {
	response *connect.Response[bossanovav1.SendChatMessageResponse]
	err      error
}

func (s sendChatMessageStub) SendChatMessage(context.Context, *connect.Request[bossanovav1.SendChatMessageRequest]) (*connect.Response[bossanovav1.SendChatMessageResponse], error) {
	return s.response, s.err
}

type tmuxChatListStub struct {
	chats []*domain.AgentChat
	err   error
}

func (s tmuxChatListStub) ListWithTmuxSession(context.Context) ([]*domain.AgentChat, error) {
	return s.chats, s.err
}

type tmuxStatusStub struct {
	alive map[string]bool
	errs  map[string]error
}

func (s tmuxStatusStub) HasSessionStatus(_ context.Context, sessionName string) (bool, error) {
	if err := s.errs[sessionName]; err != nil {
		return false, err
	}
	return s.alive[sessionName], nil
}

func TestLiveTmuxAgentSessionIDsRetainsIndeterminateProbes(t *testing.T) {
	aliveName := "tmux-live"
	errorName := "tmux-unknown"
	deadName := "tmux-dead"
	got := liveTmuxAgentSessionIDs(context.Background(), tmuxChatListStub{chats: []*domain.AgentChat{
		{AgentSessionID: "agent-live", TmuxSessionName: &aliveName},
		{AgentSessionID: "agent-unknown", TmuxSessionName: &errorName},
		{AgentSessionID: "agent-dead", TmuxSessionName: &deadName},
	}}, tmuxStatusStub{
		alive: map[string]bool{aliveName: true, deadName: false},
		errs:  map[string]error{errorName: errors.New("tmux unavailable")},
	})
	want := []string{"agent-live", "agent-unknown"}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("liveTmuxAgentSessionIDs = %v, want %v", got, want)
	}
}

func TestDeliverChatMessageRejectsUndeliveredResponses(t *testing.T) {
	tests := []struct {
		name string
		stub sendChatMessageStub
	}{
		{name: "rpc error", stub: sendChatMessageStub{err: errors.New("unavailable")}},
		{name: "nil response", stub: sendChatMessageStub{}},
		{name: "nil message", stub: sendChatMessageStub{response: connect.NewResponse[bossanovav1.SendChatMessageResponse](nil)}},
		{name: "undelivered", stub: sendChatMessageStub{response: connect.NewResponse(&bossanovav1.SendChatMessageResponse{Delivered: false})}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if err := deliverChatMessage(context.Background(), tt.stub, "chat-1", "message"); err == nil {
				t.Fatal("deliverChatMessage() error = nil, want error")
			}
		})
	}
}

// The server refuses a send into an occupied composer with a connect error
// wrapping the tmux refusal. The callback worker must still see it through
// that error, or it spends an attempt on every refusal.
func TestDeliverCallbackMessageMarksAnOccupiedComposer(t *testing.T) {
	occupied := connect.NewError(connect.CodeFailedPrecondition,
		fmt.Errorf("send message (delivery state: composer occupied): %w", tmux.ErrComposerOccupied))
	err := deliverCallbackMessage(context.Background(), sendChatMessageStub{err: occupied}, "chat-1", "message")
	if !errors.Is(err, callback.ErrComposerOccupied) {
		t.Fatalf("deliverCallbackMessage() error = %v, want it marked callback.ErrComposerOccupied", err)
	}

	err = deliverCallbackMessage(context.Background(), sendChatMessageStub{err: errors.New("unavailable")}, "chat-1", "message")
	if err == nil || errors.Is(err, callback.ErrComposerOccupied) {
		t.Fatalf("deliverCallbackMessage() error = %v, want an unmarked failure", err)
	}
}

// TestDeliverChatMessageErrorNamesDeliveryState guards the diagnosis that
// BOS-598 moved. An unconfirmed submit used to arrive here as a CodeInternal
// error whose message the rpc-error branch wrapped and logged; it now arrives as
// a SUCCESSFUL rpc carrying delivered=false. All three workers sharing this
// primitive (callback delivery, transient resume, broadcast delivery) log only
// what it returns, so collapsing that to a bare "not delivered" would erase the
// reason for exactly the case that is hardest to diagnose — and would hide that
// the capped-backoff retry they schedule can double-deliver a message the pane
// may already be running.
func TestDeliverChatMessageErrorNamesDeliveryState(t *testing.T) {
	tests := []struct {
		name     string
		response *bossanovav1.SendChatMessageResponse
		want     []string
		// wantOnce are substrings the rendered reason must state exactly once.
		// The server's notice_text already ends with the resend guidance, so a
		// headline that repeats it prints the same sentence twice in one log line.
		wantOnce []string
	}{
		{
			name: "unconfirmed carries the state and the notice",
			response: &bossanovav1.SendChatMessageResponse{
				Delivered:     false,
				DeliveryState: bossanovav1.SendChatMessageResponse_DELIVERY_STATE_UNCONFIRMED,
				NoticeText:    "message delivery could not be confirmed: capture-pane failed",
			},
			want:     []string{"unconfirmed", "may already have been submitted", "capture-pane failed"},
			wantOnce: []string{"may already have been submitted"},
		},
		{
			name: "unconfirmed states the server's own guidance once",
			response: &bossanovav1.SendChatMessageResponse{
				Delivered:     false,
				DeliveryState: bossanovav1.SendChatMessageResponse_DELIVERY_STATE_UNCONFIRMED,
				NoticeText: "message delivery could not be confirmed on tmux session \"boss-1\": capture-pane failed; " +
					"the message may already have been submitted; check the pane before resending",
			},
			want:     []string{"unconfirmed", "check the pane before resending"},
			wantOnce: []string{"may already have been submitted"},
		},
		{
			name: "not submitted names the payload's known state",
			response: &bossanovav1.SendChatMessageResponse{
				Delivered:     false,
				DeliveryState: bossanovav1.SendChatMessageResponse_DELIVERY_STATE_NOT_SUBMITTED,
			},
			want: []string{"not submitted"},
		},
		{
			name:     "unset state keeps the generic reason",
			response: &bossanovav1.SendChatMessageResponse{Delivered: false},
			want:     []string{"not delivered"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			stub := sendChatMessageStub{response: connect.NewResponse(tt.response)}
			err := deliverChatMessage(context.Background(), stub, "chat-1", "message")
			if err == nil {
				t.Fatal("deliverChatMessage() error = nil, want error")
			}
			for _, want := range tt.want {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("deliverChatMessage() error = %q, want it to mention %q", err, want)
				}
			}
			for _, once := range tt.wantOnce {
				if got := strings.Count(err.Error(), once); got != 1 {
					t.Errorf("deliverChatMessage() error = %q, mentions %q %d times, want exactly once", err, once, got)
				}
			}
		})
	}
}

// TestRun_GracefulShutdown_NoGoroutineLeak boots the full daemon with an
// isolated DB + socket, sends a synthetic SIGTERM, and asserts run() returns
// within 10s without leaking goroutines. This is the end-to-end guard for
// the shutdownWG discipline added in the Sprint 2 FL1 work: if any daemon
// goroutine is spawned without being tracked (or respects a ctx that doesn't
// fire during shutdown), goleak will catch it here.
//
// The hung-plugin Ping scenario is covered at the plugin-host level by
// plugin.TestStopNoGoroutineLeak — Kill() fires SIGTERM/SIGKILL regardless
// of Ping state, and the pingAll loop now snapshots under the lock and
// times out each ping outside it.
func TestRun_GracefulShutdown_NoGoroutineLeak(t *testing.T) {
	// lumberjack's mill goroutine (log rotation worker) has no public stop hook;
	// Close() shuts the file but not the goroutine. It's a known upstream quirk
	// (natefinch/lumberjack#56) and benign — the goroutine dies when the process
	// exits. Ignore it so this test still catches leaks we own.
	defer goleak.VerifyNone(t,
		goleak.IgnoreCurrent(),
		goleak.IgnoreAnyFunction("gopkg.in/natefinch/lumberjack%2ev2.(*Logger).millRun"),
	)

	// Use a short tempdir under /tmp so the unix socket path stays under
	// the 104-byte sun_path limit on macOS. t.TempDir() on darwin expands
	// into /private/var/folders/... which can push us past the limit once
	// we append the Library/Application Support/... suffix.
	baseDir, err := os.MkdirTemp("/tmp", "bossdtest-")
	if err != nil {
		t.Fatalf("mkdir base: %v", err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(baseDir) })

	// Isolate $HOME so config.Load, the skill installer, and other HOME-relative
	// lookups don't touch the developer's real bossd state.
	t.Setenv("HOME", baseDir)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(baseDir, ".config"))
	// Isolated so the log assertions below read THIS daemon's log rather than
	// the developer's real one, where a stale forced-exit line from a previous
	// shutdown would make them pass for the wrong reason.
	stateHome := filepath.Join(baseDir, ".state")
	t.Setenv("XDG_STATE_HOME", stateHome)
	t.Setenv("BOSS_SETTINGS_PATH", filepath.Join(baseDir, "settings.json"))
	// Opt out of the cloud orchestrator: avoids real network I/O during
	// the test (which would otherwise leak an http2 readLoop goroutine
	// and hit the real keychain, popping the "allow access to Bossanova
	// keychain" prompt on every developer run). Local-only mode is a
	// first-class production path, so this still exercises the same
	// shutdown code — just without the upstream Manager.
	t.Setenv("BOSSD_ORCHESTRATOR_URL", "")

	dbPath := filepath.Join(baseDir, "bossd.db")
	socketPath := filepath.Join(baseDir, "bossd.sock")

	stopSig := make(chan os.Signal, 1)
	ready := make(chan struct{})

	done := make(chan error, 1)
	go func() {
		done <- run(runOpts{
			stopSig:    stopSig,
			dbPath:     dbPath,
			socketPath: socketPath,
			plugins:    []config.PluginConfig{}, // disable discovery
			onReady:    func() { close(ready) },
		})
	}()

	// Wait for the daemon's startup to reach the ready point (all
	// goroutines launched, server listening).
	select {
	case <-ready:
	case err := <-done:
		t.Fatalf("run exited before ready: %v", err)
	case <-time.After(15 * time.Second):
		t.Fatal("daemon did not reach ready state within 15s")
	}

	// Give the server goroutine a moment to actually bind the socket
	// before we shut down, so Shutdown has something to stop.
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if _, err := os.Stat(socketPath); err == nil {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}

	stopSig <- syscall.SIGTERM

	// Shutdown must complete within the daemon's own 10s hard upper
	// bound, plus a small slack for the select-race and any last
	// defer unwinding.
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("run returned error: %v", err)
		}
	case <-time.After(15 * time.Second):
		t.Fatal("run did not return within 15s of SIGTERM")
	}

	// The negative control for TestRun_GracefulShutdown_ForcedExitNamesStuckGoroutine
	// below. Without it that test could pass against a daemon that named
	// goroutines on every shutdown, which would be a worse diagnostic than the
	// silence it replaced: a clean shutdown that reports abandoned work sends
	// operators chasing goroutines that stopped exactly as they should. This
	// asserts the clean line still carries no names field at all (R3).
	logged := readDaemonLog(t, stateHome)
	if !strings.Contains(logged, cleanGoroutineExitMsg) {
		t.Fatalf("expected the clean-exit line in a clean shutdown, got:\n%s", logged)
	}
	if strings.Contains(logged, forcedGoroutineExitMsg) {
		t.Fatalf("clean shutdown took the forced-exit branch:\n%s", logged)
	}
	if strings.Contains(logged, `"`+outstandingGoroutinesField+`":`) {
		t.Fatalf("clean shutdown logged an outstanding-goroutines field:\n%s", logged)
	}
}

// TestRun_GracefulShutdown_ForcedExitNamesStuckGoroutine is the end-to-end
// claim of BOS-1220: a real daemon, one tracked registration that never
// completes, and a forced-exit line that says which one.
//
// The helper's unit tests prove the branch formats what it is handed; this
// proves the running daemon hands it a real registration's identity — the delta
// incident's ten unattributable seconds would have been one grep with this in
// place. It needs a wider seam than the existing onX probes because those
// notify: observing a moment cannot inject a goroutine that refuses to stop,
// nor shorten the ten-second budget, so runOpts hands out trackDone and takes a
// budget override.
func TestRun_GracefulShutdown_ForcedExitNamesStuckGoroutine(t *testing.T) {
	// Registered first so it runs LAST: cleanups are LIFO, and the deliberately
	// stuck goroutine must be released before goleak looks at it, or the thing
	// this test exists to create is reported as a leak.
	t.Cleanup(func() {
		goleak.VerifyNone(t,
			goleak.IgnoreCurrent(),
			goleak.IgnoreAnyFunction("gopkg.in/natefinch/lumberjack%2ev2.(*Logger).millRun"),
		)
	})

	baseDir, err := os.MkdirTemp("/tmp", "bossdtest-")
	if err != nil {
		t.Fatalf("mkdir base: %v", err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(baseDir) })

	stateHome := filepath.Join(baseDir, ".state")
	t.Setenv("HOME", baseDir)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(baseDir, ".config"))
	t.Setenv("XDG_STATE_HOME", stateHome)
	t.Setenv("BOSS_SETTINGS_PATH", filepath.Join(baseDir, "settings.json"))
	t.Setenv("BOSSD_ORCHESTRATOR_URL", "")

	const stuckName = "test-goroutine-that-ignores-cancellation"

	stuck := make(chan struct{})
	var releaseOnce sync.Once
	release := func() { releaseOnce.Do(func() { close(stuck) }) }
	t.Cleanup(release)

	stopSig := make(chan os.Signal, 1)
	ready := make(chan struct{})
	done := make(chan error, 1)

	go func() {
		done <- run(runOpts{
			stopSig:                 stopSig,
			dbPath:                  filepath.Join(baseDir, "bossd.db"),
			socketPath:              filepath.Join(baseDir, "bossd.sock"),
			plugins:                 []config.PluginConfig{},
			shutdownGoroutineBudget: 300 * time.Millisecond,
			onReady:                 func() { close(ready) },
			// Registered on the startup path, from inside run()'s own call,
			// which is the invariant the tracker depends on: every Add lands
			// before any wait, so none of them can lift the counter off zero
			// concurrently with it.
			onShutdownTrackerReady: func(trackDone func(string, <-chan struct{})) {
				trackDone(stuckName, stuck)
			},
		})
	}()

	select {
	case <-ready:
	case err := <-done:
		t.Fatalf("run exited before ready: %v", err)
	case <-time.After(15 * time.Second):
		t.Fatal("daemon did not reach ready state within 15s")
	}

	stopSig <- syscall.SIGTERM

	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("run returned error: %v", err)
		}
	case <-time.After(30 * time.Second):
		t.Fatal("run did not return within 30s of SIGTERM")
	}

	logged := readDaemonLog(t, stateHome)
	if !strings.Contains(logged, forcedGoroutineExitMsg) {
		t.Fatalf("expected the forced-exit line, got:\n%s", logged)
	}
	if !strings.Contains(logged, stuckName) {
		t.Fatalf("forced-exit line did not name the stuck goroutine:\n%s", logged)
	}
	if strings.Contains(logged, cleanGoroutineExitMsg) {
		t.Fatalf("a forced exit also logged the clean line:\n%s", logged)
	}
}

func TestRun_GracefulShutdown_CancelsStartupStrandedCronRecovery(t *testing.T) {
	baseDir, err := os.MkdirTemp("/tmp", "bossdtest-")
	if err != nil {
		t.Fatalf("mkdir base: %v", err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(baseDir) })
	t.Setenv("HOME", baseDir)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(baseDir, ".config"))
	t.Setenv("BOSS_SETTINGS_PATH", filepath.Join(baseDir, "settings.json"))
	t.Setenv("BOSSD_ORCHESTRATOR_URL", "")

	stopSig := make(chan os.Signal, 1)
	ready := make(chan struct{})
	recoveryStarted := make(chan struct{})
	recoveryStopped := make(chan struct{})
	done := make(chan error, 1)
	go func() {
		done <- run(runOpts{
			stopSig:    stopSig,
			dbPath:     filepath.Join(baseDir, "bossd.db"),
			socketPath: filepath.Join(baseDir, "bossd.sock"),
			plugins:    []config.PluginConfig{},
			onReady:    func() { close(ready) },
			startupStrandedCronRecovery: func(ctx context.Context) (int, error) {
				close(recoveryStarted)
				<-ctx.Done()
				close(recoveryStopped)
				return 0, ctx.Err()
			},
		})
	}()

	select {
	case <-ready:
	case err := <-done:
		t.Fatalf("run exited before ready: %v", err)
	case <-time.After(15 * time.Second):
		t.Fatal("daemon did not reach ready state")
	}
	select {
	case <-recoveryStarted:
	case <-time.After(5 * time.Second):
		t.Fatal("startup stranded-cron recovery did not start")
	}

	stopSig <- syscall.SIGTERM
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("run returned error: %v", err)
		}
	case <-time.After(15 * time.Second):
		t.Fatal("run did not return after SIGTERM")
	}
	select {
	case <-recoveryStopped:
	default:
		t.Fatal("startup stranded-cron recovery was not cancelled before shutdown completed")
	}
}

// TestRun_StartupBootstrapReapPrecedesCronRecovery pins the ORDER of the two
// startup recovery passes (BOS-717). Both select pre-agent rows
// (CreatingWorktree/StartingAgent) and both claim one with a conditional state
// transition, so running them concurrently is not corrupting but IS a coin flip:
// whichever won decided whether a half-created session was reclaimed as a failed
// bootstrap (Blocked + worktree/branch cleanup) or finalized as a completed cron
// run — and finalize is the wrong answer for a row whose worktree may never have
// been created. The bootstrap reaper must therefore complete first; rows it
// declines still fall through to the cron sweep, so ordering narrows nothing.
//
// Run them as two goroutines again and this fails: the cron seam observes
// reapDone still false.
func TestRun_StartupBootstrapReapPrecedesCronRecovery(t *testing.T) {
	baseDir, err := os.MkdirTemp("/tmp", "bossdtest-")
	if err != nil {
		t.Fatalf("mkdir base: %v", err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(baseDir) })
	t.Setenv("HOME", baseDir)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(baseDir, ".config"))
	t.Setenv("BOSS_SETTINGS_PATH", filepath.Join(baseDir, "settings.json"))
	t.Setenv("BOSSD_ORCHESTRATOR_URL", "")

	stopSig := make(chan os.Signal, 1)
	ready := make(chan struct{})
	cronRan := make(chan struct{})
	done := make(chan error, 1)

	var mu sync.Mutex
	reapDone := false
	reapFirst := false

	go func() {
		done <- run(runOpts{
			stopSig:    stopSig,
			dbPath:     filepath.Join(baseDir, "bossd.db"),
			socketPath: filepath.Join(baseDir, "bossd.sock"),
			plugins:    []config.PluginConfig{},
			onReady:    func() { close(ready) },
			startupStrandedBootstrapReap: func(context.Context) (int, error) {
				// Hold the pass open briefly: if the two ran concurrently the
				// cron seam would observe reapDone false during this window.
				time.Sleep(150 * time.Millisecond)
				mu.Lock()
				reapDone = true
				mu.Unlock()
				return 0, nil
			},
			startupStrandedCronRecovery: func(context.Context) (int, error) {
				mu.Lock()
				reapFirst = reapDone
				mu.Unlock()
				close(cronRan)
				return 0, nil
			},
		})
	}()

	select {
	case <-ready:
	case err := <-done:
		t.Fatalf("run exited before ready: %v", err)
	case <-time.After(15 * time.Second):
		t.Fatal("daemon did not reach ready state")
	}
	select {
	case <-cronRan:
	case <-time.After(10 * time.Second):
		t.Fatal("startup stranded-cron recovery did not run")
	}

	mu.Lock()
	ordered := reapFirst
	mu.Unlock()
	if !ordered {
		t.Fatal("stranded-cron recovery ran before the stranded-bootstrap reap finished; " +
			"the two startup passes must be sequential, reaper first")
	}

	stopSig <- syscall.SIGTERM
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("run returned error: %v", err)
		}
	case <-time.After(15 * time.Second):
		t.Fatal("run did not return after SIGTERM")
	}
}

func TestDaemonDistinctIDUsesHyphenatedSharedHelper(t *testing.T) {
	got := daemonDistinctIDFromHostname("host-value")
	want := telemetry.DaemonDistinctID("host-value")
	if got != want {
		t.Fatalf("daemonDistinctIDFromHostname() = %q, want %q", got, want)
	}
	if strings.Contains(got, ":") {
		t.Fatalf("daemon distinct ID %q contains colon", got)
	}
}

func TestDaemonDistinctIDFallbackIsHyphenated(t *testing.T) {
	if got := daemonDistinctIDFromHostname(""); got != "daemon-unknown" {
		t.Fatalf("daemonDistinctIDFromHostname empty = %q, want daemon-unknown", got)
	}
}

func TestRunUsesSettingsPathProfileForDBAndSocket(t *testing.T) {
	baseDir, err := os.MkdirTemp("/tmp", "bossd-profile-")
	if err != nil {
		t.Fatalf("mkdir base: %v", err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(baseDir) })

	settingsPath := filepath.Join(baseDir, "settings.json")
	appDataDir := filepath.Join(baseDir, "data")
	socketPath := filepath.Join(baseDir, "profile.sock")
	t.Setenv("BOSS_SETTINGS_PATH", settingsPath)
	t.Setenv("BOSSD_ORCHESTRATOR_URL", "")

	settings := config.DefaultSettings()
	settings.AppDataDir = appDataDir
	settings.SocketPath = socketPath
	if err := config.SaveTo(settingsPath, settings); err != nil {
		t.Fatalf("SaveTo() returned error: %v", err)
	}

	stopSig := make(chan os.Signal, 1)
	ready := make(chan struct{})
	done := make(chan error, 1)
	go func() {
		done <- run(runOpts{
			stopSig: stopSig,
			plugins: []config.PluginConfig{},
			onReady: func() { close(ready) },
		})
	}()

	select {
	case <-ready:
	case err := <-done:
		t.Fatalf("run exited before ready: %v", err)
	case <-time.After(15 * time.Second):
		t.Fatal("daemon did not reach ready state within 15s")
	}

	if _, err := os.Stat(filepath.Join(appDataDir, "bossd.db")); err != nil {
		t.Fatalf("settings DB path was not created: %v", err)
	}
	if _, err := os.Stat(filepath.Join(appDataDir, server.LockFileName)); err != nil {
		t.Fatalf("settings lock file was not created: %v", err)
	}
	metadata, err := daemonstate.Read(appDataDir)
	if err != nil {
		t.Fatalf("daemon metadata was not written: %v", err)
	}
	if metadata.PID != os.Getpid() {
		t.Fatalf("metadata PID = %d, want %d", metadata.PID, os.Getpid())
	}
	if metadata.SettingsPath != settingsPath {
		t.Fatalf("metadata settings path = %q, want %q", metadata.SettingsPath, settingsPath)
	}
	if metadata.SocketPath != socketPath {
		t.Fatalf("metadata socket path = %q, want %q", metadata.SocketPath, socketPath)
	}
	hostname, err := os.Hostname()
	if err != nil {
		t.Fatalf("hostname: %v", err)
	}
	if want := config.DaemonDisplayName(settings, config.DefaultDisplayHostname(hostname)); metadata.DisplayName != want {
		t.Fatalf("metadata display name = %q, want %q", metadata.DisplayName, want)
	}
	if metadata.DisplayNameOverride {
		t.Fatal("metadata recorded an override for settings without daemon_name")
	}
	if want, err := upstream.ResolveDaemonID(os.Getenv, appDataDir, hostname); err != nil || metadata.DaemonID != want {
		t.Fatalf("metadata daemon ID = %q, want %q (resolve error: %v)", metadata.DaemonID, want, err)
	}

	deadline := time.Now().Add(2 * time.Second)
	for {
		if _, err := os.Stat(socketPath); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("settings socket path was not created at %s", socketPath)
		}
		time.Sleep(25 * time.Millisecond)
	}

	stopSig <- syscall.SIGTERM
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("run returned error: %v", err)
		}
	case <-time.After(15 * time.Second):
		t.Fatal("run did not return within 15s of SIGTERM")
	}
	if _, err := daemonstate.Read(appDataDir); !os.IsNotExist(err) {
		t.Fatalf("daemon metadata after shutdown error = %v, want not exist", err)
	}
}

func TestRunPersistsDaemonNameOverrideInMetadata(t *testing.T) {
	baseDir, err := os.MkdirTemp("/tmp", "bossd-profile-")
	if err != nil {
		t.Fatalf("mkdir base: %v", err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(baseDir) })

	settingsPath := filepath.Join(baseDir, "settings.json")
	appDataDir := filepath.Join(baseDir, "data")
	socketPath := filepath.Join(baseDir, "profile.sock")
	t.Setenv("BOSS_SETTINGS_PATH", settingsPath)
	t.Setenv("BOSSD_ORCHESTRATOR_URL", "")

	settings := config.DefaultSettings()
	settings.AppDataDir = appDataDir
	settings.SocketPath = socketPath
	settings.DaemonName = "  studio-mini  "
	if err := config.SaveTo(settingsPath, settings); err != nil {
		t.Fatalf("SaveTo() returned error: %v", err)
	}

	stopSig := make(chan os.Signal, 1)
	ready := make(chan struct{})
	done := make(chan error, 1)
	go func() {
		done <- run(runOpts{
			stopSig: stopSig,
			plugins: []config.PluginConfig{},
			onReady: func() { close(ready) },
		})
	}()

	select {
	case <-ready:
	case err := <-done:
		t.Fatalf("run exited before ready: %v", err)
	case <-time.After(15 * time.Second):
		t.Fatal("daemon did not reach ready state within 15s")
	}

	metadata, err := daemonstate.Read(appDataDir)
	if err != nil {
		t.Fatalf("daemon metadata was not written: %v", err)
	}
	if want := config.DaemonDisplayName(settings, "ignored-hostname"); metadata.DisplayName != want {
		t.Fatalf("metadata display name = %q, want %q", metadata.DisplayName, want)
	}
	if !metadata.DisplayNameOverride {
		t.Fatal("metadata did not record daemon_name as the display-name source")
	}
	hostname, err := os.Hostname()
	if err != nil {
		t.Fatalf("hostname: %v", err)
	}
	if want, err := upstream.ResolveDaemonID(os.Getenv, appDataDir, hostname); err != nil || metadata.DaemonID != want {
		t.Fatalf("metadata daemon ID = %q, want %q (resolve error: %v)", metadata.DaemonID, want, err)
	}

	stopSig <- syscall.SIGTERM
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("run returned error: %v", err)
		}
	case <-time.After(15 * time.Second):
		t.Fatal("run did not return within 15s of SIGTERM")
	}
}

func TestCleanupDaemonShutdownStateKeepsReplacementMetadata(t *testing.T) {
	appDataDir := t.TempDir()
	if err := daemonstate.Write(appDataDir, daemonstate.Metadata{PID: 1}); err != nil {
		t.Fatalf("write old daemon metadata: %v", err)
	}

	cleanupDaemonShutdownState(closeFunc(func() error {
		return daemonstate.Write(appDataDir, daemonstate.Metadata{PID: 2})
	}), true, appDataDir)

	metadata, err := daemonstate.Read(appDataDir)
	if err != nil {
		t.Fatalf("read replacement daemon metadata: %v", err)
	}
	if metadata.PID != 2 {
		t.Fatalf("replacement metadata PID = %d, want 2", metadata.PID)
	}
}

type closeFunc func() error

func (f closeFunc) Close() error { return f() }

func TestRunLogsSecurityRejectionForUntrustedConfiguredPlugin(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("permission hardening is a no-op on Windows")
	}

	baseDir, err := os.MkdirTemp("/tmp", "bossd-security-")
	if err != nil {
		t.Fatalf("mkdir base: %v", err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(baseDir) })

	oldWD, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	cleanWD := filepath.Join(baseDir, "cwd")
	if err := os.Mkdir(cleanWD, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(cleanWD); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(oldWD) })

	settingsPath := filepath.Join(baseDir, "settings.json")
	appDataDir := filepath.Join(baseDir, "data")
	socketPath := filepath.Join(baseDir, "bossd.sock")
	stateDir := filepath.Join(baseDir, "state")
	t.Setenv("HOME", baseDir)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(baseDir, ".config"))
	t.Setenv("XDG_STATE_HOME", stateDir)
	t.Setenv("BOSS_SETTINGS_PATH", settingsPath)
	t.Setenv("BOSSD_ORCHESTRATOR_URL", "")

	pluginDir := filepath.Join(baseDir, "plugins")
	if err := os.Mkdir(pluginDir, 0o755); err != nil {
		t.Fatal(err)
	}
	pluginPath := filepath.Join(pluginDir, "bossd-plugin-claude")
	if err := os.WriteFile(pluginPath, []byte("#!/bin/sh\nexit 0\n"), 0o777); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(pluginPath, 0o777); err != nil {
		t.Fatal(err)
	}

	settings := config.DefaultSettings()
	settings.AppDataDir = appDataDir
	settings.SocketPath = socketPath
	settings.Plugins = []config.PluginConfig{{Name: "claude", Path: pluginPath, Enabled: true}}
	if err := config.SaveTo(settingsPath, settings); err != nil {
		t.Fatalf("SaveTo() returned error: %v", err)
	}

	stopSig := make(chan os.Signal, 1)
	ready := make(chan struct{})
	done := make(chan error, 1)
	go func() {
		done <- run(runOpts{
			stopSig: stopSig,
			onReady: func() { close(ready) },
		})
	}()

	select {
	case <-ready:
	case err := <-done:
		t.Fatalf("run exited before ready: %v", err)
	case <-time.After(15 * time.Second):
		t.Fatal("daemon did not reach ready state within 15s")
	}

	stopSig <- syscall.SIGTERM
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("run returned error: %v", err)
		}
	case <-time.After(15 * time.Second):
		t.Fatal("run did not return within 15s of SIGTERM")
	}

	logPath := filepath.Join(stateDir, "bossanova", "logs", "bossd.log")
	body, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatalf("read bossd log: %v", err)
	}
	logText := string(body)
	if !strings.Contains(logText, "SECURITY: refusing to load unverified plugin binary before exec") {
		t.Fatalf("bossd log missing SECURITY rejection: %s", logText)
	}
	if !strings.Contains(logText, "group/world-writable") {
		t.Fatalf("bossd log missing group/world-writable reason: %s", logText)
	}
}

// TestClampInt32 is the BOS-413 boundary table-test for the package-local
// gosec-G115 clamp helper: normal values pass through; out-of-range int inputs
// clamp to the int32 extremes instead of wrapping. int32 range is
// [-2147483648, 2147483647].
func TestClampInt32(t *testing.T) {
	const (
		maxI32 = 2147483647
		minI32 = -2147483648
	)
	tests := []struct {
		name string
		in   int
		want int32
	}{
		{"normal", 42, 42},
		{"zero", 0, 0},
		{"max", maxI32, maxI32},
		{"min", minI32, minI32},
		{"clampsHigh", maxI32 + 1, maxI32},
		{"clampsLow", minI32 - 1, minI32},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := clampInt32(tt.in); got != tt.want {
				t.Errorf("clampInt32(%d) = %d, want %d", tt.in, got, tt.want)
			}
		})
	}
}

// TestChatUploadSenderMapsUnconfirmedToTheSentinel pins the one mapping the
// BOS-661 retention decision rests on.
//
// chatupload.Finish KEEPS an uploaded file when — and only when — the sender
// wraps chatupload.ErrDeliveryUnconfirmed, because an unconfirmed submit may
// already be running in the agent's pane and deleting the file would strand a
// live prompt on a missing path. Every other undelivered state is a definite
// non-delivery and the file is removed. If a future edit returned a bare error
// for DELIVERY_STATE_UNCONFIRMED, the manager would silently start deleting
// files underneath prompts that had already been submitted, and nothing else
// in the tree would notice.
func TestChatUploadSenderMapsUnconfirmedToTheSentinel(t *testing.T) {
	tests := []struct {
		name            string
		stub            sendChatMessageStub
		wantErr         bool
		wantUnconfirmed bool
	}{
		{
			name: "delivered",
			stub: sendChatMessageStub{response: connect.NewResponse(&bossanovav1.SendChatMessageResponse{
				Delivered: true,
			})},
		},
		{
			name: "unconfirmed keeps the bytes",
			stub: sendChatMessageStub{response: connect.NewResponse(&bossanovav1.SendChatMessageResponse{
				Delivered:     false,
				DeliveryState: bossanovav1.SendChatMessageResponse_DELIVERY_STATE_UNCONFIRMED,
				NoticeText:    "no live composer was drawn",
			})},
			wantErr:         true,
			wantUnconfirmed: true,
		},
		{
			name: "definite non-delivery does not match the sentinel",
			stub: sendChatMessageStub{response: connect.NewResponse(&bossanovav1.SendChatMessageResponse{
				Delivered:     false,
				DeliveryState: bossanovav1.SendChatMessageResponse_DELIVERY_STATE_NOT_SUBMITTED,
			})},
			wantErr: true,
		},
		{
			name:    "rpc error",
			stub:    sendChatMessageStub{err: errors.New("unavailable")},
			wantErr: true,
		},
		{
			name:    "nil response",
			stub:    sendChatMessageStub{},
			wantErr: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			sender := &chatUploadSender{}
			sender.setServer(tt.stub)
			err := sender.SendChatMessage(context.Background(), "chat-1", "message", true)
			if tt.wantErr != (err != nil) {
				t.Fatalf("SendChatMessage() error = %v, wantErr %v", err, tt.wantErr)
			}
			if got := errors.Is(err, chatupload.ErrDeliveryUnconfirmed); got != tt.wantUnconfirmed {
				t.Fatalf("errors.Is(err, ErrDeliveryUnconfirmed) = %v, want %v (err = %v)", got, tt.wantUnconfirmed, err)
			}
		})
	}

	// An unwired server is a definite non-delivery, not an unconfirmed one.
	unwired := &chatUploadSender{}
	err := unwired.SendChatMessage(context.Background(), "chat-1", "message", true)
	if err == nil {
		t.Fatal("SendChatMessage() with no server error = nil, want error")
	}
	if errors.Is(err, chatupload.ErrDeliveryUnconfirmed) {
		t.Fatal("an unwired sender must not report an unconfirmed delivery; the file would be retained for 24h")
	}
}

// --- Post-login credential reload instrumentation (BOS-942) ---

// fakeTokenReloader stages the three post-reload states NotifyLogin has to be
// able to tell apart: a good read, a read that failed and left a stale cache
// behind, and a good read of a flagged, blanked record.
type fakeTokenReloader struct {
	outcome         upstream.ReloadOutcome
	token           string
	expiresAt       time.Time
	reloginReason   string
	retryingRefresh bool
	reloads         int
}

func (f *fakeTokenReloader) ReloadResult() upstream.ReloadOutcome {
	f.reloads++
	return f.outcome
}
func (f *fakeTokenReloader) Token() string           { return f.token }
func (f *fakeTokenReloader) ExpiresAt() time.Time    { return f.expiresAt }
func (f *fakeTokenReloader) ReloginReason() string   { return f.reloginReason }
func (f *fakeTokenReloader) IsRetryingRefresh() bool { return f.retryingRefresh }

// CredentialVerdict mirrors the real provider's rule so these log-shape tests
// stay consistent with the gate they now run through: a record is usable only
// when it carries a token and no persisted re-login marker.
func (f *fakeTokenReloader) CredentialVerdict() (bool, string) {
	return f.reloginReason == "" && f.token != "", f.reloginReason
}

func notifyLoginLog(t *testing.T, provider authTokenReloader) string {
	t.Helper()
	var buf strings.Builder
	adapter := &streamAuthAdapter{
		tokenProvider: provider,
		authState:     upstream.NewAuthState(),
		logger:        zerolog.New(&buf),
	}
	// The error is deliberately ignored: these cases assert the SHAPE of the
	// reload log line, and several of them stage credentials the BOS-945 gate
	// now (correctly) rejects. The gate's own behaviour is covered in
	// login_reregister_test.go.
	_, _ = adapter.NotifyLogin(context.Background(), nil)
	return buf.String()
}

func TestNotifyLogin_LogsASuccessfulReload(t *testing.T) {
	t.Parallel()

	provider := &fakeTokenReloader{
		outcome:   upstream.ReloadOutcome{ReadOK: true},
		token:     "daemon-access-token-fixture",
		expiresAt: time.Now().Add(time.Hour),
	}
	got := notifyLoginLog(t, provider)

	for _, want := range []string{
		`"component":"auth-reload"`,
		`"reload_read_ok":true`,
		`"reload_error_class":""`,
		`"token_present":true`,
		`"keyring_backend":`,
		`"expires_at":`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("log missing %s\ngot: %s", want, got)
		}
	}
	if provider.reloads != 1 {
		t.Errorf("reloads = %d, want 1", provider.reloads)
	}
	if strings.Contains(got, provider.token) {
		t.Fatalf("log leaked the access token: %s", got)
	}
}

// The ambiguity this instrumentation exists to remove: a read that failed
// leaves the previous cache in place, so the cached token must not be
// presented as the product of a fresh read.
func TestNotifyLogin_LogsAFailedKeychainRead(t *testing.T) {
	t.Parallel()

	provider := &fakeTokenReloader{
		outcome:   upstream.ReloadOutcome{ErrorClass: upstream.ReloadErrorReadFailed},
		token:     "stale-cached-token-fixture",
		expiresAt: time.Now().Add(-time.Hour),
	}
	got := notifyLoginLog(t, provider)

	if !strings.Contains(got, `"reload_read_ok":false`) {
		t.Errorf("a failed read must not report reload_read_ok=true\ngot: %s", got)
	}
	if !strings.Contains(got, `"reload_error_class":"`+upstream.ReloadErrorReadFailed+`"`) {
		t.Errorf("log missing the enumerated error class\ngot: %s", got)
	}
	if strings.Contains(got, provider.token) {
		t.Fatalf("log leaked the stale cached token: %s", got)
	}
}

// A successful read of a flagged record is a different diagnosis from a failed
// read, and the pair of fields has to say so.
func TestNotifyLogin_LogsAFlaggedRecordAfterAGoodRead(t *testing.T) {
	t.Parallel()

	provider := &fakeTokenReloader{
		outcome:       upstream.ReloadOutcome{ReadOK: true},
		token:         "",
		reloginReason: "refresh_outcome_unknown",
	}
	got := notifyLoginLog(t, provider)

	for _, want := range []string{
		`"reload_read_ok":true`,
		`"token_present":false`,
		`"relogin_reason":"refresh_outcome_unknown"`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("log missing %s\ngot: %s", want, got)
		}
	}
}

// A record that was deleted outright reports its own class, not the generic
// read failure.
func TestNotifyLogin_LogsADeletedRecord(t *testing.T) {
	t.Parallel()

	provider := &fakeTokenReloader{
		outcome: upstream.ReloadOutcome{ErrorClass: upstream.ReloadErrorRecordDeleted},
	}
	got := notifyLoginLog(t, provider)

	if !strings.Contains(got, `"reload_error_class":"`+upstream.ReloadErrorRecordDeleted+`"`) {
		t.Errorf("log missing the record_deleted class\ngot: %s", got)
	}
}

// TestStreamAuthAdapterAuthStateToleratesNilReceiver pins the typed-nil trap on
// the AuthStateReporter seam. A nil *streamAuthAdapter stored in the interface
// field is non-nil AS an interface, so server.GetAuthState's `== nil` local-only
// check waves it through and calls the method. Before the guard that call
// dereferenced a nil pointer and panicked inside the very RPC `boss daemon
// doctor` uses to diagnose a wedged daemon.
func TestStreamAuthAdapterAuthStateToleratesNilReceiver(t *testing.T) {
	t.Parallel()

	// A typed nil in an interface reads as non-nil, so this value survives
	// server.GetAuthState's `== nil` local-only check and gets called. That is
	// the trap; the assertion below is that the call answers instead of
	// panicking. (The `reporter != nil` property itself is a Go language
	// guarantee, not this package's behaviour, so it is stated here rather
	// than asserted — staticcheck can prove such a comparison constant.)
	var adapter *streamAuthAdapter
	var reporter server.AuthStateReporter = adapter

	state := reporter.AuthState(context.Background())

	if state != (server.DaemonAuthState{}) {
		t.Fatalf("AuthState on a nil adapter = %+v, want the zero state", state)
	}
}

func TestStreamAuthAdapterReportsUpstreamOriginWithoutSecrets(t *testing.T) {
	for _, raw := range []string{
		"https://orchestrator-staging.bossanova.dev",
		"https://user:secret@orchestrator-staging.bossanova.dev/private?token=secret#fragment",
	} {
		adapter := &streamAuthAdapter{orchestratorURL: raw}
		if got := adapter.AuthState(context.Background()).UpstreamOrigin; got != "https://orchestrator-staging.bossanova.dev" {
			t.Errorf("UpstreamOrigin = %q, want staging origin", got)
		}
	}
}

// TestStreamAuthAdapterAuthStateReadsLiveSources is the positive half: the
// nil-receiver guard must not have turned the reporter into a stub that always
// answers "nothing known".
func TestStreamAuthAdapterAuthStateReadsLiveSources(t *testing.T) {
	t.Parallel()

	authState := upstream.NewAuthState()
	authState.MarkNeedsLogin()
	tokens := upstream.NewSessionTokenHolder("session-token-fixture")
	adapter := &streamAuthAdapter{
		authState:     authState,
		tokenProvider: &fakeTokenReloader{reloginReason: "refresh_token_rejected"},
		sessionTokens: tokens,
	}

	state := adapter.AuthState(context.Background())

	if !state.NeedsLogin {
		t.Error("NeedsLogin = false while the live AuthState is marked")
	}
	if state.ReloginReason != "refresh_token_rejected" {
		t.Errorf("ReloginReason = %q, want the provider's enumerated reason", state.ReloginReason)
	}
	if state.LastRegisteredAt.IsZero() {
		t.Error("LastRegisteredAt is zero while the holder carries a seeded token")
	}
	if state.IsRefreshRetrying {
		t.Error("IsRefreshRetrying = true, want false when provider is not retrying")
	}
}

func TestStreamAuthAdapterAuthStateReportsRefreshRetrying(t *testing.T) {
	t.Parallel()

	adapter := &streamAuthAdapter{
		authState:     upstream.NewAuthState(),
		tokenProvider: &fakeTokenReloader{retryingRefresh: true},
	}

	state := adapter.AuthState(context.Background())

	if !state.IsRefreshRetrying {
		t.Error("IsRefreshRetrying = false, want true while provider is retrying refresh")
	}
	if state.NeedsLogin {
		t.Error("NeedsLogin = true, want false while retrying refresh")
	}
	if state.ReloginReason != "" {
		t.Errorf("ReloginReason = %q, want empty while retrying refresh", state.ReloginReason)
	}
}

// fakeStreamAuthSnapshotter stands in for *upstream.StreamClient so the one
// adapter hop that carries the wedge clock is exercised without a live stream.
type fakeStreamAuthSnapshotter struct {
	snap upstream.AuthSnapshot
}

func (f *fakeStreamAuthSnapshotter) AuthSnapshot() upstream.AuthSnapshot { return f.snap }

// TestStreamAuthAdapterAuthStateReportsStreamSnapshot covers the seam the test
// above cannot: streamAuth is the ONLY producer of Connected and
// AuthFailingSince, and every other adapter construction in this package
// leaves it nil. Without this test both fields are asserted at their Go zero
// values everywhere, so deleting the streamAuth branch outright would leave
// the suite green while `boss daemon doctor` reported "signed in" on a daemon
// that has been unable to authenticate for hours — the exact BOS-942 reading
// the RPC exists to make impossible.
func TestStreamAuthAdapterAuthStateReportsStreamSnapshot(t *testing.T) {
	t.Parallel()

	failingSince := time.Now().Add(-97 * time.Minute)
	adapter := &streamAuthAdapter{
		authState: upstream.NewAuthState(),
		streamAuth: &fakeStreamAuthSnapshotter{snap: upstream.AuthSnapshot{
			Connected:        true,
			AuthFailingSince: failingSince,
		}},
	}

	state := adapter.AuthState(context.Background())

	if !state.Connected {
		t.Error("Connected = false while the stream snapshot reports an open stream")
	}
	if !state.AuthFailingSince.Equal(failingSince) {
		t.Errorf("AuthFailingSince = %v, want the stream snapshot's %v", state.AuthFailingSince, failingSince)
	}
	// The wedge shape the doctor's FAIL verdict is built on: an open stream is
	// not evidence the credentials work, so Connected and AuthFailingSince
	// must be able to be true and non-zero at the same time rather than one
	// overwriting the other.
	if state.NeedsLogin {
		t.Error("NeedsLogin = true while the live AuthState is unmarked")
	}
}

// Credential maintenance must survive startup wiring and stop with the daemon.
func TestBackgroundCredentialMaintenanceLivesUntilDaemonClose(t *testing.T) {
	clock := &credentialMaintenanceClock{tick: make(chan time.Time)}
	store := &credentialMaintenanceStore{listed: make(chan context.Context, 1)}
	maintainer, err := accountwiring.NewCredentialMaintainer(
		struct {
			accountwiring.CredentialVerifier
		}{}, store, nil, zerolog.Nop(),
		accountwiring.WithAuthCheckClock(clock),
	)
	if err != nil {
		t.Fatal(err)
	}
	w := &daemonWiring{
		pollerCtx:              context.Background(),
		trackedGo:              func(string, func()) {},
		accountCredMaintenance: maintainer,
	}
	t.Cleanup(w.close)
	w.wireBackgroundWorkers()

	select {
	case clock.tick <- time.Now():
	case <-time.After(5 * time.Second):
		t.Fatal("credential maintenance stopped before its boot sweep")
	}
	var sweepCtx context.Context
	select {
	case sweepCtx = <-store.listed:
	case <-time.After(5 * time.Second):
		t.Fatal("credential maintenance did not sweep after startup wiring")
	}
	if err := sweepCtx.Err(); err != nil {
		t.Fatalf("credential maintenance canceled while daemon is running: %v", err)
	}
	w.close()
	if err := sweepCtx.Err(); !errors.Is(err, context.Canceled) {
		t.Fatalf("daemon close did not cancel credential maintenance: %v", err)
	}
}

type credentialMaintenanceClock struct{ tick chan time.Time }

func (*credentialMaintenanceClock) Now() time.Time                         { return time.Now() }
func (c *credentialMaintenanceClock) After(time.Duration) <-chan time.Time { return c.tick }

type credentialMaintenanceStore struct {
	accountwiring.AuthCheckStore
	listed chan context.Context
}

func (s *credentialMaintenanceStore) List(ctx context.Context) ([]*domain.AgentAccount, error) {
	s.listed <- ctx
	return nil, nil
}

// TestRun_StartupPRReconcileDoesNotBlockReady pins that the first PR-association
// reconcile runs off the boot path. The pass makes GitHub calls per cron
// session; on the boot path it held the socket unbound for most of a minute,
// past the CLI's start budget. Move the pass back before serving and this
// test never reaches ready.
func TestRun_StartupPRReconcileDoesNotBlockReady(t *testing.T) {
	baseDir, err := os.MkdirTemp("/tmp", "bossdtest-")
	if err != nil {
		t.Fatalf("mkdir base: %v", err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(baseDir) })
	t.Setenv("HOME", baseDir)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(baseDir, ".config"))
	t.Setenv("BOSS_SETTINGS_PATH", filepath.Join(baseDir, "settings.json"))
	t.Setenv("BOSSD_ORCHESTRATOR_URL", "")

	stopSig := make(chan os.Signal, 1)
	ready := make(chan struct{})
	reconcileStarted := make(chan struct{})
	reconcileStopped := make(chan struct{})
	done := make(chan error, 1)
	go func() {
		done <- run(runOpts{
			stopSig:    stopSig,
			dbPath:     filepath.Join(baseDir, "bossd.db"),
			socketPath: filepath.Join(baseDir, "bossd.sock"),
			plugins:    []config.PluginConfig{},
			onReady:    func() { close(ready) },
			startupPRReconcile: func(ctx context.Context) (int64, error) {
				close(reconcileStarted)
				<-ctx.Done()
				close(reconcileStopped)
				return 0, ctx.Err()
			},
		})
	}()

	select {
	case <-ready:
	case err := <-done:
		t.Fatalf("run exited before ready: %v", err)
	case <-time.After(15 * time.Second):
		t.Fatal("daemon did not reach ready state while the startup PR reconcile was held open")
	}
	select {
	case <-reconcileStarted:
	case <-time.After(5 * time.Second):
		t.Fatal("startup PR reconcile did not start")
	}

	stopSig <- syscall.SIGTERM
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("run returned error: %v", err)
		}
	case <-time.After(15 * time.Second):
		t.Fatal("run did not return after SIGTERM")
	}
	select {
	case <-reconcileStopped:
	default:
		t.Fatal("startup PR reconcile was not cancelled before shutdown completed")
	}
}
