// Package cron runs scheduled prompt jobs. The scheduler loads enabled jobs
// from the CronJobStore at startup, registers each with a robfig/cron/v3
// Cron instance, and on each tick spawns a session (via the task orchestrator's
// SessionCreator) scoped to the owning cron job.
//
// Concurrency: simultaneous fires are capped by a counting semaphore (default
// 3); extra fires block until a slot frees up. Stop(ctx) drains the cron-managed
// goroutines plus any direct fire/RunNow calls before returning.
//
// Overlap policies: skip (the default) drops a fire while the last run is
// actively working; allow_concurrent fires without inspecting it;
// cancel_in_progress stops it after the gate passes, then fires. Cancellation
// requires ImplementingPlan and keeps the worktree and branch. Only the job's
// last_run_session_id is tracked; older concurrent runs are not cancelled.
// MarkFireStarted updates that pointer; finalize writes the outcome later.
//
// Limits: an allow_concurrent job may cap how many of its runs work at once
// (run_limit.go), and a job may make its scheduled fires wait for a calm
// computer (system_load.go).
package cron

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/recurser/bossd/internal/adapter/hostload"
	"github.com/recurser/bossd/internal/domain"

	"github.com/robfig/cron/v3"
	"github.com/rs/zerolog"

	"github.com/recurser/bossalib/kit/cronutil"
	"github.com/recurser/bossalib/kit/gatecmd"
	libtelemetry "github.com/recurser/bossalib/kit/telemetry"
	"github.com/recurser/bossalib/kit/trackerkey"
	"github.com/recurser/bossalib/linearurl"
	"github.com/recurser/bossalib/machine"
	"github.com/recurser/bossalib/models"
	"github.com/recurser/bossd/internal/adapter/proofenv"
	"github.com/recurser/bossd/internal/db"
	"github.com/recurser/bossd/internal/domain/repotrust"
	daemontelemetry "github.com/recurser/bossd/internal/domain/telemetry"
	"github.com/recurser/bossd/internal/ghusage"
	sessionpkg "github.com/recurser/bossd/internal/session"
	"github.com/recurser/bossd/internal/taskorchestrator"
	"github.com/recurser/bossd/internal/verifyjob"
)

// GateOptions composes the repo credentials and trusted proof overlay used by
// cron and event-driven gate runs. Callers supply output, timeout and event scope.
// Cron runs explicitly override webhook health so inherited daemon values cannot
// change their cadence, and name the GitHub quota floor the scheduler admitted
// them under (verifyjob.QuotaFloorEnv). With an installed gh wrapper, every
// run's gh calls are metered into the usage ledger as cron:<job name>; a nil
// wrapper adds nothing. ExtraEnv is never nil, so callers may add to it.
// A repo that declares a Linear apiUrl gets it as LINEAR_API_ENDPOINT, unless
// the daemon's own env has one, or an empty Linear key (see linearurl).
func GateOptions(repo *models.Repo, job *domain.CronJob, proof GateProofEnvResolver, cronRun bool, health WebhookHealth, gh *ghusage.Shim) gatecmd.Options {
	proofKey, unsetEnv := proofenv.GateEnvFor(proof, repo)
	extraEnv := gh.Env(ghusage.LabelPrefixCron + job.Name)
	if extraEnv == nil {
		extraEnv = make(map[string]string, 2)
	}
	if cronRun {
		healthy := "0"
		if health != nil && health.WebhookDeliveryHealthy(repo.OriginURL) {
			healthy = "1"
		}
		extraEnv["BOSS_WEBHOOKS_HEALTHY"] = healthy
		extraEnv[verifyjob.QuotaFloorEnv] = verifyjob.QuotaFloorValue(job)
	}
	endpoint, withhold := linearurl.Read(repo.LocalPath).Endpoint(repotrust.Allowed(repo))
	if endpoint != "" && os.Getenv(linearurl.EnvVar) == "" {
		extraEnv[linearurl.EnvVar] = endpoint
	}
	linearKey, trackerKeys := repo.LinearAPIKey, repo.TrackerKeys
	if withhold {
		linearKey, trackerKeys = "", trackerkey.Withheld(trackerKeys)
	}
	return gatecmd.Options{
		ExtraEnv:             extraEnv,
		Command:              job.GateCommand,
		RepoPath:             repo.LocalPath,
		LinearAPIKey:         linearKey,
		SentryAPIKey:         repo.SentryAPIKey,
		SentryOrg:            repo.SentryOrg,
		TrackerKeys:          trackerKeys,
		ProofAnthropicAPIKey: proofKey,
		UnsetEnv:             unsetEnv,
	}
}

// DefaultMaxConcurrent is the default cap on simultaneous cron fires.
const DefaultMaxConcurrent = 3

// ActivityChecker reports whether a previous cron run's agent is still actively
// producing output. The overlap check uses it so a fire is skipped only while
// the prior run is genuinely working -- not merely because its session row has
// not reached a terminal state (cron sessions legitimately sit non-terminal
// with an open PR awaiting review). Nil is allowed: it preserves the legacy
// "block on any non-terminal session" behavior.
type ActivityChecker interface {
	RunActive(sess *models.Session) bool
}

