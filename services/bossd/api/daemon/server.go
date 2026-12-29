package server

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"time"

	"connectrpc.com/connect"
	"github.com/recurser/bossalib/contract/cloud/contentkey"
	"github.com/recurser/bossalib/contract/daemon/socketauth"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/gen/bossanova/v1/bossanovav1connect"
	"github.com/recurser/bossalib/kit/config"
	"github.com/recurser/bossalib/kit/errortrack"
	libtelemetry "github.com/recurser/bossalib/kit/telemetry"
	"github.com/recurser/bossalib/kit/vcs"
	"github.com/recurser/bossalib/models"
	"github.com/recurser/bossd/internal/account"
	"github.com/recurser/bossd/internal/acpagents"
	"github.com/recurser/bossd/internal/agent"
	"github.com/recurser/bossd/internal/agentsignin"
	bcastsvc "github.com/recurser/bossd/internal/broadcast"
	"github.com/recurser/bossd/internal/credsync"
	"github.com/recurser/bossd/internal/cron"
	"github.com/recurser/bossd/internal/detach"
	"github.com/recurser/bossd/internal/domain"
	"github.com/recurser/bossd/internal/domain/keyedgate"
	"github.com/recurser/bossd/internal/ghusage"
	"github.com/recurser/bossd/internal/plugin"
	"github.com/recurser/bossd/internal/repoidentity"
	"github.com/recurser/bossd/internal/rotation"
	"github.com/recurser/bossd/internal/session"
	"github.com/recurser/bossd/internal/software"
	"github.com/recurser/bossd/internal/status"
	"github.com/recurser/bossd/internal/subsession"
	"github.com/recurser/bossd/internal/verifyjob"
	"github.com/rs/zerolog"
	"golang.org/x/sync/singleflight"
)

const maxSetupOutputLineBytes = 256 * 1024

// DefaultSocketPath returns the default Unix socket path for the daemon.
// On macOS: ~/Library/Application Support/bossanova/bossd.sock
// On Linux: ~/.config/bossanova/bossd.sock
func DefaultSocketPath() (string, error) {
	dir, err := config.DefaultAppDataDir()
	if err != nil {
		return "", fmt.Errorf("resolve app data dir: %w", err)
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", fmt.Errorf("create socket dir: %w", err)
	}
	return filepath.Join(dir, "bossd.sock"), nil
}

// DefaultSocketPathForSettings returns the daemon socket path for loaded
// settings. socket_path wins over app_data_dir. When both are unset, existing
// platform defaults are preserved.
func DefaultSocketPathForSettings(settings config.Settings) (string, error) {
	if p, ok, err := config.ConfiguredSocketPath(settings); err != nil {
		return "", err
	} else if ok {
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			return "", fmt.Errorf("create socket dir: %w", err)
		}
		return p, nil
	}
	return DefaultSocketPath()
}

