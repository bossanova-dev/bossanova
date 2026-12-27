package callback

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/recurser/bossalib/contract/cloud/sqlutil"
	libtelemetry "github.com/recurser/bossalib/kit/telemetry"
	"github.com/recurser/bossalib/kit/vcs"
	"github.com/recurser/bossalib/models"
	"github.com/recurser/bossd/internal/db"
	"github.com/recurser/bossd/internal/domain"
	"github.com/recurser/bossd/internal/domain/deliverydiag"
	daemontelemetry "github.com/recurser/bossd/internal/domain/telemetry"
	"github.com/rs/zerolog"
)

// Default delivery-worker tuning.
const (
	// DefaultPollInterval is how often the worker scans for deliverable callbacks.
	DefaultPollInterval = 15 * time.Second
	// DefaultLeaseDuration bounds how long a delivery attempt may hold a claim
	// before another worker may recover it (crash recovery).
	DefaultLeaseDuration = 2 * time.Minute
	// baseRetryBackoff is the first retry delay; it doubles each attempt.
	baseRetryBackoff = 30 * time.Second
	// maxRetryBackoff caps the exponential retry backoff.
	maxRetryBackoff = 15 * time.Minute
	// maxDeliveryAttempts bounds delivery attempts before a callback is left to
	// expire instead of repeatedly delivering the same registered message.
	maxDeliveryAttempts = 5
	// reconcileEveryTicks triggers a periodic full reconcile as a safety net for
	// enduring states whose webhook was missed (see DeliveryWorker.Run).
	reconcileEveryTicks = 20
)

// ChatDeliverer delivers a rendered callback prompt to a target chat. The
// bossd wiring adapts Server.SendChatMessage (wake + submit) to this interface.
type ChatDeliverer interface {
	Deliver(ctx context.Context, agentSessionID, message string) error
}

// DelivererFunc adapts a function to ChatDeliverer.
type DelivererFunc func(ctx context.Context, agentSessionID, message string) error

// Deliver implements ChatDeliverer.
func (f DelivererFunc) Deliver(ctx context.Context, agentSessionID, message string) error {
	return f(ctx, agentSessionID, message)
}

// reconciler re-evaluates all active callbacks (Evaluator satisfies it).
type reconciler interface {
	ReconcileAll(ctx context.Context) error
}

// workerStore is the subset of db.GitHubCallbackStore the worker uses.
type deliveryGate interface {
	DeliveryVerdict(context.Context, *domain.GitHubCallback) (bool, string)
	DropDelivery(context.Context, *domain.GitHubCallback, string) error
}

type workerStore interface {
	MarkCanceled(context.Context, string, string, time.Time) error
	List(ctx context.Context, filter db.ListGitHubCallbacksFilter) ([]*domain.GitHubCallback, error)
	MarkExpiredCallbacks(ctx context.Context, now time.Time) (int, []db.ExpiredGitHubCallback, error)
	SetLease(ctx context.Context, id, owner string, now time.Time, leaseFor time.Duration) (*domain.GitHubCallback, error)
	MarkDelivered(ctx context.Context, id, owner string, now time.Time) error
	SetRetry(ctx context.Context, id, owner string, params db.ScheduleGitHubCallbackRetryParams) error
}

// DeliveryWorker leases triggered callbacks and delivers their registered
// message to the target chat with bounded, capped exponential-backoff retry.
//
// Per tick it: (1) lazily expires overdue callbacks; (2) lists triggered
// callbacks and, for each, tries to acquire the lease — the store enforces the
// next_attempt_at backoff and recovers a dead lease, so a claim lost to another
// worker or a not-yet-due retry surfaces as ErrGitHubCallbackLeaseConflict and
// is skipped; (3) on a held lease, delivers and MarkDelivered on success, or
// SetRetry on failure. At-least-once: a rare duplicate is possible after a
// crash between Deliver and MarkDelivered; the callback ID in the prompt lets a
// consumer recognize it.
type DeliveryWorker struct {
	store        workerStore
	deliverer    ChatDeliverer
	gate         deliveryGate
	reconciler   reconciler
	now          func() time.Time
	logger       zerolog.Logger
	owner        string
	pollInterval time.Duration
	leaseFor     time.Duration
	telemetry    libtelemetry.Client
	wake         *domain.Waker
	rateLimitLog vcs.RateLimitLog // logs a reconcile quota refusal once per window
}

