package autoarchive

import (
	"context"
	"time"

	"github.com/recurser/bossalib/kit/safego"
	"github.com/recurser/bossalib/kit/vcs"
	"github.com/recurser/bossalib/machine"
	"github.com/recurser/bossalib/models"
	"github.com/recurser/bossd/internal/adapter/tmux"
	"github.com/recurser/bossd/internal/domain"
	"github.com/recurser/bossd/internal/status"
	"github.com/rs/zerolog"
)

const (
	// tickInterval is how often activity is recorded and the rules evaluated.
	// Idle panes are reclaimed after hours and a closed PR's panes after half
	// a minute, so this sees what they did.
	tickInterval = 30 * time.Second
	// retryAfter spaces the attempts on a session a rule chose but could not
	// archive, so its worktree and PR are not read every tick.
	retryAfter = 15 * time.Minute
)

// The worker's view of the daemon.
type (
	// Sessions reads session rows.
	Sessions interface {
		Get(ctx context.Context, id string) (*models.Session, error)
		ListActive(ctx context.Context, repoID string) ([]*models.Session, error)
	}
	// Repos reads repositories and their settings.
	Repos interface {
		Get(ctx context.Context, id string) (*domain.Repo, error)
	}
	// Chats lists a session's chats.
	Chats interface {
		ListBySession(ctx context.Context, sessionID string) ([]*domain.AgentChat, error)
	}
	// Records persists what the rules observe.
	Records interface {
		GetHeartbeat(ctx context.Context) (time.Time, error)
		SetHeartbeat(ctx context.Context, at time.Time) error
		SetReason(ctx context.Context, sessionID string, reason models.AutoArchiveReason) error
		SetHold(ctx context.Context, sessionID string, hold models.AutoArchiveHold) (bool, error)
		RecordActivity(ctx context.Context, sessionID string, at time.Time) error
		RecordPersonReply(ctx context.Context, sessionID string, at time.Time) error
		SetAwaitingAnswer(ctx context.Context, sessionID string, awaiting bool) error
	}
	// Panes reads the live tmux sessions.
	Panes interface {
		ListSessionActivity(ctx context.Context) ([]tmux.SessionActivity, error)
	}
	// Statuses reads the chat status tracker.
	Statuses interface {
		GetBatch(agentSessionIDs []string) map[string]*status.Entry
		Waiting(agentSessionID string) string
	}
	// Displays reads the display status tracker.
	Displays interface {
		Get(sessionID string) *status.DisplayEntry
	}
	// PullRequests reads a PR from the provider.
	PullRequests interface {
		GetPRStatus(ctx context.Context, repoPath string, prID int) (*vcs.PRStatus, error)
	}
	// Archiver archives a session nothing else is using. eligible is asked
	// once the archive is claimed, and record runs between the archive and
	// the update announcing it.
	Archiver interface {
		ArchiveByRule(ctx context.Context, sessionID string, eligible func(context.Context) bool, record func(context.Context)) (bool, error)
		// KeepsArchiveHold reports whether the session's hold is from an
		// archive someone asked for, or an unattended removal, that still
		// would lose files.
		KeepsArchiveHold(ctx context.Context, sessionID string) bool
	}
)

// Config wires a Worker. Every field but Now, Displays, PullRequests,
// Scheduled and Running is required.
type Config struct {
	Sessions     Sessions
	Repos        Repos
	Chats        Chats
	Records      Records
	Panes        Panes
	Statuses     Statuses
	Displays     Displays
	PullRequests PullRequests
	Archiver     Archiver
	// Scheduled reports whether a cron job or a callback still targets one of
	// the chats; archiving would disable it.
	Scheduled func(ctx context.Context, agentSessionIDs []string) (bool, error)
	// Running reports whether a headless agent run is live for the chat.
	Running func(agentName, agentSessionID string) bool
	// IsZeroOutput reports a session whose archive deletes its row.
	IsZeroOutput func(*models.Session) bool
	Now          func() time.Time
	Logger       zerolog.Logger
}

// Worker records activity and applies the rules.
type Worker struct {
	cfg      Config
	quiet    time.Time
	lastTick time.Time
	started  bool
	retry    map[string]time.Time
}

