package main

import (
	"context"
	"sync/atomic"
	"time"

	plugindoor "github.com/recurser/bossd/api/plugin"
	"github.com/recurser/bossd/api/proxy"

	"github.com/recurser/bossalib/contract/cloud/contentkey"
	"github.com/recurser/bossalib/daemonstate"
	bossanovav1 "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/kit/config"
	"github.com/recurser/bossalib/models"

	server "github.com/recurser/bossd/api/daemon"
	"github.com/recurser/bossd/api/hooks"
	"github.com/recurser/bossd/api/sessionmove"
	"github.com/recurser/bossd/api/upstream"
	"github.com/recurser/bossd/internal/account"
	"github.com/recurser/bossd/internal/accountwiring"
	"github.com/recurser/bossd/internal/acpagents"
	"github.com/recurser/bossd/internal/adapter/accountcred"
	"github.com/recurser/bossd/internal/adapter/anthropicorg"
	"github.com/recurser/bossd/internal/adapter/factoryskills"
	gitpkg "github.com/recurser/bossd/internal/adapter/git"
	"github.com/recurser/bossd/internal/adapter/github"
	"github.com/recurser/bossd/internal/adapter/proofenvkeyring"
	"github.com/recurser/bossd/internal/adapter/tmux"
	"github.com/recurser/bossd/internal/agent"
	"github.com/recurser/bossd/internal/broadcast"
	"github.com/recurser/bossd/internal/callback"
	"github.com/recurser/bossd/internal/chatupload"
	"github.com/recurser/bossd/internal/contentkeys"
	cronpkg "github.com/recurser/bossd/internal/cron"
	"github.com/recurser/bossd/internal/db"
	"github.com/recurser/bossd/internal/deviceroster"
	"github.com/recurser/bossd/internal/domain"
	"github.com/recurser/bossd/internal/domain/questionsignal"
	daemontelemetry "github.com/recurser/bossd/internal/domain/telemetry"
	"github.com/recurser/bossd/internal/evidence"
	"github.com/recurser/bossd/internal/ghtoken"
	"github.com/recurser/bossd/internal/ghusage"
	"github.com/recurser/bossd/internal/mergerule"
	"github.com/recurser/bossd/internal/notesync"
	"github.com/recurser/bossd/internal/outsidepr"
	"github.com/recurser/bossd/internal/planleft"
	"github.com/recurser/bossd/internal/plugin"
	"github.com/recurser/bossd/internal/plugin/eventbus"
	"github.com/recurser/bossd/internal/prstack"
	"github.com/recurser/bossd/internal/prstate"
	"github.com/recurser/bossd/internal/resume"
	"github.com/recurser/bossd/internal/rotation"
	"github.com/recurser/bossd/internal/serve"
	"github.com/recurser/bossd/internal/session"
	"github.com/recurser/bossd/internal/session/checkpolicy"
	"github.com/recurser/bossd/internal/status"
	"github.com/recurser/bossd/internal/taskorchestrator"
	"github.com/recurser/bossd/internal/verifyjob"
)

// The webhook dispatcher finds repo-level read invalidation by type assertion
// on its read invalidator, so pin that the shared GitHub provider offers it.
var _ upstream.RepoReadInvalidator = (*github.Provider)(nil)