// WorkerConfig configures a DeliveryWorker. Store and Deliverer are required;
// the rest default.
type WorkerConfig struct {
	Store        workerStore
	Deliverer    ChatDeliverer
	Gate         deliveryGate // optional: drops stale terminal-session deliveries
	Reconciler   reconciler   // optional: periodic reconcile safety net
	Now          func() time.Time
	Logger       zerolog.Logger
	Owner        string // lease owner id; generated when empty
	PollInterval time.Duration
	LeaseFor     time.Duration
	Telemetry    libtelemetry.Client
	// Wake, when set, triggers an immediate scan so a fired callback is not
	// held back until the next poll tick. The ticker remains the fallback.
	Wake *domain.Waker
}

// NewDeliveryWorker constructs a DeliveryWorker, applying defaults.
func NewDeliveryWorker(cfg WorkerConfig) *DeliveryWorker {
	now := cfg.Now
	if now == nil {
		now = time.Now
	}
	owner := cfg.Owner
	if owner == "" {
		if id, err := sqlutil.NewID(); err == nil {
			owner = "callback-worker-" + id
		} else {
			owner = "callback-worker"
		}
	}
	poll := cfg.PollInterval
	if poll <= 0 {
		poll = DefaultPollInterval
	}
	lease := cfg.LeaseFor
	if lease <= 0 {
		lease = DefaultLeaseDuration
	}
	return &DeliveryWorker{
		store:        cfg.Store,
		deliverer:    cfg.Deliverer,
		reconciler:   cfg.Reconciler,
		gate:         cfg.Gate,
		now:          now,
		logger:       cfg.Logger,
		owner:        owner,
		pollInterval: poll,
		leaseFor:     lease,
		telemetry:    cfg.Telemetry,
		wake:         cfg.Wake,
	}
}

// Run blocks, scanning on each tick until ctx is cancelled. Start it via
// safego.Go. It runs one scan immediately, then every pollInterval.
func (w *DeliveryWorker) Run(ctx context.Context) {
	ticker := time.NewTicker(w.pollInterval)
	defer ticker.Stop()

	w.scan(ctx)
	ticks := 0
	for {
		select {
		case <-ctx.Done():
			return
		case <-w.wake.C():
			w.scan(ctx)
		case <-ticker.C:
			w.scan(ctx)
			ticks++
			// Periodic reconcile safety net: catch enduring states whose webhook
			// was missed while the daemon was disconnected. Cheap when no active
			// callbacks exist.
			if w.reconciler != nil && ticks%reconcileEveryTicks == 0 {
				if err := w.reconciler.ReconcileAll(ctx); err != nil && ctx.Err() == nil {
					w.logger.WithLevel(w.rateLimitLog.Level("periodic reconcile", err)).Err(err).Msg("callback worker: periodic reconcile failed")
				}
			}
		}
	}
}

// scan runs one delivery pass.
func (w *DeliveryWorker) scan(ctx context.Context) {
	now := w.now()
	_, expired, err := w.store.MarkExpiredCallbacks(ctx, now)
	if err != nil && ctx.Err() == nil {
		w.logger.Warn().Err(err).Msg("callback worker: expire overdue failed")
	}
	for _, cb := range expired {
		daemontelemetry.Capture(ctx, w.telemetry, libtelemetry.EventPRCallbackDelivered, map[string]any{
			"trigger": string(cb.Trigger), "status": "abandoned", "attempt_count": cb.AttemptCount,
		})
	}

	triggered := models.GitHubCallbackStateTriggered
	cbs, err := w.store.List(ctx, db.ListGitHubCallbacksFilter{State: &triggered})
	if err != nil {
		if ctx.Err() == nil {
			w.logger.Warn().Err(err).Msg("callback worker: list triggered failed")
		}
		return
	}
	for _, cb := range cbs {
		if ctx.Err() != nil {
			return
		}
		if w.gate != nil {
			if deliver, reason := w.gate.DeliveryVerdict(ctx, cb); !deliver {
				if err := w.gate.DropDelivery(ctx, cb, reason); err != nil && !benignRetirementRace(err) {
					w.logger.Warn().Err(err).Str("callback_id", cb.ID).Msg("callback worker: drop stale delivery failed")
				}
				continue
			}
		}
		w.deliverOne(ctx, cb.ID)
	}
}