// Server wraps the ConnectRPC DaemonService handler and a Unix socket listener.
type Server struct {
	cloudRequestSigner         *CloudRequestSigner
	freshChatPanes             freshChatPanes
	viewerApprovals            *ViewerApprovals
	rosterDevices              RosterDevices
	rosterSigner               RosterSigner
	organizationRosterTrust    OrganizationRosterTrust
	sealedBodyKeys             SealedBodyKeys
	rosterViewerRevoker        RosterViewerRevoker
	encryptionStatus           EncryptionStatusSources
	credentialDevices          *CredentialDeviceService
	trackerIssueLeases         trackerIssueLeases
	providerSessionIDDiscovery providerSessionIDDiscoveryJoin
	// providerSessionReadBinds holds, per chat, when a transcript read last
	// asked the chat's live pane for its provider session (time.Time values).
	providerSessionReadBinds sync.Map

	evidenceBucketOpener evidenceBucketOpener
	// sealHostedProof seals hosted proof pages under a per-page key.
	sealHostedProof           bool
	proofCheckRuns            ProofCheckRuns
	hostedProofViews          HostedProofViews
	proofPageLinks            ProofPageLinks
	proofCheckRunSessionToken func() string
	validateBranchName        func(context.Context, string) error
	remoteBranchExists        func(context.Context, string, string) (bool, error)
	validateRepoScript        func(string) error
	detectSetupScript         func(context.Context, string) (SetupScriptDetection, error)
	repos                     repoStore
	sessions                  sessionStore
	agentChats                agentChatStore
	chatTrash                 chatTrashStore
	taskMappings              taskMappingFailureReader
	cronJobs                  cronJobStore
	factoryRepoChecker        *verifyjob.Checker
	factoryHealthVersions     func(context.Context, string) (string, string, bool, error)
	factorySkills             factorySkillsInstaller
	stageCronHost             stageCronHost
	trackerLabels             trackerLabelSeeder
	repoTracker               repoTrackerDetector
	repoSetup                 RepoSetupResolver
	setupPR                   SetupPR
	setupPRHost               SetupPRHost
	resumeAttempts            resumeAttemptReader
	// pendingTrackerMerges queues post-merge tracker writes for the worker;
	// trackerMerges is what an operator merge leaves it besides the entry.
	pendingTrackerMerges pendingTrackerMergeStore
	trackerMerges        trackerMergeOwing
	attentionCache       attentionCache
	githubCallbacks      githubCallbackStore
	telemetry            libtelemetry.Client
	// broadcasts persists broadcasts and their per-target deliveries (BOS-556);
	// broadcastResolver turns a validated selector into the frozen audience.
	// Both are optional (nil in tests/wiring that does not exercise the
	// broadcast surface), and the handlers fail with CodeUnavailable rather
	// than panicking when they are absent.
	broadcasts        broadcastStore
	broadcastResolver *bcastsvc.Resolver
	broadcastWake     *domain.Waker
	// broadcastEgress publishes a broadcast whose audience reaches beyond this
	// daemon up the reverse stream for bosso to route (BOS-558); daemonID is
	// this daemon's PERSISTED id, stamped on those events as the origin. Both
	// are optional: an unset publisher means "no upstream wiring", and the send
	// path then stays purely local rather than failing.
	broadcastEgress bcastsvc.EgressPublisher
	daemonID        string
	// notes persists free-text notes recorded against a repo (BOS-550).
	// Optional (nil where the note surface is not exercised); the handlers
	// report CodeUnavailable rather than panicking when it is absent.
	notes         noteStore
	sessionLabels domain.SessionLabelStore
	// humanTasks is what agent chats asked a person for; nil when not wired.
	humanTasks humanTaskStore
	// teams looks up who a task may be handed to; nil without a cloud account.
	teams TeamDirectory
	// noteSyncStates and noteSyncWorker back the note cloud sync (BOS-1435):
	// the outbox the SyncNotesNow counts come from, and the worker every
	// successful note write nudges. Both optional; the worker is nil on a
	// daemon with no upstream.
	noteSyncStates NoteSyncCounter
	noteSyncWorker NoteSyncNudger
	// broadcastSubscriptions persists standing subscriptions (BOS-557): the
	// rule that fires a broadcast when its owning session settles. Optional in
	// the same way as broadcasts; the handlers report CodeUnavailable when it
	// is absent. Firing is the evaluator's job, not this surface's — the
	// handlers narrow it to create/read/cancel.
	broadcastSubscriptions broadcastSubscriptionStore
	accounts               agentAccountStore
	rotationEngine         *rotation.Engine
	resolver               *account.Resolver
	accountCreds           AgentAccountCredentialStore
	claudeOrganizations    account.ClaudeOrganizationResolver
	agentAccountsChanged   func()
	credentialPublisher    func(context.Context, string, string) error
	profileHolds           *credsync.ProfileHolds
	addAccountMu           sync.Mutex
	accountSmoke           AgentAccountSmokeRunner
	usageProbe             UsageProbeRecorder
	// usageProbeSlots bounds all concurrent live usage probes on this daemon,
	// including probes started by independent ListAgentAccounts RPCs.
	usageProbeSlots     chan struct{}
	usageProbeSlotsOnce sync.Once
	// accountMaterializations and syncedAccountRemover are optional; see account_ports.go.
	accountMaterializations AgentAccountMaterializations
	syncedAccountRemover    SyncedAgentAccountRemover
	checkSnapshots          checkSnapshotReader
	agentRuns               agentRunStore
	gitHubUsage             GitHubUsageReader
	gitHubUsageShim         *ghusage.Shim
	prState                 PRStateReader
	prWaits                 PRWaiter
	rotationEvents          rotationEventReader
	evidence                EvidenceSource
	stackState
	cronScheduler *cron.Scheduler
	// cronActivity is the agent-liveness seam used to derive cron STATUS
	// (RUNNING only when the last-run agent is actively working). Shares the
	// same instance as the scheduler's overlap check (cmd/main.go). Optional,
	// may be nil — cronJobStatus then falls back to session-state heuristics.
	cronActivity     cron.ActivityChecker
	chatStatus       *status.Tracker
	statusRecomputer status.Recomputer
	displayTracker   *status.DisplayTracker
	// archiveDeferrer holds archives deferred until every chat is idle.
	// Both deferrers are wired by New before the server handles requests.
	archiveDeferrer *archiveDeferrer
	// finishDeferrer defers explicit unattended-run finishes until the session settles.
	finishDeferrer *archiveDeferrer
	// prRefresher re-polls a single PR's display status on demand. MergeSession
	// uses it to repopulate the display tracker after every merge attempt (see
	// the HoldMerging block there). Optional, may be nil in tests / older wiring.
	prRefresher          PRRefresher
	repairLease          *status.RepairLeaseManager
	repairWorkflowLoaded func() bool
	// transcriptTally reads a chat transcript's telemetry for the
	// restart-proof agent activity (wedgeActivity); nil means
	// tallyInteractiveAgentRunForServer (tests substitute it).
	transcriptTally TranscriptTallier
	// wedgeCache memoises the restart-proof agent activity, shared with the
	// reverse-stream hydrator (Config.WedgeActivityCache).
	wedgeCache *WedgeActivityCache
	tmuxPoller *status.TmuxStatusPoller
	lifecycle  *session.Lifecycle
	// promptReceipts confirms a Claude send by its UserPromptSubmit receipt
	// (BOS-1506). New derives it from Lifecycle; nil disables the receipt, which
	// leaves the pane verifier as the only signal.
	promptReceipts promptReceiptBook
	// chatAttachments resolves a send's upload ids; nil without an upload directory.
	chatAttachments ChatAttachmentResolver
	heldReplies     heldReplyDesk
	transcripts     transcriptChanges
	chatFiles       chatFiles
	// bootstrapRunner owns session bootstraps: it runs them on the daemon's
	// context rather than the RPC's, so a client disconnect cannot abort one.
	bootstrapRunner *session.BootstrapRunner
	// switchAccountFn is the account-switch seam shared by the SwitchSessionAgentAccount
	// RPC and the SendChatMessage "/boss switch" interception. It defaults to
	// lifecycle.SwitchAgentAccount (see executeAccountSwitch); tests inject a spy so the
	// interception can be exercised without a real Lifecycle.
	switchAccountFn func(context.Context, session.SwitchAgentAccountParams) (session.SwitchAgentAccountResult, error)
	// switchFlightAttached is test-only: nil in production, where
	// executeAccountSwitch passes detach.Flight no option at all. When set it
	// fires once per caller that ATTACHES to the chat's switch flight.
	//
	// The attach moment is not here. detach.Flight owns the DoChan call, and attachment is
	// complete only once DoChan has returned, so the hook is installed through
	// detach.WithAttachHook and fires inside Flight; this field is the test's channel seam.
	//
	// A field rather than a package-level var because three of those tests call
	// t.Parallel() under -race, where a shared global would be a data race and
	// would force t.Parallel() off all three. It mirrors switchAccountFn, the
	// seam the same file already uses.
	switchFlightAttached func(agentSessionID string)
	// switchRespawnBudgetOverride is test-only. Production leaves it zero and
	// resolves the budget from the tmux readiness setting below.
	switchRespawnBudgetOverride time.Duration
	agent                       agent.Runner
	agentClients                *agent.Clients
	addedAgents                 *acpagents.Manager
	software                    *software.Manager
	signIns                     *agentsignin.Manager
	modelUsage                  ModelUsageReader
	effortLists                 agentEffortCache
	worktrees                   worktreeManager
	provider                    vcs.Provider
	repoIdentity                *repoidentity.Verifier
	prResolver                  PRAssociationResolver
	pluginHost                  *plugin.Host
	chatTmux                    ChatTmuxSpawner
	tmux                        sessionStartReadiness
	chatWakeGroup               singleflight.Group // per-chat idempotency for WakeChat
	// chatSwitchGroup serializes account switches per chat, and it is the
	// mechanism BOS-897's teardown fix actually rests on — not the budget
	// beside it. A relay-bounded switch that outlives its caller leaves a user
	// pressing the button again; a resumable switch reuses the same
	// agentSessionID, and tmux.ChatSessionName is pure over repoID plus that
	// id, so both attempts compute the same tmux name. With nothing
	// serializing them the first attempt's failStartBestEffort kills the pane
	// the SECOND one established and stamps the chat start-failed. Admitting
	// one flight per chat removes the loser entirely: only the leader ever
	// calls SwitchAgentAccount, so no attempt is left to tear down a pane it does
	// not own. This holds on every route regardless of deadline arithmetic.
	//
	// A detach.Group rather than a bare singleflight.Group: the flight is
	// joined with DoChan and a caller-owned select, never Do (Do ignores a
	// joiner's context and would pin a 30s-relay joiner behind a 90s leader,
	// re-creating on the joiner the very "outlives its caller" defect this
	// removes — see upstream/terminal_stream.go's warning, BOS-885), and
	// DoChan's flight body MUST recover its own panic or the daemon dies. That
	// obligation is no longer prose: detach.Group exposes neither Do nor
	// DoChan, so detach.Flight — which always recovers — is the only way in.
	chatSwitchGroup detach.Group
	// mergeMu guards repoMergeGates. repoMergeGates serializes user-initiated
	// merges per repo (BOS-439): concurrent MergeSession calls for the same repo
	// share one local clone (.git/index.lock, refs/heads/<base>), so they must
	// not run at once. Mirrors the ref-counted-map lifecycle of the session
	// package's start/target gates, but acquisition is context-aware (see
	// acquireRepoMerge) so a queued merge whose caller cancels can bail without
	// merging.
	mergeMu               sync.Mutex
	repoMergeGates        map[string]*repoMergeGate
	wakeHook              wakeHook             // test-only: zero in production; see wake_chat.go
	mcpSurfaceHook        mcpSurfaceProber     // test-only: nil in production; see describe_chat_mcp.go
	keepCurrentSweepHook  keepCurrentSweepHook // test-only: zero in production; see keep_current.go
	trackerLabelSeedHook  trackerLabelSeedHook
	completionNotifier    session.CompletionNotifier
	authNotifier          AuthNotifier
	authStateReporter     AuthStateReporter
	githubCredentials     GitHubCredentialReporter
	gitHubReadCredentials GitHubReadCredentials
	onSessionDeleted      func(context.Context, string)
	onSessionUpdated      func(context.Context, *pb.Session)
	onHumanTaskAsked      func(context.Context, *pb.Session, *pb.HumanTaskNotice)
	autoArchiveRecords    autoArchiveRecordStore
	findUnsavedWork       UnsavedWorkFinder
	publishedHeadReads    sync.Map // sessionID -> publishedHead
	loggedHolds           sync.Map // sessionID -> automatic archive hold and detail last logged
	logger                zerolog.Logger
	fileLimitSoft         uint64
	sessionServeRunner    SessionServeRunner
	sessionWatch          sessionWatch
	// endpointReader and endpointNamespaceGate back the BOS-473 opt-in local
	// endpoint hydration. endpointReader is nil-safe (no hydration when unset);
	// endpointNamespaceGate is always non-nil after New (platform default).
	serveTmuxName         func(string) string
	endpointReader        SessionEndpointReader
	endpointNamespaceGate func(clientNS string) bool
	passthroughStats      passthroughStatsProvider // nil until SetPassthroughStatsProvider; BOS-483
	requiredChecks        requiredChecksSource     // nil until SetRequiredChecks; requires no named checks
	fixedPortStatus       fixedPortStatusProvider  // nil until SetFixedPortStatusProvider; BOS-1632
	webhookEvidence       WebhookEvidence
	listener              net.Listener
	srv                   *http.Server
	callers               CallerAuthority
	agentLogsDir          string
	// protectedRoots is the symlink-resolved protected-root list the startup
	// diagnostic derived (BOS-725). The doctor check unions it with its own
	// lexical derivation so the two surfaces cannot disagree — see
	// protectedRootsReadableCheck. Nil unless the macOS startup diagnostic ran.
	protectedRoots []string

	// trackerResolver confirms tracker ids for SetSessionTracker. New builds
	// it over pluginHost; tests substitute a fake.
	trackerResolver session.TrackerIssueResolver
	// nesting places sessions under their parents; parents and ticketParents
	// record a ticket's parent. nestingPokes wakes RunNesting.
	nestingPokes  chan struct{}
	nesting       *subsession.Resolver
	parents       SessionParentStore
	ticketParents TicketParentReader

	// newVerifyVerbs builds the boss-verify toolbox runner ApproveSessionPR and
	// OperatorMergeSession tests use; production uses the constructor-injected factory.
	newVerifyVerbs      func(env []string) verifyVerbs
	verifyVerbsFactory  func([]string) VerifyVerbs
	environmentOverlay  func(map[string]string, string, *domain.Repo) map[string]string
	verifyProofKeys     []string
	protectedRootsProbe domain.TCCProbe

	// operatorMergeBudget bounds OperatorMergeSession; the zero value means
	// defaultOperatorMergeBudget. Tests shrink it.
	operatorMergeBudget operatorMergeBudget
	setupProbes         SetupProbes
	setupDecisionMu     sync.Mutex
	setupApplyGates     keyedgate.Registry

	bossanovav1connect.UnimplementedDaemonServiceHandler
}