// New returns a Worker.
func New(cfg Config) *Worker {
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	if cfg.IsZeroOutput == nil {
		cfg.IsZeroOutput = func(*models.Session) bool { return false }
	}
	return &Worker{cfg: cfg, retry: map[string]time.Time{}}
}

// Run ticks until ctx ends. The returned channel closes when it has stopped.
func (w *Worker) Run(ctx context.Context) <-chan struct{} {
	return safego.Go(w.cfg.Logger, func() {
		ticker := time.NewTicker(tickInterval)
		defer ticker.Stop()
		for {
			w.Tick(ctx)
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
		}
	})
}

// Tick records what is happening and archives what the rules allow.
func (w *Worker) Tick(ctx context.Context) {
	// Wall clock: the monotonic reading stops while the machine sleeps.
	now := w.cfg.Now().Round(0)
	if !w.beat(ctx, now) {
		return
	}
	// An unreadable tmux is not an empty one: decide nothing this tick.
	panes, err := w.panes(ctx)
	if err != nil {
		w.cfg.Logger.Warn().Err(err).Msg("auto-archive: list tmux sessions")
		return
	}
	sessions, err := w.cfg.Sessions.ListActive(ctx, "")
	if err != nil {
		w.cfg.Logger.Warn().Err(err).Msg("auto-archive: list sessions")
		return
	}
	worktrees := map[string]int{}
	for _, sess := range sessions {
		worktrees[sess.WorktreePath]++
	}
	for _, sess := range sessions {
		if ctx.Err() != nil {
			return
		}
		view, err := w.observe(ctx, sess, panes, now)
		if err != nil {
			w.cfg.Logger.Warn().Err(err).Str("session", sess.ID).Msg("auto-archive: observe")
			continue
		}
		if now.Before(w.quiet) || view.busy || now.Before(w.retry[sess.ID]) {
			continue
		}
		w.apply(ctx, sess.ID, worktrees, now)
	}
}

// beat stores the heartbeat and extends the quiet period after a gap.
func (w *Worker) beat(ctx context.Context, now time.Time) bool {
	previous := w.lastTick
	if !w.started {
		stored, err := w.cfg.Records.GetHeartbeat(ctx)
		if err != nil {
			w.cfg.Logger.Warn().Err(err).Msg("auto-archive: read heartbeat")
			return false
		}
		previous = stored
	}
	w.quiet = quietUntil(w.quiet, previous, now, !w.started)
	w.started, w.lastTick = true, now
	if err := w.cfg.Records.SetHeartbeat(ctx, now); err != nil {
		w.cfg.Logger.Warn().Err(err).Msg("auto-archive: write heartbeat")
	}
	return true
}

func (w *Worker) panes(ctx context.Context) (map[string]tmux.SessionActivity, error) {
	list, err := w.cfg.Panes.ListSessionActivity(ctx)
	if err != nil {
		return nil, err
	}
	byName := make(map[string]tmux.SessionActivity, len(list))
	for _, pane := range list {
		byName[pane.Name] = pane
	}
	return byName, nil
}

// sessionView is what one tick saw of a session's chats and panes.
type sessionView struct {
	// busy is a working, limited, asking or waiting chat, a headless run, an
	// attached client, or a live pane nothing has read yet.
	busy     bool
	chatIDs  []string
	typedAt  time.Time
	activeAt time.Time
}

