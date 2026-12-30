package daemonrpc

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"os"
	"strings"

	"github.com/recurser/boss/internal/adapter/rpcerror"

	"github.com/recurser/boss/internal/domain/rpc"

	"connectrpc.com/connect"
	"github.com/recurser/bossalib/contract/daemon/socketauth"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/gen/bossanova/v1/bossanovav1connect"
	"github.com/recurser/bossalib/kit/config"
	"github.com/recurser/bossalib/kit/daemoncaps"
	"google.golang.org/protobuf/proto"
)

// DefaultSocketPath returns the default Unix socket path for the daemon.
// BOSS_SOCKET remains an explicit process-level override for tests and
// emergency debugging. Normal profile selection should use BOSS_SETTINGS_PATH
// plus socket_path/app_data_dir in settings.json.
func DefaultSocketPath() (result0 string, resultErr error) {
	defer func() { resultErr = rpcerror.WrapError(resultErr) }()

	if p := os.Getenv("BOSS_SOCKET"); p != "" {
		return p, nil
	}

	return config.ResolveSocketPath()
}

// LocalClient communicates with the daemon via Unix socket.
type LocalClient struct {
	rpc        bossanovav1connect.DaemonServiceClient
	socketPath string
	// httpClient is the transport the Connect client was built on. It is
	// retained only so in-package tests can assert its Timeout stays zero (see
	// newLocalClient); nothing in production reads it.
	httpClient *http.Client
}

// NewLocal creates a LocalClient connected to the daemon via the given Unix
// socket, authenticating with the bossd.token file co-located with socketPath.
// A missing or unreadable token is not fatal here: it falls through to
// newLocalClient's own empty-token handling, which still builds a working
// client that fails at RPC time with an actionable message (see
// errMapInterceptor) rather than refusing to construct at all.
func NewLocal(socketPath string) *LocalClient {
	token, err := socketauth.ReadToken(socketPath)
	if err != nil {
		token = ""
	}
	return newLocalClient(socketPath, token)
}

// NewLocalWithToken creates a LocalClient that authenticates with an explicitly
// supplied token instead of reading one co-located with the socket. A socket
// forwarded from a remote daemon over SSH has no bossd.token beside it, so the
// token is fetched from the remote host and passed in here, held in memory only.
// An empty token behaves like a missing co-located token file: the client is
// still built and the RPC fails with an actionable CodeUnauthenticated message.
func NewLocalWithToken(socketPath, token string) *LocalClient {
	return newLocalClient(socketPath, token)
}

// newLocalClient is the shared construction body for NewLocal and
// NewLocalWithToken; only where the token comes from differs between them.
func newLocalClient(socketPath, token string, extra ...connect.Interceptor) *LocalClient {
	// Timeout is deliberately left unset. http.Client.Timeout covers the entire
	// response body read, and this same client serves the only two streaming
	// RPCs on DaemonService (CreateSession and AttachSession) — a wall-clock
	// timeout here would truncate every attach and every session creation.
	// Unary calls are bounded per-call instead, by deadlineInterceptor.
	httpClient := &http.Client{
		Transport: &http.Transport{
			// Honour the caller's context: a cancelled or expired context must
			// fail the dial rather than block on a wedged daemon's socket.
			DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
				var d net.Dialer
				return d.DialContext(ctx, "unix", socketPath)
			},
		},
	}

	// Connect applies the first interceptor as the OUTERMOST one. The single
	// ordering constraint is that errMapInterceptor sits outside the auth
	// interceptor, so the CodeUnauthenticated the latter provokes reaches the
	// mapper and becomes a clear message on whichever unary RPC the TUI/CLI
	// issues first. The relative order of errMapInterceptor and
	// deadlineInterceptor does NOT matter: deadlineInterceptor words its own
	// expiry (see rpcdeadline.go), because only it can tell a bound it imposed
	// from one the caller — or the daemon — set.
	//
	// The auth interceptor is attached innermost, and only when there is a token
	// to send; an empty token (missing/unreadable co-located file, or an explicit
	// empty string) still builds the client — the RPC then fails with
	// CodeUnauthenticated, which errMapInterceptor turns into an actionable
	// message.
	interceptors := append([]connect.Interceptor{errMapInterceptor{}, deadlineInterceptor{socketPath: socketPath}}, extra...)
	if token != "" {
		interceptors = append(interceptors, socketauth.NewClientInterceptor(token))
	}

	// The base URL host is ignored; the Unix socket dialer overrides it.
	rpc := bossanovav1connect.NewDaemonServiceClient(
		httpClient,
		"http://localhost",
		connect.WithInterceptors(interceptors...),
	)

	return &LocalClient{
		rpc:        rpc,
		socketPath: socketPath,
		httpClient: httpClient,
	}
}

// mapClientErr rewrites a CodeUnauthenticated — the socket auth token was
// missing or stale on this client — into an actionable message instead of
// surfacing a raw Connect code to the TUI/CLI.
//
// It deliberately does NOT word deadline expiries. Only deadlineInterceptor can
// tell a bound it imposed from one the caller set, or from a
// CodeDeadlineExceeded the daemon raised itself, so that wording is built there
// (see rpcdeadline.go). Routing it through here instead would need a socketPath
// on both stream wrappers to feed a branch neither can ever reach: the
// streaming wrappers are pass-throughs, so no stream error is ever bounded by
// this client.
func mapClientErr(err error) error {
	if err == nil {
		return nil
	}
	if connect.CodeOf(err) == connect.CodeUnauthenticated {
		return rpcerror.WrapError(fmt.Errorf("daemon rejected this client (socket auth token missing or stale); restart the daemon and ensure boss is up to date: %w", err))
	}
	return rpcerror.WrapError(err)
}

// errMapInterceptor applies mapClientErr to every unary RPC's returned error, so
// whichever RPC the TUI/CLI issues first (ListSessions/ListRepos, not the rarely
// called Ping) surfaces a clear "restart the daemon / update boss" message on a
// missing or stale socket auth token rather than a raw CodeUnauthenticated. The
// streaming RPCs (CreateSession/AttachSession) map the same error in their
// stream wrappers' Err(), since a streaming client interceptor cannot see the
// open error.
type errMapInterceptor struct{}

