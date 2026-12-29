package main

import (
	"context"
	"os"
	"os/exec"

	"github.com/recurser/bossd/internal/adapter/setupscript"

	"github.com/recurser/bossd/internal/adapter/dotenv"
	"github.com/recurser/bossd/internal/adapter/factoryhost"
	"github.com/recurser/bossd/internal/adapter/factoryskills"
	"github.com/recurser/bossd/internal/adapter/factoryversions"
	"github.com/recurser/bossd/internal/adapter/verifybridge"

	bossanovav1 "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/rs/zerolog/log"

	server "github.com/recurser/bossd/api/daemon"
	"github.com/recurser/bossd/api/upstream"
	gitpkg "github.com/recurser/bossd/internal/adapter/git"
	"github.com/recurser/bossd/internal/adapter/proofenv"
	"github.com/recurser/bossd/internal/adapter/proofenvkeyring"
	"github.com/recurser/bossd/internal/adapter/r2upload"
	"github.com/recurser/bossd/internal/adapter/sessionports"
	"github.com/recurser/bossd/internal/adapter/skillconfig"
	"github.com/recurser/bossd/internal/adapter/tccprobe"
	"github.com/recurser/bossd/internal/adapter/trackerlabels"
	"github.com/recurser/bossd/internal/adapter/trackerread"
	"github.com/recurser/bossd/internal/session"
	"github.com/recurser/bossd/internal/setuppr"
	"github.com/recurser/bossd/internal/taskorchestrator"
)