func (w *Worker) look(ctx context.Context, sess *models.Session, panes map[string]tmux.SessionActivity, now time.Time) (sessionView, bool, bool, error) {
	var view sessionView
	chats, err := w.cfg.Chats.ListBySession(ctx, sess.ID)
	if err != nil {
		return view, false, false, err
	}
	for _, chat := range chats {
		view.chatIDs = append(view.chatIDs, chat.AgentSessionID)
	}
	entries := w.cfg.Statuses.GetBatch(view.chatIDs)
	names := map[string]bool{tmux.SessionName(sess.RepoID, sess.ID): true}
	if sess.TmuxSessionName != nil {
		names[*sess.TmuxSessionName] = true
	}
	asking, progressing := false, false
	for _, chat := range chats {
		chatNames := []string{tmux.ChatSessionName(sess.RepoID, chat.AgentSessionID)}
		if chat.TmuxSessionName != nil {
			chatNames = append(chatNames, *chat.TmuxSessionName)
		}
		live := false
		for _, name := range chatNames {
			names[name] = true
			_, up := panes[name]
			live = live || up
		}
		if w.cfg.Statuses.Waiting(chat.AgentSessionID) != "" {
			view.busy, view.activeAt = true, now
		}
		switch entry := entries[chat.AgentSessionID]; {
		case entry == nil:
			view.busy = view.busy || live
		case entry.IsWorking():
			view.busy, view.activeAt, progressing = true, now, true
		case entry.IsLimited():
			view.busy, view.activeAt = true, now
		case entry.IsAsking():
			view.busy, asking = true, true
		case entry.IsIdle():
			progressing = true
		}
		if w.cfg.Running != nil && w.cfg.Running(chat.AgentName, chat.AgentSessionID) {
			view.busy, view.activeAt = true, now
		}
	}
	for name := range names {
		pane, up := panes[name]
		if !up {
			continue
		}
		if pane.AttachedClients > 0 {
			view.busy = true
		}
		if pane.LastOutput.After(view.activeAt) {
			view.activeAt = pane.LastOutput
		}
		if typed := pane.TypedAt(); typed.After(view.typedAt) {
			view.typedAt = typed
		}
	}
	return view, asking, progressing && !asking, nil
}

// observe writes down what this tick saw, for the ticks that come after the
// panes are gone.
func (w *Worker) observe(ctx context.Context, sess *models.Session, panes map[string]tmux.SessionActivity, now time.Time) (sessionView, error) {
	view, asking, answered, err := w.look(ctx, sess, panes, now)
	if err != nil {
		return view, err
	}
	// A minute's resolution keeps a busy daemon from writing every tick.
	if newer(view.activeAt, sess.LastActiveAt, time.Minute) {
		if err := w.cfg.Records.RecordActivity(ctx, sess.ID, view.activeAt); err != nil {
			return view, err
		}
	}
	if newer(view.typedAt, sess.PersonRepliedAt, 0) {
		if err := w.cfg.Records.RecordPersonReply(ctx, sess.ID, view.typedAt); err != nil {
			return view, err
		}
	}
	if asking && !sess.IsAwaitingAnswer || answered && sess.IsAwaitingAnswer {
		if err := w.cfg.Records.SetAwaitingAnswer(ctx, sess.ID, asking); err != nil {
			return view, err
		}
	}
	return view, nil
}

func newer(at time.Time, stored *time.Time, resolution time.Duration) bool {
	if at.IsZero() {
		return false
	}
	// Stored times keep milliseconds.
	at = at.Truncate(time.Millisecond)
	return stored == nil || at.Sub(*stored) > resolution
}

// apply archives one session if a rule takes it.
func (w *Worker) apply(ctx context.Context, sessionID string, worktrees map[string]int, now time.Time) {
	// Read again: observe may have just written to the row.
	sess, repo, ok := w.read(ctx, sessionID)
	if !ok {
		return
	}
	reason := candidate(sess, repo, w.cfg.IsZeroOutput(sess), now)
	if reason == models.AutoArchiveReasonNone || !w.ruleHolds(ctx, sess, repo, reason, now) {
		w.clearHold(ctx, sess, now)
		return
	}
	// Archiving removes the worktree, so another session must not be in it.
	if sess.WorktreePath != "" && sess.WorktreePath != repo.LocalPath && worktrees[sess.WorktreePath] > 1 {
		return
	}
	archived, err := w.cfg.Archiver.ArchiveByRule(ctx, sessionID,
		func(ctx context.Context) bool { return w.stillEligible(ctx, sessionID, reason) },
		func(ctx context.Context) {
			if err := w.cfg.Records.SetReason(ctx, sessionID, reason); err != nil {
				w.cfg.Logger.Warn().Err(err).Str("session", sessionID).Msg("auto-archive: record reason")
			}
		})
	switch {
	case err != nil:
		w.cfg.Logger.Warn().Err(err).Str("session", sessionID).Msg("auto-archive failed")
	case archived:
		delete(w.retry, sessionID)
		w.cfg.Logger.Info().Str("session", sessionID).Str("reason", string(reason)).Msg("session archived automatically")
		return
	}
	w.retry[sessionID] = now.Add(retryAfter)
}