func (errMapInterceptor) WrapUnary(next connect.UnaryFunc) connect.UnaryFunc {
	return func(ctx context.Context, req connect.AnyRequest) (connect.AnyResponse, error) {
		resp, err := next(ctx, req)
		return resp, mapClientErr(err)
	}
}

func (errMapInterceptor) WrapStreamingClient(next connect.StreamingClientFunc) connect.StreamingClientFunc {
	return next
}

func (errMapInterceptor) WrapStreamingHandler(next connect.StreamingHandlerFunc) connect.StreamingHandlerFunc {
	return next
}

// Ping verifies the daemon is reachable. The unary error mapping (errMapInterceptor)
// turns a missing/stale-token CodeUnauthenticated into a clear error here too.
func (c *LocalClient) Ping(ctx context.Context) error {
	_, err := c.rpc.ListRepos(ctx, connect.NewRequest(&pb.ListReposRequest{}))
	return rpcerror.WrapError(err)
}

// --- Context Resolution ---

func (c *LocalClient) ResolveContext(ctx context.Context, workingDir string) (*pb.ResolveContextResponse, error) {
	resp, err := c.rpc.ResolveContext(ctx, connect.NewRequest(&pb.ResolveContextRequest{
		WorkingDirectory: workingDir,
	}))
	if err != nil {
		return nil, rpcerror.WrapError(err)
	}
	return resp.Msg, nil
}

// --- Repo Management ---

func (c *LocalClient) ValidateRepoPath(ctx context.Context, localPath string) (*pb.ValidateRepoPathResponse, error) {
	resp, err := c.rpc.ValidateRepoPath(ctx, connect.NewRequest(&pb.ValidateRepoPathRequest{
		LocalPath: localPath,
	}))
	if err != nil {
		return nil, rpcerror.WrapError(err)
	}
	return resp.Msg, nil
}

func (c *LocalClient) RegisterRepo(ctx context.Context, req *pb.RegisterRepoRequest) (*pb.Repo, error) {
	resp, err := c.rpc.RegisterRepo(ctx, connect.NewRequest(req))
	if err != nil {
		return nil, rpcerror.WrapError(err)
	}
	return resp.Msg.Repo, nil
}

func (c *LocalClient) CloneAndRegisterRepo(ctx context.Context, req *pb.CloneAndRegisterRepoRequest) (*pb.Repo, error) {
	resp, err := c.rpc.CloneAndRegisterRepo(ctx, connect.NewRequest(req))
	if err != nil {
		return nil, rpcerror.WrapError(err)
	}
	return resp.Msg.Repo, nil
}

func (c *LocalClient) ListRepos(ctx context.Context) ([]*pb.Repo, error) {
	resp, err := c.rpc.ListRepos(ctx, connect.NewRequest(&pb.ListReposRequest{}))
	if err != nil {
		return nil, rpcerror.WrapError(err)
	}
	return resp.Msg.Repos, nil
}

func (c *LocalClient) RemoveRepo(ctx context.Context, id string, shouldDiscardFiles bool) error {
	_, err := c.rpc.RemoveRepo(ctx, connect.NewRequest(&pb.RemoveRepoRequest{Id: id, ShouldDiscardFiles: shouldDiscardFiles}))
	return rpcerror.WrapError(err)
}

func (c *LocalClient) UpdateRepo(ctx context.Context, req *pb.UpdateRepoRequest) (*pb.Repo, error) {
	resp, err := c.rpc.UpdateRepo(ctx, connect.NewRequest(req))
	if err != nil {
		return nil, rpcerror.WrapError(err)
	}
	return resp.Msg.Repo, nil
}

func (c *LocalClient) ListRepoPRs(ctx context.Context, repoID string) ([]*pb.PRSummary, error) {
	resp, err := c.rpc.ListRepoPRs(ctx, connect.NewRequest(&pb.ListRepoPRsRequest{RepoId: repoID}))
	if err != nil {
		return nil, rpcerror.WrapError(err)
	}
	return resp.Msg.PullRequests, nil
}

func (c *LocalClient) ListTrackerIssues(ctx context.Context, repoID, query, source string) ([]*pb.TrackerIssue, error) {
	req := &pb.ListTrackerIssuesRequest{RepoId: repoID, Query: query}
	if source != "" {
		req.Source = &source
	}
	resp, err := c.rpc.ListTrackerIssues(ctx, connect.NewRequest(req))
	if err != nil {
		return nil, rpcerror.WrapError(err)
	}
	return resp.Msg.Issues, nil
}

// --- Session Lifecycle ---

func (c *LocalClient) CreateSession(ctx context.Context, req *pb.CreateSessionRequest) (rpc.CreateSessionStream, error) {
	if err := c.requirePolicyRefCapability(ctx, req); err != nil {
		return nil, err
	}
	if err := c.requireSessionPools(ctx, createNamesPool(req)); err != nil {
		return nil, err
	}
	stream, err := c.rpc.CreateSession(ctx, connect.NewRequest(req))
	if err != nil {
		return nil, rpcerror.WrapError(mapClientErr(err))
	}
	return &localCreateSessionStream{stream: stream}, nil
}

// localCreateSessionStream wraps the DaemonService CreateSession stream.
type localCreateSessionStream struct {
	stream *connect.ServerStreamForClient[pb.CreateSessionResponse]
}

func (s *localCreateSessionStream) Receive() bool {
	return s.stream.Receive()
}

func (s *localCreateSessionStream) Msg() *pb.CreateSessionResponse {
	return s.stream.Msg()
}

func (s *localCreateSessionStream) Err() error {
	return rpcerror.WrapError(mapClientErr(s.stream.Err()))
}

func (s *localCreateSessionStream) Close() error {
	return rpcerror.WrapError(s.stream.Close())
}

