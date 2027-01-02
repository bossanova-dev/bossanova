package main

import (
	"context"
	"errors"
	"os"
	"time"

	"connectrpc.com/connect"

	"github.com/recurser/bossalib/apiversion"
	"github.com/recurser/bossalib/contract/cloud/cloudorigin"
	bossanovav1 "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/gen/bossanova/v1/bossanovav1connect"
	"github.com/recurser/bossalib/kit/vcs"
	"github.com/recurser/bossalib/models"
	"github.com/rs/zerolog/log"
	"google.golang.org/protobuf/types/known/timestamppb"

	server "github.com/recurser/bossd/api/daemon"
	"github.com/recurser/bossd/api/upstream"
	"github.com/recurser/bossd/internal/adapter/proofenv"
	"github.com/recurser/bossd/internal/adapter/proofenvkeyring"
	"github.com/recurser/bossd/internal/adapter/tmux"
	"github.com/recurser/bossd/internal/broadcast"
	"github.com/recurser/bossd/internal/callback"
	"github.com/recurser/bossd/internal/domain"
	"github.com/recurser/bossd/internal/ghtoken"
	"github.com/recurser/bossd/internal/notesync"
	"github.com/recurser/bossd/internal/repoidentity"
	"github.com/recurser/bossd/internal/rotation"
	"github.com/recurser/bossd/internal/session"
	"github.com/recurser/bossd/internal/status"
	"github.com/recurser/bossd/internal/verifyevent"
)

