package upstream_test

// A relayed delivery is only a claim. These tests run the real webhook
// dispatcher, display poller, state poller, session dispatcher and archive path
// over a real database and git worktree, against a GitHub that disagrees with
// the payload.

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"time"

	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/kit/config"
	"github.com/recurser/bossalib/kit/vcs"
	"github.com/recurser/bossalib/machine"
	"github.com/recurser/bossalib/models"
	"github.com/rs/zerolog"

	"github.com/recurser/bossd/api/upstream"
	gitpkg "github.com/recurser/bossd/internal/adapter/git"
	"github.com/recurser/bossd/internal/db"
	"github.com/recurser/bossd/internal/dbtest"
	"github.com/recurser/bossd/internal/domain"
	"github.com/recurser/bossd/internal/session"
	"github.com/recurser/bossd/internal/status"
)

const (
	relayOrigin = "https://github.com/recurser/bossanova"
	relayPR     = 345 // the PR the testdata payloads name
)

// scriptedGitHub answers PR reads with whatever the test last set.
type scriptedGitHub struct {
	vcs.Provider // any other call is a test bug and panics
	mu           sync.Mutex
	state        vcs.PRState
	err          error
	reads        int
}

func (g *scriptedGitHub) answer(state vcs.PRState, err error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.state, g.err = state, err
}

func (g *scriptedGitHub) statusReads() int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.reads
}

func (g *scriptedGitHub) GetPRStatus(context.Context, string, int) (*vcs.PRStatus, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.reads++
	if g.err != nil {
		return nil, g.err
	}
	mergeable := true
	return &vcs.PRStatus{State: g.state, Mergeable: &mergeable, HeadSHA: "abc123"}, nil
}

func (g *scriptedGitHub) GetCheckResults(context.Context, string, int) ([]vcs.CheckResult, error) {
	return nil, nil
}

func (g *scriptedGitHub) GetReviewComments(context.Context, string, int) ([]vcs.ReviewComment, error) {
	return nil, nil
}

type fullAccess struct{}

func (fullAccess) Mode() config.CloudControlMode { return config.CloudControlFull }
func (fullAccess) RepoMode(context.Context, string) (config.CloudControlMode, config.CloudControlSource) {
	return config.CloudControlFull, config.CloudControlSourceMachine
}
func (fullAccess) TerminalPolicy(context.Context, string) (config.CloudControlMode, bool) {
	return config.CloudControlFull, false
}
func (fullAccess) EncryptionRequired() bool { return false }

type oneRepo string

func (r oneRepo) WebhookTargets(context.Context, string, int) (string, []upstream.CommandTargetObject, error) {
	return string(r), nil, nil
}

// relayRig is one merge-archiving repo with one ready-for-review session on
// relayPR, in its own git worktree.
type relayRig struct {
	t            *testing.T
	sessions     *db.SQLiteSessionStore
	github       *scriptedGitHub
	webhooks     *upstream.WebhookDispatcher
	lifecycleBus *session.Dispatcher
	polled       <-chan session.Event
	sessionID    string
	repoDir      string
	worktree     string

	mu       sync.Mutex
	detached []<-chan struct{}
	archives sync.WaitGroup
	finished []domain.TaskMappingStatus
	advanced int // base-advance notices, which start the keep-current sweep
}

func (r *relayRig) NotifyBaseAdvanced(context.Context, string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.advanced++
}

func (r *relayRig) baseAdvances() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.advanced
}

func (r *relayRig) HandleSessionCompleted(_ context.Context, _ string, outcome domain.TaskMappingStatus) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.finished = append(r.finished, outcome)
}

func (r *relayRig) completions() []domain.TaskMappingStatus {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]domain.TaskMappingStatus(nil), r.finished...)
}