// daemonWiring holds the daemon-owned dependencies shared by startup stages.
// It is allocated once and never copied: callbacks capture the same slots that
// later stages populate, including the atomic server publications.
type daemonWiring struct {
	serveRunner                    *serve.Runner
	opts                           runOpts
	alreadyRunning                 bool
	cleanups                       []func()
	accountCredMaintenance         *accountwiring.CredentialMaintainer
	accountSync                    *account.SyncApplier
	accountCreds                   *accountcred.Store
	claudeOrganizations            *anthropicorg.Resolver
	accountMaterializations        server.AgentAccountMaterializations
	accountMaterializer            account.Materializer
	accountResolver                *account.Resolver
	accountSmokeHook               server.AgentAccountSmokeRunner
	accountSpawnEnv                *accountwiring.SpawnEnvResolver
	accountUsageProbe              server.UsageProbeRecorder
	accounts                       *db.SQLiteAgentAccountStore
	acpAgents                      *acpagents.Manager
	agentChats                     *upstream.NotifyingAgentChatStore
	agentClients                   *agent.Clients
	agentLogsDir                   string
	agentRunner                    *agent.Dispatcher
	agentTailer                    *agent.Tailer
	agentRuns                      *db.SQLiteAgentRunStore
	appDataDir                     string
	archiveSeam                    atomic.Pointer[server.Server]
	authNotifier                   server.AuthNotifier
	authStateReporter              server.AuthStateReporter
	bossEnv                        string
	broadcastEgress                broadcast.EgressPublisher
	broadcastResolver              *broadcast.Resolver
	broadcastWake                  *domain.Waker
	callbackWake                   *domain.Waker
	broadcastSubscriptionEvaluator *broadcast.SubscriptionEvaluator
	broadcastSubscriptions         *db.SQLiteBroadcastSubscriptionStore
	broadcasts                     *db.SQLiteBroadcastStore
	callbackEvaluator              *callback.Evaluator
	callbackRetirer                *callback.Retirer
	chatRotator                    *rotation.ChatRotator
	checkPolicy                    *checkpolicy.Resolver
	chatStatusTracker              *status.Tracker
	chatUploadManager              upstream.UploadManager
	chatUploadMgr                  *chatupload.Manager
	chatUploads                    *chatUploadSender
	chatWorking                    func(agentSessionID string) bool
	checkSnapshots                 *db.SQLiteCheckSnapshotStore
	pendingTrackerMerges           db.PendingTrackerMergeStore
	sameCode                       *db.SameCodeStore
	prsElsewhere                   *db.PRElsewhereStore
	outsidePRs                     *outsidepr.Keeper
	planLeft                       *planleft.Keeper
	planLeftStore                  *db.PlanLeftStore
	mergeRules                     *mergerule.Keeper
	mergeRuleStore                 *db.MergeRuleStore
	sessionCreator                 taskorchestrator.SessionCreator
	// cloud is nil without the orchestrator.
	cloud         *cloudTeams
	chatHandovers *db.ChatHandoverStore
	sessionMoves  *db.SessionMoveStore
	sessionRows   *db.SessionRowStore
	sessionMover  *sessionmove.Mover
	// peerRelay is nil without the cloud.
	peerRelay                      sessionmove.Relay
	computerName                   *domain.ComputerName
	chatLimitWaits                 *db.ChatLimitWaitStore
	proxyTokens                    db.ProxyTokenStore
	triggerLaunches                db.TriggerLaunchStore
	cmdHandlerStream               *upstream.CommandHandlerAdapter
	creatorAdapter                 *upstream.SessionCreatorAdapter
	changeProbe                    *session.ChangeProbe
	cronActivity                   *session.CronActivityChecker
	cronGate                       *session.CronCompletionGate
	autoArchives                   *db.SQLiteAutoArchiveStore
	cronJobs                       *db.SQLiteCronJobStore
	cronScheduler                  *cronpkg.Scheduler
	daemonMetadata                 daemonstate.Metadata
	dispatcher                     *session.Dispatcher
	displayComputer                *status.DisplayStatusComputer
	displayPoller                  *session.DisplayPoller
	displayTracker                 *status.DisplayTracker
	drainArchiveWorkers            func()
	errCh                          chan error
	evictionRecomputeHookInstalled bool
	evidenceReader                 *evidence.Reader
	executablePath                 string
	ghProvider                     *github.Provider
	ghUsage                        *ghusage.Ledger
	ghUsageShim                    *ghusage.Shim
	githubCallbacks                *db.SQLiteGitHubCallbackStore
	heldReplies                    *db.SQLiteHeldReplyStore
	humanTasks                     *db.SQLiteHumanTaskStore
	githubCredentials              *ghtoken.Source
	goroutineBudget                time.Duration
	hookSrv                        *hooks.HookServer
	hostService                    *plugindoor.HostServiceServer
	hydrateSessionForStream        func(ctx context.Context, pbSess *bossanovav1.Session)
	lifecycle                      *session.Lifecycle
	livenessChecker                taskorchestrator.SessionLivenessChecker
	noteSyncStates                 *db.SQLiteNoteSyncStore
	noteSyncWorker                 *notesync.Worker
	notes                          *db.SQLiteNoteStore
	orchestrator                   *taskorchestrator.Orchestrator
	cloudRequestSigner             *server.CloudRequestSigner
	viewerApprovals                *server.ViewerApprovals
	contentKeys                    *contentkeys.Manager
	deviceRoster                   *deviceroster.Service
	organizationRoster             *upstream.OrganizationRosterSync
	teams                          server.TeamDirectory
	organizationRosterStore        func(string) upstream.OrganizationRosterStore
	deviceRosterStore              func(string) deviceroster.Store
	viewerApprovalStore            *db.ViewerDeviceApprovalStore
	viewerCommandNonces            *db.ViewerCommandNonceStore
	proofPageLinks                 *db.ProofPageLinkStore
	credentialDevices              *server.CredentialDeviceService
	trackerIssueLeaseUpstream      server.TrackerIssueLeaseUpstream
	proofCheckRuns                 server.ProofCheckRuns
	hostedProofViews               server.HostedProofViews
	hostedProof                    *hostedProofClient
	trackerIssueLeaseSessionToken  func() string
	trackerIssueLeaseKeyScope      func(context.Context, string) (contentkey.KeyRef, error)
	credentialEnrollment           *credentialEnrollmentWorker
	credentialSync                 *daemonCredentialSync
	syncedAccountRemover           server.SyncedAgentAccountRemover
	persistedDaemonID              string
	pluginBus                      *eventbus.Bus
	pluginErrorTrackingDSN         string
	pluginHost                     *plugin.Host
	poller                         *session.Poller
	pollerCancel                   context.CancelFunc
	pollerCtx                      context.Context
	prAssociationResolver          *session.PRAssociationResolver
	prStacks                       *prstack.Detector
	prState                        *prstate.Reader
	prWaits                        *prstate.WaitHub
	proofEnv                       *proofenvkeyring.Resolver
	proxySrv                       *proxy.ProxyServer
	publishStoreSessionUpdate      func(ctx context.Context, sess *models.Session)
	questionSignals                *questionsignal.Store
	rawSessions                    *db.SQLiteSessionStore
	repairLease                    *status.RepairLeaseManager
	factoryRepoChecker             *verifyjob.Checker
	factorySkills                  *factoryskills.Installer
	repos                          *db.SQLiteRepoStore
	resumeAttempts                 *db.SQLiteResumeAttemptStore
	usageShare                     *rotation.UsageShare
	rotationEngine                 *rotation.Engine
	rotationEvents                 *db.SQLiteRotationEventStore
	modelUsage                     *db.SQLiteModelUsageStore
	rotationRecorder               *rotation.Recorder
	sessionLabels                  *db.SQLiteSessionLabelStore
	sessionLister                  *sessionListerAdapter
	sessions                       db.SessionStore
	settings                       config.Settings
	severedStreamIDs               []string
	shutdownWG                     shutdownTracker
	snapshotPublisher              func(context.Context)
	socketPath                     string
	srv                            *server.Server
	startupDiagnosticWorkerDone    []<-chan struct{}
	startupProtectedRoots          []string
	streamAttentionServer          atomic.Pointer[server.Server]
	streamBus                      *upstream.StreamBus
	streamCancel                   context.CancelFunc
	streamClient                   *upstream.StreamClient
	streamHydrator                 *streamSessionHydrator
	subagentPoolServer             atomic.Pointer[server.Server]
	taskMappings                   *db.SQLiteTaskMappingStore
	telemetryClient                *daemontelemetry.Client
	terminalReapObserver           *status.TerminalReapObserver
	terminalStreamClient           *upstream.TerminalStreamClient
	tmuxClient                     *tmux.Client
	tmuxDaemonID                   string
	tmuxStatusPoller               *status.TmuxStatusPoller
	trackArchiveDone               func(sessionID string, done <-chan struct{})
	trackDone                      func(name string, done <-chan struct{})
	trackedGo                      func(name string, fn func())
	trackerLinker                  *session.TrackerLinker
	transientResumeHookInstalled   bool
	transientResumer               *resume.TransientResumer
	webhookEvidence                server.WebhookEvidence
	wedgeActivityCache             *server.WedgeActivityCache
	worktrees                      *gitpkg.Manager
}

// deferCleanup keeps resource teardown at run scope instead of stage scope.
func (w *daemonWiring) deferCleanup(cleanup func()) { w.cleanups = append(w.cleanups, cleanup) }
func (w *daemonWiring) close() {
	for _, cleanup := range w.cleanups {
		defer cleanup()
	}
}
