package autoarchive

import (
	"context"
	"errors"
	"testing"
	"time"

	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/kit/vcs"
	"github.com/recurser/bossalib/machine"
	"github.com/recurser/bossalib/models"
	"github.com/rs/zerolog"

	"github.com/recurser/bossd/internal/adapter/tmux"
	"github.com/recurser/bossd/internal/db"
	"github.com/recurser/bossd/internal/dbtest"
	"github.com/recurser/bossd/internal/domain"
	"github.com/recurser/bossd/internal/status"
)

const day = 24 * time.Hour

// world is a Worker over real stores, with tmux, the trackers, the PR provider
// and the clock played by the test.
type world struct {
	t        *testing.T
	worker   *Worker
	sessions db.SessionStore
	repos    db.RepoStore
	records  *db.SQLiteAutoArchiveStore
	repo     *domain.Repo
	sess     *models.Session
	chatID   string
	pane     string

	now       time.Time
	panes     []tmux.SessionActivity
	panesErr  error
	entries   map[string]*status.Entry
	display   *status.DisplayEntry
	pr        *vcs.PRStatus
	scheduled bool
	running   bool
	// keepsHold plays a requested archive's hold that still would lose files.
	keepsHold bool
}

func (w *world) ListSessionActivity(context.Context) ([]tmux.SessionActivity, error) {
	return w.panes, w.panesErr
}

func (w *world) GetBatch([]string) map[string]*status.Entry { return w.entries }
func (w *world) Waiting(string) string                      { return "" }

type displays struct{ w *world }

func (d displays) Get(string) *status.DisplayEntry { return d.w.display }

func (w *world) GetPRStatus(context.Context, string, int) (*vcs.PRStatus, error) { return w.pr, nil }

func (w *world) KeepsArchiveHold(context.Context, string) bool { return w.keepsHold }

// ArchiveByRule stands in for the server, which owns the claim and the
// unsaved-work check.
func (w *world) ArchiveByRule(ctx context.Context, id string, eligible func(context.Context) bool, record func(context.Context)) (bool, error) {
	if !eligible(ctx) {
		return false, nil
	}
	if err := w.sessions.MarkArchived(ctx, id); err != nil {
		return false, err
	}
	record(ctx)
	return true, nil
}

func newWorld(t *testing.T) *world {
	t.Helper()
	ctx := context.Background()
	database := dbtest.New(t)
	repos, sessions, chats := db.NewRepoStore(database), db.NewSessionStore(database), db.NewAgentChatStore(database)
	repo, err := repos.Create(ctx, db.CreateRepoParams{
		DisplayName: "demo", LocalPath: t.TempDir(), OriginURL: "https://github.com/acme/demo",
		DefaultBaseBranch: "main", WorktreeBaseDir: t.TempDir(),
	})
	if err != nil {
		t.Fatalf("create repo: %v", err)
	}
	sess, err := sessions.Create(ctx, db.CreateSessionParams{
		RepoID: repo.ID, Title: "a chat", WorktreePath: t.TempDir(), BranchName: "work", BaseBranch: "main",
	})
	if err != nil {
		t.Fatalf("create session: %v", err)
	}
	implementing := int(machine.ImplementingPlan)
	if _, err := sessions.Update(ctx, sess.ID, db.UpdateSessionParams{State: &implementing}); err != nil {
		t.Fatalf("set state: %v", err)
	}
	const chatID = "chat-0001-aaaa"
	if _, err := chats.Create(ctx, db.CreateAgentChatParams{SessionID: sess.ID, AgentSessionID: chatID, Title: "chat"}); err != nil {
		t.Fatalf("create chat: %v", err)
	}
	w := &world{
		t: t, sessions: sessions, repos: repos, records: db.NewAutoArchiveStore(database),
		repo: repo, sess: sess, chatID: chatID, pane: tmux.ChatSessionName(repo.ID, chatID),
		now: time.Now(), entries: map[string]*status.Entry{},
	}
	w.worker = New(Config{
		Sessions: sessions, Repos: repos, Chats: chats, Records: w.records,
		Panes: w, Statuses: w, Displays: displays{w}, PullRequests: w, Archiver: w,
		Scheduled: func(context.Context, []string) (bool, error) { return w.scheduled, nil },
		Running:   func(string, string) bool { return w.running },
		Now:       func() time.Time { return w.now },
		Logger:    zerolog.Nop(),
	})
	return w
}

// tickAt runs one tick of a daemon that has been awake and past its start
// grace all along.
func (w *world) tickAt(at time.Time) {
	w.now = at
	w.worker.started, w.worker.lastTick, w.worker.quiet = true, at.Add(-tickInterval), time.Time{}
	w.worker.retry = map[string]time.Time{}
	w.worker.Tick(context.Background())
}

func (w *world) after(age time.Duration) { w.tickAt(w.sess.CreatedAt.Add(age)) }

func (w *world) update(params db.UpdateSessionParams) {
	w.t.Helper()
	if _, err := w.sessions.Update(context.Background(), w.sess.ID, params); err != nil {
		w.t.Fatalf("update session: %v", err)
	}
}

