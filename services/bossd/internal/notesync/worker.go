// Package notesync drains bossd's note sync outbox (note_sync_states) to Bosso
// through the SyncDaemonNotes RPC (BOS-1435).
//
// The Worker runs only on a daemon wired to an upstream orchestrator. It claims
// due outbox rows in bounded batches, sends each batch with the daemon session
// token, and records every per-item outcome back into the outbox, which
// ignores outcomes for a version a newer local edit has superseded. Nothing on
// the note write path ever waits on it: the note server only nudges it.
package notesync

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"math/rand/v2"
	"time"

	"github.com/recurser/bossd/internal/contentkeys"
	"github.com/recurser/bossd/internal/domain"

	"connectrpc.com/connect"
	"github.com/rs/zerolog"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/recurser/bossalib/contract/cloud/contentkey"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/kit/envelope"
	"github.com/recurser/bossalib/kit/vcs"
	"github.com/recurser/bossalib/notetag"
	"github.com/recurser/bossd/internal/db"
)

// Defaults for the worker's cadence and bounds.
const (
	// DefaultInterval is how often the worker drains the outbox unnudged.
	DefaultInterval = 30 * time.Second
	// DefaultBatchSize is Bosso's SyncDaemonNotes batch cap.
	DefaultBatchSize = 50
	// DefaultMaxBatches bounds one tick, so a large backlog drains over
	// several ticks instead of monopolising one.
	DefaultMaxBatches = 10
	// DefaultCallTimeout bounds one SyncDaemonNotes call.
	DefaultCallTimeout = 15 * time.Second

	// backoffBase and backoffCap shape the retry schedule after a failed
	// call: 30 s doubling per attempt, capped at 30 minutes.
	backoffBase = 30 * time.Second
	backoffCap  = 30 * time.Minute
	// rateLimitJitter spreads RATE_LIMITED retries past retry_at so a fleet
	// of daemons does not stampede the quota window the moment it reopens.
	rateLimitJitter = 30 * time.Second
	// entitlementRetry is how long a not_entitled or refused note waits
	// before the worker asks again, so a later upgrade or mapping fix is
	// picked up without hammering Bosso.
	entitlementRetry = time.Hour
	// tombstoneHorizon is how old an unsettled tombstone must be before the
	// post-tick purge drops it (the store clamps it to the cloud TTL anyway).
	tombstoneHorizon = 90 * 24 * time.Hour
)

// Reasons recorded locally for items the worker never sends.
const (
	reasonNoOrigin             = "repository has no origin URL"
	reasonNoTombstoneMeta      = "deleted note has no recorded repository; it was deleted before sync could route deletes"
	organizationNoteSealedType = "bossanova.v1.OrganizationNote"
)

var organizationNoteIdentityFields = []string{"organization_id"}

// Store is the worker's view of the note sync outbox. db.NoteSyncStore
// satisfies it.
type Store interface {
	MarkDueClaimed(ctx context.Context, now time.Time, limit int) ([]db.NoteSyncChange, error)
	RecordOutcome(ctx context.Context, noteID string, version int64, state domain.NoteSyncStatus,
		details db.NoteSyncOutcomeDetails) (bool, error)
	DeleteSettledTombstones(ctx context.Context, olderThan time.Time) (int64, error)
}

// RepoOrigins resolves a daemon-local repository id to its raw origin URL. An
// unknown repository is ("", nil); only a lookup failure is an error.
type RepoOrigins interface {
	OriginURL(ctx context.Context, repoID string) (string, error)
}

// Client is the one orchestrator RPC the worker calls.
// bossanovav1connect.OrchestratorServiceClient satisfies it.
type Client interface {
	SyncDaemonNotes(ctx context.Context, req *connect.Request[pb.SyncDaemonNotesRequest]) (*connect.Response[pb.SyncDaemonNotesResponse], error)
}

// TokenHolder is the shared daemon session token. upstream.SessionTokenHolder
// satisfies it.
type TokenHolder interface {
	Get() string
	Set(tok string)
	CompareAndSwap(old, tok string) bool
}