func git(t *testing.T, dir string, args ...string) {
	t.Helper()
	full := append([]string{"-C", dir, "-c", "user.name=test", "-c", "user.email=test@example.com", "-c", "commit.gpgsign=false"}, args...)
	if out, err := exec.Command("git", full...).CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

func newRelayRig(t *testing.T) *relayRig {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	logger := zerolog.Nop()
	sqlDB := dbtest.New(t)
	repos := db.NewRepoStore(sqlDB)
	sessions := db.NewSessionStore(sqlDB)

	repoDir, worktreeBase := t.TempDir(), t.TempDir()
	git(t, repoDir, "init", "--initial-branch=main")
	git(t, repoDir, "commit", "--allow-empty", "-m", "base")
	worktree := filepath.Join(worktreeBase, "bossanova", "feature")
	git(t, repoDir, "worktree", "add", "-b", "feature", worktree)

	repo, err := repos.Create(ctx, db.CreateRepoParams{
		DisplayName: "bossanova", LocalPath: repoDir, OriginURL: relayOrigin,
		DefaultBaseBranch: "main", WorktreeBaseDir: worktreeBase,
	})
	if err != nil {
		t.Fatalf("create repo: %v", err)
	}
	archiveAfterMerge := true
	if _, err := repos.Update(ctx, repo.ID, db.UpdateRepoParams{ShouldArchiveSessionsAfterMerge: &archiveAfterMerge}); err != nil {
		t.Fatalf("turn on archive after merge: %v", err)
	}

	r := &relayRig{t: t, sessions: sessions, github: &scriptedGitHub{state: vcs.PRStateOpen}, repoDir: repoDir, worktree: worktree}

	poller := session.NewPoller(sessions, repos, r.github, time.Hour, session.DefaultPollTimeout, logger)
	r.polled = poller.Run(ctx)
	t.Cleanup(func() { cancel(); <-poller.Done() })
	<-poller.FirstPollDone() // before the session exists, so only deliveries read

	pr := relayPR
	created, err := sessions.Create(ctx, db.CreateSessionParams{
		RepoID: repo.ID, Title: "feature", Plan: "plan", WorktreePath: worktree,
		BranchName: "feature", BaseBranch: "main", PRNumber: &pr,
	})
	if err != nil {
		t.Fatalf("create session: %v", err)
	}
	r.sessionID = created.ID
	ready := int(machine.ReadyForReview)
	if _, err := sessions.Update(ctx, r.sessionID, db.UpdateSessionParams{State: &ready}); err != nil {
		t.Fatalf("set state: %v", err)
	}

	lifecycle := session.NewLifecycle(sessions, repos, db.NewAgentChatStore(sqlDB), db.NewCronJobStore(sqlDB),
		gitpkg.NewManager(logger), nil, nil, r.github, logger)
	track := func(_ string, done <-chan struct{}) {
		r.archives.Add(1)
		go func() { <-done; r.archives.Done() }()
	}

	r.lifecycleBus = session.NewDispatcher(sessions, repos, r.github, logger)
	r.lifecycleBus.SetArchiver(session.ArchiverFunc(lifecycle.ArchiveSession), track)
	r.lifecycleBus.SetCompletionNotifier(r)
	r.lifecycleBus.SetBaseAdvanceNotifier(r)

	display := session.NewDisplayPoller(sessions, repos, r.github, status.NewDisplayTracker(), time.Hour, logger)
	display.SetArchiver(session.ArchiverFunc(lifecycle.ArchiveSession), track)
	display.SetCompletionNotifier(r)
	display.SetBaseAdvanceNotifier(r)

	r.webhooks = upstream.NewWebhookDispatcher(display, logger).
		WithCloudControl(fullAccess{}).
		WithWebhookTargets(oneRepo(repo.ID)).
		WithPRPoller(poller)
	r.webhooks.ObserveDetached(func(done <-chan struct{}) {
		r.mu.Lock()
		defer r.mu.Unlock()
		r.detached = append(r.detached, done)
	})
	r.webhooks.StepRechecks(func(time.Duration) {})
	return r
}

func (r *relayRig) deliver(eventType string, payload []byte) error {
	r.t.Helper()
	return r.webhooks.Dispatch(context.Background(), &pb.WebhookEvent{
		EventType: eventType, Payload: payload, RepoOriginUrl: relayOrigin, PullRequest: relayPR,
	})
}

// started is how many detached goroutines deliveries have launched so far.
// Dispatch registers each before it returns.
func (r *relayRig) started() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.detached)
}

