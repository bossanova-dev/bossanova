package cron

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/recurser/bossalib/models"
	"github.com/recurser/bossd/internal/callback"
	"github.com/recurser/bossd/internal/db"
	"github.com/recurser/bossd/internal/domain"
)

const (
	chatID        = "chat-1"
	chatSessionID = "sess-coordinator"
)

// chatJobStore adds the two writes only a chat job makes: disabling itself and
// recording the chat a run went to.
type chatJobStore struct {
	*fakeStore
	updates []db.UpdateCronJobParams
	chatIDs []string
}

func (s *chatJobStore) Update(_ context.Context, _ string, params db.UpdateCronJobParams) (*domain.CronJob, error) {
	s.updates = append(s.updates, params)
	return &domain.CronJob{}, nil
}

func (s *chatJobStore) UpdateLastRun(ctx context.Context, id string, params db.UpdateCronJobLastRunParams) error {
	if params.ChatID != nil {
		s.chatIDs = append(s.chatIDs, *params.ChatID)
	}
	return s.fakeStore.UpdateLastRun(ctx, id, params)
}

type cronTargetChats map[string]*domain.AgentChat

func (f cronTargetChats) GetByAgentSessionID(_ context.Context, agentSessionID string) (*domain.AgentChat, error) {
	chat, ok := f[agentSessionID]
	if !ok {
		return nil, domain.ErrNotFound
	}
	return chat, nil
}

type chatFire struct {
	s        *Scheduler
	store    *chatJobStore
	sessions *fakeSessionStore
	chats    cronTargetChats
	creator  *fakeCreator
	posted   []string
	postErr  error
	activity ChatActivity
}

// newChatFire schedules job against a live coordinator chat.
func newChatFire(t *testing.T, job *domain.CronJob) *chatFire {
	t.Helper()
	f := &chatFire{
		store:    &chatJobStore{fakeStore: newFakeStore()},
		sessions: newFakeSessionStore(),
		chats:    cronTargetChats{chatID: {AgentSessionID: chatID, SessionID: chatSessionID, AgentName: "claude"}},
		creator:  newFakeCreator(),
	}
	f.store.put(job)
	f.sessions.put(&models.Session{ID: chatSessionID, RepoID: job.RepoID})
	f.s = newTestScheduler(t, f.store.fakeStore, f.sessions, f.creator)
	f.s.store = f.store
	f.s.chats = f.chats
	f.s.chatActivity = func(string) ChatActivity { return f.activity }
	f.s.SetChatDeliverer(func(_ context.Context, id, message string) error {
		if id != chatID {
			t.Errorf("posted into %q, want %q", id, chatID)
		}
		if f.postErr != nil {
			return f.postErr
		}
		f.posted = append(f.posted, message)
		return nil
	})
	return f
}

func chatJob() *domain.CronJob {
	job := makeJob("morning", "0 8 * * 1-5", true)
	job.TargetChatID = chatID
	zone := "Asia/Tokyo"
	job.Timezone = &zone
	return job
}

func (f *chatFire) assertOutcome(t *testing.T, want domain.CronJobOutcome) {
	t.Helper()
	if len(f.store.lastRunCalls) != 1 || f.store.lastRunCalls[0].outcome != want {
		t.Fatalf("recorded runs = %+v, want one with outcome %q", f.store.lastRunCalls, want)
	}
}

func TestChatFirePostsIntoTheChatAndCreatesNoSession(t *testing.T) {
	f := newChatFire(t, chatJob())

	sess, skipped, err := f.s.fire(context.Background(), "morning")

	if err != nil || skipped != "" || sess != nil {
		t.Fatalf("fire = (%v, %q, %v), want a posted run and no session", sess, skipped, err)
	}
	if len(f.creator.calls) != 0 {
		t.Fatalf("created %d sessions, want none", len(f.creator.calls))
	}
	// 1700000000 is 07:13 the next day in Tokyo: the header is in the job's zone.
	want := "Scheduled run · Wed 15 Nov 2023, 07:13 JST · job-morning\n\ndo the thing"
	if len(f.posted) != 1 || f.posted[0] != want {
		t.Fatalf("posted = %q, want %q", f.posted, want)
	}
	f.assertOutcome(t, domain.CronJobOutcomeChatDelivered)
	if len(f.store.chatIDs) != 1 || f.store.chatIDs[0] != chatID {
		t.Fatalf("recorded chats = %v, want %q", f.store.chatIDs, chatID)
	}
}