// ContentKeys resolves repository-to-organization routing and supplies the
// content keys used to seal note bodies and hash tags. contentkeys.Manager
// satisfies it.
type ContentKeys interface {
	SessionScope(organizationID, origin string) (contentkeys.SessionScope, bool)
	OrganizationSealingKey(organizationID string) (key []byte, ref contentkey.KeyRef, legacy, ok bool)
	Key(ref contentkey.KeyRef) ([]byte, bool)
}

// Config wires a Worker. Store, Repos, Client, Tokens and ContentKeys are
// required; every other field has a production default.
type Config struct {
	Store       Store
	Repos       RepoOrigins
	Client      Client
	Tokens      TokenHolder
	ContentKeys ContentKeys
	// ReRegister is the shared daemon re-register function. On an
	// Unauthenticated call the worker calls it once, rotates Tokens, and
	// retries; nil disables the self-heal.
	ReRegister func(context.Context) (string, error)
	Logger     zerolog.Logger

	// Now is the clock; nil means time.Now.
	Now func() time.Time
	// Jitter returns a random duration in [0, limit); nil uses math/rand.
	Jitter func(limit time.Duration) time.Duration

	Interval    time.Duration
	BatchSize   int
	MaxBatches  int
	CallTimeout time.Duration
}

// Worker drains the note sync outbox to Bosso. Construct it with New, start
// Run on its own goroutine, and call Nudge after a local note write.
type Worker struct {
	cfg   Config
	nudge chan struct{}
}

// New builds a Worker, filling every unset optional Config field with its
// default.
func New(cfg Config) *Worker {
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	if cfg.Jitter == nil {
		cfg.Jitter = func(limit time.Duration) time.Duration {
			if limit <= 0 {
				return 0
			}
			return rand.N(limit) // #nosec G404 -- retry jitter, not a secret
		}
	}
	if cfg.Interval <= 0 {
		cfg.Interval = DefaultInterval
	}
	if cfg.BatchSize <= 0 {
		cfg.BatchSize = DefaultBatchSize
	}
	if cfg.MaxBatches <= 0 {
		cfg.MaxBatches = DefaultMaxBatches
	}
	if cfg.CallTimeout <= 0 {
		cfg.CallTimeout = DefaultCallTimeout
	}
	// One slot coalesces any number of nudges between drains into one.
	return &Worker{cfg: cfg, nudge: make(chan struct{}, 1)}
}

// Nudge asks the worker to drain now. It never blocks: when a nudge is
// already queued this one is coalesced into it. Safe on a nil Worker.
func (w *Worker) Nudge() {
	if w == nil {
		return
	}
	select {
	case w.nudge <- struct{}{}:
	default:
	}
}

// Run drains once immediately, then on every Interval tick and every nudge,
// until ctx is cancelled. It returns when ctx is done.
func (w *Worker) Run(ctx context.Context) {
	w.Drain(ctx)
	ticker := time.NewTicker(w.cfg.Interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		case <-w.nudge:
		}
		w.Drain(ctx)
	}
}

// TickResult summarises one Drain for logging and tests: how many items were
// sent, the local state each claimed change settled in, how many outcomes a
// newer local edit superseded, and how many tombstones the purge removed.
type TickResult struct {
	Batches    int
	Sent       int
	States     map[domain.NoteSyncStatus]int
	Superseded int
	Purged     int64
}