func (c *LocalClient) WatchSessionSetup(ctx context.Context, sessionID string) (rpc.WatchSessionSetupStream, error) {
	stream, err := c.rpc.WatchSessionSetup(ctx, connect.NewRequest(&pb.WatchSessionSetupRequest{SessionId: sessionID}))
	if err != nil {
		return nil, rpcerror.WrapError(mapClientErr(err))
	}
	return &localWatchSessionSetupStream{stream: stream}, nil
}

type localWatchSessionSetupStream struct {
	stream *connect.ServerStreamForClient[pb.WatchSessionSetupResponse]
}

func (s *localWatchSessionSetupStream) Receive() bool                      { return s.stream.Receive() }
func (s *localWatchSessionSetupStream) Msg() *pb.WatchSessionSetupResponse { return s.stream.Msg() }
func (s *localWatchSessionSetupStream) Err() error {
	return rpcerror.WrapError(mapClientErr(s.stream.Err()))
}
func (s *localWatchSessionSetupStream) Close() error {
	return rpcerror.WrapError(mapClientErr(s.stream.Close()))
}

func (c *LocalClient) GetSession(ctx context.Context, id string, opts rpc.SessionReadOptions) (*pb.Session, error) {
	req := &pb.GetSessionRequest{Id: id}
	if opts.IncludeLocalHTTPEndpoints {
		req.IncludeLocalHttpEndpoints = true
		// On Linux this is the /proc/self/ns/net identity the daemon must match;
		// off Linux it is "" and the daemon treats the Unix-socket request as
		// local. An unreadable identity stays "" so the daemon fails closed.
		req.ClientNetworkNamespace = networkNamespaceIdentity()
	}
	resp, err := c.rpc.GetSession(ctx, connect.NewRequest(req))
	if err != nil {
		return nil, rpcerror.WrapError(err)
	}
	return resp.Msg.Session, nil
}

func (c *LocalClient) ListSessions(ctx context.Context, req *pb.ListSessionsRequest, opts rpc.SessionReadOptions) ([]*pb.Session, error) {
	if opts.IncludeLocalHTTPEndpoints {
		// The endpoint opt-in is per-call, so clone rather than mutate the
		// caller-owned request: a request object reused for a later default read
		// (zero-value rpc.SessionReadOptions) must never inherit the opt-in flag or the
		// stamped network-namespace identity.
		req = proto.CloneOf(req)
		req.IncludeLocalHttpEndpoints = true
		req.ClientNetworkNamespace = networkNamespaceIdentity()
	}
	resp, err := c.rpc.ListSessions(ctx, connect.NewRequest(req))
	if err != nil {
		return nil, rpcerror.WrapError(err)
	}
	return resp.Msg.Sessions, nil
}

// ListSessionsWithReadFailures reads one daemon, which either answers or fails
// outright, so the read is never partial and the failure list is always empty.
// The method exists only so a LocalClient satisfies the same seam the cloud
// read needs; the read itself is ListSessions unchanged.
func (c *LocalClient) ListSessionsWithReadFailures(ctx context.Context, req *pb.ListSessionsRequest, opts rpc.SessionReadOptions) ([]*pb.Session, []*pb.OrganizationSessionReadFailure, error) {
	sessions, err := c.ListSessions(ctx, req, opts)
	return sessions, nil, rpcerror.WrapError(err)
}

func (c *LocalClient) AttachSession(ctx context.Context, id string) (rpc.AttachStream, error) {
	stream, err := c.rpc.AttachSession(ctx, connect.NewRequest(&pb.AttachSessionRequest{Id: id}))
	if err != nil {
		return nil, rpcerror.WrapError(mapClientErr(err))
	}
	return &localAttachStream{stream: stream}, nil
}

func (c *LocalClient) StopSession(ctx context.Context, id string) (*pb.Session, error) {
	resp, err := c.rpc.StopSession(ctx, connect.NewRequest(&pb.StopSessionRequest{Id: id}))
	if err != nil {
		return nil, rpcerror.WrapError(err)
	}
	return resp.Msg.Session, nil
}

func (c *LocalClient) PauseSession(ctx context.Context, id string) (*pb.Session, error) {
	resp, err := c.rpc.PauseSession(ctx, connect.NewRequest(&pb.PauseSessionRequest{Id: id}))
	if err != nil {
		return nil, rpcerror.WrapError(err)
	}
	return resp.Msg.Session, nil
}

func (c *LocalClient) ResumeSession(ctx context.Context, id string) (*pb.Session, error) {
	resp, err := c.rpc.ResumeSession(ctx, connect.NewRequest(&pb.ResumeSessionRequest{Id: id}))
	if err != nil {
		return nil, rpcerror.WrapError(err)
	}
	return resp.Msg.Session, nil
}

func (c *LocalClient) ResumeSessionRun(ctx context.Context, sessionID string) (*pb.Session, error) {
	resp, err := c.rpc.ResumeSessionRun(ctx, connect.NewRequest(&pb.ResumeSessionRunRequest{SessionId: sessionID}))
	if err != nil {
		return nil, rpcerror.WrapError(err)
	}
	return resp.Msg.Session, nil
}

func (c *LocalClient) RetrySession(ctx context.Context, id string) (*pb.Session, error) {
	resp, err := c.rpc.RetrySession(ctx, connect.NewRequest(&pb.RetrySessionRequest{Id: id}))
	if err != nil {
		return nil, rpcerror.WrapError(err)
	}
	return resp.Msg.Session, nil
}

func (c *LocalClient) CloseSession(ctx context.Context, id string) (*pb.Session, error) {
	resp, err := c.rpc.CloseSession(ctx, connect.NewRequest(&pb.CloseSessionRequest{Id: id}))
	if err != nil {
		return nil, rpcerror.WrapError(err)
	}
	return resp.Msg.Session, nil
}