// RunCanceller stops an in-progress cron run before it is replaced.
// Nil disables cancellation: cancel_in_progress then behaves as skip.
type RunCanceller interface {
	CancelRun(ctx context.Context, sessionID string) error
}

// RunCancellerFunc adapts a function to RunCanceller.
type RunCancellerFunc func(ctx context.Context, sessionID string) error

func (f RunCancellerFunc) CancelRun(ctx context.Context, sessionID string) error {
	return f(ctx, sessionID)
}

// GateProofEnvResolver resolves the allowlisted proof env overlay from which
// the cron gate takes ONLY PROOF_ANTHROPIC_API_KEY. Kept as an interface so
// tests inject a fake without a real keyring. Backed in production by
// proofenvkeyring.Resolver.
type GateProofEnvResolver interface {
	Resolve() map[string]string
}

// Config bundles Scheduler dependencies. Store and Sessions are used for
// load/overlap checks; Repos resolves the per-job base branch; Creator spawns
// the actual session.
type Config struct {
	Store     db.CronJobStore
	Sessions  db.SessionStore
	Repos     db.RepoStore
	Creator   taskorchestrator.SessionCreator
	Activity  ActivityChecker
	Canceller RunCanceller
	// GateProofEnv resolves the proof overlay for the single credential that
	// pre-session gates may receive. Nil means no proof injection.
	GateProofEnv GateProofEnvResolver
	// Quota reads the GitHub quotas a scheduled fire must leave its floor of.
	// Nil never reserves quota.
	Quota QuotaReader
	// AgentLogin checks whether the job's agent CLI is logged in before
	// spawning a session. Nil disables the check.
	AgentLogin AgentLoginChecker
	// GHUsage meters gate gh calls into the usage ledger. Nil leaves gates
	// unmetered.
	GHUsage *ghusage.Shim
	// Notes receives the operator note for a cron whose fires keep failing
	// (FailedFiresToAlert). Nil only logs.
	Notes NoteCreator
	// AgentAccountAuth fails an agent account whose credential a failed start
	// names as refused. Nil leaves account health alone.
	AgentAccountAuth AgentAccountAuthFailures
	// Chats and ChatActivity serve jobs that post into an existing chat. A nil
	// ChatActivity reads every chat as free. Delivery is wired later, with
	// SetChatDeliverer.
	Chats        ChatLookup
	ChatActivity func(agentSessionID string) ChatActivity
	// SystemLoad reads the computer for jobs that respect its load. Nil never
	// waits.
	SystemLoad    func() (hostload.Reading, error)
	MaxConcurrent int
	Logger        zerolog.Logger

	// NowFunc, if non-nil, overrides time.Now for fire timestamps and
	// next-run computations. Tests inject a fixed clock here.
	NowFunc   func() time.Time
	Telemetry libtelemetry.Client
}

// WebhookHealth reports whether a repo receives webhooks on the current stream.
type WebhookHealth interface {
	WebhookDeliveryHealthy(repo string) bool
}

// Scheduler runs scheduled prompt jobs.
type Scheduler struct {
	store         db.CronJobStore
	sessions      db.SessionStore
	repos         db.RepoStore
	creator       taskorchestrator.SessionCreator
	activity      ActivityChecker
	canceller     RunCanceller
	gateProofEnv  GateProofEnvResolver
	quota         QuotaReader
	loginGate     *loginGate
	webhookHealth WebhookHealth
	ghUsage       *ghusage.Shim
	notes         NoteCreator
	refusals      AgentAccountAuthFailures
	chats         ChatLookup
	chatActivity  func(agentSessionID string) ChatActivity
	deliver       ChatDeliverer
	logger        zerolog.Logger

	cron *cron.Cron
	sem  chan struct{}

	// entriesMu guards entries; each entry carries both the cron EntryID
	// (for removal) and the parsed schedule (for computing next_run_at
	// independently of the cron runner's internal state).
	entriesMu sync.Mutex
	entries   map[string]scheduledEntry

	// gatingMu guards gating, the set of job IDs currently executing their
	// gate command. Entries are present only for the brief duration of the
	// gatecmd.Run call; they are cleared before CreateSession is invoked.
	gatingMu sync.Mutex
	gating   map[string]struct{}

	// starting counts fires holding one of their job's places (reserveRun).
	startingMu sync.Mutex
	starting   map[string]int

	loadGate *loadGate
	// stopping is closed by Stop, to release fires waiting on system load.
	stopping     chan struct{}
	stoppingOnce sync.Once

	// wg tracks in-flight fires (cron-driven and direct). Stop waits on
	// this in addition to cron.Stop()'s own context.
	wg sync.WaitGroup

	// gateTimeout overrides the gate command timeout. Zero — the production
	// value — means gatecmd.DefaultTimeout (60s). Tests shorten it so the
	// timeout classification path is exercisable in milliseconds.
	gateTimeout time.Duration

	nowFunc   func() time.Time
	telemetry libtelemetry.Client
}