// Drain runs one tick: at most MaxBatches claims of at most BatchSize rows,
// then a tombstone purge. Exported so tests and callers can run a tick
// synchronously.
func (w *Worker) Drain(ctx context.Context) TickResult {
	res := TickResult{States: map[domain.NoteSyncStatus]int{}}
	log := w.cfg.Logger
	if w.token() == "" {
		// Claiming would bump attempt_count on rows nothing can send yet.
		log.Debug().Msg("note sync: waiting for daemon session token")
		return res
	}
	for res.Batches < w.cfg.MaxBatches && ctx.Err() == nil {
		changes, err := w.cfg.Store.MarkDueClaimed(ctx, w.cfg.Now(), w.cfg.BatchSize)
		if err != nil {
			if ctx.Err() == nil {
				log.Warn().Err(err).Msg("note sync: claim due changes")
			}
			break
		}
		if len(changes) == 0 {
			break
		}
		res.Batches++
		if !w.syncBatch(ctx, changes, &res) || len(changes) < w.cfg.BatchSize {
			// A failed call backs every row off, and a short batch drained
			// what was due; either way another claim this tick finds nothing
			// worth sending.
			break
		}
	}
	if ctx.Err() == nil {
		purged, err := w.cfg.Store.DeleteSettledTombstones(ctx, w.cfg.Now().Add(-tombstoneHorizon))
		if err != nil {
			log.Warn().Err(err).Msg("note sync: purge settled tombstones")
		}
		res.Purged = purged
	}
	w.logTick(res)
	return res
}

// logTick logs counts only — never a body, tag or note id.
func (w *Worker) logTick(res TickResult) {
	if res.Batches == 0 && res.Purged == 0 {
		w.cfg.Logger.Debug().Msg("note sync: nothing due")
		return
	}
	states := zerolog.Dict()
	for state, n := range res.States {
		states.Int(string(state), n)
	}
	w.cfg.Logger.Info().
		Int("batches", res.Batches).
		Int("sent", res.Sent).
		Dict("states", states).
		Int("superseded", res.Superseded).
		Int64("purged_tombstones", res.Purged).
		Msg("note sync: drained outbox")
}

func (w *Worker) token() string {
	if w.cfg.Tokens == nil {
		return ""
	}
	return w.cfg.Tokens.Get()
}

// pending is one claimed change that became a request item.
type pending struct {
	change          db.NoteSyncChange
	item            *pb.NoteSyncItem
	sealedDigest    string
	sealedBodyBytes []byte
	tagHashes       []string
}

type sealedNotePayload struct {
	digest          string
	sealedBodyBytes []byte
	tagHashes       []string
}

// syncBatch sends one claimed batch and records every outcome. It reports
// false when the call as a whole failed, any item came back rate limited, or
// the worker is shutting down, so the caller stops claiming for this tick.
func (w *Worker) syncBatch(ctx context.Context, changes []db.NoteSyncChange, res *TickResult) bool {
	now := w.cfg.Now()
	sendable := make([]pending, 0, len(changes))
	for _, change := range changes {
		item, payload, reason, err := w.buildItem(ctx, change)
		switch {
		case err != nil:
			w.record(ctx, change, domain.NoteSyncFailed, db.NoteSyncOutcomeDetails{
				NextAttemptAt: w.backoff(now, change.AttemptCount),
				Error:         err.Error(),
			}, res)
		case item == nil:
			// Recorded locally and never sent: retrying this version cannot
			// succeed until the note (or its repository) changes.
			w.record(ctx, change, domain.NoteSyncRejected, db.NoteSyncOutcomeDetails{Error: reason}, res)
		default:
			sendable = append(sendable, pending{
				change:          change,
				item:            item,
				sealedDigest:    payload.digest,
				sealedBodyBytes: payload.sealedBodyBytes,
				tagHashes:       payload.tagHashes,
			})
		}
	}
	if len(sendable) == 0 {
		return true
	}

	items := make([]*pb.NoteSyncItem, len(sendable))
	for i, p := range sendable {
		items[i] = p.item
	}
	res.Sent += len(items)
	resp, err := w.call(ctx, items)
	if ctx.Err() != nil {
		// Shutting down: leave the rows as claimed. They are due again on the
		// next start, and resending a version is idempotent.
		return false
	}
	if err != nil {
		w.recordCallFailure(ctx, sendable, err, res)
		return false
	}

	byID := make(map[string]*pb.NoteSyncResult, len(resp.Msg.GetResults()))
	for _, r := range resp.Msg.GetResults() {
		byID[r.GetSourceNoteId()] = r
	}
	rateLimited := false
	for _, p := range sendable {
		r, ok := byID[p.change.NoteID]
		if !ok || r.GetSourceVersion() != p.change.SourceVersion {
			w.record(ctx, p.change, domain.NoteSyncFailed, db.NoteSyncOutcomeDetails{
				NextAttemptAt: w.backoff(now, p.change.AttemptCount),
				Error:         "Bosso returned no result for this note",
			}, res)
			continue
		}
		state, details := w.outcome(r, now, p.change.AttemptCount)
		if state == domain.NoteSyncRateLimited {
			rateLimited = true
		}
		if state == domain.NoteSyncSynced && !p.change.IsDeleted {
			details.SyncedContentDigest = p.sealedDigest
			details.SyncedSealedBody = p.sealedBodyBytes
			details.SyncedTagHashes = p.tagHashes
		}
		w.record(ctx, p.change, state, details, res)
	}
	return !rateLimited
}