// MergeSession probes pinned merges so an older daemon cannot silently discard the pin.
func (c *LocalClient) MergeSession(ctx context.Context, id, matchHead string) (*pb.Session, string, error) {
	if matchHead != "" {
		if err := daemoncaps.Require(ctx, c.rpc, daemoncaps.MergeExpectedHeadSHA); err != nil {
			return nil, "", rpcerror.WrapError(err)
		}
	}
	resp, err := c.rpc.MergeSession(ctx, connect.NewRequest(&pb.MergeSessionRequest{Id: id, ExpectedHeadSha: matchHead}))
	if err != nil {
		return nil, "", rpcerror.WrapError(err)
	}
	return resp.Msg.GetSession(), resp.Msg.GetDetail(), nil
}

func (c *LocalClient) ApproveSessionPR(ctx context.Context, id string, dryRun bool) (*pb.VerifyApproveResult, error) {
	resp, err := c.rpc.ApproveSessionPR(ctx, connect.NewRequest(&pb.ApproveSessionPRRequest{Id: id, IsDryRun: dryRun}))
	if err != nil {
		return nil, rpcerror.WrapError(err)
	}
	return resp.Msg.GetResult(), nil
}

func (c *LocalClient) OperatorMergeSession(ctx context.Context, id, head string, approve bool, waives []string) (*pb.OperatorMergeSessionResponse, error) {
	resp, err := c.rpc.OperatorMergeSession(ctx, connect.NewRequest(&pb.OperatorMergeSessionRequest{Id: id, ExpectedHeadSha: head, ShouldApprove: approve, Waives: waives}))
	if err != nil {
		return nil, rpcerror.WrapError(err)
	}
	return resp.Msg, nil
}

func (c *LocalClient) RemoveSession(ctx context.Context, id string) error {
	_, err := c.rpc.RemoveSession(ctx, connect.NewRequest(&pb.RemoveSessionRequest{Id: id}))
	return rpcerror.WrapError(err)
}

func (c *LocalClient) UpdateSession(ctx context.Context, req *pb.UpdateSessionRequest) (*pb.Session, error) {
	resp, err := c.rpc.UpdateSession(ctx, connect.NewRequest(req))
	if err != nil {
		return nil, rpcerror.WrapError(err)
	}
	return resp.Msg.Session, nil
}

// MoveSession forwards the reorder to the daemon, which owns the neighbour
// arithmetic. is_moved comes back unchanged: a false is the daemon reporting a
// successful boundary no-op, so callers must not treat it as a failure.
func (c *LocalClient) MoveSession(ctx context.Context, req *pb.MoveSessionRequest) (*pb.Session, bool, error) {
	resp, err := c.rpc.MoveSession(ctx, connect.NewRequest(req))
	if err != nil {
		return nil, false, rpcerror.WrapError(err)
	}
	return resp.Msg.GetSession(), resp.Msg.GetIsMoved(), nil
}

// DismissSessionAlert forwards the dismissal to the daemon, which persists the
// key and republishes the session.
func (c *LocalClient) DismissSessionAlert(ctx context.Context, sessionID, alertKey string) (*pb.Session, error) {
	resp, err := c.rpc.DismissSessionAlert(ctx, connect.NewRequest(&pb.DismissSessionAlertRequest{
		SessionId: sessionID,
		AlertKey:  alertKey,
	}))
	if err != nil {
		return nil, rpcerror.WrapError(err)
	}
	return resp.Msg.GetSession(), nil
}

func (c *LocalClient) LinkSessionPR(ctx context.Context, id, pr string) (*pb.LinkSessionPRResponse, error) {
	resp, err := c.rpc.LinkSessionPR(ctx, connect.NewRequest(&pb.LinkSessionPRRequest{Id: id, Pr: pr}))
	if err != nil {
		return nil, rpcerror.WrapError(err)
	}
	return resp.Msg, nil
}

func (c *LocalClient) SetSessionTracker(ctx context.Context, id, trackerID string) (*pb.Session, error) {
	resp, err := c.rpc.SetSessionTracker(ctx, connect.NewRequest(&pb.SetSessionTrackerRequest{Id: id, TrackerId: trackerID}))
	if err != nil {
		return nil, rpcerror.WrapError(err)
	}
	return resp.Msg.Session, nil
}

func (c *LocalClient) RefreshSessionPR(ctx context.Context, req *pb.RefreshSessionPRRequest) (*pb.Session, error) {
	resp, err := c.rpc.RefreshSessionPR(ctx, connect.NewRequest(req))
	if err != nil {
		return nil, rpcerror.WrapError(err)
	}
	return resp.Msg.GetSession(), nil
}

// --- Archive / Resurrect ---

func (c *LocalClient) ArchiveSession(ctx context.Context, req *pb.ArchiveSessionRequest) (*pb.ArchiveSessionResponse, error) {
	resp, err := c.rpc.ArchiveSession(ctx, connect.NewRequest(req))
	if err != nil {
		return nil, rpcerror.WrapError(err)
	}
	return resp.Msg, nil
}

func (c *LocalClient) ResurrectSession(ctx context.Context, id string) (rpc.ResurrectSessionStream, error) {
	stream, err := c.rpc.ResurrectSession(ctx, connect.NewRequest(&pb.ResurrectSessionRequest{Id: id}))
	if err != nil {
		return nil, rpcerror.WrapError(mapClientErr(err))
	}
	return &localResurrectSessionStream{stream: stream}, nil
}

// localResurrectSessionStream wraps the DaemonService ResurrectSession stream.
// Mirrors localCreateSessionStream exactly.
type localResurrectSessionStream struct {
	stream *connect.ServerStreamForClient[pb.ResurrectSessionResponse]
}

func (s *localResurrectSessionStream) Receive() bool { return s.stream.Receive() }

func (s *localResurrectSessionStream) Msg() *pb.ResurrectSessionResponse { return s.stream.Msg() }

func (s *localResurrectSessionStream) Err() error {
	return rpcerror.WrapError(mapClientErr(s.stream.Err()))
}

func (s *localResurrectSessionStream) Close() error {
	return rpcerror.WrapError(s.stream.Close())
}

func (c *LocalClient) EmptyTrash(ctx context.Context, req *pb.EmptyTrashRequest) (int32, error) {
	resp, err := c.rpc.EmptyTrash(ctx, connect.NewRequest(req))
	if err != nil {
		return 0, rpcerror.WrapError(err)
	}
	return resp.Msg.DeletedCount, nil
}