// wait blocks until the i'th detached goroutine finishes.
func (r *relayRig) wait(i int) {
	r.mu.Lock()
	done := r.detached[i]
	r.mu.Unlock()
	<-done
}

func (r *relayRig) waitAll() {
	for i := range r.started() {
		r.wait(i)
	}
}

// apply hands the session dispatcher every event raised so far, then joins the
// archives it or the display poller started.
func (r *relayRig) apply() {
	var raised []session.Event
	for {
		select {
		case ev := <-r.polled:
			raised = append(raised, ev)
			continue
		default:
		}
		break
	}
	batch := make(chan session.Event, len(raised))
	for _, ev := range raised {
		batch <- ev
	}
	close(batch)
	r.lifecycleBus.Run(context.Background(), batch)
	r.archives.Wait()
}

func (r *relayRig) session() *models.Session {
	r.t.Helper()
	sess, err := r.sessions.Get(context.Background(), r.sessionID)
	if err != nil {
		r.t.Fatalf("get session: %v", err)
	}
	return sess
}

func (r *relayRig) assertUntouched() {
	r.t.Helper()
	sess := r.session()
	if sess.State != machine.ReadyForReview || sess.AttemptCount != 0 || sess.BlockedReason != nil ||
		sess.LastObservedReviewState != 0 || sess.ArchivedAt != nil {
		r.t.Fatalf("session changed: state=%v attempts=%d blocked=%v review=%d archived=%v",
			sess.State, sess.AttemptCount, sess.BlockedReason, sess.LastObservedReviewState, sess.ArchivedAt)
	}
	if _, err := os.Stat(filepath.Join(r.worktree, ".git")); err != nil {
		r.t.Fatalf("worktree touched: %v", err)
	}
	if got := r.completions(); len(got) != 0 || r.baseAdvances() != 0 {
		r.t.Fatalf("session reported finished: %v, base advances = %d", got, r.baseAdvances())
	}
}

func (r *relayRig) assertMergedAndArchived() {
	r.t.Helper()
	sess := r.session()
	if sess.State != machine.Merged || sess.ArchivedAt == nil {
		r.t.Fatalf("state=%v archived=%v, want merged and archived", sess.State, sess.ArchivedAt)
	}
	if _, err := os.Stat(r.worktree); !errors.Is(err, os.ErrNotExist) {
		r.t.Fatalf("worktree still present after the archive: %v", err)
	}
	// The display poller and the state poller may each report the same end.
	got := r.completions()
	if len(got) == 0 || slices.ContainsFunc(got, func(s domain.TaskMappingStatus) bool { return s != domain.TaskMappingStatusCompleted }) {
		r.t.Fatalf("completions = %v, want completed", got)
	}
	if r.baseAdvances() == 0 {
		r.t.Fatal("the merge did not report the base advancing")
	}
}

func relayFixture(t *testing.T, name string, replace ...string) []byte {
	t.Helper()
	payload, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatalf("read fixture: %v", err)
	}
	for i := 0; i+1 < len(replace); i += 2 {
		if !bytes.Contains(payload, []byte(replace[i])) {
			t.Fatalf("fixture %s has no %q", name, replace[i])
		}
		payload = bytes.ReplaceAll(payload, []byte(replace[i]), []byte(replace[i+1]))
	}
	return payload
}