// repoMergeGate is a per-repo, capacity-1 serialization gate for user-initiated
// merges (BOS-439). sem is a buffered channel of capacity 1 used as a
// context-aware mutex; refs counts live acquirers so the map entry can be reaped
// when the last releases (the same lifecycle bossalib/keyedgate implements for
// the session start/target locks and the per-clone git gate).
type repoMergeGate struct {
	sem  chan struct{}
	refs int
}

type listSessionsPRAssociationResult struct {
	updated int64
	err     error
}

var (
	providerSessionIDBackgroundDiscoveryTimeout      = time.Minute
	providerSessionIDBackgroundDiscoveryPollInterval = time.Second
	// providerSessionIDLegacyBackfillTimeout bounds the legacy backfill on both
	// attach paths — ensureChatTmuxSession (record) and WakeChatInternal (wake).
	// That resolution allows the legacy time-window scan as its fallback, and a
	// codex rollout scan's cost scales with the corpus, so the 2s the fd path
	// gets in spawn_chat_tmux.go is the wrong size for it. (Since BOS-1298 the
	// call also carries the chat's live pane pid where one exists, so the fast
	// fd path can answer first — but the budget must still cover the scan that
	// runs when it cannot.) It is also not the minute above: that budget bounds a
	// genuinely background poll loop, whereas this one has a caller waiting on
	// chat creation.
	//
	// It must stay strictly BELOW the daemon→plugin unary RPC ceiling
	// (plugin.defaultPluginRPCTimeout, 30s), which bounds the same call one layer
	// down. At equal values the two deadlines race, and which one fires first
	// decides the error text an operator has to diagnose from. Keeping ours
	// smaller makes this budget the authoritative one. 20s still clears a
	// cold-cache scan of the shard window the prefilters leave (see
	// shardDirStartsAfter in the codex plugin, which bounds that window by the
	// legacy notAfter rather than by the chat's age) while staying visibly
	// foreground. Package-level var (not const) so tests can shrink it to
	// milliseconds.
	providerSessionIDLegacyBackfillTimeout = 20 * time.Second
	// providerSessionIDBackfillPersistTimeout bounds the write that records a
	// backfilled id. Like plugin.providerSessionIDForAgentSession it is NOT the
	// scan's context: a late id would get an all-but-spent deadline, be lost
	// silently, and every later attach would repeat the whole scan.
	providerSessionIDBackfillPersistTimeout = 5 * time.Second
	listSessionsPRAssociationTimeout        = 10 * time.Second
	interactiveAgentRunRecordTimeout        = 10 * time.Second
)