// --- Claude Chat Tracking ---

func (c *LocalClient) RecordChat(ctx context.Context, req *pb.RecordChatRequest) (*pb.AgentChat, error) {
	if err := c.requireSessionPools(ctx, recordChatNamesPool(req)); err != nil {
		return nil, err
	}
	resp, err := c.rpc.RecordChat(ctx, connect.NewRequest(req))
	if err != nil {
		return nil, rpcerror.WrapError(err)
	}
	return resp.Msg.Chat, nil
}

func (c *LocalClient) DescribeChatLaunch(ctx context.Context, agentSessionID string) (*pb.DescribeChatLaunchResponse, error) {
	resp, err := c.rpc.DescribeChatLaunch(ctx, connect.NewRequest(&pb.DescribeChatLaunchRequest{
		AgentSessionId: agentSessionID,
	}))
	if err != nil {
		return nil, rpcerror.WrapError(err)
	}
	return resp.Msg, nil
}

func (c *LocalClient) DescribeChatMCP(ctx context.Context, agentSessionID string) (*pb.DescribeChatMCPResponse, error) {
	resp, err := c.rpc.DescribeChatMCP(ctx, connect.NewRequest(&pb.DescribeChatMCPRequest{
		AgentSessionId: agentSessionID,
	}))
	if err != nil {
		return nil, rpcerror.WrapError(err)
	}
	return resp.Msg, nil
}

func (c *LocalClient) ListChats(ctx context.Context, sessionID string) ([]*pb.AgentChat, error) {
	resp, err := c.rpc.ListChats(ctx, connect.NewRequest(&pb.ListChatsRequest{
		SessionId: sessionID,
	}))
	if err != nil {
		return nil, rpcerror.WrapError(err)
	}
	return resp.Msg.Chats, nil
}

func (c *LocalClient) UpdateChatTitle(ctx context.Context, agentSessionID, title string) error {
	_, err := c.rpc.UpdateChatTitle(ctx, connect.NewRequest(&pb.UpdateChatTitleRequest{
		AgentSessionId: agentSessionID,
		Title:          title,
	}))
	return rpcerror.WrapError(err)
}

// DeleteChat forwards the caller's reason to the local daemon verbatim. This is
// the only DeleteChat path that carries it end to end: the remote path proxies
// through ProxyDeleteChatRequest, which has no reason field (see remote.go).
func (c *LocalClient) DeleteChat(ctx context.Context, agentSessionID string, reason pb.DeleteChatRequest_DeletionReason) error {
	_, err := c.rpc.DeleteChat(ctx, connect.NewRequest(&pb.DeleteChatRequest{
		AgentSessionId: agentSessionID,
		Reason:         reason,
	}))
	return rpcerror.WrapError(err)
}

// WakeChat asks the daemon to bring a stopped chat back online. The sessionID
// argument is part of the BossClient signature (used by RemoteClient for the
// orchestrator authz check) but ignored here since the local daemon scopes
// directly off agent_session_id.
func (c *LocalClient) WakeChat(ctx context.Context, _, agentSessionID string, forceFresh bool) (*pb.WakeChatResponse, error) {
	resp, err := c.rpc.WakeChat(ctx, connect.NewRequest(&pb.WakeChatRequest{
		AgentSessionId: agentSessionID,
		ForceFresh:     forceFresh,
	}))
	if err != nil {
		return nil, rpcerror.WrapError(err)
	}
	return resp.Msg, nil
}

// --- Chat Transcript and Messaging ---

func (c *LocalClient) GetChatTranscript(ctx context.Context, req *pb.GetChatTranscriptRequest) (*pb.GetChatTranscriptResponse, error) {
	resp, err := c.rpc.GetChatTranscript(ctx, connect.NewRequest(req))
	if err != nil {
		return nil, rpcerror.WrapError(err)
	}
	return resp.Msg, nil
}

func (c *LocalClient) SendChatMessage(ctx context.Context, req *pb.SendChatMessageRequest) (*pb.SendChatMessageResponse, error) {
	resp, err := c.rpc.SendChatMessage(ctx, connect.NewRequest(req))
	if err != nil {
		return nil, rpcerror.WrapError(err)
	}
	return resp.Msg, nil
}

// --- Chat Status ---

func (c *LocalClient) ReportChatStatus(ctx context.Context, statuses []*pb.ChatStatusReport) error {
	_, err := c.rpc.ReportChatStatus(ctx, connect.NewRequest(&pb.ReportChatStatusRequest{
		Reports: statuses,
	}))
	return rpcerror.WrapError(err)
}

func (c *LocalClient) SetChatPhase(ctx context.Context, sessionID, agentSessionID, phase string) error {
	_, err := c.rpc.SetChatPhase(ctx, connect.NewRequest(&pb.SetChatPhaseRequest{
		SessionId:      sessionID,
		AgentSessionId: agentSessionID,
		Phase:          phase,
	}))
	return rpcerror.WrapError(err)
}

func (c *LocalClient) FinishUnattendedRun(ctx context.Context, req *pb.FinishUnattendedRunRequest) (*pb.FinishUnattendedRunResponse, error) {
	resp, err := c.rpc.FinishUnattendedRun(ctx, connect.NewRequest(req))
	if err != nil {
		return nil, rpcerror.WrapError(err)
	}
	return resp.Msg, nil
}

func (c *LocalClient) GetChatStatuses(ctx context.Context, sessionID string) ([]*pb.ChatStatusEntry, error) {
	resp, err := c.rpc.GetChatStatuses(ctx, connect.NewRequest(&pb.GetChatStatusesRequest{
		SessionId: sessionID,
	}))
	if err != nil {
		return nil, rpcerror.WrapError(err)
	}
	return resp.Msg.Statuses, nil
}

func (c *LocalClient) GetSessionStatuses(ctx context.Context, sessionIDs []string) ([]*pb.SessionStatusEntry, error) {
	resp, err := c.rpc.GetSessionStatuses(ctx, connect.NewRequest(&pb.GetSessionStatusesRequest{
		SessionIds: sessionIDs,
	}))
	if err != nil {
		return nil, rpcerror.WrapError(err)
	}
	return resp.Msg.Statuses, nil
}