func (w *world) current() *models.Session {
	w.t.Helper()
	sess, err := w.sessions.Get(context.Background(), w.sess.ID)
	if err != nil {
		w.t.Fatalf("get session: %v", err)
	}
	return sess
}

func (w *world) expect(reason models.AutoArchiveReason) {
	w.t.Helper()
	sess := w.current()
	if reason == models.AutoArchiveReasonNone {
		if sess.ArchivedAt != nil {
			w.t.Fatalf("session was archived (%q)", sess.AutoArchiveReason)
		}
		return
	}
	if sess.ArchivedAt == nil || sess.AutoArchiveReason != reason {
		w.t.Fatalf("archived = %v, reason = %q, want %q", sess.ArchivedAt != nil, sess.AutoArchiveReason, reason)
	}
}

// closedPR gives the session a PR that closed unmerged at closedAt.
func (w *world) closedPR(closedAt time.Time) {
	number := 7
	ptr := &number
	w.update(db.UpdateSessionParams{PRNumber: &ptr})
	w.display = &status.DisplayEntry{Status: vcs.DisplayStatusClosed}
	w.pr = &vcs.PRStatus{State: vcs.PRStateClosed, ClosedAt: &closedAt}
}

// A repository added after the upgrade has both rules on.
func TestANewRepositoryHasBothRulesOn_Sessions_AC306323(t *testing.T) {
	w := newWorld(t)
	if !w.repo.ShouldArchiveSessionsAfterPRClose || !w.repo.ShouldArchiveIdleSessions {
		t.Fatalf("rules = %v, %v, want both on", w.repo.ShouldArchiveSessionsAfterPRClose, w.repo.ShouldArchiveIdleSessions)
	}
}

func TestIdleSessionIsArchivedAfterSevenDays_Sessions_AC306322(t *testing.T) {
	w := newWorld(t)
	w.after(IdleAfter - time.Hour)
	w.expect(models.AutoArchiveReasonNone)
	w.after(IdleAfter + time.Minute)
	w.expect(models.AutoArchiveReasonIdle)
}

func TestClosedPRSessionIsArchivedADayAfterTheClose_Sessions_AC306322(t *testing.T) {
	w := newWorld(t)
	closed := w.sess.CreatedAt
	w.closedPR(closed)
	w.tickAt(closed.Add(PRClosedAfter - time.Hour))
	w.expect(models.AutoArchiveReasonNone)
	w.tickAt(closed.Add(PRClosedAfter + time.Minute))
	w.expect(models.AutoArchiveReasonPRClosed)
}

func TestEachRuleCanBeTurnedOff_Sessions_AC306323(t *testing.T) {
	off := false
	for name, tc := range map[string]struct {
		params db.UpdateRepoParams
		closed bool
	}{
		"idle":      {params: db.UpdateRepoParams{ShouldArchiveIdleSessions: &off}},
		"closed PR": {params: db.UpdateRepoParams{ShouldArchiveSessionsAfterPRClose: &off}, closed: true},
	} {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t)
			if _, err := w.repos.Update(context.Background(), w.repo.ID, tc.params); err != nil {
				t.Fatalf("update repo: %v", err)
			}
			if tc.closed {
				w.closedPR(w.sess.CreatedAt)
			}
			w.after(IdleAfter + day)
			w.expect(models.AutoArchiveReasonNone)
		})
	}
}

func TestExemptions_Sessions_AC306322(t *testing.T) {
	ctx := context.Background()
	entry := func(s pb.ChatStatus) func(*world) {
		return func(w *world) { w.entries[w.chatID] = &status.Entry{Status: s} }
	}
	for name, tc := range map[string]struct {
		age     time.Duration
		arrange func(*world)
	}{
		"orchestrator idle for 30 days": {30 * day, func(w *world) {
			on := true
			w.update(db.UpdateSessionParams{IsOrchestrator: &on})
		}},
		"the person replied 20 days ago": {21 * day, func(w *world) {
			if err := w.records.RecordPersonReply(ctx, w.sess.ID, w.sess.CreatedAt.Add(day)); err != nil {
				w.t.Fatal(err)
			}
		}},
		"waiting on a question": {8 * day, func(w *world) {
			if err := w.records.SetAwaitingAnswer(ctx, w.sess.ID, true); err != nil {
				w.t.Fatal(err)
			}
		}},
		"working": {8 * day, entry(pb.ChatStatus_CHAT_STATUS_WORKING)},
		"limited": {8 * day, entry(pb.ChatStatus_CHAT_STATUS_LIMITED)},
		"asking":  {8 * day, entry(pb.ChatStatus_CHAT_STATUS_QUESTION)},
		"live pane nothing has read": {8 * day, func(w *world) {
			w.panes = []tmux.SessionActivity{{Name: w.pane, Created: w.sess.CreatedAt}}
		}},
		"attached client": {8 * day, func(w *world) {
			entry(pb.ChatStatus_CHAT_STATUS_IDLE)(w)
			w.panes = []tmux.SessionActivity{{Name: w.pane, Created: w.sess.CreatedAt, AttachedClients: 1}}
		}},
		"headless run":        {8 * day, func(w *world) { w.running = true }},
		"cron or callback":    {8 * day, func(w *world) { w.scheduled = true }},
		"tmux cannot be read": {8 * day, func(w *world) { w.panesErr = errors.New("boom") }},
		"replies not tracked yet": {8 * day, func(w *world) {
			w.worker.cfg.Sessions = trackingSince{w.sessions, w.sess.CreatedAt}
		}},
	} {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t)
			tc.arrange(w)
			w.after(tc.age)
			w.expect(models.AutoArchiveReasonNone)
		})
	}
}