// Config holds all dependencies for creating a new Server.
type Config struct {
	CloudRequestSigner *CloudRequestSigner
	Callers            CallerAuthority

	ViewerApprovals         *ViewerApprovals
	RosterDevices           RosterDevices
	RosterSigner            RosterSigner
	OrganizationRosterTrust OrganizationRosterTrust
	SealedBodyKeys          SealedBodyKeys
	RosterViewerRevoker     RosterViewerRevoker
	CredentialDevices       *CredentialDeviceService
	EncryptionStatus        EncryptionStatusSources
	// TrackerIssueLeaseUpstream and its rotating daemon token are nil in local-only mode.
	TrackerIssueLeaseUpstream     TrackerIssueLeaseUpstream
	TrackerIssueLeaseSessionToken func() string
	TrackerIssueLeaseKeys         TrackerIssueLeaseKeys
	TrackerIssueLeaseKeyScope     func(context.Context, string) (contentkey.KeyRef, error)
	// TrackerIssueLeaseNow defaults to time.Now.
	TrackerIssueLeaseNow func() time.Time

	EvidenceBucketOpener      evidenceBucketOpener
	ProofCheckRuns            ProofCheckRuns
	HostedProofViews          HostedProofViews
	ProofPageLinks            ProofPageLinks
	ProofCheckRunSessionToken func() string
	ChatTmux                  ChatTmuxSpawner
	ProtectedRootsProbe       domain.TCCProbe
	NewVerifyVerbs            func([]string) VerifyVerbs
	EnvironmentOverlay        func(map[string]string, string, *domain.Repo) map[string]string
	VerifyProofKeys           []string
	// ValidateBranchName checks git branch syntax before session creation.
	// Required for session creation; the composition root supplies the git adapter.
	ValidateBranchName func(context.Context, string) error

	// RemoteBranchExists distinguishes a missing origin branch from a failed probe.
	RemoteBranchExists func(context.Context, string, string) (bool, error)
	// ValidateRepoScript validates the stored structured command format.
	ValidateRepoScript func(string) error
	// DetectSetupScript detects a repository's worktree setup command.
	DetectSetupScript func(context.Context, string) (SetupScriptDetection, error)

	// AgentLogsDir is the daemon-owned directory containing live agent logs.
	AgentLogsDir string
	Repos        repoStore
	Sessions     sessionStore
	AgentChats   agentChatStore
	// ChatTrash moves chats in and out of their session's trash. Nil makes
	// DeleteChat delete permanently and the trash RPCs answer Unimplemented.
	ChatTrash             chatTrashStore
	TaskMappings          taskMappingFailureReader
	CronJobs              cronJobStore
	FactoryRepoChecker    *verifyjob.Checker
	FactoryHealthVersions func(context.Context, string) (string, string, bool, error)
	FactorySkills         factorySkillsInstaller
	// StageCronHost probes bossd's host environment to seed default factory stage crons; pass a nil interface, never a typed nil pointer.
	StageCronHost stageCronHost
	// TrackerLabels seeds missing required GitHub labels after repo registration; pass a nil interface, never a typed nil pointer.
	TrackerLabels  trackerLabelSeeder
	RepoTracker    repoTrackerDetector
	RepoSetup      RepoSetupResolver
	SetupPR        SetupPR
	SetupPRHost    SetupPRHost
	ResumeAttempts resumeAttemptReader
	// PendingTrackerMerges queues post-merge tracker writes to retry. Optional.
	PendingTrackerMerges pendingTrackerMergeStore
	// GithubCallbacks persists one-shot GitHub callback registrations (BOS-467).
	// May be nil in tests/contexts that do not exercise the callback surface.
	GithubCallbacks githubCallbackStore
	// Telemetry records daemon-owned terminal callback outcomes. Optional so
	// tests and minimal server wiring retain their existing behavior.
	Telemetry libtelemetry.Client
	// Broadcasts persists broadcasts and their per-target deliveries (BOS-556).
	// May be nil in tests/contexts that do not exercise the broadcast RPCs; the
	// handlers then report CodeUnavailable.
	Broadcasts broadcastStore
	// BroadcastResolver resolves a validated selector to the audience frozen
	// into a broadcast's delivery rows. Shares the daemon's chat and session
	// stores. May be nil alongside Broadcasts.
	BroadcastResolver *bcastsvc.Resolver
	// BroadcastWake nudges the broadcast delivery worker after a send resolves.
	BroadcastWake *domain.Waker
	// BroadcastEgress publishes a broadcast whose selector reaches beyond this
	// daemon up the reverse stream so bosso can route it (BOS-558). May be nil:
	// the upstream stream is then unwired and a send stays local.
	BroadcastEgress bcastsvc.EgressPublisher
	// DaemonID is this daemon's PERSISTED id (upstream.ResolveDaemonID), never
	// a per-process value. It is stamped on every egress event as the origin,
	// and the receiving side's loop guard drops a command whose origin daemon
	// id equals its own — an id that changed per process would defeat that
	// guard and let a broadcast echo back into a storm. May be empty when no
	// upstream is configured; the egress predicate then infers nothing from a
	// selector (see broadcast.ReachesBeyondDaemon).
	DaemonID string
	// Notes persists free-text notes recorded against a repo (BOS-550). May be
	// nil in tests/contexts that do not exercise the note RPCs; the handlers
	// then report CodeUnavailable.
	Notes         noteStore
	SessionLabels domain.SessionLabelStore
	// NoteSyncStates is the note sync outbox (BOS-1435) that SyncNotesNow
	// counts. May be nil; SyncNotesNow then reports CodeUnavailable.
	NoteSyncStates NoteSyncCounter
	// NoteSyncWorker is nudged after every successful note write and by
	// SyncNotesNow. Nil on a daemon not wired to Bosso, which runs no worker;
	// pass a nil interface, never a typed nil pointer.
	NoteSyncWorker NoteSyncNudger
	// BroadcastSubscriptions persists standing broadcast subscriptions
	// (BOS-557). May be nil in tests/contexts that do not exercise the
	// subscription RPCs; the handlers then report CodeUnavailable.
	BroadcastSubscriptions broadcastSubscriptionStore
	Accounts               agentAccountStore
	// RotationEngine is the account-rotation policy engine, held on the daemon
	// for future auto-rotate consumers (BOS-174/175). Optional, may be nil.
	RotationEngine *rotation.Engine
	// Resolver applies the creation-time default-account policy (which registry
	// account a new session binds to when the client omits account_id).
	// Optional, may be nil (older/test wiring then leaves sessions on account 0).
	Resolver *account.Resolver
	// AccountCredentials is the keyring-backed credential-blob plane for
	// accounts (satisfied by accountcred.Store on the daemon). Metadata lives
	// in Accounts; secrets never touch SQLite. Optional, may be nil (account
	// RPCs then fail closed with a clear error).
	AccountCredentials AgentAccountCredentialStore
	// ClaudeOrganizations resolves a Claude token's Anthropic organization for
	// account identity. Optional, may be nil; Claude identities then stay none.
	ClaudeOrganizations account.ClaudeOrganizationResolver
	// AgentAccountsChanged invalidates the upstream metadata inventory after account changes.
	AgentAccountsChanged func()
	CredentialPublisher  func(context.Context, string, string) error
	// ProfileHolds is the credential-sync engine's record of third-party
	// profiles it kept local. Optional, may be nil; no account then shows a reason.
	ProfileHolds *credsync.ProfileHolds
	// AgentAccountSmokeRunner runs TestAgentAccount provider verification. Optional, may be nil;
	// when nil, TestAgentAccount records live_smoke_ran=false with an unavailable
	// detail.
	AccountSmokeRunner AgentAccountSmokeRunner
	// UsageProbe refreshes cached account usage metadata for list refreshes.
	// Optional, may be nil; refresh then falls back to cached values.
	UsageProbe UsageProbeRecorder
	// AccountMaterializations and SyncedAccountRemover are optional; see account_ports.go.
	AccountMaterializations AgentAccountMaterializations
	SyncedAccountRemover    SyncedAgentAccountRemover
	CheckSnapshots          checkSnapshotReader
	AgentRuns               agentRunStore
	GitHubUsage             GitHubUsageReader // nil: GetGitHubUsage fails FailedPrecondition
	GitHubUsageShim         *ghusage.Shim     // nil: spawned chats' gh calls go unmetered
	// PRState reads PRs through the shared GitHub provider's read cache
	// (*prstate.Reader). nil: GetPRState fails FailedPrecondition.
	PRState PRStateReader
	// PRWaits blocks PR waits until a webhook names the PR (*prstate.WaitHub).
	// nil: WaitPRState fails FailedPrecondition.
	PRWaits PRWaiter
	// RotationEvents is the rotation audit store hydrated onto
	// Session.rotation_events for TUI/web history (BOS-176). Nil-safe.
	RotationEvents rotationEventReader
	// WebhookEvidence flags repos whose GitHub webhooks never reach the daemon
	// (upstream.WebhookHealth), surfaced as Repo.is_missing_webhooks by
	// ListRepos. Nil on a daemon with no upstream; pass a nil interface, never
	// a typed nil pointer.
	WebhookEvidence WebhookEvidence
	// Evidence serves each session's current-head verify evidence summary for
	// GetSessionTimeline (*evidence.Reader). Optional, may be nil; the
	// timeline then omits the evidence step.
	Evidence EvidenceSource
	// PRStacks serves each session's open-PR base branch and stacked-on PRs
	// (*prstack.Detector). Optional; nil serves none.
	PRStacks StackSource
	// SessionParents reads and records what decides a session's nesting.
	// Optional; nil nests nothing.
	SessionParents SessionParentStore
	// WedgeActivityCache memoises the restart-proof agent activity
	// (WedgeActivity). Pass the reverse-stream hydrator's cache so both hand
	// clients the same value. Optional; nil gives the server its own.
	WedgeActivityCache *WedgeActivityCache
	CronScheduler      *cron.Scheduler
	// CronActivity is the agent-liveness checker shared with the cron
	// scheduler's overlap suppression; cronJobStatus uses it so the TUI STATUS
	// column reads RUNNING only for an actively-working last run. Optional, may
	// be nil (STATUS then falls back to session-state heuristics).
	CronActivity cron.ActivityChecker
	ChatStatus   *status.Tracker
	// StatusRecomputer refreshes the display state after a callback changes
	// what an otherwise-idle chat is waiting for. Optional for minimal test
	// wiring; the periodic sweep remains the recovery path when it is absent.
	StatusRecomputer status.Recomputer
	DisplayTracker   *status.DisplayTracker
	// PRRefresher re-polls one PR's display status on demand, repopulating the
	// display tracker. Satisfied by *session.DisplayPoller. Optional, may be
	// nil; MergeSession then simply skips the post-merge re-poll and the next
	// scheduled poll repairs the label instead.
	PRRefresher PRRefresher
	RepairLease *status.RepairLeaseManager
	// RepairWorkflowLoaded reports whether repair was discovered at boot. Nil means loaded.
	RepairWorkflowLoaded func() bool
	TmuxPoller           *status.TmuxStatusPoller
	Lifecycle            *session.Lifecycle
	// BootstrapRunner runs session bootstraps on the daemon's root context.
	// Optional: when nil and Lifecycle is set, New derives one from Lifecycle so
	// existing wiring (and tests) keep working — but real daemon wiring MUST
	// supply one built on the context Shutdown cancels, or bootstraps outlive it.
	BootstrapRunner *session.BootstrapRunner
	Agent           agent.Runner
	AgentClients    *agent.Clients
	AddedAgents     *acpagents.Manager
	Software        *software.Manager
	// LookAgentProgram finds an agent's program. Nil leaves out signing in to agents.
	LookAgentProgram   func(name string) (string, error)
	ModelUsage         ModelUsageReader
	Worktrees          worktreeManager
	Provider           vcs.Provider
	PRResolver         PRAssociationResolver // optional, may be nil
	PluginHost         *plugin.Host
	GitHubIssues       GitHubIssueReader
	Tmux               sessionStartReadiness
	CompletionNotifier session.CompletionNotifier // optional, may be nil
	AuthNotifier       AuthNotifier               // optional, nil in local-only mode
	// AuthStateReporter answers the GetAuthState diagnostic RPC. Optional and
	// nil in local-only mode, where the handler reports
	// upstream_configured=false rather than an error — "this daemon has no
	// upstream" is a real answer, not a failure to produce one.
	AuthStateReporter     AuthStateReporter
	GitHubCredentials     GitHubCredentialReporter // optional; see auth_state.go
	GitHubReadCredentials GitHubReadCredentials    // optional; local-only read tokens
	// OnSessionDeleted, when non-nil, is invoked after a session row is
	// removed from the local DB. cmd/main.go wires this to publish a
	// SessionDelta_KIND_DELETED on the reverse stream so bosso's in-memory
	// Registry stops surfacing the deleted session in the web UI. Without
	// this callback bosso only learns about deletions on daemon reconnect
	// (when it replaces its state with a fresh DaemonSnapshot).
	OnSessionDeleted func(context.Context, string)
	// OnSessionUpdated, when non-nil, is invoked after local session
	// mutations that should replace bosso's in-memory session projection.
	// cmd/main.go wires this to publish SessionDelta_KIND_UPDATED on the
	// reverse stream; archive/resurrect depend on it because they hide/show
	// rows in the default web session list without deleting the DB row.
	OnSessionUpdated func(context.Context, *pb.Session)
	// OnHumanTaskAsked, when non-nil, is invoked instead of OnSessionUpdated
	// when a human task starts waiting for somebody, with its words for the
	// notification that tells them.
	OnHumanTaskAsked func(context.Context, *pb.Session, *pb.HumanTaskNotice)
	// AutoArchiveRecords records what the automatic archive rules read.
	// Optional: without it a skipped archive's reason reaches only the log.
	AutoArchiveRecords autoArchiveRecordStore
	// FindUnsavedWork guards every automatic archive; unset, they all hold.
	FindUnsavedWork UnsavedWorkFinder
	Logger          zerolog.Logger
	// FileLimitSoft is the RLIMIT_NOFILE soft limit the daemon achieved at
	// startup (0 = unknown/non-unix). RepairDoctor surfaces a WARN when it is
	// below the safe floor (BOS-465).
	FileLimitSoft      uint64
	SessionServeRunner SessionServeRunner
	// SessionChanges yields the ID of each changed session until ctx ends. Optional.
	SessionChanges func(context.Context) <-chan string
	// EndpointReader supplies verified machine-local HTTP endpoints for opted-in
	// local session reads (BOS-473), backed by the sessionports tracker in
	// cmd/main.go. Optional/nil-safe: when nil, GetSession/ListSessions never
	// hydrate Session.http_endpoints.
	ServeTmuxName  func(string) string
	EndpointReader SessionEndpointReader
	// EndpointNamespaceGate overrides the platform network-namespace check used
	// to gate endpoint hydration (a test seam). Nil selects the platform default
	// (platformEndpointNamespaceGate): fail-closed exact match on Linux, always
	// satisfied off Linux.
	EndpointNamespaceGate func(clientNS string) bool
	// ProtectedRoots is the symlink-resolved protected-root list the macOS
	// startup diagnostic derived. The doctor check probes these in addition to
	// the roots it derives lexically, so a working path that only reaches a
	// protected root through a symlink is still reported (BOS-725). Nil unless
	// the macOS startup diagnostic ran.
	ProtectedRoots []string
	// ChatAttachments resolves the files a chat reply box uploaded for a
	// send. Nil refuses every send that names an attachment.
	ChatAttachments ChatAttachmentResolver
	// ChatFiles reads back the files sent with messages; nil without an upload
	// directory.
	ChatFiles   ChatFileReader
	SetupProbes SetupProbes
}

