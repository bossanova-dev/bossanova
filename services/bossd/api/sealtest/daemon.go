package sealtest

import (
	"context"
	"crypto/tls"
	"errors"
	"net"
	"net/http"
	"sync"
	"time"

	bcast "github.com/recurser/bossalib/broadcast"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/gen/bossanova/v1/bossanovav1connect"
	"github.com/recurser/bossalib/kit/config"
	"github.com/recurser/bossalib/kit/vcs"
	"github.com/recurser/bossd/api/upstream"
	bcastsvc "github.com/recurser/bossd/internal/broadcast"
	"github.com/rs/zerolog"
	"golang.org/x/net/http2"
	"google.golang.org/protobuf/proto"
)

func NewH2CHTTPClient() *http.Client {
	return &http.Client{
		Transport: &http2.Transport{
			AllowHTTP: true,
			DialTLSContext: func(ctx context.Context, network, addr string, _ *tls.Config) (net.Conn, error) {
				var d net.Dialer
				return d.DialContext(ctx, network, addr)
			},
		},
	}
}

type ChatTarget struct {
	SessionID string
	RepoID    string
}

type DaemonConfig struct {
	Client         bossanovav1connect.OrchestratorServiceClient
	AuthToken      string
	SessionToken   string
	DaemonID       string
	Hostname       string
	RepoID         string
	RepoOriginURL  string
	RepoLocalPath  string
	OrganizationID string
	OwnerUserID    string
	KeyManager     *KeyManager // nil disables sealing (unsealed control run)
	Logger         zerolog.Logger
	CoalesceWindow time.Duration

	Sessions      []*pb.Session
	Chats         []*pb.AgentChatMetadata
	AgentAccounts []*pb.AgentAccount

	ExtraSessions map[string]string
	ExtraChats    map[string]ChatTarget

	OnGetChatTranscript    func(ctx context.Context, sessionID, agentSessionID string, maxMessages int32, withActivity bool) (*pb.GetChatTranscriptResponse, error)
	OnSendChatMessage      func(ctx context.Context, agentSessionID, message string, wakeIfAsleep, submit bool) (*pb.SendChatMessageResponse, error)
	OnDeliverBroadcast     func(ctx context.Context, cmd *pb.BroadcastCommand) error
	OnTriggerCreateSession func(ctx context.Context, req *pb.CreateSessionRequest) (string, error)
}

// Daemon runs bossd's real upstream.StreamClient with real egress redaction,
// content-key sealing, and broadcast publishing.
type Daemon struct {
	daemonID     string
	repoID       string
	client       *upstream.StreamClient
	bus          *upstream.StreamBus
	broadcastPub *upstream.BroadcastEgressPublisher
	targets      *targetStore
	snapshots    *snapshotStore
	viewer       *harnessViewer

	readyCh   chan struct{}
	readyOnce sync.Once

	startOnce sync.Once
	closeOnce sync.Once
	cancel    context.CancelFunc
	doneCh    chan struct{}
}

// NewDaemon constructs a Daemon configured from cfg. Call Start to connect the
// stream and Close to shut it down cleanly.
func NewDaemon(cfg DaemonConfig) (*Daemon, error) {
	if cfg.Client == nil {
		return nil, errors.New("sealtest: orchestrator client is required")
	}
	if cfg.DaemonID == "" {
		return nil, errors.New("sealtest: daemon id is required")
	}
	hostname := cfg.Hostname
	if hostname == "" {
		hostname = cfg.DaemonID + ".test"
	}
	logger := cfg.Logger
	if logger.GetLevel() == zerolog.NoLevel {
		logger = zerolog.Nop()
	}

	targets := newTargetStore(cfg.RepoID, cfg.RepoOriginURL)
	for _, s := range cfg.Sessions {
		targets.registerSession(s.GetId(), s.GetRepoId())
	}
	for sessionID, repoID := range cfg.ExtraSessions {
		targets.registerSession(sessionID, repoID)
	}
	for _, c := range cfg.Chats {
		targets.registerChat(c.GetAgentSessionId(), c.GetId(), c.GetSessionId(), "")
	}
	for chatID, ct := range cfg.ExtraChats {
		targets.registerChat(chatID, "", ct.SessionID, ct.RepoID)
	}

	snapshots := newSnapshotStore(cfg.RepoID, cfg.RepoOriginURL, cfg.Sessions, cfg.Chats, cfg.AgentAccounts)
	viewer, err := newHarnessViewer()
	if err != nil {
		return nil, err
	}
	bus := upstream.NewStreamBus(logger)

	d := &Daemon{
		daemonID:     cfg.DaemonID,
		repoID:       cfg.RepoID,
		bus:          bus,
		broadcastPub: upstream.NewBroadcastEgressPublisher(bus),
		targets:      targets,
		snapshots:    snapshots,
		viewer:       viewer,
		readyCh:      make(chan struct{}),
		doneCh:       make(chan struct{}),
	}

	var keys upstream.SessionContentKeys
	if cfg.KeyManager != nil {
		keys = cfg.KeyManager.manager
	}

	coalesceWindow := cfg.CoalesceWindow
	if coalesceWindow == 0 {
		coalesceWindow = 10 * time.Millisecond
	}

	events := &readyEventSource{
		bus: bus,
		onSubscribe: func() {
			d.readyOnce.Do(func() { close(d.readyCh) })
		},
	}

	streamCfg := upstream.StreamClientConfig{
		Client:         cfg.Client,
		AuthToken:      cfg.AuthToken,
		SessionToken:   upstream.NewSessionTokenHolder(cfg.SessionToken),
		DaemonID:       cfg.DaemonID,
		Hostname:       hostname,
		TargetObjects:  targets,
		CloudControl:   fullCloudControlPolicy{encryptionRequired: cfg.KeyManager != nil},
		ContentKeys:    keys,
		ViewerCommands: viewer.verifier(cfg.DaemonID),
		DeviceRoster:   viewer,
		Stores:         snapshots.streamStores(),
		Events:         events,
		CommandHandler: &daemonCommandHandler{CommandHandlerAdapter: buildTriggerCommandAdapter(cfg, logger), cfg: cfg},
		Logger:         logger,
		CoalesceWindow: coalesceWindow,
	}
	d.client = upstream.NewStreamClient(streamCfg)
	return d, nil
}