// Every payload here says something GitHub does not. None of it may reach the
// session, its row or its worktree.
func TestRelayedClaimGitHubDeniesChangesNothing_Sessions_AC308501(t *testing.T) {
	for _, tc := range []struct {
		name, eventType, fixture string
		replace                  []string
		// reads is the whole cost of the claim: the display refresh, the state
		// poll and, for a claimed end, one read per recheck delay.
		reads int
	}{
		{name: "merged", eventType: "pull_request", fixture: "pull_request_closed_merged.json", reads: 7},
		{name: "closed", eventType: "pull_request", fixture: "pull_request_closed_unmerged.json", reads: 7},
		{name: "conflict", eventType: "pull_request", fixture: "pull_request_synchronize_conflict.json", reads: 2},
		{name: "changes requested", eventType: "pull_request_review", fixture: "pull_request_review_changes_requested.json", reads: 2},
		{name: "check run failed", eventType: "check_run", fixture: "check_run_completed_failure.json", reads: 2},
		{name: "check suite failed", eventType: "check_suite", fixture: "check_suite_completed_success.json",
			replace: []string{`"success"`, `"failure"`}, reads: 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newRelayRig(t)
			if err := r.deliver(tc.eventType, relayFixture(t, tc.fixture, tc.replace...)); err != nil {
				t.Fatalf("Dispatch: %v", err)
			}
			r.waitAll()
			r.apply()
			r.assertUntouched()
			if got := r.github.statusReads(); got != tc.reads {
				t.Fatalf("GitHub PR reads = %d, want %d", got, tc.reads)
			}
		})
	}
}

// A real merge whose first read is stale or fails is picked up by the re-read
// the delivery earned, without waiting for a scheduled poll.
func TestRelayedMergeSurvivesAnUnhelpfulFirstRead_Sessions_AC308502(t *testing.T) {
	for _, tc := range []struct {
		name  string
		first error // nil: GitHub still answers "open"
	}{
		{name: "stale open answer"},
		{name: "rate limited", first: vcs.ErrRateLimited},
		{name: "unreachable", first: errors.New("dial tcp: no route to host")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newRelayRig(t)
			waits, resume := make(chan time.Duration, 8), make(chan struct{})
			r.webhooks.StepRechecks(func(d time.Duration) { waits <- d; <-resume })
			r.github.answer(vcs.PRStateOpen, tc.first)

			if err := r.deliver("pull_request", relayFixture(t, "pull_request_closed_merged.json")); err != nil {
				t.Fatalf("Dispatch: %v", err)
			}
			r.wait(0) // the state poll
			r.apply()
			r.assertUntouched()

			if got := r.started(); got != 2 {
				t.Fatalf("detached goroutines = %d, want the state poll and the re-reads", got)
			}
			if first := <-waits; first != 2*time.Second {
				t.Fatalf("first re-read waits %v, want 2s", first)
			}
			r.github.answer(vcs.PRStateMerged, nil)
			close(resume)
			r.waitAll()
			r.apply()
			r.assertMergedAndArchived()
		})
	}
}

// A real merge the first read confirms is handled by that read, before Dispatch
// returns, and costs no re-read.
func TestRelayedMergeConfirmedAtOnceIsNotReRead(t *testing.T) {
	r := newRelayRig(t)
	r.github.answer(vcs.PRStateMerged, nil)
	if err := r.deliver("pull_request", relayFixture(t, "pull_request_closed_merged.json")); err != nil {
		t.Fatalf("Dispatch: %v", err)
	}
	// No state-poller event has been handled yet: this is the refresh alone.
	if r.session().State != machine.Merged || r.baseAdvances() == 0 {
		t.Fatalf("state = %v, base advances = %d, want the refresh to merge and report it",
			r.session().State, r.baseAdvances())
	}
	r.waitAll()
	r.apply()
	r.assertMergedAndArchived()
	if got := r.github.statusReads(); got > 2 {
		t.Fatalf("GitHub PR reads = %d, want the refresh and at most the state poll", got)
	}
	if got := r.started(); got != 1 {
		t.Fatalf("detached goroutines = %d, want only the state poll", got)
	}
}

// However often the relay repeats a claim, one PR has one re-read sequence.
func TestRepeatedRelayedClaimsShareOneReReadSequence(t *testing.T) {
	r := newRelayRig(t)
	resume := make(chan struct{})
	r.webhooks.StepRechecks(func(time.Duration) { <-resume })
	claim := relayFixture(t, "pull_request_closed_merged.json")
	for range 3 {
		if err := r.deliver("pull_request", claim); err != nil {
			t.Fatalf("Dispatch: %v", err)
		}
	}
	if got := r.started(); got != 4 {
		t.Fatalf("detached goroutines = %d, want three state polls and one re-read sequence", got)
	}
	close(resume)
	r.waitAll()
	r.apply()
	r.assertUntouched()
}
