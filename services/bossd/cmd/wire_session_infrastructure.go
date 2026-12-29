package main

import (
	"context"
	"fmt"
	"os"
	"time"

	bossanovav1 "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/kit/buildinfo"
	"github.com/recurser/bossalib/kit/config"
	"github.com/recurser/bossalib/kit/errortrack"
	bossalog "github.com/recurser/bossalib/kit/log"
	"github.com/recurser/bossalib/kit/vcs"
	"github.com/recurser/bossalib/models"
	"github.com/rs/zerolog/log"

	server "github.com/recurser/bossd/api/daemon"
	"github.com/recurser/bossd/api/upstream"
	gitpkg "github.com/recurser/bossd/internal/adapter/git"
	"github.com/recurser/bossd/internal/adapter/github"
	"github.com/recurser/bossd/internal/adapter/tmux"
	"github.com/recurser/bossd/internal/callback"
	"github.com/recurser/bossd/internal/evidence"
	"github.com/recurser/bossd/internal/ghusage"
	"github.com/recurser/bossd/internal/prstack"
	"github.com/recurser/bossd/internal/prstate"
	"github.com/recurser/bossd/internal/session"
	"github.com/recurser/bossd/internal/session/checkpolicy"
	"github.com/recurser/bossd/internal/verifyjob"
)