// AuthNotifier is the narrow interface the NotifyAuthChange RPC
// delegates to. Under the legacy heartbeat Manager this was the full
// upstream.Manager; under the new StreamClient wiring it's satisfied by
// a small adapter in cmd/main.go that toggles the stream's
// reconnect-with-new-token path. Defined here rather than in the
// upstream package so the server doesn't need to import upstream just
// to depend on this one interface.
type AuthNotifier interface {
	NotifyLogin(ctx context.Context, repoIDs []string) (LoginVerdict, error)
	// NotifyLogout signs out and reports whether the session token it held is
	// still usable because it could not be revoked.
	NotifyLogout(ctx context.Context) (hasUnrevokedSessionToken bool)
}

// PRAssociationResolver refreshes local session-to-PR links.
type PRAssociationResolver interface {
	ReconcileSessions(context.Context, []*models.Session) (int64, error)
}

// New creates a new Server wired to the given stores and lifecycle orchestrator.
func New(cfg Config) *Server {
	identityReader, _ := cfg.Provider.(repoidentity.Reader)
	if cfg.TrackerIssueLeaseNow == nil {
		cfg.TrackerIssueLeaseNow = time.Now
	}
	srv := &Server{
		cloudRequestSigner:    cfg.CloudRequestSigner,
		chatTmux:              cfg.ChatTmux,
		callers:               cfg.Callers,
		protectedRootsProbe:   cfg.ProtectedRootsProbe,
		verifyVerbsFactory:    cfg.NewVerifyVerbs,
		environmentOverlay:    cfg.EnvironmentOverlay,
		verifyProofKeys:       cfg.VerifyProofKeys,
		validateBranchName:    cfg.ValidateBranchName,
		remoteBranchExists:    cfg.RemoteBranchExists,
		validateRepoScript:    cfg.ValidateRepoScript,
		detectSetupScript:     cfg.DetectSetupScript,
		repos:                 cfg.Repos,
		sessions:              cfg.Sessions,
		agentChats:            cfg.AgentChats,
		chatTrash:             cfg.ChatTrash,
		taskMappings:          cfg.TaskMappings,
		cronJobs:              cfg.CronJobs,
		factoryRepoChecker:    cfg.FactoryRepoChecker,
		factoryHealthVersions: cfg.FactoryHealthVersions,
		factorySkills:         cfg.FactorySkills,
		stageCronHost:         cfg.StageCronHost,
		trackerLabels:         cfg.TrackerLabels,
		repoTracker:           cfg.RepoTracker,
		repoSetup:             cfg.RepoSetup,
		setupPR:               cfg.SetupPR,
		setupPRHost:           cfg.SetupPRHost,
		resumeAttempts:        cfg.ResumeAttempts,

		pendingTrackerMerges: cfg.PendingTrackerMerges,
		trackerMerges:        trackerMergeOwing{nudge: make(chan struct{}, 1)},
		githubCallbacks:      cfg.GithubCallbacks,
		telemetry:            cfg.Telemetry,

		broadcasts:                cfg.Broadcasts,
		broadcastResolver:         cfg.BroadcastResolver,
		broadcastWake:             cfg.BroadcastWake,
		broadcastEgress:           cfg.BroadcastEgress,
		daemonID:                  cfg.DaemonID,
		notes:                     cfg.Notes,
		sessionLabels:             cfg.SessionLabels,
		evidenceBucketOpener:      cfg.EvidenceBucketOpener,
		sealHostedProof:           hostedProofSealing,
		proofCheckRuns:            cfg.ProofCheckRuns,
		hostedProofViews:          cfg.HostedProofViews,
		proofPageLinks:            cfg.ProofPageLinks,
		proofCheckRunSessionToken: cfg.ProofCheckRunSessionToken,
		noteSyncStates:            cfg.NoteSyncStates,
		noteSyncWorker:            cfg.NoteSyncWorker,
		broadcastSubscriptions:    cfg.BroadcastSubscriptions,

		accounts:                cfg.Accounts,
		rotationEngine:          cfg.RotationEngine,
		resolver:                cfg.Resolver,
		accountCreds:            cfg.AccountCredentials,
		claudeOrganizations:     cfg.ClaudeOrganizations,
		agentAccountsChanged:    cfg.AgentAccountsChanged,
		credentialPublisher:     cfg.CredentialPublisher,
		profileHolds:            cfg.ProfileHolds,
		credentialDevices:       cfg.CredentialDevices,
		viewerApprovals:         cfg.ViewerApprovals,
		rosterDevices:           cfg.RosterDevices,
		rosterSigner:            cfg.RosterSigner,
		organizationRosterTrust: cfg.OrganizationRosterTrust,
		sealedBodyKeys:          cfg.SealedBodyKeys,
		rosterViewerRevoker:     cfg.RosterViewerRevoker,
		encryptionStatus:        cfg.EncryptionStatus,
		trackerIssueLeases:      trackerIssueLeases{entries: make(map[trackerIssueLeaseKey]trackerIssueLeaseEntry), now: cfg.TrackerIssueLeaseNow, upstream: cfg.TrackerIssueLeaseUpstream, sessionToken: cfg.TrackerIssueLeaseSessionToken, keys: cfg.TrackerIssueLeaseKeys, keyScope: cfg.TrackerIssueLeaseKeyScope},
		accountSmoke:            cfg.AccountSmokeRunner,
		usageProbe:              cfg.UsageProbe,
		accountMaterializations: cfg.AccountMaterializations,
		syncedAccountRemover:    cfg.SyncedAccountRemover,

		checkSnapshots:       cfg.CheckSnapshots,
		agentRuns:            cfg.AgentRuns,
		gitHubUsage:          cfg.GitHubUsage,
		gitHubUsageShim:      cfg.GitHubUsageShim,
		prState:              cfg.PRState,
		prWaits:              cfg.PRWaits,
		rotationEvents:       cfg.RotationEvents,
		evidence:             cfg.Evidence,
		stackState:           stackState{stacks: cfg.PRStacks},
		parents:              cfg.SessionParents,
		webhookEvidence:      cfg.WebhookEvidence,
		wedgeCache:           cfg.WedgeActivityCache,
		cronScheduler:        cfg.CronScheduler,
		cronActivity:         cfg.CronActivity,
		chatStatus:           cfg.ChatStatus,
		statusRecomputer:     cfg.StatusRecomputer,
		displayTracker:       cfg.DisplayTracker,
		prRefresher:          cfg.PRRefresher,
		repairLease:          cfg.RepairLease,
		repairWorkflowLoaded: cfg.RepairWorkflowLoaded,
		tmuxPoller:           cfg.TmuxPoller,
		lifecycle:            cfg.Lifecycle,
		bootstrapRunner:      cfg.BootstrapRunner,

		agent:        cfg.Agent,
		agentClients: cfg.AgentClients,
		addedAgents:  cfg.AddedAgents,
		software:     cfg.Software,
		modelUsage:   cfg.ModelUsage,
		worktrees:    cfg.Worktrees,
		provider:     cfg.Provider,
		repoIdentity: repoidentity.New(identityReader, cfg.Logger),

		prResolver:            cfg.PRResolver,
		pluginHost:            cfg.PluginHost,
		trackerResolver:       NewTrackerResolver(cfg.PluginHost, cfg.GitHubIssues),
		tmux:                  cfg.Tmux,
		repoMergeGates:        map[string]*repoMergeGate{},
		completionNotifier:    cfg.CompletionNotifier,
		authNotifier:          cfg.AuthNotifier,
		authStateReporter:     cfg.AuthStateReporter,
		githubCredentials:     cfg.GitHubCredentials,
		gitHubReadCredentials: cfg.GitHubReadCredentials,
		onSessionDeleted:      cfg.OnSessionDeleted,
		onSessionUpdated:      cfg.OnSessionUpdated,
		onHumanTaskAsked:      cfg.OnHumanTaskAsked,
		autoArchiveRecords:    cfg.AutoArchiveRecords,
		findUnsavedWork:       cfg.FindUnsavedWork,
		logger:                cfg.Logger,
		fileLimitSoft:         cfg.FileLimitSoft,
		sessionServeRunner:    cfg.SessionServeRunner,
		sessionWatch:          newSessionWatch(cfg.SessionChanges),
		serveTmuxName:         cfg.ServeTmuxName,
		endpointReader:        cfg.EndpointReader,
		agentLogsDir:          cfg.AgentLogsDir,
		protectedRoots:        cfg.ProtectedRoots,

		endpointNamespaceGate: cfg.EndpointNamespaceGate,
		chatAttachments:       cfg.ChatAttachments,
		chatFiles:             chatFiles{reader: cfg.ChatFiles},
		setupProbes:           cfg.SetupProbes,
	}
	srv.nestingPokes = make(chan struct{}, 1)
	srv.nesting = srv.newNesting(cfg)
	if cfg.PluginHost != nil || cfg.GitHubIssues != nil {
		srv.ticketParents = NewTrackerResolver(cfg.PluginHost, cfg.GitHubIssues)
	}
	if srv.endpointNamespaceGate == nil {
		srv.endpointNamespaceGate = platformEndpointNamespaceGate
	}
	if cfg.Lifecycle != nil {
		srv.promptReceipts = cfg.Lifecycle
		cfg.Lifecycle.SetChatCreatedNotifier(srv.cancelPendingForNewChat)
	}
	if srv.wedgeCache == nil {
		srv.wedgeCache = NewWedgeActivityCache()
	}
	if srv.bootstrapRunner == nil && cfg.Lifecycle != nil {
		// Fallback for wiring that predates the runner (and for tests that build a
		// Server from a Lifecycle alone). context.Background() is deliberately the
		// WRONG context for the daemon — main.go passes the root context Shutdown
		// cancels — but it is the right one here: a nil runner would panic on the
		// first non-quick-chat create.
		srv.bootstrapRunner = session.NewBootstrapRunner(context.Background(), cfg.Lifecycle, cfg.Logger)
	}
	srv.initDeferrers()
	if cfg.LookAgentProgram != nil {
		srv.signIns = agentsignin.NewManager(cfg.LookAgentProgram, srv.storeSignIn, cfg.Logger)
	}
	return srv
}