// trackingSince reads every row as one that predates reply tracking.
type trackingSince struct {
	db.SessionStore
	at time.Time
}

func (s trackingSince) Get(ctx context.Context, id string) (*models.Session, error) {
	sess, err := s.SessionStore.Get(ctx, id)
	if err == nil {
		sess.ReplyTrackingStartedAt = &s.at
	}
	return sess, err
}

// Typing into the pane, which tmux dates, keeps the session after the pane is
// gone.
func TestTypingInTheTerminalCountsAsAReply(t *testing.T) {
	w := newWorld(t)
	typed := w.sess.CreatedAt.Add(time.Hour).Truncate(time.Second)
	w.entries[w.chatID] = &status.Entry{Status: pb.ChatStatus_CHAT_STATUS_IDLE}
	w.panes = []tmux.SessionActivity{{Name: w.pane, Created: w.sess.CreatedAt, LastInput: typed, LastOutput: typed}}
	w.after(2 * time.Hour)
	w.panes, w.entries = nil, map[string]*status.Entry{}
	w.after(IdleAfter + 2*day)
	w.expect(models.AutoArchiveReasonNone)
}

// Output a person did not type, such as a delivered message, is activity but
// no reply: the session goes once it has been quiet for seven days.
func TestPaneOutputDelaysTheIdleRule(t *testing.T) {
	w := newWorld(t)
	printed := w.sess.CreatedAt.Add(3 * day).Truncate(time.Second)
	w.entries[w.chatID] = &status.Entry{Status: pb.ChatStatus_CHAT_STATUS_IDLE}
	w.panes = []tmux.SessionActivity{{Name: w.pane, Created: w.sess.CreatedAt, LastInput: w.sess.CreatedAt, LastOutput: printed}}
	w.tickAt(printed)
	w.panes, w.entries = nil, map[string]*status.Entry{}
	w.after(IdleAfter + day)
	w.expect(models.AutoArchiveReasonNone)
	w.tickAt(printed.Add(IdleAfter + time.Minute))
	w.expect(models.AutoArchiveReasonIdle)
}

func TestARestoredSessionIsNotArchivedAgain_Sessions_AC306322(t *testing.T) {
	for name, closed := range map[string]bool{"idle": false, "closed PR": true} {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t)
			if closed {
				w.closedPR(w.sess.CreatedAt)
			}
			w.after(IdleAfter + time.Minute)
			if w.current().ArchivedAt == nil {
				t.Fatal("setup: not archived")
			}
			if _, err := w.sessions.SetResurrectedState(context.Background(), w.sess.ID, int(machine.ImplementingPlan)); err != nil {
				t.Fatalf("restore: %v", err)
			}
			w.after(60 * day)
			w.expect(models.AutoArchiveReasonNone)
		})
	}
}

// A daemon that was off for a month waits a day before it archives anything.
func TestADaemonBackFromAMonthOffWaitsADay_Sessions_AC306322(t *testing.T) {
	w := newWorld(t)
	ctx := context.Background()
	if err := w.records.SetHeartbeat(ctx, w.sess.CreatedAt); err != nil {
		t.Fatal(err)
	}
	back := w.sess.CreatedAt.Add(30 * day)
	for at := back; at.Before(back.Add(absenceGrace)); at = at.Add(9 * time.Minute) {
		w.now = at
		w.worker.Tick(ctx)
	}
	w.now = back.Add(absenceGrace - time.Minute)
	w.worker.Tick(ctx)
	w.expect(models.AutoArchiveReasonNone)
	w.now = back.Add(absenceGrace + time.Minute)
	w.worker.Tick(ctx)
	w.expect(models.AutoArchiveReasonIdle)
}

func TestNothingIsArchivedInTheHourAfterStart_Sessions_AC306322(t *testing.T) {
	w := newWorld(t)
	ctx := context.Background()
	start := w.sess.CreatedAt.Add(8 * day)
	if err := w.records.SetHeartbeat(ctx, start.Add(-time.Minute)); err != nil {
		t.Fatal(err)
	}
	for at := start; at.Before(start.Add(startGrace)); at = at.Add(9 * time.Minute) {
		w.now = at
		w.worker.Tick(ctx)
	}
	w.expect(models.AutoArchiveReasonNone)
	w.now = start.Add(startGrace + time.Minute)
	w.worker.Tick(ctx)
	w.expect(models.AutoArchiveReasonIdle)
}