// --- Auth Change Notification ---

func (c *LocalClient) NotifyAuthChange(ctx context.Context, action string) (*pb.NotifyAuthChangeResponse, error) {
	resp, err := c.rpc.NotifyAuthChange(ctx, connect.NewRequest(&pb.NotifyAuthChangeRequest{
		Action: action,
	}))
	if err != nil {
		return nil, rpcerror.WrapError(err)
	}
	return resp.Msg, nil
}

// --- Cloud Billing (remote only) ---

func (c *LocalClient) GetCloudAccessStatus(_ context.Context) (*pb.CloudAccessStatus, error) {
	return nil, rpcerror.WrapError(errLocalOnly("cloud billing"))
}

func (c *LocalClient) CreateCheckoutSession(_ context.Context, _, _ string) (string, error) {
	return "", rpcerror.WrapError(errLocalOnly("cloud billing"))
}

func (c *LocalClient) CreateBillingPortalSession(_ context.Context, _ string) (string, error) {
	return "", rpcerror.WrapError(errLocalOnly("cloud billing"))
}

func (c *LocalClient) RefreshCloudEntitlements(_ context.Context) (*pb.CloudAccessStatus, error) {
	return nil, rpcerror.WrapError(errLocalOnly("cloud billing"))
}

// --- Organizations and repo-organization mapping (cloud only) ---
//
// A local daemon holds no organizations and no repo-organization mapping: both
// live in bosso. These exist so the surface fails in a defined, non-panicking
// way if a caller ever reaches them through a LocalClient, and so *LocalClient
// satisfies the same narrow organization client interface *RemoteClient does.
// The TUI does not route here — it only asks its authenticated cloud client.

func (c *LocalClient) ListOrganizations(_ context.Context) ([]*pb.Organization, error) {
	return nil, rpcerror.WrapError(errCloudOnly("organizations"))
}

func (c *LocalClient) GetRepoOrganization(_ context.Context, _ string) (*pb.RepoOrganizationMapping, error) {
	return nil, rpcerror.WrapError(errCloudOnly("the repo organization mapping"))
}

func (c *LocalClient) SetRepoOrganization(_ context.Context, _, _ string) (*pb.RepoOrganizationMapping, error) {
	return nil, rpcerror.WrapError(errCloudOnly("the repo organization mapping"))
}

func (c *LocalClient) ClearRepoOrganization(_ context.Context, _, _ string) error {
	return rpcerror.WrapError(errCloudOnly("the repo organization mapping"))
}

// --- Cron Jobs ---

func (c *LocalClient) CreateCronJob(ctx context.Context, req *pb.CreateCronJobRequest) (*pb.CronJob, error) {
	if err := c.requireCronTargetChat(ctx, req.GetTargetChatId()); err != nil {
		return nil, err
	}
	resp, err := c.rpc.CreateCronJob(ctx, connect.NewRequest(req))
	if err != nil {
		return nil, rpcerror.WrapError(err)
	}
	return resp.Msg.CronJob, nil
}

func (c *LocalClient) GetCronJob(ctx context.Context, id string) (*pb.CronJob, error) {
	resp, err := c.rpc.GetCronJob(ctx, connect.NewRequest(&pb.GetCronJobRequest{Id: id}))
	if err != nil {
		return nil, rpcerror.WrapError(err)
	}
	return resp.Msg.CronJob, nil
}

func (c *LocalClient) ListCronJobs(ctx context.Context, repoID string) ([]*pb.CronJob, error) {
	req := &pb.ListCronJobsRequest{}
	if repoID != "" {
		req.RepoId = &repoID
	}
	resp, err := c.rpc.ListCronJobs(ctx, connect.NewRequest(req))
	if err != nil {
		return nil, rpcerror.WrapError(err)
	}
	return resp.Msg.CronJobs, nil
}

func (c *LocalClient) UpdateCronJob(ctx context.Context, req *pb.UpdateCronJobRequest) (*pb.CronJob, error) {
	if err := c.requireCronTargetChat(ctx, req.GetTargetChatId()); err != nil {
		return nil, err
	}
	resp, err := c.rpc.UpdateCronJob(ctx, connect.NewRequest(req))
	if err != nil {
		return nil, rpcerror.WrapError(err)
	}
	return resp.Msg.CronJob, nil
}

func (c *LocalClient) DeleteCronJob(ctx context.Context, id string) error {
	_, err := c.rpc.DeleteCronJob(ctx, connect.NewRequest(&pb.DeleteCronJobRequest{Id: id}))
	return rpcerror.WrapError(err)
}

func (c *LocalClient) RunCronJobNow(ctx context.Context, id string) (*pb.RunCronJobNowResponse, error) {
	resp, err := c.rpc.RunCronJobNow(ctx, connect.NewRequest(&pb.RunCronJobNowRequest{Id: id}))
	if err != nil {
		return nil, rpcerror.WrapError(err)
	}
	return resp.Msg, nil
}

// --- GitHub Callbacks ---

func (c *LocalClient) CreateGitHubCallback(ctx context.Context, req *pb.CreateGitHubCallbackRequest) (*pb.CreateGitHubCallbackResponse, error) {
	resp, err := c.rpc.CreateGitHubCallback(ctx, connect.NewRequest(req))
	if err != nil {
		return nil, rpcerror.WrapError(err)
	}
	return resp.Msg, nil
}

func (c *LocalClient) ListGitHubCallbacks(ctx context.Context, req *pb.ListGitHubCallbacksRequest) ([]*pb.GitHubCallback, error) {
	resp, err := c.rpc.ListGitHubCallbacks(ctx, connect.NewRequest(req))
	if err != nil {
		return nil, rpcerror.WrapError(err)
	}
	return resp.Msg.GetGithubCallbacks(), nil
}