// passthroughStatsProvider exposes the failover proxy's bounded pass-through
// error tally to RepairDoctor. *ProxyServer satisfies it; the seam is a setter
// (SetPassthroughStatsProvider) because the ProxyServer is constructed AFTER
// server.New (main.go), so it cannot arrive through server.Config (BOS-483).
type passthroughStatsProvider interface {
	PassthroughStatsSnapshot() []domain.PassthroughSessionSnapshot
}

// fixedPortStatusProvider exposes the failover proxy's configured and live ports
// to RepairDoctor. *ProxyServer satisfies it; it is wired after server.New.
type fixedPortStatusProvider interface {
	FixedPortLost() bool
	ConfiguredPort() int
	Port() int
}

// SetFixedPortStatusProvider wires the failover proxy's port status into the
// daemon so RepairDoctor can surface a lost fixed port. Nil-safe on the read
// side; a daemon with no proxy has no fixed port to report.
func (s *Server) SetFixedPortStatusProvider(p fixedPortStatusProvider) {
	s.fixedPortStatus = p
}

// SetPassthroughStatsProvider wires the failover proxy's pass-through counters
// into the daemon so RepairDoctor can surface them as an informational check.
// Nil-safe on the read side; a daemon with no proxy simply omits the tally.
func (s *Server) SetPassthroughStatsProvider(p passthroughStatsProvider) {
	s.passthroughStats = p
}