// buildItem maps one claimed change to a request item. A nil item with a
// reason means the change is settled locally as rejected; an error means the
// repository lookup or content-key sealing failed and the change should be
// retried.
func (w *Worker) buildItem(ctx context.Context, change db.NoteSyncChange) (*pb.NoteSyncItem, sealedNotePayload, string, error) {
	item := &pb.NoteSyncItem{
		SourceNoteId:  change.NoteID,
		SourceVersion: change.SourceVersion,
		IsDeleted:     change.IsDeleted,
	}
	var repoID string
	if change.IsDeleted {
		if change.TombstoneRepoID == "" || change.TombstoneNoteCreatedAt == nil {
			return nil, sealedNotePayload{}, reasonNoTombstoneMeta, nil
		}
		repoID = change.TombstoneRepoID
		item.SourceCreatedAt = timestamppb.New(*change.TombstoneNoteCreatedAt)
	} else {
		note := change.Note
		if note == nil {
			// MarkDueClaimed never returns a live change without its note; treat a
			// broken invariant as a lookup failure rather than send nothing.
			return nil, sealedNotePayload{}, "", errors.New("claimed note has no content")
		}
		repoID = note.RepoID
		item.SessionId = deref(note.SessionID)
		item.ChatId = deref(note.ChatID)
		item.SourceCreatedAt = timestamppb.New(note.CreatedAt)
		item.SourceUpdatedAt = timestamppb.New(note.UpdatedAt)
	}
	raw, err := w.cfg.Repos.OriginURL(ctx, repoID)
	if err != nil {
		return nil, sealedNotePayload{}, "", fmt.Errorf("look up repository: %w", err)
	}
	origin := vcs.NormalizeRepoURL(raw)
	if origin == "" {
		return nil, sealedNotePayload{}, reasonNoOrigin, nil
	}
	item.RepoOriginUrl = origin
	if change.IsDeleted {
		return item, sealedNotePayload{}, "", nil
	}
	normalizedTags, err := notetag.Normalize(change.Note.Tags)
	if err != nil {
		return nil, sealedNotePayload{}, err.Error(), nil
	}
	sealedBody, payload, err := w.sealLiveNote(origin, change.Note.Body, normalizedTags, change)
	if err != nil {
		return nil, sealedNotePayload{}, "", err
	}
	item.SealedBody = sealedBody
	item.TagHashes = payload.tagHashes
	return item, payload, "", nil
}