func (c *LocalClient) DeleteGitHubCallback(ctx context.Context, targetChatID, id string) (*pb.DeleteGitHubCallbackResponse, error) {
	resp, err := c.rpc.DeleteGitHubCallback(ctx, connect.NewRequest(&pb.DeleteGitHubCallbackRequest{
		Id:                 id,
		ExpectTargetChatId: stringPtrIfNotEmpty(targetChatID),
	}))
	if err != nil {
		return nil, rpcerror.WrapError(err)
	}
	return resp.Msg, nil
}

func stringPtrIfNotEmpty(s string) *string {
	if strings.TrimSpace(s) == "" {
		return nil
	}
	out := strings.TrimSpace(s)
	return &out
}

// --- Notes ---

func (c *LocalClient) CreateNote(ctx context.Context, req *pb.CreateNoteRequest) (*pb.Note, error) {
	resp, err := c.rpc.CreateNote(ctx, connect.NewRequest(req))
	if err != nil {
		return nil, rpcerror.WrapError(err)
	}
	return resp.Msg.GetNote(), nil
}

// GetNote ignores repoID: the local daemon owns every note in its own
// registry, so the id alone resolves it.
func (c *LocalClient) GetNote(ctx context.Context, _ string, id string) (*pb.Note, error) {
	resp, err := c.rpc.GetNote(ctx, connect.NewRequest(&pb.GetNoteRequest{Id: id}))
	if err != nil {
		return nil, rpcerror.WrapError(err)
	}
	return resp.Msg.GetNote(), nil
}

func (c *LocalClient) ListNotes(ctx context.Context, req *pb.ListNotesRequest) ([]*pb.Note, error) {
	resp, err := c.rpc.ListNotes(ctx, connect.NewRequest(req))
	if err != nil {
		return nil, rpcerror.WrapError(err)
	}
	return resp.Msg.GetNotes(), nil
}

// UpdateNote ignores repoID: see GetNote. req.Tags is *pb.NoteTagSet and is
// passed through unmodified — nil means leave the tag set alone, a non-nil
// pointer (even one wrapping an empty list) replaces it wholesale.
func (c *LocalClient) UpdateNote(ctx context.Context, _ string, req *pb.UpdateNoteRequest) (*pb.Note, error) {
	resp, err := c.rpc.UpdateNote(ctx, connect.NewRequest(req))
	if err != nil {
		return nil, rpcerror.WrapError(err)
	}
	return resp.Msg.GetNote(), nil
}

// DeleteNote ignores repoID: see GetNote.
func (c *LocalClient) DeleteNote(ctx context.Context, _ string, id string) error {
	_, err := c.rpc.DeleteNote(ctx, connect.NewRequest(&pb.DeleteNoteRequest{Id: id}))
	return rpcerror.WrapError(err)
}

// SyncNotesNow nudges the daemon's note sync worker and returns the outbox's
// per-state counts.
func (c *LocalClient) SyncNotesNow(ctx context.Context) (*pb.SyncNotesNowResponse, error) {
	resp, err := c.rpc.SyncNotesNow(ctx, connect.NewRequest(&pb.SyncNotesNowRequest{}))
	if err != nil {
		return nil, rpcerror.WrapError(err)
	}
	return resp.Msg, nil
}

// --- Broadcasts ---

func (c *LocalClient) SendBroadcast(ctx context.Context, req *pb.SendBroadcastRequest) (*pb.SendBroadcastResponse, error) {
	resp, err := c.rpc.SendBroadcast(ctx, connect.NewRequest(req))
	if err != nil {
		return nil, rpcerror.WrapError(err)
	}
	return resp.Msg, nil
}

func (c *LocalClient) ListBroadcasts(ctx context.Context, req *pb.ListBroadcastsRequest) ([]*pb.Broadcast, error) {
	resp, err := c.rpc.ListBroadcasts(ctx, connect.NewRequest(req))
	if err != nil {
		return nil, rpcerror.WrapError(err)
	}
	return resp.Msg.GetBroadcasts(), nil
}

func (c *LocalClient) DeleteBroadcast(ctx context.Context, id string) error {
	_, err := c.rpc.DeleteBroadcast(ctx, connect.NewRequest(&pb.DeleteBroadcastRequest{Id: id}))
	return rpcerror.WrapError(err)
}

func (c *LocalClient) CreateBroadcastSubscription(ctx context.Context, req *pb.CreateBroadcastSubscriptionRequest) (*pb.BroadcastSubscription, error) {
	resp, err := c.rpc.CreateBroadcastSubscription(ctx, connect.NewRequest(req))
	if err != nil {
		return nil, rpcerror.WrapError(err)
	}
	return resp.Msg.GetSubscription(), nil
}

func (c *LocalClient) ListBroadcastSubscriptions(ctx context.Context, req *pb.ListBroadcastSubscriptionsRequest) ([]*pb.BroadcastSubscription, error) {
	resp, err := c.rpc.ListBroadcastSubscriptions(ctx, connect.NewRequest(req))
	if err != nil {
		return nil, rpcerror.WrapError(err)
	}
	return resp.Msg.GetSubscriptions(), nil
}

func (c *LocalClient) DeleteBroadcastSubscription(ctx context.Context, id string) error {
	_, err := c.rpc.DeleteBroadcastSubscription(ctx, connect.NewRequest(&pb.DeleteBroadcastSubscriptionRequest{Id: id}))
	return rpcerror.WrapError(err)
}

// --- Accounts ---

func (c *LocalClient) ListAgentAccounts(ctx context.Context, provider string, refresh bool) ([]*pb.AgentAccount, error) {
	req := &pb.ListAgentAccountsRequest{}
	if provider != "" {
		req.Provider = &provider
	}
	if refresh {
		req.Refresh = &refresh
	}
	resp, err := c.rpc.ListAgentAccounts(ctx, connect.NewRequest(req))
	if err != nil {
		return nil, rpcerror.WrapError(err)
	}
	return resp.Msg.Accounts, nil
}