func TestChatFireRunNowKeepsACommandPromptFirst(t *testing.T) {
	job := chatJob()
	job.Prompt = "/boss-epic BOS-1"
	f := newChatFire(t, job)

	if _, skipped, err := f.s.RunNow(context.Background(), job.ID); err != nil || skipped != "" {
		t.Fatalf("RunNow = (%q, %v)", skipped, err)
	}

	if len(f.posted) != 1 || !strings.HasPrefix(f.posted[0], "/boss-epic BOS-1\n\n(Manual run · ") {
		t.Fatalf("posted = %q, want the command first and a manual-run note", f.posted)
	}
}

func TestChatFireConcurrencyPolicy(t *testing.T) {
	skip := models.CronJobConcurrencyPolicySkip
	allow := models.CronJobConcurrencyPolicyAllowConcurrent
	for _, tt := range []struct {
		name     string
		activity ChatActivity
		policy   models.CronJobConcurrencyPolicy
		posts    bool
	}{
		{"working, skip", ChatActivityWorking, skip, false},
		{"working, allow concurrent queues the turn", ChatActivityWorking, allow, true},
		{"question pending, allow concurrent", ChatActivityAsking, allow, false},
		{"question pending, skip", ChatActivityAsking, skip, false},
		{"free, skip", ChatActivityFree, skip, true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			job := chatJob()
			job.ConcurrencyPolicy = tt.policy
			f := newChatFire(t, job)
			f.activity = tt.activity

			_, skipped, err := f.s.fire(context.Background(), job.ID)

			if err != nil {
				t.Fatalf("fire: %v", err)
			}
			if tt.posts {
				if skipped != "" || len(f.posted) != 1 {
					t.Fatalf("fire = %q with %d posts, want one post", skipped, len(f.posted))
				}
				return
			}
			if skipped != SkipReasonChatBusy || len(f.posted) != 0 {
				t.Fatalf("fire = %q with %d posts, want %q and none", skipped, len(f.posted), SkipReasonChatBusy)
			}
			f.assertOutcome(t, domain.CronJobOutcomeChatBusy)
		})
	}
}

func TestChatFireSkipsWhileTheChatHoldsADraft(t *testing.T) {
	f := newChatFire(t, chatJob())
	f.postErr = callback.ErrComposerOccupied

	_, skipped, err := f.s.fire(context.Background(), "morning")

	if err != nil || skipped != SkipReasonChatDraft {
		t.Fatalf("fire = (%q, %v), want %q", skipped, err, SkipReasonChatDraft)
	}
	f.assertOutcome(t, domain.CronJobOutcomeChatDraft)
}

func TestChatFireReportsAFailedDelivery(t *testing.T) {
	f := newChatFire(t, chatJob())
	f.postErr = errors.New("tmux gone")

	_, _, err := f.s.fire(context.Background(), "morning")

	if !errors.Is(err, f.postErr) {
		t.Fatalf("fire error = %v, want the delivery error", err)
	}
	job, getErr := f.store.Get(context.Background(), "morning")
	if getErr != nil || job.ConsecutiveFailedFireCount != 1 {
		t.Fatalf("job = %+v (%v), want one counted failure", job, getErr)
	}
}

func TestChatFireDisablesAJobWhoseChatIsGone(t *testing.T) {
	for _, tt := range []struct {
		name   string
		remove func(*chatFire)
		reason string
	}{
		{"chat removed", func(f *chatFire) { delete(f.chats, chatID) }, domain.CronDisabledChatMissing},
		{"session archived", func(f *chatFire) {
			now := f.s.nowFunc()
			f.sessions.put(&models.Session{ID: chatSessionID, ArchivedAt: &now})
		}, domain.CronDisabledSessionArchived},
		{"session deleted", func(f *chatFire) { delete(f.sessions.sessions, chatSessionID) }, domain.CronDisabledSessionDeleted},
	} {
		t.Run(tt.name, func(t *testing.T) {
			f := newChatFire(t, chatJob())
			tt.remove(f)

			_, skipped, err := f.s.fire(context.Background(), "morning")

			if err != nil || skipped != SkipReasonTargetGone || len(f.posted) != 0 || len(f.creator.calls) != 0 {
				t.Fatalf("fire = (%q, %v) with %d posts, want %q and nothing started", skipped, err, len(f.posted), SkipReasonTargetGone)
			}
			if len(f.store.updates) != 1 {
				t.Fatalf("updates = %d, want 1", len(f.store.updates))
			}
			got := f.store.updates[0]
			if got.IsEnabled == nil || *got.IsEnabled || got.DisabledReason == nil || *got.DisabledReason != tt.reason {
				t.Fatalf("update = %+v, want disabled with %q", got, tt.reason)
			}
		})
	}
}