func (w *Worker) sealLiveNote(origin, body string, normalizedTags []string, change db.NoteSyncChange) (*pb.SealedBody, sealedNotePayload, error) {
	if w.cfg.ContentKeys == nil {
		return nil, sealedNotePayload{}, errors.New("content keys unavailable")
	}
	scope, ok := w.cfg.ContentKeys.SessionScope("", origin)
	if !ok || scope.OrganizationID == "" {
		return nil, sealedNotePayload{}, errors.New("content key scope unavailable for repository")
	}
	key, ref, legacy, ready := w.cfg.ContentKeys.OrganizationSealingKey(scope.OrganizationID)
	defer clear(key)
	if !ready {
		if legacy {
			return nil, sealedNotePayload{}, errors.New("organization has no content key for sealed note sync")
		}
		return nil, sealedNotePayload{}, errors.New("organization content key unavailable")
	}
	digest := noteContentDigest(scope.OrganizationID, ref, body, normalizedTags)
	wireRef := &pb.ContentKeyRef{
		ScopeKind:  pb.ContentKeyScope(ref.ScopeKind),
		ScopeId:    ref.ScopeID,
		KeyVersion: ref.Version,
	}
	if change.SyncedContentDigest == digest && len(change.SyncedSealedBody) > 0 {
		cached := &pb.SealedBody{}
		if err := proto.Unmarshal(change.SyncedSealedBody, cached); err == nil &&
			cached.GetSealedType() == organizationNoteSealedType &&
			len(cached.GetCiphertext()) > 0 &&
			len(cached.GetSalt()) == contentkey.SaltSize &&
			proto.Equal(cached.GetKeyRef(), wireRef) {
			var tagHashes []string
			switch {
			case len(normalizedTags) == 0:
			case len(change.SyncedTagHashes) == len(normalizedTags):
				tagHashes = change.SyncedTagHashes
			default:
				var hashErr error
				tagHashes, hashErr = w.hashNoteTags(ref, normalizedTags)
				if hashErr != nil {
					return nil, sealedNotePayload{}, hashErr
				}
			}
			return cached, sealedNotePayload{
				digest:          digest,
				sealedBodyBytes: change.SyncedSealedBody,
				tagHashes:       tagHashes,
			}, nil
		}
	}
	tagHashes, err := w.hashNoteTags(ref, normalizedTags)
	if err != nil {
		return nil, sealedNotePayload{}, err
	}
	sealed, err := envelope.Seal(&pb.OrganizationNote{
		OrganizationId: scope.OrganizationID,
		Body:           body,
		Tags:           normalizedTags,
	}, wireRef, organizationNoteIdentityFields, noteBodySealer{key: key})
	if err != nil {
		return nil, sealedNotePayload{}, fmt.Errorf("seal note body: %w", err)
	}
	sealedBody := sealed.GetSealedBody()
	rawSealed, err := (proto.MarshalOptions{Deterministic: true}).Marshal(sealedBody)
	if err != nil {
		return nil, sealedNotePayload{}, fmt.Errorf("marshal sealed note body: %w", err)
	}
	return sealedBody, sealedNotePayload{
		digest:          digest,
		sealedBodyBytes: rawSealed,
		tagHashes:       tagHashes,
	}, nil
}

func (w *Worker) hashNoteTags(ref contentkey.KeyRef, normalizedTags []string) ([]string, error) {
	if len(normalizedTags) == 0 {
		return nil, nil
	}
	v1Key, ok := w.cfg.ContentKeys.Key(contentkey.KeyRef{
		ScopeKind: ref.ScopeKind,
		ScopeID:   ref.ScopeID,
		Version:   1,
	})
	if !ok {
		return nil, errors.New("organization v1 content key unavailable for tag hashing")
	}
	defer clear(v1Key)
	hashes, err := notetag.HashAll(v1Key, normalizedTags)
	if err != nil {
		return nil, fmt.Errorf("hash note tags: %w", err)
	}
	return hashes, nil
}

func noteContentDigest(orgID string, ref contentkey.KeyRef, body string, normalizedTags []string) string {
	h := sha256.New()
	writeLenPrefixed := func(s string) {
		var lenBuf [8]byte
		binary.BigEndian.PutUint64(lenBuf[:], uint64(len(s)))
		_, _ = h.Write(lenBuf[:])
		_, _ = h.Write([]byte(s))
	}
	writeLenPrefixed("bossanova.notesync.digest.v1")
	writeLenPrefixed(orgID)
	var refBuf [8]byte
	binary.BigEndian.PutUint32(refBuf[:4], uint32(ref.ScopeKind))
	binary.BigEndian.PutUint32(refBuf[4:], ref.Version)
	_, _ = h.Write(refBuf[:])
	writeLenPrefixed(ref.ScopeID)
	writeLenPrefixed(body)
	var tagCount [8]byte
	binary.BigEndian.PutUint64(tagCount[:], uint64(len(normalizedTags)))
	_, _ = h.Write(tagCount[:])
	for _, tag := range normalizedTags {
		writeLenPrefixed(tag)
	}
	return hex.EncodeToString(h.Sum(nil))
}