// Start launches StreamClient.Run in a background goroutine. Safe to call once.
func (d *Daemon) Start(ctx context.Context) {
	d.startOnce.Do(func() {
		runCtx, cancel := context.WithCancel(ctx)
		d.cancel = cancel
		go func() {
			defer close(d.doneCh)
			d.client.Run(runCtx)
		}()
	})
}

// WaitReady blocks until the initial snapshot has been sent and delta
// forwarding is subscribed on the stream bus, or until ctx ends.
func (d *Daemon) WaitReady(ctx context.Context) error {
	select {
	case <-d.readyCh:
		return nil
	case <-d.doneCh:
		return errors.New("sealtest: daemon stream exited before becoming ready")
	case <-ctx.Done():
		return ctx.Err()
	}
}

// Close stops the stream client, closes the internal bus, and waits for the
// run goroutine to exit so no goroutines leak.
func (d *Daemon) Close() {
	d.closeOnce.Do(func() {
		if d.cancel != nil {
			d.cancel()
		}
		d.bus.Close()
		if d.cancel != nil {
			<-d.doneCh
		}
	})
}

// RegisterSession adds a session target so command authorization and scope
// resolution find it even before a session delta is published.
func (d *Daemon) RegisterSession(sessionID, repoID string) {
	d.targets.registerSession(sessionID, repoID)
}

// RegisterChat adds a chat target so command authorization and broadcast scope
// resolution find it.
func (d *Daemon) RegisterChat(chatID, sessionID, repoID string) {
	d.targets.registerChat(chatID, "", sessionID, repoID)
}

func (d *Daemon) PublishSession(s *pb.Session) {
	if s == nil {
		return
	}
	d.targets.registerSession(s.GetId(), s.GetRepoId())
	d.bus.Publish(upstream.StreamEvent{
		Session: &upstream.SessionEvent{
			Kind:    pb.SessionDelta_KIND_UPDATED,
			Session: proto.CloneOf(s),
		},
	})
}

func (d *Daemon) PublishChat(c *pb.AgentChatMetadata) {
	if c == nil {
		return
	}
	d.targets.registerChat(c.GetAgentSessionId(), c.GetId(), c.GetSessionId(), "")
	d.bus.Publish(upstream.StreamEvent{
		Chat: &upstream.ChatEvent{
			Kind: pb.ChatDelta_KIND_UPDATED,
			Chat: proto.CloneOf(c),
		},
	})
}

func (d *Daemon) PublishChatStatus(s *pb.ChatStatusDelta) {
	if s == nil {
		return
	}
	d.bus.Publish(upstream.StreamEvent{
		Status: &upstream.StatusEvent{
			Status: proto.CloneOf(s),
		},
	})
}

func (d *Daemon) PublishBroadcast(b *pb.BroadcastEgress) error {
	if b == nil {
		return errors.New("sealtest: broadcast egress is nil")
	}
	originDaemonID := b.GetOriginDaemonId()
	if originDaemonID == "" {
		originDaemonID = d.daemonID
	}
	expiresAt := time.Now().Add(5 * time.Minute)
	if b.GetExpiresAt() != nil {
		expiresAt = b.GetExpiresAt().AsTime()
	}
	return d.broadcastPub.PublishBroadcastEgress(context.Background(), bcastsvc.EgressEvent{
		BroadcastID:    b.GetBroadcastId(),
		Selector:       bcast.SelectorFromProto(b.GetSelector()),
		OriginDaemonID: originDaemonID,
		OriginChatID:   b.GetOriginChatId(),
		Message:        b.GetMessage(),
		ExpiresAt:      expiresAt,
	})
}