func (w *daemonWiring) wireDaemon() {
	w.wireACPAgents()
	// sessionPortsTracker discovers verified machine-local HTTP endpoints for a
	// session's tmux process tree (BOS-472). It backs the BOS-473 opt-in local
	// endpoint hydration and is nil-safe on the server side. The tracker owns a
	// background worker over the tmux pane lister; Close cancels it on shutdown.
	// It only scans sessions a caller has requested, so an idle daemon does no
	// work. tmux errors surface as empty endpoint lists (fail-soft).
	sessionPortsTracker := sessionports.New(context.Background(), w.tmuxClient.PanePID, sessionports.WithLogger(log.Logger))
	w.deferCleanup(func() { sessionPortsTracker.Close() })

	// The daemon-scoped context. Created here rather than beside the poller
	// below because server.New now needs it too: BOS-720's bootstrap runner
	// starts session bootstraps on THIS context, so a client disconnect cannot
	// abort one and daemon shutdown still can. It is handed to the lifecycle
	// unchanged further down (lifecycle.SetDaemonCtx), and pollerCancel is
	// invoked during shutdown, draining all armed polls.
	w.pollerCtx, w.pollerCancel = context.WithCancel(context.Background())
	w.deferCleanup(func() { w.pollerCancel() })

	// bootstrapRunner must be built on pollerCtx, never on a request context and
	// never on context.Background(): the first would put us back where BOS-720
	// started, and the second would leave bootstraps running past shutdown.
	bootstrapRunner := session.NewBootstrapRunner(w.pollerCtx, w.lifecycle, log.Logger)
	w.factorySkills = factoryskills.New(log.Logger)
	skillConfigRunner := &skillconfig.Runner{}

	var rosterDevices server.RosterDevices
	var leaseKeys server.TrackerIssueLeaseKeys
	var sealedBodyKeys server.SealedBodyKeys
	var rosterSigner server.RosterSigner
	var rosterViewerRevoker server.RosterViewerRevoker
	if w.deviceRoster != nil {
		rosterDevices = w.deviceRoster
		rosterSigner = w.deviceRoster
		rosterViewerRevoker = w.deviceRoster
	}
	var organizationRosterTrust server.OrganizationRosterTrust
	if w.organizationRoster != nil {
		organizationRosterTrust = w.organizationRoster
	}
	if w.contentKeys != nil {
		leaseKeys = w.contentKeys
		sealedBodyKeys = w.contentKeys
	}

	daemonConfig := server.Config{
		AutoArchiveRecords:      w.autoArchives,
		FindUnsavedWork:         gitpkg.FindUnsavedWork,
		Callers:                 w.callerAuthority(),
		CloudRequestSigner:      w.cloudRequestSigner,
		CredentialDevices:       w.credentialDevices,
		ViewerApprovals:         w.viewerApprovals,
		RosterDevices:           rosterDevices,
		RosterSigner:            rosterSigner,
		OrganizationRosterTrust: organizationRosterTrust,
		SealedBodyKeys:          sealedBodyKeys,
		RosterViewerRevoker:     rosterViewerRevoker,
		EncryptionStatus:        w.encryptionStatusSources(),

		TrackerIssueLeaseUpstream:     w.trackerIssueLeaseUpstream,
		TrackerIssueLeaseSessionToken: w.trackerIssueLeaseSessionToken,
		TrackerIssueLeaseKeys:         leaseKeys,
		TrackerIssueLeaseKeyScope:     w.trackerIssueLeaseKeyScope,
		ProofCheckRuns:                w.proofCheckRuns,
		HostedProofViews:              w.hostedProofViews,
		ProofPageLinks:                w.proofPageLinks,
		ProofCheckRunSessionToken:     w.trackerIssueLeaseSessionToken,
		CredentialPublisher: func(ctx context.Context, syncedID, localID string) error {
			if w.credentialSync == nil {
				return nil
			}
			return w.credentialSync.Publish(ctx, syncedID, localID)
		},
		ProfileHolds:          credentialProfileHolds(w.credentialSync),
		EvidenceBucketOpener:  evidenceDestinations{Uploader: r2upload.New(proofenvkeyring.New(log.Logger)), hosted: w.hostedProof},
		ChatTmux:              w.tmuxClient,
		ProtectedRootsProbe:   tccprobe.Probe,
		NewVerifyVerbs:        func(env []string) server.VerifyVerbs { return &verifybridge.Bridge{Env: env} },
		EnvironmentOverlay:    dotenv.OverlayWithRepo,
		ValidateBranchName:    gitpkg.ValidateBranchName,
		RemoteBranchExists:    gitpkg.RemoteBranchExists,
		ValidateRepoScript:    setupscript.ValidateStored,
		DetectSetupScript:     detectSetupScript(w.settings.LoginShell),
		VerifyProofKeys:       proofenv.Keys(),
		BootstrapRunner:       bootstrapRunner,
		AgentLogsDir:          w.agentLogsDir,
		Repos:                 w.repos,
		Sessions:              w.sessions,
		AgentChats:            w.agentChats,
		ChatTrash:             w.agentChats,
		TaskMappings:          w.taskMappings,
		CronJobs:              w.cronJobs,
		FactoryRepoChecker:    w.factoryRepoChecker,
		FactoryHealthVersions: factoryversions.Read,
		FactorySkills:         w.factorySkills,
		StageCronHost:         factoryhost.New(),
		TrackerLabels:         trackerlabels.New(),
		RepoTracker:           skillConfigRunner,
		RepoSetup:             skillConfigRunner,
		SetupPR:               &setuppr.Service{Branch: w.worktrees, PullRequests: w.ghProvider},
		SetupPRHost:           server.SetupPRHost{AppDataDir: w.appDataDir, SocketPath: w.socketPath, FallbackName: w.daemonMetadata.DisplayName},
		GithubCallbacks:       w.githubCallbacks,
		Telemetry:             w.telemetryClient,
		Notes:                 w.notes,
		SessionLabels:         w.sessionLabels,
		NoteSyncStates:        w.noteSyncStates,
		NoteSyncWorker:        noteSyncNudger(w.noteSyncWorker),
		Broadcasts:            w.broadcasts,
		BroadcastResolver:     w.broadcastResolver,
		BroadcastWake:         w.broadcastWake,
		// Cross-daemon egress (BOS-558): both are zero unless an upstream is
		// configured, which leaves the send path purely local. DaemonID is the
		// one persisted id resolved for the reverse stream — the same value the
		// ingress loop guard compares against, so it is threaded, never
		// re-derived.
		BroadcastEgress: w.broadcastEgress,
		DaemonID:        w.persistedDaemonID,
		WebhookEvidence: w.webhookEvidence,
		// The RPC surface gets create/read/cancel only; firing stays with the
		// evaluator wired into the session store above.
		BroadcastSubscriptions:  w.broadcastSubscriptions,
		Accounts:                w.accounts,
		RotationEngine:          w.rotationEngine,
		Resolver:                w.accountResolver,
		AccountCredentials:      w.accountCreds,
		ClaudeOrganizations:     w.claudeOrganizations,
		AgentAccountsChanged:    w.PublishAgentAccountsChanged,
		AccountSmokeRunner:      w.accountSmokeHook,
		UsageProbe:              w.accountUsageProbe,
		AccountMaterializations: w.accountMaterializations,
		SyncedAccountRemover:    w.syncedAccountRemover,
		CheckSnapshots:          w.checkSnapshots,
		AgentRuns:               w.agentRuns,
		GitHubUsage:             w.ghUsage,
		GitHubUsageShim:         w.ghUsageShim,
		// The same provider the webhook dispatcher invalidates, so a read
		// after a PR's webhook is post-event; a second provider would keep
		// its own cold cache.
		PRState:              w.prState,
		PRWaits:              w.prWaits,
		RotationEvents:       w.rotationEvents,
		Evidence:             w.evidenceReader,
		PRStacks:             w.prStacks,
		SessionParents:       w.rawSessions,
		ResumeAttempts:       w.resumeAttempts,
		PendingTrackerMerges: w.pendingTrackerMerges,
		WedgeActivityCache:   w.wedgeActivityCache,
		CronScheduler:        w.cronScheduler,
		CronActivity:         w.cronActivity,
		ChatStatus:           w.chatStatusTracker,
		StatusRecomputer:     w.displayComputer,
		DisplayTracker:       w.displayTracker,
		PRRefresher:          w.displayPoller,
		RepairLease:          w.repairLease,
		RepairWorkflowLoaded: func() bool { return w.pluginHost != nil && w.pluginHost.WorkflowDesire("repair") != nil },
		TmuxPoller:           w.tmuxStatusPoller,
		Lifecycle:            w.lifecycle,
		Agent:                w.agentRunner,
		AgentClients:         w.agentClients,
		AddedAgents:          w.acpAgents,
		Software:             w.newSoftwareManager(),
		LookAgentProgram:     w.lookAgentCommand,
		ModelUsage:           w.modelUsage,
		Worktrees:            w.worktrees,
		Provider:             w.ghProvider,

		PRResolver:         w.prAssociationResolver,
		PluginHost:         w.pluginHost,
		GitHubIssues:       w.ghProvider,
		Tmux:               w.tmuxClient,
		CompletionNotifier: w.orchestrator,
		AuthNotifier:       w.authNotifier,
		AuthStateReporter:  w.authStateReporter,
		// Publish a SessionDelta_KIND_DELETED on the reverse stream for
		// every session row removed from the DB (failed setup cleanup,
		// RemoveSession, EmptyTrash). Without this, bosso's in-memory
		// Registry retains the session until the daemon reconnects and
		// replaces its state from a fresh DaemonSnapshot — so failed
		// sessions linger as "stopped" rows in the web UI long after the
		// local TUI has lost sight of them.
		OnSessionDeleted: func(_ context.Context, sessionID string) {
			w.streamBus.Publish(upstream.StreamEvent{
				Session: &upstream.SessionEvent{
					Kind:    bossanovav1.SessionDelta_KIND_DELETED,
					Session: &bossanovav1.Session{Id: sessionID},
				},
			})
		},
		OnSessionUpdated:   func(ctx context.Context, sess *bossanovav1.Session) { w.publishSessionUpdate(ctx, sess, nil) },
		OnHumanTaskAsked:   w.publishSessionUpdate,
		SessionChanges:     w.sessionChanges,
		Logger:             log.Logger,
		FileLimitSoft:      achievedFileLimitSoft,
		EndpointReader:     sessionPortsTracker,
		SessionServeRunner: w.serveRunner,
		ServeTmuxName:      w.serveRunner.LiveTmuxName,
		ProtectedRoots:     w.startupProtectedRoots,

		SetupProbes: server.SetupProbes{
			Tracker:   &trackerread.Client{},
			LookPath:  exec.LookPath,
			ReadAtRef: gitpkg.ReadFileAtRef,
			ReadFile:  os.ReadFile,
			Skills:    factoryversions.ReadSetupSkills,
		},
	}
	setGitHubCredentialReporter(&daemonConfig, w.githubCredentials)
	// Assigned only when the manager exists: a typed-nil *chatupload.Manager
	// would read as a live resolver and panic on the first attachment.
	if w.chatUploadMgr != nil {
		daemonConfig.ChatAttachments = w.chatUploadMgr
		daemonConfig.ChatFiles = w.chatUploadMgr
	}
	w.srv = server.New(daemonConfig)
	// Cron chat runs use the callback worker's delivery path, which is the
	// server's; the scheduler is started after this.
	w.cronScheduler.SetChatDeliverer(func(ctx context.Context, agentSessionID, message string) error {
		return deliverCallbackMessage(server.WithChatPaneWait(ctx, cronPaneWait), w.srv, agentSessionID, message)
	})
	w.srv.SetRequiredChecks(w.checkPolicy)
	if w.opts.onVerifyJobSeamsWired != nil {
		w.opts.onVerifyJobSeamsWired(w.orchestrator.HasFactoryRepoChecker() && w.orchestrator.HasRepairActivity() && w.orchestrator.HasDependabotGate(), daemonConfig.FactoryRepoChecker == w.factoryRepoChecker && w.factoryRepoChecker != nil && w.orchestrator.UsesFactoryRepoChecker(w.factoryRepoChecker))
	}

	w.orchestrator.SetDependabotRepairGate(w.lifecycle)
	w.lifecycle.SetRunResumeStore(w.resumeAttempts)
	w.streamAttentionServer.Store(w.srv)

	w.srv.SetHeldReplies(w.heldReplies, w.chatCloudContext())
	w.lifecycle.SetHeldReplies(w.heldReplies)
	w.srv.SetHumanTasks(w.humanTasks)
	if w.teams != nil {
		w.srv.SetTeamDirectory(w.teams)
	}
	w.archiveSeam.Store(w.srv)
	w.subagentPoolServer.Store(w.srv)

	// Every automatic archiver below goes through the server's deferral seam
	// (BOS-1380), not straight to ArchiveSessionAndNotify: a session whose chat
	// is still working is archived once every chat is idle, so an in-session
	// merge no longer tears the worktree out from under its own agent. With no
	// busy chat the seam archives synchronously, exactly as before.
	//
	// Auto-archive dependabot repair sessions when their PR merges (BOS-101).
	// The server's archive-and-notify path also emits the stream update so the
	// session leaves the TUI immediately.
	w.orchestrator.SetSessionArchiver(taskorchestrator.SessionArchiverFunc(w.srv.RequestArchiveAutomatic), w.trackArchiveDone)

	// Auto-archive a session when its PR merges, if the repo has the
	// ShouldArchiveSessionsAfterMerge flag on (BOS-46). Reuses the same
	// archive path as the dependabot auto-archive above.
	w.dispatcher.SetArchiver(session.ArchiverFunc(w.srv.RequestArchiveAutomatic), w.trackArchiveDone)

	// The state poller's event is not the only path to Merged (BOS-697). The
	// display poller's terminal reconcile often lands it first, on a webhook
	// delivery, a scheduled poll or MergeSession's post-merge refresh, so it
	// needs the same archiver, or those merges never auto-archive.
	w.displayPoller.SetArchiver(session.ArchiverFunc(w.srv.RequestArchiveAutomatic), w.trackArchiveDone)

	// Heal rows that reached Merged while the archive hook was unreachable
	// (BOS-697). Wired here rather than into the builder chain above because
	// srv — and therefore its archive seam — does not exist until now; the
	// option mutates the resolver in place, so the periodic reconcile picks it
	// up. The startup reconcile above runs without it, which only defers the
	// heal to the first tick. After a daemon restart this sweep is also what
	// re-derives merge-driven archives that were pending in memory.
	w.prAssociationResolver.WithArchiver(session.ArchiverFunc(w.srv.RequestArchiveAutomatic), w.trackArchiveDone)

	// Every archiver above must have been handed trackArchiveDone, or its
	// archives run outside shutdown coordination again — the exact defect BOS-923 fixed, and
	// one with no shape at runtime. Report liveness (and the tracker itself) so a
	// startup test can assert both the wiring and the join it buys.
	if w.opts.onArchiveTrackerSeamsWired != nil {
		w.opts.onArchiveTrackerSeamsWired(
			w.orchestrator.HasArchiveTracker() &&
				w.dispatcher.HasArchiveTracker() &&
				w.displayPoller.HasArchiveTracker() &&
				w.prAssociationResolver.HasArchiveTracker(),
			w.trackArchiveDone,
		)
	}

	// Rebase the repo's other in-flight branches onto the base a merged PR just
	// advanced, when the repo opted in (BOS-521). Wired on both paths that can
	// see a merge first, so it also covers PRs merged outside boss.
	w.dispatcher.SetBaseAdvanceNotifier(session.BaseAdvanceNotifierFunc(w.srv.NotifyBaseAdvanced))
	w.displayPoller.SetStackRefresher(w.srv.StackKeeper(w.prStacks, w.worktrees))
	w.srv.SetTrialMerger(w.worktrees)
	w.srv.SetSameCode(w.worktrees, w.sameCode)
	w.srv.SetChatHandovers(w.chatHandovers, w.worktrees, w.chatLimitWaits)
	w.wireSessionMoves()
	w.wireOutsidePRs()
	w.wirePlanLeft()
	w.wireMergeRules()
	w.displayPoller.SetBaseAdvanceNotifier(session.BaseAdvanceNotifierFunc(w.srv.NotifyBaseAdvanced))

	// Wire the chat-waker on the existing CommandHandlerAdapter now that
	// the server is constructed. Done post-hoc rather than at adapter
	// construction time because the adapter is built before srv.New
	// (it's passed into the StreamClient configuration above) — and
	// CommandHandlerAdapter is a pointer, so this mutates the same
	// instance the StreamClient's interface dispatches through.
	if w.cmdHandlerStream != nil {
		w.cmdHandlerStream.Waker = w.srv
		w.cmdHandlerStream.Commands = w.srv
		w.cmdHandlerStream.Automation = automationToggleAdapter{server: w.srv}
		w.cmdHandlerStream.AgentModels = w.srv
		w.cmdHandlerStream.Settings = w.srv
		w.cmdHandlerStream.AddedAgents = w.srv
		w.cmdHandlerStream.Software = w.srv
		w.cmdHandlerStream.AgentSignIn = w.srv
		if w.cmdHandlerStream.Triggers != nil {
			w.cmdHandlerStream.Triggers.Creator = w.srv
		}
	}
	// The web terminal attach needs the same waker (BOS-885): a chat whose
	// tmux_session_name was cleared is revived on attach instead of rejected,
	// exactly as the TUI attach already does. Post-hoc for the same reason as
	// above — terminalStreamClient is constructed before srv — and safely so,
	// because its Run loop is not started until further below.
	if w.terminalStreamClient != nil {
		w.terminalStreamClient.SetWaker(w.srv)
	}
	// Wire the creator adapter's server now that srv exists (it was passed
	// into the StreamClient config above as a pointer). *server.Server
	// satisfies upstream.StreamCreateSessioner via StreamCreateSession.
	if w.creatorAdapter != nil {
		w.creatorAdapter.Server = w.srv
	}
	// Same post-hoc wiring for the BOS-661 upload manager's chat sender:
	// the manager was built above (the terminal stream client needs it),
	// but its one output is a verified SendChatMessage, which only exists
	// now. Bound before any stream runs, so no upload can outrun it.
	w.chatUploads.setServer(w.srv)

}