type noteBodySealer struct{ key []byte }

func (s noteBodySealer) Seal(ref *pb.ContentKeyRef, aad, body []byte) (*pb.SealedBody, error) {
	sealed, err := contentkey.Seal(s.key, contentkey.KeyRef{
		ScopeKind: contentkey.ScopeKind(ref.GetScopeKind()),
		ScopeID:   ref.GetScopeId(),
		Version:   ref.GetKeyVersion(),
	}, aad, body)
	if err != nil {
		return nil, err
	}
	return &pb.SealedBody{
		KeyRef:     proto.CloneOf(ref),
		Salt:       sealed.Salt,
		Ciphertext: sealed.Ciphertext,
	}, nil
}

// call sends one batch with the daemon session token. On Unauthenticated it
// re-registers exactly once, rotates the shared token, and retries — the same
// self-heal the snapshot publisher uses. The first attempt, the re-register
// and the retry each get their own CallTimeout, so a slow rejection cannot
// starve the retry that the rotated token makes possible.
func (w *Worker) call(ctx context.Context, items []*pb.NoteSyncItem) (*connect.Response[pb.SyncDaemonNotesResponse], error) {
	attempt := func(token string) (*connect.Response[pb.SyncDaemonNotesResponse], error) {
		callCtx, cancel := context.WithTimeout(ctx, w.cfg.CallTimeout)
		defer cancel()
		req := connect.NewRequest(&pb.SyncDaemonNotesRequest{Items: items})
		req.Header().Set("Authorization", "Bearer "+token)
		return w.cfg.Client.SyncDaemonNotes(callCtx, req)
	}
	token := w.token()
	resp, err := attempt(token)
	if err == nil || connect.CodeOf(err) != connect.CodeUnauthenticated || w.cfg.ReRegister == nil {
		return resp, err
	}
	regCtx, cancelReg := context.WithTimeout(ctx, w.cfg.CallTimeout)
	newTok, regErr := w.cfg.ReRegister(regCtx)
	cancelReg()
	switch {
	case regErr != nil:
		w.cfg.Logger.Warn().Err(regErr).Msg("note sync: re-register after auth rejection failed")
		return nil, err
	case newTok == "":
		w.cfg.Logger.Warn().Msg("note sync: re-register returned empty session token")
		return nil, err
	}
	// Another feed may already have rotated the token; then use the winner.
	retryToken, _ := AdoptReRegisteredToken(w.cfg.Tokens, token, newTok)
	w.cfg.Logger.Info().Msg("note sync: rotated session_token after auth rejection")
	return attempt(retryToken)
}

// recordCallFailure settles every sent item after the call as a whole failed.
// PermissionDenied means the daemon owner lost cloud access: every item is
// not_entitled and re-checked hourly. Anything else — transport, 5xx,
// timeout, a still-rejected token — is a transient failure with backoff.
func (w *Worker) recordCallFailure(ctx context.Context, sent []pending, err error, res *TickResult) {
	now := w.cfg.Now()
	denied := connect.CodeOf(err) == connect.CodePermissionDenied
	w.cfg.Logger.Warn().Err(err).Int("items", len(sent)).Bool("permission_denied", denied).
		Msg("note sync: SyncDaemonNotes failed")
	for _, p := range sent {
		if denied {
			next := now.Add(entitlementRetry)
			w.record(ctx, p.change, domain.NoteSyncNotEntitled, db.NoteSyncOutcomeDetails{
				NextAttemptAt: &next,
				Error:         "the daemon owner does not have cloud access",
			}, res)
			continue
		}
		w.record(ctx, p.change, domain.NoteSyncFailed, db.NoteSyncOutcomeDetails{
			NextAttemptAt: w.backoff(now, p.change.AttemptCount),
			Error:         fmt.Sprintf("sync call failed (%s)", connect.CodeOf(err)),
		}, res)
	}
}

