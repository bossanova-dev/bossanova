package main

import (
	"context"

	"github.com/rs/zerolog/log"

	bossanovav1 "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/kit/config"
	"github.com/recurser/bossalib/models"

	"github.com/recurser/bossd/api/upstream"
	"github.com/recurser/bossd/internal/adapter/hostload"
	"github.com/recurser/bossd/internal/adapter/proofenvkeyring"
	cronpkg "github.com/recurser/bossd/internal/cron"
	"github.com/recurser/bossd/internal/domain"
	"github.com/recurser/bossd/internal/domain/questionsignal"
	"github.com/recurser/bossd/internal/plugin"
	"github.com/recurser/bossd/internal/session"
	"github.com/recurser/bossd/internal/status"
	"github.com/recurser/bossd/internal/taskorchestrator"
)

func (w *daemonWiring) wireTaskWorkers() {
	// --- Task Orchestrator ---

	// Warn if tmux is not available — interactive sessions will fail at attach
	// time, and cron fires will record fire_failed (cron-spawned sessions are
	// hosted in tmux with no headless fallback).
	if !w.tmuxClient.Available(context.Background()) {
		log.Warn().Msg("tmux is not installed or not in PATH; interactive sessions will not work, and cron fires will record fire_failed")
	}

	defaultAgent := func() string {
		loaded, err := config.Load()
		if err != nil {
			log.Warn().Err(err).Msg("load config for orchestrated session default agent")
			return w.settings.DefaultAgent
		}
		return loaded.DefaultAgent
	}

	w.sessionCreator = taskorchestrator.NewSessionCreatorWithAgentAccountResolver(w.sessions, w.lifecycle, defaultAgent, w.livenessChecker, func(_ context.Context, sessionID string) {
		// Propagate cleanup of a half-started session so it doesn't linger
		// as a phantom row in the web read model until the daemon reconnects.
		w.streamBus.Publish(upstream.StreamEvent{
			Session: &upstream.SessionEvent{
				Kind:    bossanovav1.SessionDelta_KIND_DELETED,
				Session: &bossanovav1.Session{Id: sessionID},
			},
		})
	}, w.accountResolver, log.Logger, taskorchestrator.WithRepoSubagentBinder(w.repoSubagentBinder()))
	w.orchestrator = taskorchestrator.New(
		w.pluginHost, w.repos, w.taskMappings, w.sessionCreator, w.ghProvider,
		w.worktrees, w.livenessChecker, taskorchestrator.DefaultPollInterval, log.Logger,
	)

	w.orchestrator.SetDependabotGate(w.checkPolicy, w.worktrees)
	w.orchestrator.SetFactoryRepoChecker(w.factoryRepoChecker)
	w.orchestrator.SetRepairActivity(w.repairLease)

	// --- Cron Scheduler ---

	// cronActivity is shared by BOTH the scheduler's overlap suppression and the
	// server's cron STATUS derivation (BOS-332), so the TUI STATUS column and the
	// scheduler agree on "is this run still active" from one source of truth.
	w.cronActivity = session.NewCronActivityChecker(w.agentLogsDir, w.livenessChecker)
	// The adapter uses the same lifecycle stop and queue notification as the RPC.
	cronCanceller := cronpkg.RunCancellerFunc(func(ctx context.Context, id string) error {
		if err := w.lifecycle.StopSession(ctx, id); err != nil {
			return err
		}
		w.orchestrator.HandleSessionCompleted(ctx, id, domain.TaskMappingStatusFailed)
		return nil
	})
	var _ cronpkg.RunCanceller = cronCanceller
	w.cronScheduler = cronpkg.New(cronpkg.Config{
		Store:      w.cronJobs,
		Sessions:   w.sessions,
		Repos:      w.repos,
		Creator:    w.sessionCreator,
		Activity:   w.cronActivity,
		Canceller:  cronCanceller,
		SystemLoad: hostload.Read,
		// Cron gates receive only the scoped proof model key, never the upload token.
		GateProofEnv: proofenvkeyring.New(log.Logger),
		// Scheduled fires leave the daemon token's GitHub quota floor for verify.
		Quota: w.ghProvider,
		AgentLogin: newAgentLoginChecker(
			defaultAgent,
			func(name string) plugin.AgentRunner {
				if w.pluginHost == nil {
					return nil
				}
				return w.pluginHost.AgentRunnerByName(name)
			},
			w.accountResolver,
			nil,
		),
		GHUsage: w.ghUsageShim,
		// A cron that keeps failing before a session exists leaves a note, and
		// a start the provider refused fails the account it ran on.
		Notes:            w.notes,
		AgentAccountAuth: cronAgentAccountAuthFailures{accounts: w.accounts},
		// A job that targets a chat posts into it instead of starting a session.
		Chats:        w.agentChats,
		ChatActivity: cronChatActivity(w.chatStatusTracker),
		Logger:       log.Logger,
		Telemetry:    w.telemetryClient,
	})
	// NOTE: cronScheduler.Start is intentionally deferred until after the hook
	// server is bound and lifecycle.SetHookPort has run (below). A tick that
	// fires before the port is set would have its session rejected by
	// StartSession (hookPort == 0) and be recorded as fire_failed, which is most
	// likely right after a restart that lands near a scheduled tick.

	// Wire the orchestrator as the completion notifier for the dispatcher
	// display poller, and server so terminal session states unblock the per-repo task queue.
	w.dispatcher.SetCompletionNotifier(w.orchestrator)
	w.displayPoller.SetCompletionNotifier(w.orchestrator)

	// --- Tmux Status Poller ---

	// questionSignals is the structured "a question is pending" store (BOS-485),
	// shared between the poller (reads/clears it to drive CHAT_STATUS_QUESTION)
	// and the hook server (writes it when the agent's Notification hook fires).
	// One instance so both sides see the same records.
	w.questionSignals = questionsignal.NewStore(questionsignal.DefaultTTL)

	w.tmuxStatusPoller = status.NewTmuxStatusPoller(w.chatStatusTracker, w.agentChats, w.sessions, w.tmuxClient, w.agentClients, log.Logger)
	w.tmuxStatusPoller.SetQuestionSignals(w.questionSignals)
	w.tmuxStatusPoller.SetAgentRunStore(w.agentRuns)
	// BOS-667: per-phase stall thresholds come from settings.json so an operator
	// with an unusually slow tool step can widen them without a rebuild. Zero /
	// absent values fall back to the built-in defaults inside SetStallThresholds
	// rather than firing instantly, so an untouched settings.json is safe.
	w.tmuxStatusPoller.SetStallThresholds(
		w.settings.StallDetection.AwaitingModelThreshold(),
		w.settings.StallDetection.ExecutingToolThreshold(),
	)
	w.lifecycle.SetQuestionSignals(w.questionSignals)

}

// repoSubagentBinder gives task-created sessions their repo's default subagent
// pool through the daemon server's pool checks. The server is built after the
// task workers, so the binder reads it through subagentPoolServer; before it is
// published (and never after) sessions are left on the main agent's pool.
func (w *daemonWiring) repoSubagentBinder() taskorchestrator.RepoSubagentBinderFunc {
	return taskorchestrator.RepoSubagentBinderFunc(func(ctx context.Context, repoID, agentName, mainAccountID, model string) models.SubagentBinding {
		srv := w.subagentPoolServer.Load()
		if srv == nil {
			return models.SubagentBinding{}
		}
		return srv.DefaultSubagentBinding(ctx, repoID, agentName, mainAccountID, model)
	})
}