func (w *daemonWiring) wireUpstream() {
	// githubCredentials answers which GitHub credential each repo uses
	// (BOS-2264). The local-only source has no client, so every answer is the
	// user's gh login with not_signed_in; the upstream block below replaces it
	// with a signed-in source. Building it here keeps the field non-nil for
	// every consumer.
	w.githubCredentials = ghtoken.New(ghtoken.Config{
		Repos:  w.repos,
		Logger: log.Logger.With().Str("component", "github-credentials").Logger(),
	})

	// webhookEvidence stays a nil interface without an upstream, so ListRepos
	// never flags a repo on a local-only daemon.

	// noteSyncWorker drains the note sync outbox to Bosso (BOS-1435). Built
	// only inside the upstream block: a local-only daemon runs no worker and
	// its outbox rows stay pending.

	// authStateReporter stays nil in local-only mode; the GetAuthState handler
	// reads that as upstream_configured=false rather than an error.

	// Cross-daemon broadcasts (BOS-558). Both halves of the path are inert
	// without an upstream, and both are wired ONLY inside the block below:
	//
	//   - persistedDaemonID is hoisted out of that block because server.New (far
	//     below) needs the SAME resolved id the stream registers under. It is
	//     resolved exactly once; re-resolving it ad hoc would risk a second value
	//     and the ingress loop guard compares against it, so a mismatch would
	//     stop this daemon recognising its own echo.
	//   - broadcastEgress stays a nil INTERFACE with no upstream (not a typed nil
	//     pointer, which would read as non-nil at the server's `== nil` guard and
	//     turn every local send into a publish attempt).
	//
	// With no upstream both stay zero, which is exactly the fail-closed state the
	// egress predicate and the ingress loop guard were written for: an unknown
	// daemon id publishes nothing and originates nothing.

	_, upstreamURLExplicit := os.LookupEnv("BOSSD_ORCHESTRATOR_URL")
	if cfg := resolveUpstreamConfig(); cfg != nil {
		// Pin daemon_id to a UUID persisted under the data dir (not the
		// rotating hostname) so a hostname change doesn't orphan the old
		// id's rows in the orchestrator read model. BOSSD_DAEMON_ID still
		// wins when set; hostname remains the last-resort fallback. The same
		// call swaps cfg.Hostname for the display name config.DaemonDisplayName
		// and config.DefaultDisplayHostname derive (BOS-662, BOS-1226) —
		// presentation only, and applied after the real hostname has been
		// handed to identity resolution.
		if idErr := resolveDaemonIdentity(cfg, w.settings, os.Getenv, w.appDataDir); idErr != nil {
			log.Warn().Err(idErr).Str("daemon_id", cfg.DaemonID).Msg("stable daemon id unavailable; using fallback")
		}
		w.persistedDaemonID = cfg.DaemonID
		exportReviewAppURL(cfg.OrchestratorURL)
		w.usageShare = rotation.NewUsageShare(w.publishUsageReport, w.settings.ManagedAccounts.UsageStalenessWindow())
		// EGRESS: a broadcast issued here whose audience reaches beyond this
		// daemon rides the reverse stream to bosso for routing. The bus is
		// drop-oldest, so this is best-effort by construction — the send path's
		// contract is that a publish failure never fails the RPC or the local
		// deliveries.
		w.broadcastEgress = upstream.NewBroadcastEgressPublisher(w.streamBus)

		httpClient, identityKey, err := newSignedUpstreamHTTPClient(cfg)
		if err != nil {
			log.Error().Err(err).Msg("cannot configure upstream device signing")
			return
		}
		w.cloudRequestSigner, err = server.NewCloudRequestSigner(cfg.OrchestratorURL, identityKey)
		if err != nil {
			log.Error().Err(err).Msg("cannot configure local cloud request signing")
			return
		}
		// Every opener that sends X-Daemon-Token reads this holder. `boss logout`
		// signs it out, and the transport then sends nothing to the orchestrator.
		sessionTokenHolder := upstream.NewSessionTokenHolder("")
		httpClient.Transport = upstream.NewSignInTransport(sessionTokenHolder, httpClient.Transport)
		rosterOwner := &rosterRegistrationOwner{onRegistration: w.onRosterRegistration, onName: w.learnComputerName}
		client := bossanovav1connect.NewOrchestratorServiceClient(
			httpClient,
			cfg.OrchestratorURL,
			// Stamp the API version this daemon was built against so bosso
			// keeps us on compatible behavior after the API advances.
			connect.WithInterceptors(apiversion.ClientInterceptor(apiversion.DefaultRegistry().Current()), connect.UnaryInterceptorFunc(rosterOwner.intercept)),
		)

		// Gather repo IDs for registration.
		allRepos, err := w.repos.List(context.Background())
		if err != nil {
			log.Warn().Err(err).Msg("failed to list repos for upstream registration")
		}
		repoIDs := make([]string, 0, len(allRepos))
		for _, r := range allRepos {
			repoIDs = append(repoIDs, r.ID)
		}

		// Scope the keychain provider to cfg.OrchestratorURL so the stored
		// Bossanova Cloud login is sent only to the matching Bossanova Cloud
		// origin. When BOSSD_USER_JWT is set, bypass the keychain so startup
		// registration, re-registration, and streams stay on the explicit JWT.
		// Empty is allowed — bosso will reject the handshake and the outer Run
		// loop will back off, but the daemon stays up in local-only mode.
		tokens, authToken := wireUpstreamTokens(cfg)

		regCtx, regCancel := context.WithTimeout(context.Background(), 10*time.Second)
		sessionToken, err := upstream.Register(regCtx, client, cfg.DaemonID, cfg.Hostname, authToken, repoIDs, identityKey)
		regCancel()
		if errors.Is(err, upstream.ErrNotSignedIn) {
			log.Info().Str("daemon_id", cfg.DaemonID).Msg("not signed in; registering after boss login")
		} else if err != nil {
			// Non-fatal: the stream's outer Run loop sees CodeUnauthenticated
			// on its first attempt and calls reRegister, which retries with
			// whatever tokenProvider holds. After `boss login`, NotifyLogin
			// reloads the keychain so the next reRegister succeeds — no
			// daemon restart required.
			log.Warn().Err(err).Msg("upstream register failed; stream will retry via reRegister")

			// Diagnostic dump: print the register inputs and the JWT
			// claims (unverified) so it's obvious when the daemon is
			// sending an expired or wrong-client token. Access token
			// itself is not logged — just the claims.
			iss, sub, aud, expStr, jwtErr := decodeJWTClaimsForLog(authToken)
			log.Warn().
				Str("orchestrator_url", cfg.OrchestratorURL).
				Str("daemon_id", cfg.DaemonID).
				Str("hostname", cfg.Hostname).
				Bool("bossd_user_jwt_set", cfg.UserJWT != "").
				Int("token_len", len(authToken)).
				Str("boss_workos_client_id", os.Getenv("BOSS_WORKOS_CLIENT_ID")).
				Str("bosso_workos_client_id", os.Getenv("BOSSO_WORKOS_CLIENT_ID")).
				Str("jwt_iss", iss).
				Str("jwt_sub", sub).
				Str("jwt_aud", aud).
				Str("jwt_exp", expStr).
				AnErr("jwt_decode_err", jwtErr).
				Msg("upstream register diagnostic")
		} else {
			log.Info().Str("daemon_id", cfg.DaemonID).Msg("registered with orchestrator")
		}

		// Always wire up the stream pipeline, regardless of whether the
		// initial Register succeeded. When it failed, sessionToken is
		// empty and the stream's outer Run loop will see
		// CodeUnauthenticated on its first DaemonStream open, then call
		// reRegister to rotate in a fresh session_token. Combined with
		// streamAuthAdapter.NotifyLogin reloading the keychain, this
		// lets a fresh `boss login` recover bossd from a startup auth
		// failure without restarting the daemon.
		//
		// bosso expects BOTH credentials on the stream:
		//   Authorization: Bearer <WorkOS JWT>   — proves user identity
		//   X-Daemon-Token: <session_token>      — proves daemon identity
		// See services/bosso/internal/server/stream.go DaemonStream.

		// Snapshot readers pull from the bossd stores, projecting
		// to the slim pb types the snapshot expects.
		// Hydrate the observability overlay onto every snapshot session so the
		// cloud/web read model's initial state on (re)connect matches what the
		// local RPCs serve — a session already login-required at connect time
		// shows AGENT_AUTH_FAILED without waiting for the next auth transition.
		snapshotSessions := upstream.NewSessionSnapshotReader(protoSessionListerFunc(
			func(ctx context.Context) ([]*bossanovav1.Session, error) {
				pbSessions, err := w.sessionLister.ListSessions(ctx)
				if err != nil {
					return nil, err
				}
				// One shared wait for every restart-proof read the snapshot
				// starts; reads that outlast it republish when they land.
				wedgeCtx := w.wedgeActivityCache.ShareReadWait(ctx)
				for _, s := range pbSessions {
					w.hydrateSessionForStream(wedgeCtx, s)
				}
				return withoutLeft(ctx, w, pbSessions, (*bossanovav1.Session).GetId), nil
			},
		))
		// Snapshot the canonical https://<host>/<owner>/<repo> form of each
		// repo's origin URL so it matches the identifier bosso's webhook
		// dispatcher routes by (the GitHub html_url / GitLab web_url, also
		// normalized on the receiving end). Internal DB IDs would never
		// match a webhook payload. Repos without a parseable origin
		// (local-only, malformed) drop out — they can't receive webhooks
		// anyway, so leaving them out of the snapshot's repo set is
		// strictly correct.
		snapshotRepos := upstream.NewRepoSnapshotReader(func(ctx context.Context) ([]string, error) {
			rs, err := w.repos.List(ctx)
			if err != nil {
				return nil, err
			}
			out := make([]string, 0, len(rs))
			for _, r := range rs {
				canonical := vcs.NormalizeRepoURL(r.OriginURL)
				if canonical == "" {
					continue
				}
				out = append(out, canonical)
			}
			return out, nil
		})
		snapshotAgentAccounts := upstream.AgentAccountSnapshotReaderFunc(w.snapshotAgentAccounts)
		// Snapshot the daemon's live GitHub callback-interest set (distinct
		// repo_origin_url + pr_number over every non-terminal callback) so bosso
		// can reconcile which daemon to route a PR webhook to on every reconnect.
		// The repo_origin_url is the canonical https://github.com/<owner>/<repo>
		// form (callback.RepoOriginURL), matching the repo snapshot above and the
		// identifier bosso's webhook dispatcher routes by (vcs.GitHubNWO).
		snapshotInterests := upstream.NewCallbackInterestReader(func(ctx context.Context) ([]*bossanovav1.CallbackInterest, error) {
			return callback.DeriveInterests(ctx, w.githubCallbacks)
		})
		snapshotChats := upstream.NewChatSnapshotReader(func(ctx context.Context) ([]*bossanovav1.AgentChatMetadata, error) {
			// Routable (not tmux-only): headless runs have no tmux session
			// name, so the old ListWithTmuxSession snapshot dropped them and
			// bosso's FindDaemonForChat 404'd remote send/transcript calls
			// after a reconnect that missed the create delta.
			chats, err := w.agentChats.ListRoutableChats(ctx)
			if err != nil {
				return nil, err
			}
			out := make([]*bossanovav1.AgentChatMetadata, 0, len(chats))
			for _, c := range chats {
				out = append(out, chatMetadata(c))
			}
			return withoutLeft(ctx, w, out, (*bossanovav1.AgentChatMetadata).GetSessionId), nil
		})
		snapshotStatuses := upstream.NewStatusSnapshotReader(func(ctx context.Context) ([]*bossanovav1.ChatStatusEntry, error) {
			// Walk the tracker's current (non-stale) entries so a
			// freshly-connected orchestrator inherits per-chat
			// status without waiting for the next transition. The
			// Tracker.Update hook suppresses no-op heartbeats, so
			// long-lived "working" chats that haven't transitioned
			// since the daemon's last connect would otherwise be
			// invisible to bosso (and the web UI) until they next
			// change state.
			entries := w.chatStatusTracker.Snapshot()
			out := make([]*bossanovav1.ChatStatusEntry, 0, len(entries))
			for agentSessionID, e := range entries {
				st, reason := status.PromoteWaiting(e.Status, w.chatStatusTracker.Waiting(agentSessionID))
				out = append(out, &bossanovav1.ChatStatusEntry{
					AgentSessionId: agentSessionID,
					Status:         st,
					WaitingReason:  reason,
					LastOutputAt:   timestamppb.New(e.LastOutputAt),
				})
			}
			return out, nil
		})

		// Command adapters delegate back to the existing
		// lifecycle/store surfaces.
		cmdHandler := &upstream.CommandHandlerAdapter{
			AccountSync:    w.accountSync,
			CredentialSync: credentialCommandForwarder{w: w},
			Lifecycle:      w.lifecycle,
			Sessions:       sessionGetterAdapter{sessions: w.sessions},
			// INGRESS (BOS-558): a broadcast bosso routed here from another
			// daemon becomes LOCAL delivery rows. It goes through the SAME store,
			// resolver and Sender the SendBroadcast RPC uses — reusing the values
			// built above rather than constructing new ones is what makes "no
			// second delivery path" structural: the existing worker drains the
			// rows with no knowledge they arrived from elsewhere.
			//
			// cfg.DaemonID (the persisted id resolved just above) backs the loop
			// guard that drops a command this daemon originated. The Ingress
			// deliberately holds no egress publisher — see its file comment.
			Broadcasts: broadcast.NewIngress(
				w.broadcasts,
				broadcast.NewSender(w.broadcasts, w.broadcastResolver, log.Logger).WithWaker(w.broadcastWake),
				w.persistedDaemonID,
				nil, // time.Now
				log.Logger,
			),
			// BOS-1418: inbound trigger launches. Creator is wired post-hoc
			// with the server (below), like Waker and Commands. The budget is
			// the worst legitimate create: a full wait for the per-target start
			// lock followed by a full bootstrap.
			Triggers: &upstream.TriggerSessionLauncher{
				Launches: w.triggerLaunches,
				Repos:    w.repos,
				Logger:   log.Logger,
				Budget:   session.TargetStartLockTimeout + session.BootstrapTimeout,
			},
			// BOS-1467: trigger gate scripts. Like the cron gate, a trigger
			// gate receives only the scoped proof model key.
			TriggerGates: &upstream.TriggerGateRunner{
				Repos:    w.repos,
				ProofEnv: w.proofEnv,
				GateEnv: func(r upstream.ProofResolver, repo *models.Repo) (string, []string) {
					return proofenv.GateEnvFor(r, repo)
				},
				Logger: log.Logger,
			},
			OnCompletion: func(ctx context.Context, sessionID string) {
				if w.orchestrator != nil {
					w.orchestrator.HandleSessionCompleted(ctx, sessionID, domain.TaskMappingStatusFailed)
				}
			},
		}
		// Surface the adapter to the outer scope so we can attach
		// the chat-waker once srv exists. Keeping the assignment here
		// (rather than inside StreamClient construction) keeps the
		// happy path uncluttered when no orchestrator is configured.
		w.cmdHandlerStream = cmdHandler

		// Attacher bridges to claude.Runner's subscribe/history.
		attacher := &upstream.SessionAttacherAdapter{
			Sessions: attachLookupAdapter{sessions: w.sessions},
			Agent:    claudeAttachAdapter{runner: w.agentRunner},
			Logger:   log.Logger,
		}

		// Shared auth state: when the stored refresh token can no longer
		// be exchanged — WorkOS rejected it, or the exchange outcome could
		// never be confirmed (BOS-659) — the opener flips this to
		// NeedsLogin and both Run loops pause until NotifyLogin clears it
		// after a fresh `boss login`. Without this, the daemon tight-loops
		// on an unusable credential indefinitely. The registrar below flips
		// it too when bosso refuses the daemon as removed.
		authState := upstream.NewAuthState()
		// register self-heals from a stale or missing session_token
		// (another bossd with the same daemon_id rotated it via UPSERT,
		// bosso's daemons row was cleared, OR the initial Register at
		// startup failed). The Run loop calls it, through the registrar,
		// after a CodeUnauthenticated handshake; we re-use the fresh JWT
		// path from startup (tokenProvider auto-refreshes inside the
		// opener) and gather repoIDs each call so a repo set that changed
		// since startup is reflected. The registrar serializes token
		// issuance across the stream and snapshot-publisher recovery paths
		// because bosso keeps one current session_token per daemon_id.
		register := func(ctx context.Context) (string, error) {
			currentRepos, err := w.repos.List(ctx)
			if err != nil {
				log.Warn().Err(err).Msg("reRegister: repos.List failed; proceeding with empty set")
				currentRepos = nil
			}
			ids := make([]string, 0, len(currentRepos))
			for _, r := range currentRepos {
				ids = append(ids, r.ID)
			}
			jwt := upstream.RegisterJWT(tokens.provider, cfg)
			regCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
			defer cancel()
			signedInAs := sessionTokenHolder.Session()
			tok, err := upstream.Register(regCtx, client, cfg.DaemonID, cfg.Hostname, jwt, ids, identityKey)
			if err != nil {
				return "", err
			}
			if tok != "" && !sessionTokenHolder.SetForSession(signedInAs, tok) {
				return "", upstream.ErrSignedOut
			}
			return tok, nil
		}
		registrar := upstream.NewRegistrar(register, authState, log.Logger)
		reRegister := registrar.Reregister

		// Shared session_token holder: every opener that sends
		// X-Daemon-Token reads from this so a re-register-driven
		// rotation fans out to all of them. When initial Register
		// failed, sessionToken is "" — the first stream open will be
		// rejected, reRegister fires, and the holder is populated.
		sessionTokenHolder.Set(sessionToken)
		w.wireCredentialDistribution(cfg, client, sessionTokenHolder, identityKey, authToken)
		// The orchestrator mints proof view links only for a user scope.
		w.hostedProofViews = hostedProofViewClient{rpc: client, userToken: tokens.userToken}
		w.wireViewerApprovals(httpClient, cfg.OrchestratorURL, sessionTokenHolder.Get, identityKey)
		// BOS-376: positive terminal-liveness signal shared by the
		// TerminalStream reader (sets it healthy on TerminalReady) and its
		// Run-loop watchdog (escalates to a forced paired re-register when a
		// run of ready-timeouts shows the stream is alive but bound to the
		// wrong bosso pod after a deploy).
		//
		// Deploy-ordering note: the readiness gate is unconditional here by
		// design — an old bosso and a new-bosso-but-wrongly-bound stream are
		// indistinguishable (both send no TerminalReady), so the daemon must
		// treat "no ready" as unhealthy for cross-pod-split detection to work
		// at all, and the ticket asks for unbounded self-heal ("instigate
		// restart until they know that they are connected"). The one cost is a
		// version skew where a NEWER daemon runs against an OLDER bosso that
		// predates WithTerminalLiveness: that bosso never sends TerminalReady,
		// so the daemon will churn its terminal stream (and periodically force
		// a DaemonStream re-register). bosso's liveness is server-side and
		// additive and ships from the same monorepo commit, so it deploys
		// ahead of any released daemon; the skew direction is a dogfooding-only
		// state the operator controls (run a matching-or-older daemon against
		// deployed bosso). See the plan's Open Questions.
		terminalHealth := upstream.NewTerminalHealth()
		// creatorAdapter drives the daemon's StreamCreateSession core for
		// reverse-stream CreateSessionCommands. Server is wired post-hoc
		// (after srv.New, below) — same pattern as cmdHandlerStream.Waker.
		w.creatorAdapter = &upstream.SessionCreatorAdapter{Logger: log.Logger}
		// webhookHealth lets the GitHub pollers drop to a slow safety-net
		// interval for repos whose webhooks reach this daemon over the stream.
		// It reads streamClient lazily: the closure runs only after the stream
		// is up, by which point the assignment below has happened.
		webhookHealth := upstream.NewWebhookHealth(func() (time.Time, bool) {
			if w.streamClient == nil {
				return time.Time{}, false
			}
			return w.streamClient.StreamOpenSince()
		})
		w.poller.SetWebhookHealth(webhookHealth)
		w.cronScheduler.SetWebhookHealth(webhookHealth)
		w.displayPoller.SetWebhookHealth(webhookHealth)
		w.changeProbe.SetWebhookHealth(webhookHealth)
		w.callbackEvaluator.SetWebhookHealth(webhookHealth)
		w.ghProvider.SetWebhookHealth(webhookHealth)
		w.prWaits.SetWebhookHealth(webhookHealth)
		w.webhookEvidence = webhookHealth
		targets := upstreamTargets{repos: w.repos, sessions: w.sessions, chats: w.agentChats, cronJobs: w.cronJobs, notes: w.notes, callbacks: w.githubCallbacks, identities: repoidentity.New(w.ghProvider, log.Logger)}
		cloudControl := upstream.NewCloudControlPolicy(log.Logger)
		cloudControl.RepoIdentities = targets
		rosterApprovals := w.wireDeviceRoster(cfg, client, sessionTokenHolder.Get, tokens.userToken, identityKey, rosterOwner.Get)
		w.wireOrganizationRoster(cfg, client, sessionTokenHolder.Get, tokens.provider, authToken, rosterOwner.Get)
		w.wireContentKeys(client, sessionTokenHolder.Get, tokens.userToken, rosterOwner.Get, identityKey, cfg.DaemonID, cfg.OrchestratorURL)
		w.peerRelay = peerRelay{client: client, token: sessionTokenHolder.Get}
		if w.credentialSync != nil && w.contentKeys != nil {
			w.credentialSync.remote.ContentKeys = w.contentKeys
		}
		terminalSealing := w.terminalSealingConfig(cfg.DaemonID, identityKey, rosterApprovals)
		var rosterNotifications upstream.DeviceRosterNotifications
		if w.deviceRoster != nil {
			rosterNotifications = w.deviceRoster
		}
		var sessionKeys upstream.SessionContentKeys
		if w.contentKeys != nil {
			sessionKeys = w.contentKeys
			cmdHandler.Triggers.ContentKeys = w.contentKeys
			cmdHandler.TriggerGates.ContentKeys = w.contentKeys
		}
		redialer, _ := httpClient.Transport.(interface{ Redial() })
		w.streamClient = upstream.NewStreamClient(upstream.StreamClientConfig{
			DeviceRoster:             rosterNotifications,
			OrganizationRoster:       w.organizationRoster,
			Redialer:                 redialer,
			CloudControl:             cloudControl,
			ContentKeys:              sessionKeys,
			ViewerCommands:           upstream.NewViewerCommandVerifier(w.commandSigningKeys(), w.viewerCommandNonces, cfg.DaemonID, nil),
			ProofPageKeys:            upstream.ProofPageKeyConfig{IdentityKey: identityKey, Sessions: w.sessions, Links: w.proofPageLinks, SealingKeys: terminalSealing.Approvals},
			TargetObjects:            targets,
			TerminalSealingSupported: terminalSealing.IsAvailable(),
			ChatAttachmentSupported:  w.chatUploadMgr != nil,
			Client:                   client,
			AuthToken:                authToken,          // WorkOS JWT → Authorization header
			SessionToken:             sessionTokenHolder, // daemon token → X-Daemon-Token header
			DaemonID:                 cfg.DaemonID,
			Hostname:                 cfg.Hostname,
			Stores: upstream.StreamStores{
				Sessions:      snapshotSessions,
				Chats:         snapshotChats,
				Repos:         snapshotRepos,
				Statuses:      snapshotStatuses,
				Interests:     snapshotInterests,
				AgentAccounts: snapshotAgentAccounts,
			},
			Events:         w.streamBus,
			TokenProvider:  tokens.provider,
			CommandHandler: cmdHandler,
			DaemonSettings: cmdHandler,
			AddedAgents:    func() upstream.AddedAgentServer { return cmdHandler.AddedAgents },
			Software:       func() upstream.SoftwareServer { return cmdHandler.Software },
			AgentSignIn:    func() upstream.AgentSignInServer { return cmdHandler.AgentSignIn },
			UsageShare:     w.usageShare,
			UsageRecorder: sharedUsageCooldownRecorder{
				store: w.accounts, logger: log.Logger, now: time.Now,
				staleness: w.settings.ManagedAccounts.UsageStalenessWindow(),
			},
			Webhooks: upstream.NewWebhookDispatcher(w.displayPoller, log.Logger).
				WithCloudControl(cloudControl).
				WithWebhookTargets(targets).
				WithEvaluator(w.callbackEvaluator).
				WithVerifyEvents(verifyevent.New(w.repos, w.cronJobs, w.callbackEvaluator, proofenvkeyring.New(log.Logger), log.Logger).WithGHUsage(w.ghUsageShim)).
				WithReadInvalidator(w.ghProvider).
				WithPRWaiters(w.prWaits).
				WithPRPoller(w.poller).
				WithBaseMoves(w.displayPoller).
				WithWebhookHealth(webhookHealth),
			Attacher:   attacher,
			Creator:    w.creatorAdapter,
			ReRegister: reRegister,
			AuthState:  authState,
			// Every DaemonStream registration builds a fresh DaemonState
			// on bosso, stranding any terminal sender bound to the prior
			// state (2026-07-11 incident). Cycle the TerminalStream so its
			// sender rebinds to the current state. terminalStreamClient is
			// assigned just below; CycleStream is nil-safe and no
			// handshake can complete before the Run loops start.
			OnHandshake:  w.onUpstreamHandshake,
			ComputerName: w.computerName,
			Logger:       log.Logger,
		})
		// Periodic read-model reconciliation. The bidi DaemonStream is the
		// primary feed, but delta delivery is best-effort (forwardEvent drops
		// deltas on reconnect) and not every delete path publishes, so a
		// long-lived stream's read model drifts — deleted sessions linger as
		// phantom rows in the web until the daemon reconnects and re-snapshots.
		// A periodic full-snapshot re-publish reconciles the read model via
		// ReplaceDaemonSessions. It is unary (transport-agnostic), so it works
		// even where the bidi stream is half-duplexed by an intermediary.
		if !snapshotReconcileDisabled(os.Getenv) {
			// Steady state: gentle cadence, and MUST NOT close the live
			// stream's idle connections (they share the HTTP client).
			interval := steadyStateSnapshotInterval
			closeIdle := func() {}
			if upstreamURLExplicit && snapshotFallbackEnabled(os.Getenv) {
				// Break-glass: the bidi stream can't be carried at all, so the
				// publisher is the SOLE feed — publish aggressively and reclaim
				// idle connections (no long-lived stream to disrupt).
				interval = snapshotFallbackInterval
				closeIdle = httpClient.CloseIdleConnections
			}
			w.snapshotPublisher = func(ctx context.Context) {
				runSnapshotPublisher(ctx, client, sessionTokenHolder, upstream.StreamStores{
					Sessions:      snapshotSessions,
					Chats:         snapshotChats,
					Repos:         snapshotRepos,
					Statuses:      snapshotStatuses,
					Interests:     snapshotInterests,
					AgentAccounts: snapshotAgentAccounts,
				}, cfg.DaemonID, cfg.Hostname, reRegister, closeIdle, interval, cloudControl, targets, sessionKeys, log.Logger)
			}
		}

		// Note cloud sync (BOS-1435): the same orchestrator client, daemon
		// session token holder and re-register self-heal the snapshot
		// publisher uses. Started on streamCtx below and nudged by the note
		// server after every successful write.
		var noteSyncKeys notesync.ContentKeys
		if w.contentKeys != nil {
			noteSyncKeys = w.contentKeys
		}
		w.noteSyncWorker = notesync.New(notesync.Config{
			Store:       w.noteSyncStates,
			Repos:       notesync.RepoStoreOrigins{Repos: w.repos},
			Client:      client,
			Tokens:      sessionTokenHolder,
			ContentKeys: noteSyncKeys,
			ReRegister:  reRegister,
			Logger:      log.Logger.With().Str("component", "note-sync").Logger(),
		})

		// GitHub App installation tokens (BOS-2264): the same client, session
		// token holder and re-register self-heal as note sync. A logout or a
		// rejected refresh token (authState) stops minting and serving them.
		w.githubCredentials = ghtoken.New(ghtoken.Config{
			Client:     githubInstallationTokenClient{rpc: client},
			Tokens:     sessionTokenHolder,
			ReRegister: reRegister,
			NeedsLogin: authState.NeedsLogin,
			Repos:      w.repos,
			Logger:     log.Logger.With().Str("component", "github-credentials").Logger(),
		})
		// The GitHub adapter's reads, and its status posts when the token
		// allows, run on each repo's installation pool (BOS-2265). A
		// local-only daemon attaches nothing, so every call stays on the
		// user's gh login.
		w.ghProvider.SetInstallationTokens(installationTokenSource{src: w.githubCredentials})

		authAdapter := &streamAuthAdapter{
			orchestratorURL: cfg.OrchestratorURL,
			streamClient:    w.streamClient,
			tokenProvider:   tokens.reloader,
			authState:       authState,
			logger:          log.Logger,
			// Read-only sources for the GetAuthState diagnostic. The stream
			// client owns the wedge clock; the holder owns "when did this
			// process last successfully register".
			streamAuth:    w.streamClient,
			sessionTokens: sessionTokenHolder,
			// Signs the revocation a logout sends, like every other request.
			identityKey: identityKey,
			// Proactive login-triggered register. Same registrar the reactive
			// Run-loop path uses, so both serialize on it and write the one
			// shared sessionTokenHolder — login and auth-failure recovery can
			// never double-register or fight each other. Only a login lifts
			// a removal the registrar remembers.
			reRegister: registrar.RegisterAfterLogin,
			takePlace:  registrar.RegisterTakingPlace,
			// A logout or a fresh login (possibly another account) drops
			// every cached installation token.
			githubCredentials: w.githubCredentials,
		}
		w.authNotifier = authAdapter
		// A nil *streamAuthAdapter stored in the AuthStateReporter INTERFACE is
		// non-nil AS an interface, so the handler's `s.authStateReporter == nil`
		// local-only check would wave it through and call straight into a nil
		// pointer — a panic inside the very diagnostic used to explain a wedged
		// daemon. The composite literal above can never be nil, so there is no
		// guard to write here; the defence that actually holds is AuthState's
		// own nil-receiver guard, which returns the zero state instead of
		// dereferencing. Keep that guard if this assignment ever moves behind a
		// constructor that can return nil.
		w.authStateReporter = authAdapter

		// TerminalStream is a sibling of DaemonStream — separate bidi
		// for keystroke / data-chunk traffic so it cannot starve
		// control-plane commands. Reuses the SAME orchestrator client,
		// AuthToken, sessionTokenHolder, TokenProvider, and AuthState so
		// a re-register-driven session_token rotation or a re-login
		// pause fans out to both streams. Idle until bosso pushes the
		// first attach.
		w.terminalStreamClient = upstream.NewTerminalStreamClient(upstream.TerminalStreamClientConfig{
			CloudControl:  cloudControl,
			TargetObjects: targets,
			Sealing:       terminalSealing,
			Client:        client,
			AuthToken:     authToken,
			SessionToken:  sessionTokenHolder,
			TokenProvider: tokens.provider,
			AuthState:     authState,
			// A refused machine dials at the stream's slow pace.
			IsOverMachineLimit: w.streamClient.IsOverMachineLimit,
			TmuxClient:         w.tmuxClient,
			AttachFactory: func(ctx context.Context, cfg upstream.AttachConfig) (upstream.TerminalAttach, error) {
				return tmux.NewTerminalAttach(ctx, tmux.AttachConfig{ReadOnly: cfg.ReadOnly, IgnoreSize: cfg.IgnoreSize, AttachID: cfg.AttachID, SessionName: cfg.SessionName, Cols: cfg.Cols, Rows: cfg.Rows, Logger: cfg.Logger, TmuxClient: w.tmuxClient})
			},
			Chats: upstream.NewChatStoreLookup(w.agentChats),
			// BOS-661: the streamed chat-upload receiver. Nil when the
			// upload directory could not be created, which leaves every
			// upload frame answered with a permanent rejection.
			Uploads: w.chatUploadManager,
			// BOS-376 self-heal wiring. Health is the positive-liveness
			// signal; ReRegister + CloseIdle are the watchdog's paired
			// re-dial hooks. reRegister rotates the DaemonStream session
			// token and streamClient.Reconnect() wakes its Run loop, then
			// httpClient.CloseIdleConnections drops pooled HTTP/2
			// connections so the next dial of BOTH reverse streams lands on
			// one fresh connection and co-locates on a single bosso pod.
			Health:     terminalHealth,
			ReRegister: w.repairTerminalStream(reRegister),
			CloseIdle:  httpClient.CloseIdleConnections,
			Logger:     log.Logger,
		})
	}

}