func (w *daemonWiring) wireSessionInfrastructure() error {
	// --- Lifecycle ---

	w.worktrees = gitpkg.NewManager(log.Logger)
	// Run repo setup scripts through the user's login shell so per-project
	// version-manager shims (nodenv/asdf/…) are on PATH — otherwise the daemon's
	// restricted PATH can't find pnpm and worktree dependency/hook install
	// silently skips, leaving cron worktrees dependency-free.
	w.worktrees.LoginShell = w.settings.LoginShell
	// Every session this client creates carries BOSS_DAEMON_ID, which is the
	// only thing that lets the reaper tell its own orphans from a peer
	// daemon's panes on a shared host.
	// The two composer-readiness budgets come from settings.json (BOS-893) via
	// accessors that supply the defaults and clamp the send path, so the tmux
	// package never has to import config to carry two integers. They are passed
	// unconditionally: an unset block yields the same defaults the package
	// already holds, which the drift guard in the tmux tests keeps in step.
	w.tmuxClient = tmux.NewClient(
		tmux.WithDaemonID(w.tmuxDaemonID),
		tmux.WithSessionStartReadyDeadline(w.settings.TmuxDelivery.SessionStartReadyDeadline()),
		tmux.WithSendReadyDeadline(w.settings.TmuxDelivery.SendReadyDeadline()),
	)
	// Every GitHub call the provider sends is metered into the shared usage
	// ledger, which gate and session processes append to as well. Background
	// reads stop at the cron quota floors, so the crons and the daemon's own
	// loops leave the same reserve for verify and finalize. Sent calls are paced
	// below GitHub's per-minute limit at the settings' github_pacing rates.
	w.ghUsage = ghusage.New(ghusage.Dir(w.appDataDir), log.Logger)
	w.ghProvider = github.New(log.Logger,
		github.WithUsageRecorder(w.ghUsage),
		github.WithBackgroundQuotaFloors(verifyjob.StandardQuotaFloor, verifyjob.ReserveQuotaFloor),
		github.WithCallPacing(github.CallPacing{
			CorePointsPerMinute:    w.settings.GitHubPacing.CorePointsPerMinute(),
			GraphQLPointsPerMinute: w.settings.GitHubPacing.GraphQLPointsPerMinute(),
		}),
	)
	// The gh wrapper meters the calls bossd does not make itself: cron gates
	// and the agent sessions it spawns put it first on PATH. Best-effort — a
	// wrapper that cannot be written leaves gh unmetered, never broken.
	trustedBoss := config.ResolveTrustedExecutable("boss")
	if trustedBoss == "" {
		log.Info().Msg("github usage: no trusted boss binary found; gate and session gh reads stay on the user login")
	}
	shim, shimErr := ghusage.InstallShim(ghusage.Dir(w.appDataDir), os.Getenv("PATH"), ghusage.WithReadCredentialHelper(trustedBoss))
	switch {
	case shimErr != nil:
		log.Warn().Err(shimErr).Msg("github usage: gh wrapper not installed; gate and session gh calls are not metered")
	case shim == nil:
		log.Warn().Msg("github usage: gh not found on PATH; gate and session gh calls are not metered")
	}
	w.ghUsageShim = shim
	// publishStoreSessionUpdate emits the update event for a session a daemon
	// pass wrote directly through the store. The PR-association reconcile
	// (rename to the PR title) and the tracker linker (tracker_id/tracker_url)
	// both bypass the UpdateSession RPC that would emit it, so without this
	// bosso/web keep showing stale fields until the next full snapshot.
	w.publishStoreSessionUpdate = func(ctx context.Context, sess *models.Session) {
		pbSess := server.SessionToProto(sess)
		// bosso applies session deltas as full replacements
		// (state.go applySessionDelta), so populate the joined repo
		// display name or the web UI would lose the Repo column.
		if sess.RepoID != "" {
			if r, err := w.repos.Get(ctx, sess.RepoID); err == nil && r != nil {
				pbSess.RepoDisplayName = r.DisplayName
				pbSess.RepoOriginUrl = server.CanonicalRepoOriginURL(r.OriginURL)
			}
		}
		w.hydrateSessionForStream(ctx, pbSess)
		w.streamBus.Publish(upstream.StreamEvent{
			Session: &upstream.SessionEvent{
				Kind:    bossanovav1.SessionDelta_KIND_UPDATED,
				Session: pbSess,
			},
		})
	}
	w.prAssociationResolver = session.NewPRAssociationResolver(w.sessions, w.repos, w.ghProvider, log.Logger).
		WithBranchResolver(w.worktrees).
		WithCommitSubjects(w.worktrees).
		WithCronJobs(w.cronJobs).
		WithUpdateNotifier(w.publishStoreSessionUpdate)

	// --- Dispatcher + Poller ---
	// Note: FixLoop removed - repair functionality moved to plugin

	w.dispatcher = session.NewDispatcher(w.sessions, w.repos, w.ghProvider, log.Logger)
	// Let the dispatcher poke the display tracker the instant a PR merges/closes
	// so the STATUS column flips immediately instead of waiting for the display
	// poller's next cycle.
	w.dispatcher.SetDisplayStatusSetter(w.displayTracker)
	w.poller = session.NewPoller(w.sessions, w.repos, w.ghProvider, session.DefaultPollInterval, session.DefaultPollTimeout, log.Logger)
	// Every green reader (state poller, callbacks, display, merge gate) holds a
	// head whose .boss-skills.json ci.required checks have not run (BOS-2231).
	w.checkPolicy = checkpolicy.New(w.repos, log.Logger)
	w.poller.SetRequiredChecks(w.checkPolicy)
	// One PR-state reader over the shared provider (the instance the webhook
	// dispatcher invalidates) serves GetPRState and the PR wait hub, which
	// wireUpstream attaches to the dispatcher before wireDaemon serves it.
	w.prState = prstate.NewReader(w.ghProvider, nil)
	w.prState.SetRequiredChecks(w.checkPolicy)
	w.prWaits = prstate.NewWaitHub(w.prState)
	// Both evaluate the FixingChecks release against the live repair lease
	// (BOS-2162); wireStores created w.repairLease before this runs.
	w.dispatcher.SetRepairActivity(w.repairLease)
	w.poller.SetRepairActivity(w.repairLease)
	if w.opts.onRepairLapseSeamsWired != nil {
		w.opts.onRepairLapseSeamsWired(w.repairLease != nil && w.dispatcher.HasRepairActivity() && w.poller.HasRepairActivity())
	}

	// GitHub callback evaluator (BOS-468): verifies authoritative PR/check state
	// and fires durable callbacks. Wired into the webhook dispatcher below, run
	// at startup for reconciliation, and used as the delivery worker's periodic
	// reconcile safety net.
	w.callbackEvaluator = callback.NewEvaluator(w.githubCallbacks, w.ghProvider, time.Now, log.Logger)
	w.callbackEvaluator.SetRetirer(w.callbackRetirer)
	w.callbackEvaluator.SetRequiredChecks(w.checkPolicy)
	w.callbackEvaluator.SetWake(w.callbackWake)

	// --- Settings + Display Poller ---

	w.bossEnv = config.EnvOr("BOSS_ENV", "local")
	var errortrackClose = func() {}

	if w.settings.ErrorTrackingEnabled {
		errortrackDSN := config.EnvOr("BOSSD_SENTRY_DSN", "https://f8081ecc39984438b534485cb56a7391@o4511396716871680.ingest.de.sentry.io/4511396747608144")
		close, err := errortrack.Init(errortrack.Opts{
			DSN:         errortrackDSN,
			App:         "bossd",
			Environment: w.bossEnv,
			Release:     buildinfo.Version + "-" + buildinfo.Commit,
		})
		if err != nil {
			log.Warn().Err(err).Msg("errortrack disabled")
		} else {
			errortrackClose = close
			w.pluginErrorTrackingDSN = errortrackDSN
		}
	}
	w.deferCleanup(func() { errortrackClose() })

	// Bossd-owned log dir for agent runs. Lives outside the worktree so a
	// hostile/buggy plugin can't path-traverse via symlinks. Plugin opens
	// log files here with O_NOFOLLOW (Task 7).
	//
	// An unset worktree base directory yields an empty agent-logs dir, which is
	// tolerated rather than fatal: agent logging degrades, and every consumer
	// already guards the empty case (HostServiceServer.StartAgentRun and
	// StartChatRun, Lifecycle.StartTmuxChat, agentLogIdleFor). The settings RPC
	// rejects an empty worktree_base_dir, so only a hand-edited settings.json
	// reaches this state — narrow, but it must not brick the daemon.
	w.agentLogsDir = bossalog.AgentLogsDir(w.settings.WorktreeBaseDir)
	if w.agentLogsDir == "" {
		log.Warn().Msg("no worktree base directory configured: agent logging disabled")
	} else if err := os.MkdirAll(w.agentLogsDir, 0o700); err != nil {
		return fmt.Errorf("create agent-logs dir %s: %w", w.agentLogsDir, err)
	}

	w.displayPoller = session.NewDisplayPoller(
		w.sessions, w.repos, w.ghProvider, w.displayTracker,
		w.settings.DisplayPollInterval(), log.Logger,
	)
	w.changeProbe = session.NewChangeProbe(
		w.sessions, w.repos, w.ghProvider, w.displayTracker,
		w.settings.DisplayPollInterval(), w.readChangedPR, log.Logger,
	)
	// Persist every poll's check list so `boss session checks <id>` can show
	// the daemon's view of CI history. Disk volume is bounded by poll
	// interval × active sessions and is fine for ops debugging. The same
	// store is shared with the gRPC server below so reads and writes hit
	// one instance.
	w.displayPoller.SetSnapshotStore(w.checkSnapshots)
	w.displayPoller.SetRequiredChecks(w.checkPolicy)
	// Carry the boss/build receipt forward when a session's own worktree
	// pushes on top of a receipted head (BOS-1452).
	w.displayPoller.SetReceiptCarrier(w.ghProvider, w.worktrees)
	// Keep each session's verify evidence summary (video, length, proven
	// counts) for its current PR head. The poller reports every poll; package
	// evidence documents when the reader actually reads PR comments.
	// The reader reads through the daemon's vcs.Provider, not the GitHub
	// type, so any provider's FindPRCommentsWithMarker feeds it; the contract
	// it relies on is pinned in internal/evidence/provider_contract_test.go.
	var evidenceComments vcs.Provider = w.ghProvider
	w.evidenceReader = evidence.NewReader(evidenceComments, log.Logger)
	w.displayPoller.SetEvidenceObserver(w.evidenceReader)
	// Each cycle also reads which open PRs every session's PR is stacked on,
	// from the cached open-PR snapshot and the repository's local clone.
	w.prStacks = prstack.NewDetector(w.ghProvider, w.worktrees, log.Logger)
	w.displayPoller.SetStackRefresher(w.prStacks)
	if reconciled, err := w.agentRuns.MarkOpenStopped(context.Background(), time.Now(), liveTmuxAgentSessionIDs(context.Background(), w.agentChats, w.tmuxClient)); err != nil {
		log.Warn().Err(err).Msg("failed to reconcile open agent runs")
	} else if reconciled > 0 {
		log.Info().Int64("count", reconciled).Msg("reconciled open agent runs after daemon restart")
	}

	return nil
}