// deliverOne attempts to lease and deliver a single callback. All store CAS
// conflicts are tolerated as benign lost races.
func (w *DeliveryWorker) deliverOne(ctx context.Context, id string) {
	now := w.now()
	cb, err := w.store.SetLease(ctx, id, w.owner, now, w.leaseFor)
	if err != nil {
		if errors.Is(err, db.ErrGitHubCallbackLeaseConflict) || errors.Is(err, domain.ErrNotFound) {
			return // another worker holds it, or backoff not yet elapsed, or gone
		}
		w.logger.Warn().Err(err).Str("callback_id", id).Msg("callback worker: acquire lease failed")
		return
	}
	if cb.AttemptCount >= maxDeliveryAttempts {
		w.abandon(ctx, cb, cb.AttemptCount, errors.New("delivery attempts exhausted before delivery"), true)
		return
	}

	verified := verifiedStateLabel(cb)
	prompt := BuildCallbackPrompt(cb, verified)

	if derr := w.deliverer.Deliver(ctx, cb.TargetChatID, prompt); derr != nil {
		switch {
		case errors.Is(derr, ErrComposerOccupied):
			w.awaitChat(ctx, cb, derr, models.GitHubCallbackComposerOccupiedWait)
			return
		case errors.Is(derr, ErrChatBusy):
			w.awaitChat(ctx, cb, derr, models.GitHubCallbackChatBusyWait)
			return
		}
		w.scheduleRetry(ctx, cb, derr)
		return
	}

	if err := w.store.MarkDelivered(ctx, cb.ID, w.owner, w.now()); err != nil {
		// The claim no longer matches (lease recovered, expired, or already
		// delivered by a racer). Benign under at-least-once; log and move on.
		w.logger.Info().Err(err).Str("callback_id", cb.ID).
			Msg("callback worker: mark delivered did not apply (benign race)")
		return
	}
	w.logger.Info().Str("callback_id", cb.ID).Str("chat_id", cb.TargetChatID).
		Msg("callback worker: delivered")
	daemontelemetry.Capture(ctx, w.telemetry, libtelemetry.EventPRCallbackDelivered, map[string]any{
		"trigger": string(cb.Trigger), "status": "delivered", "attempt_count": cb.AttemptCount + 1,
	})
}

// scheduleRetry records a failed delivery with capped exponential backoff. If
// the next attempt would fall at or after expiry, the retry is pinned to
// ExpiresAt so the backoff guard keeps the callback out of contention until the
// lazy expiry sweep reaps it — i.e. it is left to expire rather than retried.
func (w *DeliveryWorker) scheduleRetry(ctx context.Context, cb *domain.GitHubCallback, cause error) {
	now := w.now()
	attempt := cb.AttemptCount + 1
	if attempt >= maxDeliveryAttempts {
		w.abandon(ctx, cb, attempt, cause, false)
		return
	}
	next := now.Add(backoffFor(cb.AttemptCount))
	expiring := false
	if !next.Before(cb.ExpiresAt) {
		next = cb.ExpiresAt
		expiring = true
	}
	// last_error is a diagnostic string and must never carry the message body.
	// Transport errors can echo the rendered prompt, including this body.
	if err := w.store.SetRetry(ctx, cb.ID, w.owner, db.ScheduleGitHubCallbackRetryParams{
		NextAttemptAt: next,
		LastError:     callbackDiagnostic(cause, cb.Message),
		LastEvent:     string(cb.Trigger),
	}); err != nil {
		w.logger.Warn().Err(err).Str("callback_id", cb.ID).
			Msg("callback worker: schedule retry failed")
		return
	}
	w.logger.Info().Str("callback_id", cb.ID).Int("attempt", attempt).
		Time("next_attempt_at", next).Bool("expiring", expiring).
		Msg("callback worker: delivery failed, retry scheduled")
}