// repairTerminalStream is the terminal watchdog's forced re-dial: rotate the
// DaemonStream session token and wake the stream loop.
func (w *daemonWiring) repairTerminalStream(reRegister upstream.ReRegisterFunc) func(context.Context) {
	return func(ctx context.Context) {
		// A refused machine has no terminal stream to repair, and waking the
		// stream loop would cut its slow retry short.
		if w.streamClient.IsOverMachineLimit() {
			return
		}
		if _, err := reRegister(ctx); err != nil {
			log.Warn().Err(err).Msg("terminal watchdog: forced DaemonStream re-register failed")
		}
		w.streamClient.Reconnect()
	}
}

func resolveUpstreamConfig() *upstream.Config {
	cfg := upstream.ConfigFromEnv()
	if cfg == nil {
		return nil
	}
	if err := cfg.CredentialRefusal(); err != nil {
		log.Error().
			Err(err).
			Str("orchestrator_origin", cloudorigin.OriginString(cfg.OrchestratorURL)).
			Msg("upstream disabled; running local-only")
		return nil
	}
	return cfg
}

type upstreamTokenWiring struct {
	provider  upstream.TokenProvider
	reloader  authTokenReloader
	userToken func() string
}

func wireUpstreamTokens(cfg *upstream.Config) (upstreamTokenWiring, string) {
	if cfg.UserJWT != "" {
		return upstreamTokenWiring{
			userToken: func() string { return cfg.UserJWT },
		}, cfg.UserJWT
	}
	tokenProvider := upstream.NewKeychainTokenProvider()
	tokenProvider.SetOrchestratorScope(cfg.OrchestratorURL)
	// Give the provider the daemon logger so its credential-state
	// transition warning lands in bossd's log. Without this the provider
	// is silent by construction, which is how a daemon reloaded from an
	// already-marked record started up looking healthy (BOS-942).
	tokenProvider.SetLogger(log.Logger)
	refreshTokenAtStartup(tokenProvider)
	return upstreamTokenWiring{
		provider:  tokenProvider,
		reloader:  tokenProvider,
		userToken: userTokenOr(tokenProvider.Token, cfg.UserJWT),
	}, upstream.RegisterJWT(tokenProvider, cfg)
}