type scheduledEntry struct {
	entryID cron.EntryID
	sched   cron.Schedule
	fn      func() // the raw fire func, stored so Tick can invoke it synchronously
	jobID   string
	lastRun time.Time // last time Tick fired this entry (zero = never)
}

// New constructs a Scheduler. If cfg.MaxConcurrent <= 0 it falls back to
// DefaultMaxConcurrent. The returned scheduler is not started until Start.
func New(cfg Config) *Scheduler {
	maxC := cfg.MaxConcurrent
	if maxC <= 0 {
		maxC = DefaultMaxConcurrent
	}
	nowFn := cfg.NowFunc
	if nowFn == nil {
		nowFn = time.Now
	}
	logger := cfg.Logger.With().Str("component", "cron-scheduler").Logger()
	s := &Scheduler{
		store:        cfg.Store,
		sessions:     cfg.Sessions,
		repos:        cfg.Repos,
		creator:      cfg.Creator,
		activity:     cfg.Activity,
		canceller:    cfg.Canceller,
		gateProofEnv: cfg.GateProofEnv,
		quota:        cfg.Quota,
		ghUsage:      cfg.GHUsage,
		notes:        cfg.Notes,
		refusals:     cfg.AgentAccountAuth,
		chats:        cfg.Chats,
		chatActivity: cfg.ChatActivity,
		logger:       logger,
		cron: cron.New(
			cron.WithLocation(time.UTC),
			cron.WithChain(cron.Recover(cronLogger{logger})),
		),
		sem:       make(chan struct{}, maxC),
		entries:   make(map[string]scheduledEntry),
		gating:    make(map[string]struct{}),
		starting:  make(map[string]int),
		stopping:  make(chan struct{}),
		nowFunc:   nowFn,
		telemetry: cfg.Telemetry,
	}
	if cfg.AgentLogin != nil {
		s.loginGate = newLoginGate(cfg.AgentLogin, func() time.Time { return s.nowFunc() })
	}
	if cfg.SystemLoad != nil {
		s.loadGate = &loadGate{read: cfg.SystemLoad, waiting: make(map[string]struct{})}
	}
	return s
}

// SetWebhookHealth wires the optional per-repo webhook tracker. Call before Start.
// A nil tracker leaves all cron gates on their normal polling cadence.
func (s *Scheduler) SetWebhookHealth(h WebhookHealth) {
	s.webhookHealth = h
}

// Start loads all enabled cron jobs, registers each, and starts the cron
// runner. Jobs with invalid schedules are logged and skipped; they do not
// abort startup.
func (s *Scheduler) Start(ctx context.Context) error {
	jobs, err := s.store.ListByEnabled(ctx)
	if err != nil {
		return fmt.Errorf("list enabled cron jobs: %w", err)
	}
	for _, job := range jobs {
		if err := s.AddJob(job); err != nil {
			s.logger.Warn().Err(err).
				Str("cron_job_id", job.ID).
				Str("schedule", job.Schedule).
				Msg("skipping cron job with invalid schedule")
			continue
		}
	}
	s.cron.Start()
	s.logger.Info().Int("loaded", len(s.entries)).Msg("cron scheduler started")
	return nil
}