// PublishAgentAccountsChanged invalidates the upstream account inventory so
// bosso sees local account changes, including newly derived identities.
func (w *daemonWiring) PublishAgentAccountsChanged() {
	w.streamBus.Publish(upstream.StreamEvent{AgentAccounts: &upstream.AgentAccountsEvent{}})
}

func detectSetupScript(loginShell string) func(context.Context, string) (server.SetupScriptDetection, error) {
	lookPath := setupscript.LoginShellLookPath(loginShell)
	return func(_ context.Context, path string) (server.SetupScriptDetection, error) {
		det, err := setupscript.Detect(path, setupscript.DetectOptions{LookPath: lookPath})
		if err != nil {
			return server.SetupScriptDetection{}, err
		}
		out := server.SetupScriptDetection{
			Source:   det.Source,
			Evidence: det.Evidence,
		}
		if det.Found() {
			stored, err := det.Spec.Stored()
			if err != nil {
				return server.SetupScriptDetection{}, err
			}
			out.SetupScript = stored
			out.DisplayCommand = det.Spec.DisplayCommand()
		}
		return out, nil
	}
}

// publishSessionUpdate sends a changed session upstream, with what the human task
// it newly asks says, if it asks one.
func (w *daemonWiring) publishSessionUpdate(ctx context.Context, sess *bossanovav1.Session, asked *bossanovav1.HumanTaskNotice) {
	// Re-assert the observability overlay under bosso's full-replacement
	// delta semantics so an RPC-driven update (rename, PR link, …)
	// doesn't clobber a live AGENT_AUTH_FAILED. The RPC handlers that
	// serve GetSession/ListSessions already overlay it locally; this
	// keeps the reverse-stream copy consistent.
	w.hydrateSessionForStream(ctx, sess)
	w.streamBus.Publish(upstream.StreamEvent{
		Session: &upstream.SessionEvent{Kind: bossanovav1.SessionDelta_KIND_UPDATED, Session: sess, HumanTask: asked},
	})
}
