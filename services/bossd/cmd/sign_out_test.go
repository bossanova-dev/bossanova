package main

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/coder/websocket"
	"github.com/rs/zerolog"
	"golang.org/x/net/http2"

	"github.com/recurser/bossalib/contract/daemon/socketauth"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/gen/bossanova/v1/bossanovav1connect"
	"github.com/recurser/bossalib/kit/config"
	"github.com/recurser/bossalib/wstunnel"

	"github.com/recurser/bossd/api/upstream"
)

// standInOrchestrator is a bosso that records what reaches it. It serves the
// daemon's tunnel the way the real one does: HTTP/2 inside a WebSocket.
type standInOrchestrator struct {
	bossanovav1connect.UnimplementedOrchestratorServiceHandler

	srv *httptest.Server

	mu       sync.Mutex
	requests []string // "<method> <Authorization> <X-Daemon-Token>"
	tunnels  int
	streams  int
	sessions int
	// holdRegister, when non-nil, parks RegisterDaemon until it is closed.
	holdRegister chan struct{}
	// revokeErr is what RevokeDaemonToken answers.
	revokeErr error
	// upgrade, when non-nil, serves a new tunnel's dial in place of accepting
	// it: an orchestrator that is unreachable.
	upgrade http.HandlerFunc
}

func newStandInOrchestrator(t *testing.T) *standInOrchestrator {
	t.Helper()
	o := &standInOrchestrator{}
	path, handler := bossanovav1connect.NewOrchestratorServiceHandler(o)
	mux := http.NewServeMux()
	mux.Handle(path, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		o.mu.Lock()
		o.requests = append(o.requests, strings.TrimPrefix(r.URL.Path, path)+" "+r.Header.Get("Authorization")+" "+r.Header.Get("X-Daemon-Token"))
		o.mu.Unlock()
		handler.ServeHTTP(w, r)
	}))
	o.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		o.mu.Lock()
		upgrade := o.upgrade
		o.mu.Unlock()
		if upgrade != nil {
			upgrade(w, r)
			return
		}
		ws, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		o.count(&o.tunnels, 1)
		defer o.count(&o.tunnels, -1)
		conn := wstunnel.Conn(ws)
		defer func() { _ = conn.Close() }()
		(&http2.Server{}).ServeConn(conn, &http2.ServeConnOpts{Handler: mux}) //nolint:staticcheck // The production server serves the tunnel the same way.
	}))
	t.Cleanup(o.srv.Close)
	return o
}

func (o *standInOrchestrator) count(field *int, delta int) {
	o.mu.Lock()
	defer o.mu.Unlock()
	*field += delta
}

func (o *standInOrchestrator) read(field *int) int {
	o.mu.Lock()
	defer o.mu.Unlock()
	return *field
}

func (o *standInOrchestrator) seen() []string {
	o.mu.Lock()
	defer o.mu.Unlock()
	return append([]string(nil), o.requests...)
}

func (o *standInOrchestrator) saw(method, containing string) bool {
	for _, request := range o.seen() {
		if strings.HasPrefix(request, method+" ") && strings.Contains(request, containing) {
			return true
		}
	}
	return false
}