type startupRefresher interface {
	ExpiresAt() time.Time
	NeedsStartupRefresh() bool
	Refresh(ctx context.Context) (string, error)
}

func refreshTokenAtStartup(tokenProvider startupRefresher) {
	exp := tokenProvider.ExpiresAt()
	if (!exp.IsZero() && time.Until(exp) < 60*time.Second) || tokenProvider.NeedsStartupRefresh() {
		refreshCtx, refreshCancel := context.WithTimeout(
			log.Logger.WithContext(context.Background()), 10*time.Second)
		if _, err := tokenProvider.Refresh(refreshCtx); err != nil {
			log.Warn().Err(err).Msg("proactive token refresh before register failed")
		}
		refreshCancel()
	}
}

func (w *daemonWiring) snapshotAgentAccounts(ctx context.Context) ([]*bossanovav1.AgentAccount, error) {
	accounts, err := w.accounts.List(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]*bossanovav1.AgentAccount, 0, len(accounts))
	for _, account := range accounts {
		// Third-party profile accounts are reported like any other: only the
		// registry row (provider, label, status) reaches bosso. Their credential
		// reaches a peer only as an end-to-end encrypted blob of its own kind
		// that a daemon without profile support cannot open.
		out = append(out, server.AgentAccountMetadata(account, w.credentialDevices.Readiness()))
	}
	return out, nil
}

func (w *daemonWiring) publishUsageReport(_ context.Context, accountID string, usage *domain.UsageSnapshot, until time.Time) {
	report := &bossanovav1.AgentAccountUsageReport{LocalAgentAccountId: accountID,
		Usage: server.AgentAccountMetadata(&domain.AgentAccount{Usage: usage}, w.credentialDevices.Readiness()).GetUsage()}
	if !until.IsZero() {
		report.ThrottledUntilAt = timestamppb.New(until)
	}
	w.streamBus.Publish(upstream.StreamEvent{AgentAccountUsageReport: report})
}