// PublishAgentAccounts replaces the daemon's agent-account snapshot set and
// publishes an inventory invalidation onto the real StreamBus.
func (d *Daemon) PublishAgentAccounts(accounts []*pb.AgentAccount) {
	d.snapshots.setAgentAccounts(accounts)
	d.bus.Publish(upstream.StreamEvent{
		AgentAccounts: &upstream.AgentAccountsEvent{},
	})
}

func (d *Daemon) PublishAgentAccountUsage(report *pb.AgentAccountUsageReport) {
	if report == nil {
		return
	}
	d.bus.Publish(upstream.StreamEvent{
		AgentAccountUsageReport: proto.CloneOf(report),
	})
}

// HasSessionWebhookFullOrganization reports whether the daemon has applied a
// SyncSessionWebhookFullOrgsCommand that includes organizationID.
func (d *Daemon) HasSessionWebhookFullOrganization(organizationID string) bool {
	return d.client.HasSessionWebhookFullOrganization(organizationID)
}

type readyEventSource struct {
	bus         *upstream.StreamBus
	onSubscribe func()
}

func (e *readyEventSource) Subscribe(ctx context.Context) <-chan upstream.StreamEvent {
	ch := e.bus.Subscribe(ctx)
	if e.onSubscribe != nil {
		e.onSubscribe()
	}
	return ch
}

type fullCloudControlPolicy struct {
	encryptionRequired bool
}

func (fullCloudControlPolicy) Mode() config.CloudControlMode {
	return config.CloudControlFull
}

func (fullCloudControlPolicy) RepoMode(_ context.Context, _ string) (config.CloudControlMode, config.CloudControlSource) {
	return config.CloudControlFull, config.CloudControlSourceGrant
}

func (p fullCloudControlPolicy) TerminalPolicy(_ context.Context, _ string) (config.CloudControlMode, bool) {
	return config.CloudControlFull, p.encryptionRequired
}

func (fullCloudControlPolicy) UnscopedMode() config.CloudControlMode {
	return config.CloudControlFull
}

func (p fullCloudControlPolicy) EncryptionRequired() bool {
	return p.encryptionRequired
}

type targetKey struct {
	kind string
	id   string
}

type targetStore struct {
	mu          sync.RWMutex
	defaultRepo string
	repos       []upstream.CommandTargetObject
	objects     map[targetKey]upstream.CommandTargetObject
}

func newTargetStore(repoID, originURL string) *targetStore {
	s := &targetStore{
		defaultRepo: repoID,
		objects:     make(map[targetKey]upstream.CommandTargetObject),
	}
	if repoID != "" {
		repoObj := upstream.CommandTargetObject{
			RepoID:    repoID,
			OriginURL: originURL,
			Name:      repoID,
		}
		s.repos = append(s.repos, repoObj)
		s.objects[targetKey{"repo", repoID}] = repoObj
		if originURL != "" {
			s.objects[targetKey{"origin", originURL}] = repoObj
			s.objects[targetKey{"trigger", originURL}] = repoObj
			if canon := vcs.CanonicalRepoURL(originURL); canon != "" {
				s.objects[targetKey{"origin", canon}] = repoObj
				s.objects[targetKey{"trigger", canon}] = repoObj
			}
		}
	}
	return s
}

func (s *targetStore) registerSession(sessionID, repoID string) {
	if sessionID == "" {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if repoID == "" {
		repoID = s.defaultRepo
	}
	s.objects[targetKey{"session", sessionID}] = upstream.CommandTargetObject{
		RepoID:    repoID,
		SessionID: sessionID,
	}
}

func (s *targetStore) registerChat(agentSessionID, chatID, sessionID, repoID string) {
	if agentSessionID == "" && chatID == "" {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if repoID == "" && sessionID != "" {
		if sess, ok := s.objects[targetKey{"session", sessionID}]; ok {
			repoID = sess.RepoID
		}
	}
	if repoID == "" {
		repoID = s.defaultRepo
	}
	obj := upstream.CommandTargetObject{
		RepoID:    repoID,
		SessionID: sessionID,
		ChatID:    agentSessionID,
	}
	if agentSessionID != "" {
		s.objects[targetKey{"chat", agentSessionID}] = obj
	}
	if chatID != "" && chatID != agentSessionID {
		s.objects[targetKey{"chat", chatID}] = obj
	}
}

func (s *targetStore) GetTarget(_ context.Context, kind, id string) (upstream.CommandTargetObject, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	obj, ok := s.objects[targetKey{kind, id}]
	if !ok && (kind == "origin" || kind == "trigger") {
		if canon := vcs.CanonicalRepoURL(id); canon != "" {
			obj, ok = s.objects[targetKey{kind, canon}]
		}
	}
	if !ok {
		return upstream.CommandTargetObject{}, errors.New("target not found")
	}
	return obj, nil
}

func (s *targetStore) ListTargetRepos(_ context.Context) ([]upstream.CommandTargetObject, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]upstream.CommandTargetObject, len(s.repos))
	copy(out, s.repos)
	return out, nil
}