func (o *standInOrchestrator) RegisterDaemon(ctx context.Context, _ *connect.Request[pb.RegisterDaemonRequest]) (*connect.Response[pb.RegisterDaemonResponse], error) {
	o.mu.Lock()
	hold := o.holdRegister
	o.sessions++
	token := "session-" + strconv.Itoa(o.sessions)
	o.mu.Unlock()
	if hold != nil {
		select {
		case <-hold:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	return connect.NewResponse(&pb.RegisterDaemonResponse{SessionToken: token, UserId: "user"}), nil
}

func (o *standInOrchestrator) RevokeDaemonToken(context.Context, *connect.Request[pb.RevokeDaemonTokenRequest]) (*connect.Response[pb.RevokeDaemonTokenResponse], error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.revokeErr != nil {
		return nil, o.revokeErr
	}
	return connect.NewResponse(&pb.RevokeDaemonTokenResponse{}), nil
}

func (o *standInOrchestrator) DaemonStream(_ context.Context, stream *connect.BidiStream[pb.DaemonEvent, pb.OrchestratorCommand]) error {
	o.count(&o.streams, 1)
	defer o.count(&o.streams, -1)
	for {
		if _, err := stream.Receive(); err != nil {
			return err
		}
	}
}

func (o *standInOrchestrator) TerminalStream(_ context.Context, stream *connect.BidiStream[pb.TerminalServerMessage, pb.TerminalClientMessage]) error {
	o.count(&o.streams, 1)
	defer o.count(&o.streams, -1)
	// Without it the daemon's watchdog keeps re-dialling and re-registering.
	if err := stream.Send(&pb.TerminalClientMessage{Msg: &pb.TerminalClientMessage_Ready{Ready: &pb.TerminalReady{}}}); err != nil {
		return err
	}
	for {
		if _, err := stream.Receive(); err != nil {
			return err
		}
	}
}

func (o *standInOrchestrator) PublishDaemonSnapshot(context.Context, *connect.Request[pb.PublishDaemonSnapshotRequest]) (*connect.Response[pb.PublishDaemonSnapshotResponse], error) {
	return connect.NewResponse(&pb.PublishDaemonSnapshotResponse{}), nil
}

func (o *standInOrchestrator) ListAgentCredentialDevices(context.Context, *connect.Request[pb.ListAgentCredentialDevicesRequest]) (*connect.Response[pb.ListAgentCredentialDevicesResponse], error) {
	return connect.NewResponse(&pb.ListAgentCredentialDevicesResponse{}), nil
}

const (
	// signOutDeadline bounds each wait for the daemon to act, a boot on a
	// loaded host included.
	signOutDeadline = 2 * time.Minute
	// closeDeadline is under the upstream transport's 90s idle timeout, so only
	// a deliberate close meets it.
	closeDeadline = 45 * time.Second
	// signOutPoll is how often a wait looks again.
	signOutPoll = 20 * time.Millisecond
)

func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	eventuallyWithin(t, signOutDeadline, what, ok)
}

func eventuallyWithin(t *testing.T, budget time.Duration, what string, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(budget)
	for !ok() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		<-time.After(signOutPoll)
	}
}

// startSignedInDaemon boots the whole daemon against o and returns a client on
// its local socket, the one `boss login` and `boss logout` use.
func startSignedInDaemon(t *testing.T, o *standInOrchestrator) bossanovav1connect.DaemonServiceClient {
	t.Helper()
	// Under /tmp: a unix socket path must stay short.
	baseDir, err := os.MkdirTemp("/tmp", "bossd-signout-")
	if err != nil {
		t.Fatalf("mkdir base: %v", err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(baseDir) })
	t.Setenv("HOME", baseDir)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(baseDir, ".config"))
	t.Setenv("XDG_STATE_HOME", baseDir)
	t.Setenv("BOSS_SETTINGS_PATH", filepath.Join(baseDir, "settings.json"))
	t.Setenv("BOSS_KEYRING_BACKEND", "file")
	t.Setenv("BOSSD_ORCHESTRATOR_URL", o.srv.URL)
	t.Setenv("BOSSD_USER_JWT", "user-jwt")

	socketPath := filepath.Join(baseDir, "bossd.sock")
	stopSig := make(chan os.Signal, 1)
	ready := make(chan struct{})
	done := make(chan error, 1)
	go func() {
		done <- run(runOpts{
			stopSig:    stopSig,
			dbPath:     filepath.Join(baseDir, "bossd.db"),
			socketPath: socketPath,
			plugins:    []config.PluginConfig{},
			onReady:    func() { close(ready) },
		})
	}()
	t.Cleanup(func() {
		stopSig <- syscall.SIGTERM
		select {
		case <-done:
		case <-time.After(signOutDeadline):
			t.Error("daemon did not stop")
		}
	})
	select {
	case <-ready:
	case err := <-done:
		t.Fatalf("run exited before ready: %v", err)
	case <-time.After(signOutDeadline):
		t.Fatal("daemon did not become ready")
	}

	var token string
	eventually(t, "the daemon socket token", func() bool {
		token, err = socketauth.ReadToken(socketPath)
		return err == nil && token != ""
	})
	httpClient := &http.Client{Transport: &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, "unix", socketPath)
		},
	}}
	t.Cleanup(httpClient.CloseIdleConnections)
	return bossanovav1connect.NewDaemonServiceClient(httpClient, "http://localhost",
		connect.WithInterceptors(socketauth.NewClientInterceptor(token)))
}