// RotationEngine returns the account-rotation policy engine held on the
// daemon. It is wired but not yet invoked on any cap signal (BOS-174/175
// own the live rotation flow). May be nil if no account store was configured.
func (s *Server) RotationEngine() *rotation.Engine { return s.rotationEngine }

// Broadcasts returns the broadcast store held on the daemon (BOS-556), wired at
// startup and exposed through the Send/List/DeleteBroadcast RPC handlers. May
// be nil in contexts that did not configure one.
func (s *Server) Broadcasts() broadcastStore { return s.broadcasts }

// Notes returns the note store held on the daemon (BOS-550), wired at startup
// and exposed through the Create/Get/List/Update/DeleteNote RPC handlers. May
// be nil in contexts that did not configure one.
func (s *Server) Notes() noteStore { return s.notes }

// BroadcastSubscriptions returns the standing-subscription store held on the
// daemon (BOS-557), wired at startup and exposed through the
// Create/List/DeleteBroadcastSubscription RPC handlers. May be nil in contexts
// that did not configure one.
func (s *Server) BroadcastSubscriptions() broadcastSubscriptionStore {
	return s.broadcastSubscriptions
}

// Listen binds a Unix socket and initializes the underlying http.Server
// synchronously. After Listen returns the server is fully configured and
// Shutdown can be called safely; use Serve (typically in a goroutine) to
// accept requests.
//
// Splitting bind-and-configure from Serve eliminates a race where a caller
// firing Shutdown before the serving goroutine had written s.srv would
// observe a nil pointer (or worse, race the write under -race).
func (s *Server) Listen(socketPath string) error {
	// Defense in depth behind the singleton flock: if the socket is still being
	// served by a live daemon, refuse to start rather than os.Remove + rebind
	// (which would steal the socket from the running instance). The flock guard
	// in cmd/run should already prevent reaching here, but a socket left by a
	// process that crashed without releasing its lock would otherwise be stolen.
	if socketIsServing(socketPath) {
		return fmt.Errorf("socket %s is already served by a running daemon", socketPath)
	}

	if err := os.MkdirAll(filepath.Dir(socketPath), 0o700); err != nil {
		return fmt.Errorf("create socket dir: %w", err)
	}

	// Remove only stale socket files from previous runs. Never unlink an
	// arbitrary configured path.
	if info, err := os.Lstat(socketPath); err == nil {
		if info.Mode().Type() != os.ModeSocket {
			return fmt.Errorf("socket path exists and is not a socket: %s", socketPath)
		}
		if err := os.Remove(socketPath); err != nil {
			return fmt.Errorf("remove stale socket: %w", err)
		}
	} else if !os.IsNotExist(err) {
		return fmt.Errorf("stat socket path: %w", err)
	}

	ln, err := net.Listen("unix", socketPath)
	if err != nil {
		return fmt.Errorf("listen unix %s: %w", socketPath, err)
	}
	s.listener = ln

	// Make socket accessible only to the current user: owner read/write only.
	// Connecting to a Unix domain socket needs the write bit, not execute, so
	// 0o600 is functionally equivalent for an owner-only socket and strictly
	// more restrictive than 0o700 (drops the unused execute bit).
	if err := os.Chmod(socketPath, 0o600); err != nil {
		_ = ln.Close()
		return fmt.Errorf("chmod socket: %w", err)
	}

	// Application-level auth (defence-in-depth behind the 0700 socket perms):
	// generate/load a stable Bearer token co-located with the socket and reject
	// any RPC lacking it. Never log the token itself.
	token, err := socketauth.LoadOrCreateToken(socketPath)
	if err != nil {
		_ = ln.Close()
		return fmt.Errorf("load socket auth token: %w", err)
	}

	mux := http.NewServeMux()
	path, handler := bossanovav1connect.NewDaemonServiceHandler(s, connect.WithInterceptors(
		socketauth.NewServerInterceptor(token),
		NewCallerInterceptor(s.callers),
		errortrack.Interceptor(),
	))
	mux.Handle(path, withStreamingWriteDeadlineOverride(handler))
	registerPprofHandlers(mux)

	s.srv = &http.Server{
		Handler:           mux,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		// Keep this generic response ceiling equal to
		// config.SwitchResultCeiling; TestServerListenSetsWriteTimeout guards the
		// cross-service account-switch boundary.
		WriteTimeout: 120 * time.Second,
		IdleTimeout:  120 * time.Second,
	}
	if s.callers != nil {
		s.srv.ConnContext = s.callers.ConnContext
	}
	return nil
}