// outcome maps one per-item result to the local state and retry schedule.
func (w *Worker) outcome(r *pb.NoteSyncResult, now time.Time, attempt int) (domain.NoteSyncStatus, db.NoteSyncOutcomeDetails) {
	details := db.NoteSyncOutcomeDetails{Error: r.GetReason()}
	if org := r.GetOrganizationId(); org != "" {
		details.OrganizationID = &org
	}
	switch r.GetOutcome() {
	case pb.NoteSyncOutcome_NOTE_SYNC_OUTCOME_SYNCED, pb.NoteSyncOutcome_NOTE_SYNC_OUTCOME_STALE:
		// STALE: Bosso already holds this version or a newer one.
		return domain.NoteSyncSynced, details
	case pb.NoteSyncOutcome_NOTE_SYNC_OUTCOME_SUPPRESSED:
		return domain.NoteSyncSuppressed, details
	case pb.NoteSyncOutcome_NOTE_SYNC_OUTCOME_EXPIRED:
		return domain.NoteSyncExpired, details
	case pb.NoteSyncOutcome_NOTE_SYNC_OUTCOME_REJECTED:
		return domain.NoteSyncRejected, details
	case pb.NoteSyncOutcome_NOTE_SYNC_OUTCOME_RATE_LIMITED:
		next := now.Add(backoffBase)
		if r.GetRetryAt().IsValid() {
			if at := r.GetRetryAt().AsTime(); at.After(now) {
				next = at
			}
		}
		next = next.Add(w.cfg.Jitter(rateLimitJitter))
		details.NextAttemptAt = &next
		return domain.NoteSyncRateLimited, details
	case pb.NoteSyncOutcome_NOTE_SYNC_OUTCOME_NOT_ENTITLED:
		next := now.Add(entitlementRetry)
		details.NextAttemptAt = &next
		return domain.NoteSyncNotEntitled, details
	case pb.NoteSyncOutcome_NOTE_SYNC_OUTCOME_ORGANIZATION_REFUSED:
		next := now.Add(entitlementRetry)
		details.NextAttemptAt = &next
		return domain.NoteSyncRefused, details
	default:
		// An outcome this daemon does not know (a newer Bosso): retry with
		// backoff rather than settle on a guess.
		details.NextAttemptAt = w.backoff(now, attempt)
		details.Error = fmt.Sprintf("unrecognised sync outcome %s", r.GetOutcome())
		return domain.NoteSyncFailed, details
	}
}

// backoff schedules the retry after the attempt-th failed attempt: 30 s
// doubling per attempt, capped at 30 minutes, with equal jitter (the delay is
// half fixed, half random) so the result stays within the cap.
func (w *Worker) backoff(now time.Time, attempt int) *time.Time {
	delay := backoffCap
	if attempt < 1 {
		attempt = 1
	}
	if shift := attempt - 1; shift < 16 {
		if d := backoffBase << shift; d < backoffCap {
			delay = d
		}
	}
	half := delay / 2
	next := now.Add(half + w.cfg.Jitter(half+1))
	return &next
}

// record applies one outcome and tallies it. A version a newer local edit has
// superseded is dropped by the store and counted as superseded.
func (w *Worker) record(ctx context.Context, change db.NoteSyncChange, state domain.NoteSyncStatus,
	details db.NoteSyncOutcomeDetails, res *TickResult,
) {
	applied, err := w.cfg.Store.RecordOutcome(ctx, change.NoteID, change.SourceVersion, state, details)
	if err != nil {
		if ctx.Err() == nil {
			w.cfg.Logger.Warn().Err(err).Str("state", string(state)).Msg("note sync: record outcome")
		}
		return
	}
	if !applied {
		res.Superseded++
		return
	}
	res.States[state]++
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

// RepoStoreOrigins adapts a db.RepoStore to RepoOrigins.
type RepoStoreOrigins struct {
	Repos db.RepoStore
}

// OriginURL implements RepoOrigins. A repository that no longer exists has no
// origin.
func (r RepoStoreOrigins) OriginURL(ctx context.Context, repoID string) (string, error) {
	repo, err := r.Repos.Get(ctx, repoID)
	if errors.Is(err, domain.ErrNotFound) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	return repo.OriginURL, nil
}