// ErrComposerOccupied marks a delivery the target chat refused before anything
// was typed, because its composer held a draft. The bossd wiring wraps the
// tmux refusal in it.
var ErrComposerOccupied = errors.New("the target chat's composer holds a draft")

// ErrChatBusy marks a delivery refused before anything was typed because
// another message to the chat was still being sent.
var ErrChatBusy = errors.New("another message to the target chat is still being sent")

// awaitChat reschedules a delivery refused because the target chat could not
// take it yet, without counting the attempt. Nothing reached the agent, and a
// draft is usually an operator typing, so spending the five attempts would
// abandon the callback within minutes while the person is still there. It
// waits instead, at the backoff it has reached, until the chat is free or the
// callback expires. waitText is a sentence for the operator, which `boss
// callback list` shows as the reason the callback waits. The refusal itself,
// redacted, goes to the log.
func (w *DeliveryWorker) awaitChat(ctx context.Context, cb *domain.GitHubCallback, cause error, waitText string) {
	next := w.now().Add(backoffFor(cb.AttemptCount))
	if next.After(cb.ExpiresAt) {
		next = cb.ExpiresAt
	}
	if err := w.store.SetRetry(ctx, cb.ID, w.owner, db.ScheduleGitHubCallbackRetryParams{
		NextAttemptAt:        next,
		LastError:            waitText,
		LastEvent:            string(cb.Trigger),
		PreserveAttemptCount: true,
	}); err != nil {
		w.logger.Warn().Err(err).Str("callback_id", cb.ID).
			Msg("callback worker: reschedule for a chat that cannot take it yet failed")
		return
	}
	w.logger.Info().Str("callback_id", cb.ID).Str("chat_id", cb.TargetChatID).
		Time("next_attempt_at", next).Str("cause", callbackDiagnostic(cause, cb.Message)).
		Msg("callback worker: target chat cannot take a message yet; delivery waits for it")
}

// abandon pins a callback to expiry after delivery attempts are exhausted. The
// existing retry mutation releases the held lease so MarkExpired can reap the
// callback without adding another lifecycle state.
func (w *DeliveryWorker) abandon(ctx context.Context, cb *domain.GitHubCallback, attempts int, cause error, preserveAttemptCount bool) {
	if err := w.store.SetRetry(ctx, cb.ID, w.owner, db.ScheduleGitHubCallbackRetryParams{
		NextAttemptAt:        cb.ExpiresAt,
		LastError:            callbackDiagnostic(fmt.Errorf("delivery attempt exhaustion after %d attempts: %v", attempts, cause), cb.Message),
		LastEvent:            string(cb.Trigger),
		PreserveAttemptCount: preserveAttemptCount,
	}); err != nil {
		w.logger.Warn().Err(err).Str("callback_id", cb.ID).
			Msg("callback worker: abandon exhausted delivery failed")
		return
	}
	w.logger.Warn().Str("callback_id", cb.ID).Int("attempt", attempts).
		Time("expires_at", cb.ExpiresAt).
		Msg("callback worker: delivery attempts exhausted; callback will expire")
}

const (
	callbackRedactedMessageMarker = "[callback message redacted]"
)

// callbackDiagnostic removes every representation of a registered callback
// message from a delivery transport error before it is persisted in last_error.
func callbackDiagnostic(cause error, body string) string {
	return deliverydiag.Redact(cause, body, callbackRedactedMessageMarker)
}

// backoffFor returns the retry delay for the given prior attempt count, doubling
// from baseRetryBackoff and capped at maxRetryBackoff.
func backoffFor(attemptCount int) time.Duration {
	d := baseRetryBackoff
	for range attemptCount {
		d *= 2
		if d >= maxRetryBackoff {
			return maxRetryBackoff
		}
	}
	if d > maxRetryBackoff {
		return maxRetryBackoff
	}
	return d
}

// verifiedStateLabel returns the best available human label of the verified
// state for the prompt: the store-recorded last_event when present, else the
// requested trigger name.
func verifiedStateLabel(cb *domain.GitHubCallback) string {
	if cb.LastEvent != nil && *cb.LastEvent != "" {
		return *cb.LastEvent
	}
	return string(cb.Trigger)
}
