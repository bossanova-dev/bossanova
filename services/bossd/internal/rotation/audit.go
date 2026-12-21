package rotation

import (
	"context"
	"strings"
	"time"

	"github.com/rs/zerolog"

	"github.com/recurser/bossalib/contract/cloud/sqlutil"
)

// AuditEvent is one rotation-decision audit record (BOS-176). It is defined
// here — not in the db package — because db imports this package for the engine
// ports, so rotation must not import db. The db package provides a store
// adapter that converts AuditEvent to/from its persisted row type.
// Account fields carry labels/ids only — never credentials.
type AuditEvent struct {
	ID          string
	SessionID   string
	ChatID      string
	Provider    string
	Trigger     string // proto enum name, e.g. "ROTATION_TRIGGER_USAGE_LIMITED"
	FromAccount string
	ToAccount   string
	ResetAt     *time.Time
	Outcome     string // proto enum name, e.g. "ROTATION_OUTCOME_ROTATED"
	Detail      string
	CreatedAt   time.Time
}

// subagentPoolDetailPrefix opens the detail of an event about a subagent pool.
// The audit row carries no other pool column, so the detail is what tells a
// subagent pool's events from the main agent's.
const subagentPoolDetailPrefix = "subagent pool "

// PoolDetail names the subagent pool in an audit detail; the main agent's events
// (pool "") keep their text.
func PoolDetail(pool, detail string) string {
	if pool == "" {
		return detail
	}
	return subagentPoolDetailPrefix + pool + ": " + detail
}

// PoolOfDetail is the subagent pool an audit detail names, "" for the main
// agent's events. It is the inverse of PoolDetail.
func PoolOfDetail(detail string) string {
	rest, ok := strings.CutPrefix(detail, subagentPoolDetailPrefix)
	if !ok {
		return ""
	}
	pool, _, ok := strings.Cut(rest, ": ")
	if !ok {
		return ""
	}
	return pool
}

// AuditStore is the narrow persistence port the Recorder needs. The db package
// adapts its SQLite store to this interface.
type AuditStore interface {
	Create(ctx context.Context, ev AuditEvent) error
	ListBySession(ctx context.Context, sessionID string, limit int) ([]AuditEvent, error)
}

// Recorder persists rotation audit events and mirrors each one to the
// structured daemon log. Auditing must never fail a rotation: Record logs
// insert errors instead of returning them. (BOS-176)
type Recorder struct {
	store  AuditStore
	logger zerolog.Logger
	now    func() time.Time
}

// NewRecorder builds a Recorder over the audit store.
func NewRecorder(store AuditStore, logger zerolog.Logger) *Recorder {
	return &Recorder{store: store, logger: logger, now: time.Now}
}

// Record fills ID/CreatedAt, persists the event, and writes a structured log.
// It never returns an error — auditing must never fail a rotation.
func (r *Recorder) Record(ctx context.Context, ev AuditEvent) {
	if r == nil {
		return
	}
	id, err := sqlutil.NewID()
	if err != nil {
		r.logger.Error().Err(err).Msg("rotation audit: id generation failed")
		return
	}
	ev.ID = id
	if ev.CreatedAt.IsZero() {
		ev.CreatedAt = r.now().UTC()
	}

	log := r.logger.Info().
		Str("session_id", ev.SessionID).
		Str("chat_id", ev.ChatID).
		Str("provider", ev.Provider).
		Str("trigger", ev.Trigger).
		Str("from_account", ev.FromAccount).
		Str("to_account", ev.ToAccount).
		Str("outcome", ev.Outcome).
		Str("detail", ev.Detail)
	if ev.ResetAt != nil {
		log = log.Time("reset_at", *ev.ResetAt)
	}
	log.Msg("rotation decision")

	if err := r.store.Create(ctx, ev); err != nil {
		r.logger.Error().Err(err).Str("session_id", ev.SessionID).
			Msg("rotation audit: insert failed")
	}
}

// RecordExhausted records an all-accounts-exhausted event at most once per
// episode. An episode runs from the first exhausted decision until any
// non-exhausted decision (or a different reset minute) follows. Returns true
// when a new episode event was recorded — callers gate the single per-episode
// user notification/toast on this. (BOS-176)
func (r *Recorder) RecordExhausted(ctx context.Context, ev AuditEvent) bool {
	return r.recordIfNewEpisode(ctx, ev)
}

// RecordNoEligible records a no-eligible-account (status-only) rotation decline
// at most once per episode, with the identical newest-row/same-reset-minute
// dedup as RecordExhausted. Surfaces the exhausted-pool 429 the proxy path sees
// when every account is disabled/unauthenticated and none can be rotated to.
// Returns true when a new episode event was recorded. (BOS-484)
func (r *Recorder) RecordNoEligible(ctx context.Context, ev AuditEvent) bool {
	return r.recordIfNewEpisode(ctx, ev)
}

// episodeLookback is how many of a session's newest rows the episode check
// reads to find the newest row of the event's own pool. Rows of other pools
// interleave with it, so one row is not enough.
const episodeLookback = 50

// recordIfNewEpisode persists ev unless the newest row for the same session and
// pool is already the same outcome in the same reset minute (a still-running
// episode). The main agent's pool and each subagent pool are separate episodes:
// another pool's row neither suppresses ev nor ends this pool's episode.
// Returns true when a new episode event was recorded. Shared by the exhausted
// and no-eligible sibling recorders so both dedup identically. (BOS-176/484)
func (r *Recorder) recordIfNewEpisode(ctx context.Context, ev AuditEvent) bool {
	if r == nil {
		return false
	}
	recent, err := r.store.ListBySession(ctx, ev.SessionID, episodeLookback)
	if err != nil {
		r.logger.Error().Err(err).Str("session_id", ev.SessionID).
			Msg("rotation audit: episode lookup failed; recording anyway")
	}
	if err == nil {
		pool := PoolOfDetail(ev.Detail)
		for _, row := range recent {
			if PoolOfDetail(row.Detail) != pool {
				continue
			}
			if row.Outcome == ev.Outcome && sameMinute(row.ResetAt, ev.ResetAt) {
				return false // same episode — dedup
			}
			break // the pool's newest row is not this episode
		}
	}
	r.Record(ctx, ev)
	return true
}

// sameMinute reports whether two optional reset times fall in the same UTC
// minute (both nil counts as the same episode).
func sameMinute(a, b *time.Time) bool {
	if a == nil || b == nil {
		return a == b
	}
	return a.UTC().Truncate(time.Minute).Equal(b.UTC().Truncate(time.Minute))
}