// clearHold drops the reason for a skipped archive once no rule wants the
// session. A merged session's belongs to archive-after-merge, which keeps
// retrying it, and a requested archive's or an unattended removal's stays while
// it still would lose files.
func (w *Worker) clearHold(ctx context.Context, sess *models.Session, now time.Time) {
	if sess.AutoArchiveHold == models.AutoArchiveHoldNone || sess.State == machine.Merged {
		return
	}
	if w.cfg.Archiver.KeepsArchiveHold(ctx, sess.ID) {
		// A removal's hold outlives restarts, so it is not read every tick.
		if sess.IsRemovalHeld {
			w.retry[sess.ID] = now.Add(retryAfter)
		}
		return
	}
	if _, err := w.cfg.Records.SetHold(ctx, sess.ID, models.AutoArchiveHoldNone); err != nil {
		w.cfg.Logger.Warn().Err(err).Str("session", sess.ID).Msg("auto-archive: clear hold")
	}
}

func (w *Worker) read(ctx context.Context, sessionID string) (*models.Session, *domain.Repo, bool) {
	sess, err := w.cfg.Sessions.Get(ctx, sessionID)
	if err != nil {
		w.cfg.Logger.Warn().Err(err).Str("session", sessionID).Msg("auto-archive: read session")
		return nil, nil, false
	}
	repo, err := w.cfg.Repos.Get(ctx, sess.RepoID)
	if err != nil {
		w.cfg.Logger.Warn().Err(err).Str("session", sessionID).Msg("auto-archive: read repo")
		return nil, nil, false
	}
	return sess, repo, true
}

// ruleHolds checks what the row cannot say: for a closed PR, the provider's own
// account of it, read fresh.
func (w *Worker) ruleHolds(ctx context.Context, sess *models.Session, repo *domain.Repo, reason models.AutoArchiveReason, now time.Time) bool {
	if reason != models.AutoArchiveReasonPRClosed {
		return true
	}
	if w.cfg.Displays == nil || w.cfg.PullRequests == nil {
		return false
	}
	// The display status is a cheap first filter, so open PRs cost no read.
	if entry := w.cfg.Displays.Get(sess.ID); entry == nil || entry.Status != vcs.DisplayStatusClosed {
		return false
	}
	pr, err := w.cfg.PullRequests.GetPRStatus(ctx, repo.OriginURL, *sess.PRNumber)
	if err != nil {
		w.cfg.Logger.Warn().Err(err).Str("session", sess.ID).Msg("auto-archive: read PR")
		return false
	}
	return pr != nil && pr.State == vcs.PRStateClosed && pr.ClosedAt != nil && now.Sub(*pr.ClosedAt) >= PRClosedAfter
}

// stillEligible repeats every check at the moment of the archive.
func (w *Worker) stillEligible(ctx context.Context, sessionID string, reason models.AutoArchiveReason) bool {
	now := w.cfg.Now().Round(0)
	panes, err := w.panes(ctx)
	if err != nil {
		return false
	}
	sess, _, ok := w.read(ctx, sessionID)
	if !ok {
		return false
	}
	view, err := w.observe(ctx, sess, panes, now)
	if err != nil || view.busy {
		return false
	}
	// Read again: observe may have just written to the row.
	sess, repo, ok := w.read(ctx, sessionID)
	if !ok || candidate(sess, repo, w.cfg.IsZeroOutput(sess), now) != reason {
		return false
	}
	if w.cfg.Scheduled != nil {
		scheduled, err := w.cfg.Scheduled(ctx, view.chatIDs)
		if err != nil || scheduled {
			return false
		}
	}
	return w.ruleHolds(ctx, sess, repo, reason, now)
}