// writeDeadlineExemptProcedures are the DaemonService procedures that
// legitimately outlive the daemon's generic non-streaming write timeout.
// CreateSession and ResurrectSession stream repo setup-script output. GetRunCost
// can backfill transcript archives inside one long unary response. The 120s
// WriteTimeout would otherwise cut each healthy response off before its
// operation-level deadline.
// UploadEvidence owns its ten-minute operation ceiling. WatchSessions stays open
// until its client leaves.
//
// Keying on the generated constants makes a rename a build failure. Adding a
// long-running response RPC without adding it here reproduces the same defect:
// a healthy daemon reporting deadline_exceeded because the transport write
// ceiling fired first. Extend this set for such procedures.
var writeDeadlineExemptProcedures = map[string]struct{}{
	bossanovav1connect.DaemonServiceUploadEvidenceProcedure:    {},
	bossanovav1connect.DaemonServiceWatchSessionSetupProcedure: {},
	bossanovav1connect.DaemonServiceWatchSessionsProcedure:     {},
	bossanovav1connect.DaemonServiceCreateSessionProcedure:     {},
	bossanovav1connect.DaemonServiceResurrectSessionProcedure:  {},
	bossanovav1connect.DaemonServiceGetRunCostProcedure:        {},
	// OperatorMergeSession runs detached for up to config.OperatorMergeCeiling,
	// so a merge queued behind another still reports its outcome.
	bossanovav1connect.DaemonServiceOperatorMergeSessionProcedure: {},
	// WaitPRState owns its own config.PRWaitCeiling.
	bossanovav1connect.DaemonServiceWaitPRStateProcedure: {},
}

func withStreamingWriteDeadlineOverride(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, ok := writeDeadlineExemptProcedures[r.URL.Path]; ok {
			_ = http.NewResponseController(w).SetWriteDeadline(time.Time{})
		}
		next.ServeHTTP(w, r)
	})
}

// Serve blocks serving requests on the listener created by Listen. It
// returns http.ErrServerClosed when Shutdown completes successfully.
func (s *Server) Serve() error {
	return s.srv.Serve(s.listener)
}

// ListenAndServe is a convenience for Listen followed by Serve. Callers
// that need to invoke Shutdown concurrently with the serving goroutine
// should prefer the two-phase API (Listen sync, Serve in a goroutine).
func (s *Server) ListenAndServe(socketPath string) error {
	if err := s.Listen(socketPath); err != nil {
		return err
	}
	return s.Serve()
}

// Shutdown gracefully stops the server. Safe to call before or after
// Serve, but the caller must ensure Listen has returned first.
func (s *Server) Shutdown(ctx context.Context) error {
	s.signIns.Close()
	s.sessionWatch.end()
	if s.srv != nil {
		return s.srv.Shutdown(ctx)
	}
	return nil
}