type snapshotStore struct {
	mu            sync.RWMutex
	repoIDs       []string
	sessions      []*pb.Session
	chats         []*pb.AgentChatMetadata
	agentAccounts []*pb.AgentAccount
}

func newSnapshotStore(repoID, originURL string, sessions []*pb.Session, chats []*pb.AgentChatMetadata, accounts []*pb.AgentAccount) *snapshotStore {
	var repoIDs []string
	if originURL != "" {
		repoIDs = []string{originURL}
	} else if repoID != "" {
		repoIDs = []string{repoID}
	}
	s := &snapshotStore{repoIDs: repoIDs}
	s.sessions = cloneSessions(sessions)
	s.chats = cloneChats(chats)
	s.agentAccounts = cloneAccounts(accounts)
	return s
}

func (s *snapshotStore) streamStores() upstream.StreamStores {
	return upstream.StreamStores{
		Repos:         s,
		Sessions:      s,
		Chats:         s,
		AgentAccounts: s,
	}
}

func (s *snapshotStore) SnapshotRepoIDs(_ context.Context) ([]string, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]string, len(s.repoIDs))
	copy(out, s.repoIDs)
	return out, nil
}

func (s *snapshotStore) SnapshotSessions(_ context.Context) ([]*pb.Session, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return cloneSessions(s.sessions), nil
}

func (s *snapshotStore) SnapshotChats(_ context.Context) ([]*pb.AgentChatMetadata, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return cloneChats(s.chats), nil
}

func (s *snapshotStore) SnapshotAgentAccounts(_ context.Context) ([]*pb.AgentAccount, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return cloneAccounts(s.agentAccounts), nil
}

func (s *snapshotStore) setAgentAccounts(accounts []*pb.AgentAccount) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.agentAccounts = cloneAccounts(accounts)
}

func cloneSessions(in []*pb.Session) []*pb.Session {
	out := make([]*pb.Session, len(in))
	for i, s := range in {
		out[i] = proto.CloneOf(s)
	}
	return out
}

func cloneChats(in []*pb.AgentChatMetadata) []*pb.AgentChatMetadata {
	out := make([]*pb.AgentChatMetadata, len(in))
	for i, c := range in {
		out[i] = proto.CloneOf(c)
	}
	return out
}

func cloneAccounts(in []*pb.AgentAccount) []*pb.AgentAccount {
	out := make([]*pb.AgentAccount, len(in))
	for i, a := range in {
		out[i] = proto.CloneOf(a)
	}
	return out
}

type daemonCommandHandler struct {
	*upstream.CommandHandlerAdapter
	cfg DaemonConfig
}

func (h *daemonCommandHandler) GetChatTranscript(ctx context.Context, sessionID, agentSessionID string, maxMessages int32, withActivity bool) (*pb.GetChatTranscriptResponse, error) {
	if h.cfg.OnGetChatTranscript != nil {
		return h.cfg.OnGetChatTranscript(ctx, sessionID, agentSessionID, maxMessages, withActivity)
	}
	return h.CommandHandlerAdapter.GetChatTranscript(ctx, sessionID, agentSessionID, maxMessages, withActivity)
}

func (h *daemonCommandHandler) SendChatMessage(ctx context.Context, agentSessionID, message string, wakeIfAsleep, submit bool, attachments upstream.ChatAttachmentRef) (*pb.SendChatMessageResponse, error) {
	if h.cfg.OnSendChatMessage != nil {
		return h.cfg.OnSendChatMessage(ctx, agentSessionID, message, wakeIfAsleep, submit)
	}
	return h.CommandHandlerAdapter.SendChatMessage(ctx, agentSessionID, message, wakeIfAsleep, submit, attachments)
}

func (h *daemonCommandHandler) DeliverBroadcast(ctx context.Context, cmd *pb.BroadcastCommand) error {
	if h.cfg.OnDeliverBroadcast != nil {
		return h.cfg.OnDeliverBroadcast(ctx, cmd)
	}
	return h.CommandHandlerAdapter.DeliverBroadcast(ctx, cmd)
}