func notifyAuth(t *testing.T, daemon bossanovav1connect.DaemonServiceClient, action string) *pb.NotifyAuthChangeResponse {
	t.Helper()
	resp, err := daemon.NotifyAuthChange(t.Context(), connect.NewRequest(&pb.NotifyAuthChangeRequest{Action: action}))
	if err != nil {
		t.Errorf("notify %s: %v", action, err)
		return nil
	}
	return resp.Msg
}

func listDevices(t *testing.T, daemon bossanovav1connect.DaemonServiceClient) error {
	t.Helper()
	_, err := daemon.ListAgentCredentialDevices(t.Context(), connect.NewRequest(&pb.ListAgentCredentialDevicesRequest{}))
	return err
}

// TestLogoutStopsEverySendAndLoginRestoresIt signs a running daemon in, out and
// in again. Logout revokes the session token it held; after it nothing more
// reaches the orchestrator and no connection to it stays open; after login
// everything is back, without a restart.
func TestLogoutStopsEverySendAndLoginRestoresIt(t *testing.T) {
	o := newStandInOrchestrator(t)
	daemon := startSignedInDaemon(t, o)

	eventually(t, "both streams", func() bool { return o.read(&o.streams) == 2 })
	eventually(t, "a snapshot", func() bool { return o.saw("PublishDaemonSnapshot", "session-1") })
	if err := listDevices(t, daemon); err != nil {
		t.Fatalf("list devices while signed in: %v", err)
	}

	if notifyAuth(t, daemon, "logout").GetHasUnrevokedSessionToken() {
		t.Error("logout reported an unrevoked token after the orchestrator revoked it")
	}
	if !o.saw("RevokeDaemonToken", "Bearer session-1") {
		t.Errorf("logout did not revoke the session token it held: %q", o.seen())
	}
	eventually(t, "the streams to end", func() bool { return o.read(&o.streams) == 0 })

	sent := len(o.seen())
	if err := listDevices(t, daemon); err == nil {
		t.Error("list devices after logout succeeded; want a refusal")
	}
	if after := o.seen(); len(after) != sent {
		t.Errorf("sent after logout: %q", after[sent:])
	}
	// Local work carries on.
	if _, err := daemon.ListSessions(t.Context(), connect.NewRequest(&pb.ListSessionsRequest{})); err != nil {
		t.Errorf("list local sessions after logout: %v", err)
	}
	eventuallyWithin(t, closeDeadline, "the connection to close", func() bool { return o.read(&o.tunnels) == 0 })

	notifyAuth(t, daemon, "login")
	eventually(t, "both streams again", func() bool { return o.read(&o.streams) == 2 })
	if err := listDevices(t, daemon); err != nil {
		t.Fatalf("list devices after login: %v", err)
	}
	if !o.saw("ListAgentCredentialDevices", "session-2") {
		t.Errorf("devices were not listed with the new session token: %q", o.seen())
	}
}

// TestLogoutSucceedsWhenTheTokenCannotBeRevoked logs out of an orchestrator
// that cannot take the revocation. Logout still signs the daemon out and says
// the token was not revoked.
func TestLogoutSucceedsWhenTheTokenCannotBeRevoked(t *testing.T) {
	o := newStandInOrchestrator(t)
	daemon := startSignedInDaemon(t, o)

	for _, tc := range []struct {
		name      string
		revokeErr error
		upgrade   http.HandlerFunc
		isRevoked bool
	}{
		{name: "an orchestrator older than the call", revokeErr: connect.NewError(connect.CodePermissionDenied, errors.New("daemon credentials cannot call this procedure"))},
		{name: "a refused connection", upgrade: func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusServiceUnavailable) }},
		// Never answers: only the daemon's own bound ends the wait.
		{name: "a silent network", upgrade: func(_ http.ResponseWriter, r *http.Request) { <-r.Context().Done() }},
		{name: "a token already refused", revokeErr: connect.NewError(connect.CodeUnauthenticated, errors.New("invalid credentials")), isRevoked: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			eventually(t, "both streams", func() bool { return o.read(&o.streams) == 2 })
			o.mu.Lock()
			o.revokeErr, o.upgrade = tc.revokeErr, tc.upgrade
			o.mu.Unlock()

			response := notifyAuth(t, daemon, "logout")
			if got := response.GetHasUnrevokedSessionToken(); got == tc.isRevoked {
				t.Errorf("HasUnrevokedSessionToken = %v, want %v", got, !tc.isRevoked)
			}
			eventually(t, "the streams to end", func() bool { return o.read(&o.streams) == 0 })
			if err := listDevices(t, daemon); err == nil {
				t.Error("list devices after logout succeeded; want a refusal")
			}
			eventuallyWithin(t, closeDeadline, "the connection to close", func() bool { return o.read(&o.tunnels) == 0 })
			// A second logout holds no token, so there is nothing to report.
			if notifyAuth(t, daemon, "logout").GetHasUnrevokedSessionToken() {
				t.Error("a second logout reported an unrevoked token")
			}

			o.mu.Lock()
			o.revokeErr, o.upgrade = nil, nil
			o.mu.Unlock()
			notifyAuth(t, daemon, "login")
		})
	}
}