func (c *LocalClient) UpdateAgentAccount(ctx context.Context, req *pb.UpdateAgentAccountRequest) (*pb.AgentAccount, error) {
	resp, err := c.rpc.UpdateAgentAccount(ctx, connect.NewRequest(req))
	if err != nil {
		return nil, rpcerror.WrapError(err)
	}
	return resp.Msg.Account, nil
}

func (c *LocalClient) RemoveAgentAccount(ctx context.Context, id string, scope pb.SyncedAgentAccountRemovalScope) error {
	_, err := c.rpc.RemoveAgentAccount(ctx, connect.NewRequest(&pb.RemoveAgentAccountRequest{Id: id, Scope: scope}))
	return rpcerror.WrapError(err)
}

func (c *LocalClient) TestAgentAccount(ctx context.Context, id string) (*pb.TestAgentAccountResponse, error) {
	resp, err := c.rpc.TestAgentAccount(ctx, connect.NewRequest(&pb.TestAgentAccountRequest{Id: id}))
	if err != nil {
		return nil, rpcerror.WrapError(err)
	}
	return resp.Msg, nil
}

func (c *LocalClient) SwitchSessionAgentAccount(ctx context.Context, req *pb.SwitchSessionAgentAccountRequest) (*pb.SwitchSessionAgentAccountResponse, error) {
	if err := c.requireSessionPools(ctx, switchNamesPool(req)); err != nil {
		return nil, err
	}
	resp, err := c.rpc.SwitchSessionAgentAccount(ctx, connect.NewRequest(req))
	if err != nil {
		return nil, rpcerror.WrapError(err)
	}
	return resp.Msg, nil
}

func (c *LocalClient) RepairDoctor(ctx context.Context) (*pb.RepairDoctorResponse, error) {
	resp, err := c.rpc.RepairDoctor(ctx, connect.NewRequest(&pb.RepairDoctorRequest{}))
	if err != nil {
		return nil, rpcerror.WrapError(err)
	}
	return resp.Msg, nil
}

// TakeFreePlace connects this machine in place of the one that holds the free
// plan's place.
func (c *LocalClient) TakeFreePlace(ctx context.Context) error {
	if _, err := c.rpc.TakeFreePlace(ctx, connect.NewRequest(&pb.TakeFreePlaceRequest{})); err != nil {
		return rpcerror.WrapError(err)
	}
	return nil
}

func (c *LocalClient) GetAuthState(ctx context.Context) (*pb.GetAuthStateResponse, error) {
	resp, err := c.rpc.GetAuthState(ctx, connect.NewRequest(&pb.GetAuthStateRequest{}))
	if err != nil {
		return nil, rpcerror.WrapError(err)
	}
	return resp.Msg, nil
}

func (c *LocalClient) StartRepairWorkflow(ctx context.Context) (*pb.StartRepairWorkflowResponse, error) {
	resp, err := c.rpc.StartRepairWorkflow(ctx, connect.NewRequest(&pb.StartRepairWorkflowRequest{}))
	if err != nil {
		return nil, rpcerror.WrapError(err)
	}
	return resp.Msg, nil
}

func (c *LocalClient) ListCheckSnapshots(ctx context.Context, sessionID string, limit int32) (*pb.ListCheckSnapshotsResponse, error) {
	resp, err := c.rpc.ListCheckSnapshots(ctx, connect.NewRequest(&pb.ListCheckSnapshotsRequest{
		SessionId: sessionID,
		Limit:     limit,
	}))
	if err != nil {
		return nil, rpcerror.WrapError(err)
	}
	return resp.Msg, nil
}

func (c *LocalClient) GetSessionTimeline(ctx context.Context, sessionID string) ([]*pb.TimelineStep, error) {
	resp, err := c.rpc.GetSessionTimeline(ctx, connect.NewRequest(&pb.GetSessionTimelineRequest{SessionId: sessionID}))
	if err != nil {
		return nil, rpcerror.WrapError(err)
	}
	return resp.Msg.GetSteps(), nil
}

func (c *LocalClient) GetRunCost(ctx context.Context, req *pb.GetRunCostRequest) (*pb.GetRunCostResponse, error) {
	resp, err := c.rpc.GetRunCost(ctx, connect.NewRequest(req))
	if err != nil {
		return nil, rpcerror.WrapError(err)
	}
	return resp.Msg, nil
}

func (c *LocalClient) ListAgents(ctx context.Context) ([]rpc.AgentInfo, error) {
	resp, err := c.rpc.ListAgents(ctx, connect.NewRequest(&pb.ListAgentsRequest{}))
	if err != nil {
		return nil, rpcerror.WrapError(err)
	}
	out := make([]rpc.AgentInfo, 0, len(resp.Msg.GetAgents()))
	for _, a := range resp.Msg.GetAgents() {
		out = append(out, rpc.AgentInfoFromProto(a))
	}
	return out, nil
}

func (c *LocalClient) ListPlugins(ctx context.Context) ([]*pb.InstalledPlugin, error) {
	resp, err := c.rpc.ListPlugins(ctx, connect.NewRequest(&pb.ListPluginsRequest{}))
	if err != nil {
		return nil, rpcerror.WrapError(err)
	}
	return resp.Msg.GetPlugins(), nil
}

// localAttachStream wraps the DaemonService AttachSession stream.
type localAttachStream struct {
	stream *connect.ServerStreamForClient[pb.AttachSessionResponse]
}

func (s *localAttachStream) Receive() bool {
	return s.stream.Receive()
}

func (s *localAttachStream) Msg() *rpc.AttachEvent {
	msg := s.stream.Msg()
	ev := &rpc.AttachEvent{}
	switch e := msg.Event.(type) {
	case *pb.AttachSessionResponse_OutputLine:
		ev.OutputLine = e.OutputLine
	case *pb.AttachSessionResponse_StateChange:
		ev.StateChange = e.StateChange
	case *pb.AttachSessionResponse_SessionEnded:
		ev.SessionEnded = e.SessionEnded
	}
	return ev
}

func (s *localAttachStream) Err() error {
	return rpcerror.WrapError(mapClientErr(s.stream.Err()))
}

func (s *localAttachStream) Close() error {
	return rpcerror.WrapError(s.stream.Close())
}