// Stop shuts down the cron runner and waits for all in-flight fires to
// finish. Returns ctx.Err() on deadline; a successful drain returns nil.
func (s *Scheduler) Stop(ctx context.Context) error {
	s.stoppingOnce.Do(func() { close(s.stopping) })
	cronCtx := s.cron.Stop()

	select {
	case <-cronCtx.Done():
	case <-ctx.Done():
		return ctx.Err()
	}

	// Also wait for direct fire/RunNow invocations that weren't dispatched
	// by the cron runner.
	done := make(chan struct{})
	go func() {
		s.wg.Wait()
		close(done)
	}()
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// AddJob registers job with the cron runner. Returns an error if the schedule
// or timezone is invalid; the job is not registered in that case.
func (s *Scheduler) AddJob(job *domain.CronJob) error {
	sched, err := s.buildSchedule(job)
	if err != nil {
		return err
	}

	id := job.ID
	fn := func() { s.fireJob(id) }
	entryID := s.cron.Schedule(sched, cron.FuncJob(fn))

	s.entriesMu.Lock()
	s.entries[id] = scheduledEntry{entryID: entryID, sched: sched, fn: fn, jobID: id}
	s.entriesMu.Unlock()

	s.logger.Info().
		Str("cron_job_id", id).
		Str("name", job.Name).
		Str("schedule", job.Schedule).
		Msg("registered cron job")
	return nil
}

// RemoveJob deregisters the cron job with the given id. A missing id is a
// no-op (logged at debug level).
func (s *Scheduler) RemoveJob(id string) {
	s.entriesMu.Lock()
	entry, ok := s.entries[id]
	if ok {
		delete(s.entries, id)
	}
	s.entriesMu.Unlock()

	if !ok {
		s.logger.Debug().Str("cron_job_id", id).Msg("remove: no such cron job registered")
		return
	}
	s.cron.Remove(entry.entryID)
	s.logger.Info().Str("cron_job_id", id).Msg("deregistered cron job")
}

// UpdateJob re-registers the job. Equivalent to RemoveJob + AddJob; kept as a
// single entry point so callers can swap in a new schedule/timezone atomically
// from their point of view.
func (s *Scheduler) UpdateJob(job *domain.CronJob) error {
	s.RemoveJob(job.ID)
	return s.AddJob(job)
}

// RunNow fires the given job synchronously, bypassing the schedule. Returns
// the created session on success, a non-empty skippedReason if the fire was
// skipped (job disabled, previous run still active, or blocked by the gate
// command), or an error if the fire failed outright. Honors the concurrency
// cap. A configured gate command is evaluated exactly as it is on a scheduled
// fire — a manual run that fails the gate spawns no session and is reported as
// the "gated" skip reason when the gate ran and said no, or "gate_failed" when
// the gate could not be evaluated at all.
//
// The caller's ctx is intentionally NOT propagated into the spawn pipeline:
// claude.Start binds the spawned process to its ctx via cmd.Cancel, so a
// gRPC request ctx (which cancels as soon as RunCronJobNow returns) would
// SIGTERM Claude before the prompt finishes. fireJob uses context.Background()
// for the same reason — RunNow now matches that. Stop(ctx) still drains the
// in-flight fires via the WaitGroup, so daemon shutdown remains bounded.
func (s *Scheduler) RunNow(ctx context.Context, jobID string) (*models.Session, string, error) {
	// Honor an already-cancelled caller ctx so we don't kick off work after
	// the request gave up — but otherwise detach.
	if err := ctx.Err(); err != nil {
		return nil, "", err
	}
	return s.fireWith(context.Background(), jobID, false)
}

// Tick is a test-only deterministic clock driver. It iterates over every
// registered job, computes the next fire time from the job's last Tick fire
// (zero = epoch), and invokes the job function synchronously (not in a
// goroutine) for every job whose next scheduled time is ≤ now.
//
// Tick does NOT interact with robfig/cron's internal timer loop; it is a
// parallel execution path used exclusively in tests to drive jobs forward
// without sleeping. The concurrency semaphore and overlap-skip logic in
// fire() are still honoured because Tick calls fireJob → fire.
//
// Calling Tick on a Scheduler that has been Start()-ed is safe but unusual;
// in tests you will typically skip Start and drive time manually via Tick.
func (s *Scheduler) Tick(now time.Time) {
	s.entriesMu.Lock()
	// Snapshot the entries so we don't hold the lock while calling fn (which
	// may itself re-acquire the lock via peekNextFire).
	type snap struct {
		jobID   string
		sched   cron.Schedule
		fn      func()
		lastRun time.Time
	}
	snaps := make([]snap, 0, len(s.entries))
	for _, e := range s.entries {
		snaps = append(snaps, snap{
			jobID:   e.jobID,
			sched:   e.sched,
			fn:      e.fn,
			lastRun: e.lastRun,
		})
	}
	s.entriesMu.Unlock()

	for _, sn := range snaps {
		next := sn.sched.Next(sn.lastRun)
		if !next.IsZero() && !next.After(now) {
			// Update lastRun before calling fn so re-entrant Tick calls don't
			// fire the same job twice.
			s.entriesMu.Lock()
			if e, ok := s.entries[sn.jobID]; ok {
				e.lastRun = now
				s.entries[sn.jobID] = e
			}
			s.entriesMu.Unlock()

			sn.fn()
		}
	}
}

// buildSchedule parses the job's schedule and wraps it in a timezone-aware
// shim so the cron runner (which is UTC-based) still fires at the correct
// wall-clock time in the job's IANA zone.
func (s *Scheduler) buildSchedule(job *domain.CronJob) (cron.Schedule, error) {
	inner, err := cronutil.Parse(job.Schedule)
	if err != nil {
		return nil, fmt.Errorf("parse schedule %q: %w", job.Schedule, err)
	}
	tzName := ""
	if job.Timezone != nil {
		tzName = *job.Timezone
	}
	loc, err := cronutil.ResolveTimezone(tzName)
	if err != nil {
		return nil, fmt.Errorf("resolve timezone %q: %w", tzName, err)
	}
	return &tzSchedule{inner: inner, loc: loc}, nil
}

// tzSchedule wraps a cron.Schedule so Next is evaluated at wall-clock time in
// the supplied location. The returned Time inherits that location; cron
// compares it against its own UTC clock and wall-clock semantics are
// preserved regardless of the cron instance's configured zone.
type tzSchedule struct {
	inner cron.Schedule
	loc   *time.Location
}

func (s *tzSchedule) Next(t time.Time) time.Time {
	return cronutil.NextAt(s.inner, t, s.loc)
}

// fireJob is the cron runner entry point. It delegates to fire and swallows
// the result — cron has no channel for it. Logs any skip/error.
func (s *Scheduler) fireJob(jobID string) {
	ctx := context.Background()
	releaseLoad, ok := s.awaitSystemLoad(ctx, jobID)
	if !ok {
		return
	}
	_, reason, err := s.fire(ctx, jobID)
	if err != nil || reason != "" {
		releaseLoad()
	}
	if err != nil {
		s.logger.Error().Err(err).
			Str("cron_job_id", jobID).
			Msg("scheduled fire failed")
	} else if reason != "" {
		s.logger.Info().
			Str("cron_job_id", jobID).
			Str("reason", reason).
			Msg("scheduled fire skipped")
	}
}

// Skip reasons returned by fire and RunNow as the non-error skippedReason.
// They are a wire contract: RunCronJobNow echoes them to clients, and the TUI
// maps them to human phrasing in views.runNowSkipLabel.
const (
	// SkipReasonDisabled: the job is not enabled.
	SkipReasonDisabled = "disabled"
	// SkipReasonDBFetchError: the job row could not be re-read before firing.
	SkipReasonDBFetchError = "db_fetch_error"
	// SkipReasonOverlapPrevActive: the previous run is still in flight.
	SkipReasonOverlapPrevActive = "overlap_prev_active"
	// SkipReasonGated: the gate command RAN and exited non-zero — a real gate
	// decision that there is no work.
	SkipReasonGated = "gated"
	// SkipReasonGateFailed: the gate command could not be evaluated at all
	// (timeout, launch failure, shell 126/127). The fire is still blocked, but
	// the gate condition is unknown rather than false (BOS-881).
	SkipReasonGateFailed = "gate_failed"
)

// fire acquires a concurrency slot, performs the freshness + overlap checks,
// and asks the session creator to spawn a cron-scoped session. Returns the
// created session, a non-empty skippedReason, or an error.
//
// A configured gate command runs before the fire on every path — scheduled and
// manual (RunNow) alike. A non-zero exit blocks the fire with outcome=gated; a
// gate that could not run at all blocks it with outcome=gate_failed.
//
// Skip reasons (non-error skips) are the SkipReason* constants above.
//
// fire is the scheduled path: it also leaves GitHub quota for higher-priority
// crons (SkipReasonQuotaReserved). A manual run is an operator spending quota
// on purpose, so RunNow skips that check.
func (s *Scheduler) fire(ctx context.Context, jobID string) (*models.Session, string, error) {
	return s.fireWith(ctx, jobID, true)
}

func (s *Scheduler) fireWith(ctx context.Context, jobID string, scheduled bool) (session *models.Session, skippedReason string, fireErr error) {
	s.wg.Add(1)
	defer s.wg.Done()
	zeroOutput := false
	defer func() {
		status := "success"
		if fireErr != nil {
			status = "error"
		} else if skippedReason != "" {
			status = "skipped"
		}
		daemontelemetry.Capture(ctx, s.telemetry, libtelemetry.EventCronJobFired, map[string]any{
			"status": status, "skip_reason": skippedReason, "zero_output": zeroOutput,
		})
	}()

	// Concurrency cap. Block until a slot frees up, honoring ctx.
	select {
	case s.sem <- struct{}{}:
		defer func() { <-s.sem }()
	case <-ctx.Done():
		return nil, "", ctx.Err()
	}

	logger := s.logger.With().Str("cron_job_id", jobID).Logger()

	// Re-fetch: the job may have been disabled/deleted/re-scheduled between
	// the tick and this fire.
	job, err := s.store.Get(ctx, jobID)
	if err != nil {
		logger.Warn().Err(err).Msg("fire: could not fetch cron job; skipping")
		return nil, SkipReasonDBFetchError, nil
	}
	if !job.IsEnabled {
		logger.Info().Msg("fire: job disabled between tick and fire; skipping")
		return nil, SkipReasonDisabled, nil
	}
	if job.TargetChatID != "" {
		// No session, worktree, branch or PR: the run is a turn in that chat.
		reason, err := s.fireIntoChat(ctx, job, scheduled, logger)
		return nil, reason, err
	}
	zeroOutput = job.IsZeroOutput
	previous, blocked := s.overlapDecision(ctx, job)
	if blocked {
		logger.Info().Str("last_run_session_id", strOrEmpty(job.LastRunSessionID)).Msg("fire: previous run still active; skipping")
		return nil, SkipReasonOverlapPrevActive, nil
	}
	releaseRun, reason := s.takeRunPlace(ctx, job, logger)
	if reason != "" {
		return nil, reason, nil
	}
	defer releaseRun()

	// Generate a per-fire hook token so the Stop hook can authenticate back
	// to the daemon's loopback listener (wired in flight leg 5).
	token, err := sessionpkg.NewHookToken()
	if err != nil {
		logger.Error().Err(err).Msg("fire: failed to generate hook token")
		return nil, "", fmt.Errorf("generate hook token: %w", err)
	}

	// Resolve the base branch from the repo. The cron path bypasses the
	// server's CreateSession handler (which defaults this), so we apply the
	// same fallback here. Without it, lifecycle.StartSession runs
	// `git worktree add ... origin/` against an empty ref and fails.
	repo, err := s.repos.Get(ctx, job.RepoID)
	if err != nil {
		logger.Error().Err(err).Msg("fire: failed to load repo for base branch")
		fireErr := fmt.Errorf("load repo for cron job %s: %w", job.ID, err)
		if markErr := s.markFireFailed(ctx, job, nil, fireErr, logger); markErr != nil {
			logger.Warn().Err(markErr).Msg("fire: also failed to mark outcome=fire_failed")
		}
		return nil, "", fireErr
	}

	if scheduled && s.skipForQuota(ctx, job, repo, logger) {
		return nil, SkipReasonQuotaReserved, nil
	}

	if reason := s.gateBlocks(ctx, job, repo, logger); reason != "" {
		return nil, reason, nil
	}

	if err := s.checkAgentLogin(ctx, job, scheduled, logger); err != nil {
		return nil, "", err
	}

	opts := taskorchestrator.CreateSessionOpts{
		RepoID:          job.RepoID,
		Title:           job.Name,
		Plan:            job.Prompt,
		BaseBranch:      repo.DefaultBaseBranch,
		AgentName:       job.AgentName,
		Model:           job.Model,
		Effort:          job.Effort,
		SkipSetupScript: !job.ShouldRunSetupCommand,
		// Per-fire branch name. Without this, every fire of the same cron
		// job tries to create the same branch (e.g. cron-test) and the
		// second fire trips ErrBranchExists once the first run's branch
		// is left behind by a PR, an archived orphan, or a SIGTERM'd
		// session. Including the unix timestamp keeps consecutive fires
		// (≥1 minute apart by cron's smallest granularity) collision-free.
		CronJobID:  job.ID,
		DeferPR:    true,
		HookToken:  token,
		ZeroOutput: job.IsZeroOutput,
	}
	if !job.IsZeroOutput {
		opts.BranchName = cronBranchName(job.Name, s.nowFunc())
	}

	if !s.cancelPreviousRun(ctx, job, previous, logger) {
		return nil, SkipReasonOverlapPrevActive, nil
	}

	sess, err := s.creator.CreateSession(ctx, opts)
	if err != nil {
		logger.Error().Err(err).Msg("fire: session create failed")
		fireErr := fmt.Errorf("create session for cron job %s: %w", job.ID, err)
		if markErr := s.markFireFailed(ctx, job, sessionIDFromCreateError(err), fireErr, logger); markErr != nil {
			logger.Warn().Err(markErr).Msg("fire: also failed to mark outcome=fire_failed")
		}
		return nil, "", fireErr
	}

	if previous != nil {
		logger.Info().Str("previous_session_id", previous.ID).Str("session_id", sess.ID).
			Msg("cancelled in-progress previous run")
	}

	// Persist last_run_session_id and the resolved session agent so the next
	// tick's overlap check sees this session as the current run and operators can
	// diagnose job/session agent mismatches from the job record alone.
	// next_run_at is computed from the parsed schedule so the DB reflects the
	// runner's next decision.
	firedAt := s.nowFunc()
	nextArg := s.nextRunArg(jobID, firedAt)
	if markErr := s.store.MarkFireStarted(ctx, job.ID, sess.ID, sess.AgentName, firedAt, nextArg); markErr != nil {
		// Non-fatal: the session is already spawned. Overlap detection
		// will fall back to whatever last_run_session_id was previously,
		// which is stale but safe (worst case: a duplicate fire).
		logger.Warn().Err(markErr).
			Str("session_id", sess.ID).
			Msg("fire: MarkFireStarted failed; overlap check for next tick may be stale")
	}

	logger.Info().
		Str("session_id", sess.ID).
		Str("name", job.Name).
		Msg("fire: cron session spawned")
	return sess, "", nil
}

// gateBlocks runs the job's gate command and returns the skip reason when it
// blocks the fire, "" when the fire may go ahead. A blocked fire is recorded
// here.
//
// Gate command: run the configured command before firing. Anything other
// than exit 0 blocks the fire — the gate contract fails closed — but the
// two ways of blocking are recorded DIFFERENTLY (BOS-881). A gate that ran
// and exited non-zero is a healthy decision (outcome=gated). A gate that
// could not be evaluated at all — timeout, launch failure, shell 126/127 —
// leaves the condition unknown and records outcome=gate_failed, which
// derives cron STATUS FAILED so a broken gate is red rather than a quiet,
// healthy-looking skip. This runs on both scheduled and manual (RunNow)
// fires.
func (s *Scheduler) gateBlocks(ctx context.Context, job *domain.CronJob, repo *models.Repo, logger zerolog.Logger) string {
	if strings.TrimSpace(job.GateCommand) == "" {
		return ""
	}
	var buf bytes.Buffer
	// Run inside a closure so the gating marker is cleared via defer —
	// always before CreateSession on a pass, and even if gatecmd.Run
	// panics (the cron.Recover chain would otherwise leave the job stuck
	// in the gating set forever).
	gate := func() gatecmd.Result {
		s.markGating(job.ID)
		defer s.unmarkGating(job.ID)
		opts := GateOptions(repo, job, s.gateProofEnv, true, s.webhookHealth, s.ghUsage)
		// Zero in production uses gatecmd.DefaultTimeout; tests shorten it.
		opts.Timeout = s.gateTimeout
		opts.Output = &buf
		// A scheduled sweep must never inherit a webhook's PR scope.
		opts.UnsetEnv = append(opts.UnsetEnv, "BOSS_VERIFY_EVENT_PR_URL")
		return gatecmd.Run(ctx, opts)
	}()
	if !gate.Passed {
		// Block the fire. Advance next_run_at; no session either way. Only
		// the recorded outcome and the log level differ.
		outcome := domain.CronJobOutcomeGated
		skipReason := SkipReasonGated
		if gate.CouldNotRun() {
			outcome = domain.CronJobOutcomeGateFailed
			skipReason = SkipReasonGateFailed
		}
		s.recordBlockedFire(ctx, job, outcome, logger)
		if gate.CouldNotRun() {
			// WARN, not debug: this is the one line that names the real
			// problem (e.g. "node: command not found"). Logging it at debug
			// is why the BOS-880 incident needed a human reading the
			// daemon's PATH by hand.
			logger.Warn().
				Err(gate.Err).
				Str("gate_output", buf.String()).
				Str("gate_failure", gate.Failure.String()).
				Int("gate_exit_code", gate.ExitCode).
				Msg("fire: gate command could not be evaluated; blocking the fire and recording gate_failed")
		} else {
			logger.Info().
				Str("gate_output", buf.String()).
				Int("gate_exit_code", gate.ExitCode).
				Msg("fire: gate command blocked run")
		}
		return skipReason
	}
	logger.Debug().Str("gate_output", buf.String()).Msg("fire: gate command passed")
	return ""
}

// cancelPreviousRun stops previous when cancel_in_progress selected one.
// Returns false if cancellation failed and the replacement fire should skip.
func (s *Scheduler) cancelPreviousRun(ctx context.Context, job *domain.CronJob, previous *models.Session, logger zerolog.Logger) bool {
	if previous == nil {
		return true
	}
	if err := s.canceller.CancelRun(ctx, previous.ID); err != nil {
		logger.Warn().Err(err).Str("previous_session_id", previous.ID).
			Str("last_run_session_id", strOrEmpty(job.LastRunSessionID)).
			Msg("fire: failed to cancel previous run; skipping replacement")
		return false
	}
	logger.Info().Str("previous_session_id", previous.ID).Msg("cancelled in-progress previous run before replacement")
	return true
}

// recordBlockedFire records a fire that spawned nothing and advances
// next_run_at. A failed write is logged: the skip itself still stands.
func (s *Scheduler) recordBlockedFire(ctx context.Context, job *domain.CronJob, outcome domain.CronJobOutcome, logger zerolog.Logger) {
	firedAt := s.nowFunc()
	nextArg := s.nextRunArg(job.ID, firedAt)
	if err := s.store.UpdateLastRun(ctx, job.ID, db.UpdateCronJobLastRunParams{
		RanAt:     firedAt,
		Outcome:   outcome,
		NextRunAt: &nextArg,
		// SessionID nil: this was not a fired run.
	}); err != nil {
		logger.Warn().Err(err).Str("cron_outcome", string(outcome)).Msg("fire: failed to record blocked outcome")
	}
}

// nextRunArg returns nil when the job has no registered next fire.
func (s *Scheduler) nextRunArg(jobID string, from time.Time) *time.Time {
	next := s.peekNextFire(jobID, from)
	if next.IsZero() {
		return nil
	}
	return &next
}

// peekNextFire returns the next scheduled time for jobID strictly after `from`,
// computed from the registered schedule. Returns the zero Time if the job is
// not registered (e.g. removed between CreateSession and this call).
func (s *Scheduler) peekNextFire(jobID string, from time.Time) time.Time {
	s.entriesMu.Lock()
	entry, ok := s.entries[jobID]
	s.entriesMu.Unlock()
	if !ok {
		return time.Time{}
	}
	return entry.sched.Next(from)
}

// GatingJobIDs returns a snapshot copy of the set of job IDs currently
// executing their gate command. The returned map is safe to read and mutate
// without affecting the scheduler's internal state.
func (s *Scheduler) GatingJobIDs() map[string]struct{} {
	s.gatingMu.Lock()
	defer s.gatingMu.Unlock()
	c := make(map[string]struct{}, len(s.gating))
	for k := range s.gating {
		c[k] = struct{}{}
	}
	return c
}

func (s *Scheduler) markGating(jobID string) {
	s.gatingMu.Lock()
	s.gating[jobID] = struct{}{}
	s.gatingMu.Unlock()
}

func (s *Scheduler) unmarkGating(jobID string) {
	s.gatingMu.Lock()
	delete(s.gating, jobID)
	s.gatingMu.Unlock()
}

// overlapDecision keeps policy selection separate from the spawn pipeline.
// No dated API bump: local CLI/TUI and cloud clients may be version-skewed,
// but these policies are explicit opt-ins restoring their documented behavior;
// skip retains the default. Spawn/cancel side effects cannot be down-converted
// by a response transform or handler gate for an older client.
// See docs/structure/contracts.md#skipping-a-bump-justify-it-in-the-diff.
// A returned session must be cancelled after the gate passes. Blocked fires
// skip before running the gate, including bootstrap and a nil canceller.
func (s *Scheduler) overlapDecision(ctx context.Context, job *domain.CronJob) (*models.Session, bool) {
	if job.ConcurrencyPolicy == models.CronJobConcurrencyPolicyAllowConcurrent {
		return nil, false
	}
	previous := s.previousRunActive(ctx, job)
	if previous == nil {
		return nil, false
	}
	if job.ConcurrencyPolicy == models.CronJobConcurrencyPolicyCancelInProgress &&
		s.canceller != nil && previous.State == machine.ImplementingPlan {
		return previous, false
	}
	return nil, true
}

// previousRunActive returns the last run only while it is actively working.
// A missing/deleted, archived, terminal or idle session does not block a fire.
func (s *Scheduler) previousRunActive(ctx context.Context, job *domain.CronJob) *models.Session {
	if job.LastRunSessionID == nil || *job.LastRunSessionID == "" {
		return nil
	}
	sess, err := s.sessions.Get(ctx, *job.LastRunSessionID)
	if err != nil || sess.ArchivedAt != nil || isTerminalState(sess.State) {
		return nil
	}
	// Nil checker preserves the legacy block-on-any-non-terminal behavior.
	if s.activity != nil && !s.activity.RunActive(sess) {
		return nil
	}
	return sess
}

// markFireFailed records fire_failed and advances next_run_at like a gated skip,
// then counts the failure toward the operator alert (recordFireFailure).
// A failed spawn neither disables nor deregisters the job.
func (s *Scheduler) markFireFailed(ctx context.Context, job *domain.CronJob, sessionID *string, cause error, logger zerolog.Logger) error {
	firedAt := s.nowFunc()
	next := s.nextRunArg(job.ID, firedAt)
	s.recordFireFailure(ctx, job, firedAt, cause, logger)
	return s.store.UpdateLastRun(ctx, job.ID, db.UpdateCronJobLastRunParams{
		SessionID: sessionID,
		RanAt:     firedAt,
		Outcome:   domain.CronJobOutcomeFireFailed,
		NextRunAt: &next,
	})
}

func sessionIDFromCreateError(err error) *string {
	var postRow *taskorchestrator.SessionPostRowError
	if errors.As(err, &postRow) && postRow.SessionID != "" {
		sessionID := postRow.SessionID
		return &sessionID
	}
	return nil
}

// isTerminalState reports whether a session has reached the end of its
// lifecycle (Merged or Closed). Anything else counts as "still active" for
// overlap-check purposes.
func isTerminalState(st machine.State) bool {
	return st == machine.Merged || st == machine.Closed
}

func strOrEmpty(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

// cronBranchSlugRE strips characters that aren't safe in a git ref. Mirrors
// the slugging in services/bossd/internal/adapter/git/worktree.go but lives here so
// the cron path can pre-compute the branch and feed it through CreateOpts.
var cronBranchSlugRE = regexp.MustCompile(`[^a-z0-9]+`)

// cronBranchName returns a branch name unique to this fire. Format:
//
//	cron-<slug>-<unix>
//
// Cron's smallest granularity is one minute, so a unix-second suffix is
// always unique across consecutive fires of the same job. Even successful
// runs that leave their branch behind (PR not yet merged) won't block the
// next fire, and SIGTERM'd / archived orphans can't trip ErrBranchExists.
func cronBranchName(jobName string, now time.Time) string {
	slug := strings.ToLower(strings.TrimSpace(jobName))
	slug = cronBranchSlugRE.ReplaceAllString(slug, "-")
	slug = strings.Trim(slug, "-")
	if slug == "" {
		slug = "job"
	}
	// Truncate the slug so the final branch (slug + "-" + 10-digit unix +
	// "cron-" prefix) stays well under git's 255-byte ref limit.
	const maxSlug = 40
	if len(slug) > maxSlug {
		slug = strings.TrimRight(slug[:maxSlug], "-")
	}
	return fmt.Sprintf("cron-%s-%d", slug, now.Unix())
}

// cronLogger bridges robfig/cron's logger interface to zerolog so recovered
// panics and internal warnings surface in the daemon's normal log stream.
type cronLogger struct {
	l zerolog.Logger
}

func (c cronLogger) Info(msg string, keysAndValues ...any) {
	c.l.Info().Fields(keysAndValues).Msg("cron: " + msg)
}

func (c cronLogger) Error(err error, msg string, keysAndValues ...any) {
	c.l.Error().Err(err).Fields(keysAndValues).Msg("cron: " + msg)
}