// TestLogoutDuringRegistrationStaysSignedOut covers a registration that is
// still waiting on the orchestrator when the logout arrives.
func TestLogoutDuringRegistrationStaysSignedOut(t *testing.T) {
	o := newStandInOrchestrator(t)
	daemon := startSignedInDaemon(t, o)
	eventually(t, "both streams", func() bool { return o.read(&o.streams) == 2 })
	notifyAuth(t, daemon, "logout")
	eventually(t, "the streams to end", func() bool { return o.read(&o.streams) == 0 })

	hold := make(chan struct{})
	o.mu.Lock()
	o.holdRegister = hold
	o.mu.Unlock()
	login := make(chan struct{})
	go func() {
		defer close(login)
		notifyAuth(t, daemon, "login")
	}()
	eventually(t, "the login registration", func() bool { return o.read(&o.sessions) == 2 })
	notifyAuth(t, daemon, "logout")
	close(hold)
	<-login

	sent := len(o.seen())
	if err := listDevices(t, daemon); err == nil {
		t.Error("list devices after logout succeeded; want a refusal")
	}
	eventuallyWithin(t, closeDeadline, "the connection to close", func() bool { return o.read(&o.tunnels) == 0 })
	if after := o.seen(); len(after) != sent || o.read(&o.streams) != 0 {
		t.Errorf("sent after logout: %q, open streams %d", after[sent:], o.read(&o.streams))
	}
}

// TestLogoutStopsTheSnapshotPublisher runs the publisher on a short interval,
// since the daemon's own ticks every few minutes.
func TestLogoutStopsTheSnapshotPublisher(t *testing.T) {
	o := newStandInOrchestrator(t)
	tunnel := upstream.BuildUpstreamHTTPClient(o.srv.URL)
	t.Cleanup(tunnel.CloseIdleConnections)
	client := bossanovav1connect.NewOrchestratorServiceClient(tunnel, o.srv.URL)
	tokens := upstream.NewSessionTokenHolder("session-1")
	adapter := &streamAuthAdapter{orchestratorURL: o.srv.URL, authState: upstream.NewAuthState(), sessionTokens: tokens, logger: zerolog.Nop()}
	adapter.reRegister = func(context.Context) (string, error) {
		tokens.Set("session-2")
		return "session-2", nil
	}

	const (
		interval = 10 * time.Millisecond
		// quiet spans many publish intervals.
		quiet = 20 * interval
	)
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() {
		defer close(done)
		runSnapshotPublisher(ctx, client, tokens, upstream.StreamStores{}, "daemon", "host",
			nil, nil, interval, upstream.NewCloudControlPolicy(zerolog.Nop()), nil, nil, zerolog.Nop())
	}()
	t.Cleanup(func() { cancel(); <-done })

	eventually(t, "a snapshot", func() bool { return o.saw("PublishDaemonSnapshot", "session-1") })
	adapter.NotifyLogout(t.Context())
	// Let a publish already under way finish, then watch many intervals.
	<-time.After(quiet)
	sent := len(o.seen())
	<-time.After(quiet)
	if after := o.seen(); len(after) != sent {
		t.Fatalf("published after logout: %q", after[sent:])
	}

	if _, err := adapter.NotifyLogin(t.Context(), nil); err != nil {
		t.Fatalf("login: %v", err)
	}
	eventually(t, "a snapshot after login", func() bool { return o.saw("PublishDaemonSnapshot", "session-2") })
}
