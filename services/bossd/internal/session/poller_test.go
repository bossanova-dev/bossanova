package session

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/rs/zerolog"

	"github.com/recurser/bossalib/kit/vcs"
	"github.com/recurser/bossalib/machine"
	"github.com/recurser/bossalib/models"
)

func TestPollerEmitsChecksPassed(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	sessions := newMockSessionStore()
	repos := newMockRepoStore()
	vp := newMockVCSProvider()
	logger := zerolog.Nop()

	prNum := 42
	repos.repos["repo-1"] = &models.Repo{
		ID:        "repo-1",
		OriginURL: "owner/repo",
	}
	sessions.sessions["sess-1"] = &models.Session{
		ID:       "sess-1",
		RepoID:   "repo-1",
		State:    machine.AwaitingChecks,
		PRNumber: &prNum,
	}

	// Configure mock to return all checks passed.
	success := vcs.CheckConclusionSuccess
	vp.nextCheckResults = []vcs.CheckResult{
		{Status: vcs.CheckStatusCompleted, Conclusion: &success},
	}
	vp.nextPRStatus = &vcs.PRStatus{State: vcs.PRStateOpen, HeadSHA: "sha-pass"}

	poller := NewPoller(sessions, repos, vp, 50*time.Millisecond, DefaultPollTimeout, logger)
	ch := poller.Run(ctx)

	// Wait for the first event.
	select {
	case ev := <-ch:
		if ev.SessionID != "sess-1" {
			t.Errorf("session = %q, want sess-1", ev.SessionID)
		}
		passed, ok := ev.Event.(vcs.ChecksPassed)
		if !ok {
			t.Errorf("event type = %T, want ChecksPassed", ev.Event)
		} else {
			if passed.HeadSHA != "sha-pass" {
				t.Errorf("ChecksPassed.HeadSHA = %q, want sha-pass", passed.HeadSHA)
			}
			if !passed.Demonstrated {
				t.Error("ChecksPassed.Demonstrated = false, want true")
			}
		}
	case <-ctx.Done():
		t.Fatal("timed out waiting for event")
	}
}

// TestPollerEmitsChecksPassedBesidePendingVerify pins BOS-1382: a pending
// boss/verify commit status is the verify stage holding a settled head, not
// ordinary CI, so it must not stop the poller from emitting ChecksPassed.
func TestPollerEmitsChecksPassedBesidePendingVerify(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	sessions := newMockSessionStore()
	repos := newMockRepoStore()
	vp := newMockVCSProvider()

	prNum := 42
	repos.repos["repo-1"] = &models.Repo{ID: "repo-1", OriginURL: "owner/repo"}
	sessions.sessions["sess-1"] = &models.Session{
		ID:       "sess-1",
		RepoID:   "repo-1",
		State:    machine.AwaitingChecks,
		PRNumber: &prNum,
	}

	success := vcs.CheckConclusionSuccess
	vp.nextCheckResults = []vcs.CheckResult{
		{Name: "build", Status: vcs.CheckStatusCompleted, Conclusion: &success},
		{Name: vcs.VerifyStatusContext, Status: vcs.CheckStatusQueued, Description: "needs human: always-human-path"},
	}
	vp.nextPRStatus = &vcs.PRStatus{State: vcs.PRStateOpen, HeadSHA: "sha-verify"}

	poller := NewPoller(sessions, repos, vp, 50*time.Millisecond, DefaultPollTimeout, zerolog.Nop())
	ch := poller.Run(ctx)

	select {
	case ev := <-ch:
		passed, ok := ev.Event.(vcs.ChecksPassed)
		if !ok {
			t.Fatalf("event type = %T, want ChecksPassed", ev.Event)
		}
		if passed.HeadSHA != "sha-verify" || !passed.Demonstrated {
			t.Errorf("ChecksPassed = %+v, want HeadSHA sha-verify and Demonstrated", passed)
		}
	case <-ctx.Done():
		t.Fatal("timed out waiting for ChecksPassed beside a pending boss/verify")
	}
}

func TestPollerEmitsChecksFailed(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	sessions := newMockSessionStore()
	repos := newMockRepoStore()
	vp := newMockVCSProvider()
	logger := zerolog.Nop()

	prNum := 42
	repos.repos["repo-1"] = &models.Repo{
		ID:        "repo-1",
		OriginURL: "owner/repo",
	}
	sessions.sessions["sess-1"] = &models.Session{
		ID:       "sess-1",
		RepoID:   "repo-1",
		State:    machine.AwaitingChecks,
		PRNumber: &prNum,
	}

	// Configure mock to return every failing conclusion class.
	failure := vcs.CheckConclusionFailure
	cancelled := vcs.CheckConclusionCancelled
	timedOut := vcs.CheckConclusionTimedOut
	vp.nextCheckResults = []vcs.CheckResult{
		{Status: vcs.CheckStatusCompleted, Conclusion: &failure},
		{Status: vcs.CheckStatusCompleted, Conclusion: &cancelled},
		{Status: vcs.CheckStatusCompleted, Conclusion: &timedOut},
	}
	vp.nextPRStatus = &vcs.PRStatus{State: vcs.PRStateOpen}

	poller := NewPoller(sessions, repos, vp, 50*time.Millisecond, DefaultPollTimeout, logger)
	ch := poller.Run(ctx)

	select {
	case ev := <-ch:
		if ev.SessionID != "sess-1" {
			t.Errorf("session = %q, want sess-1", ev.SessionID)
		}
		failed, ok := ev.Event.(vcs.ChecksFailed)
		if !ok {
			t.Errorf("event type = %T, want ChecksFailed", ev.Event)
		}
		if len(failed.FailedChecks) != 3 {
			t.Errorf("failed checks = %d, want 3", len(failed.FailedChecks))
		}
	case <-ctx.Done():
		t.Fatal("timed out waiting for event")
	}
}

func TestPollerEmitsPRMerged(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	sessions := newMockSessionStore()
	repos := newMockRepoStore()
	vp := newMockVCSProvider()
	logger := zerolog.Nop()

	prNum := 42
	repos.repos["repo-1"] = &models.Repo{
		ID:        "repo-1",
		OriginURL: "owner/repo",
	}
	sessions.sessions["sess-1"] = &models.Session{
		ID:       "sess-1",
		RepoID:   "repo-1",
		State:    machine.AwaitingChecks,
		PRNumber: &prNum,
	}

	// Configure mock to return PR merged.
	vp.nextPRStatus = &vcs.PRStatus{State: vcs.PRStateMerged}

	poller := NewPoller(sessions, repos, vp, 50*time.Millisecond, DefaultPollTimeout, logger)
	ch := poller.Run(ctx)

	select {
	case ev := <-ch:
		if _, ok := ev.Event.(vcs.PRMerged); !ok {
			t.Errorf("event type = %T, want PRMerged", ev.Event)
		}
	case <-ctx.Done():
		t.Fatal("timed out waiting for event")
	}
}

func TestPollerEmitsConflictDetected(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	sessions := newMockSessionStore()
	repos := newMockRepoStore()
	vp := newMockVCSProvider()
	logger := zerolog.Nop()

	prNum := 42
	repos.repos["repo-1"] = &models.Repo{
		ID:        "repo-1",
		OriginURL: "owner/repo",
	}
	sessions.sessions["sess-1"] = &models.Session{
		ID:       "sess-1",
		RepoID:   "repo-1",
		State:    machine.AwaitingChecks,
		PRNumber: &prNum,
	}

	// Configure mock to return conflict.
	mergeable := false
	vp.nextPRStatus = &vcs.PRStatus{State: vcs.PRStateOpen, Mergeable: &mergeable}

	poller := NewPoller(sessions, repos, vp, 50*time.Millisecond, DefaultPollTimeout, logger)
	ch := poller.Run(ctx)

	select {
	case ev := <-ch:
		if _, ok := ev.Event.(vcs.ConflictDetected); !ok {
			t.Errorf("event type = %T, want ConflictDetected", ev.Event)
		}
	case <-ctx.Done():
		t.Fatal("timed out waiting for event")
	}
}

func TestPollerDoesNotEmitConflictDetectedForUnstablePR(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()

	mergeable := true
	rebaseable := false
	sessions := newMockSessionStore()
	repos := newMockRepoStore()
	vp := newMockVCSProvider()
	logger := zerolog.Nop()

	repo := &models.Repo{ID: "repo-1", OriginURL: "owner/repo", MergeStrategy: models.MergeStrategyRebase}
	repos.repos["repo-1"] = repo
	prNumber := 42
	sessions.sessions["sess-1"] = &models.Session{
		ID:         "sess-1",
		RepoID:     "repo-1",
		PRNumber:   &prNumber,
		State:      machine.AwaitingChecks,
		BranchName: "feature",
	}
	vp.nextPRStatus = &vcs.PRStatus{
		State:            vcs.PRStateOpen,
		Mergeable:        &mergeable,
		Rebaseable:       &rebaseable,
		MergeStateStatus: vcs.MergeStateStatusUnstable,
	}
	vp.nextCheckResults = []vcs.CheckResult{}

	poller := NewPoller(sessions, repos, vp, 50*time.Millisecond, DefaultPollTimeout, logger)
	ch := make(chan Event, 1)
	poller.checkSession(ctx, ch, repo, sessions.sessions["sess-1"])

	select {
	case ev := <-ch:
		if _, ok := ev.Event.(vcs.ConflictDetected); ok {
			t.Fatalf("got ConflictDetected for UNSTABLE PR")
		}
	default:
	}
}

func TestRepairableConflictBlockKeepsPlainMergeConflictWhenStrategyResolutionFails(t *testing.T) {
	ctx := context.Background()
	mergeable := false
	rebaseable := false
	repo := &models.Repo{ID: "repo-1", OriginURL: "owner/repo"}
	vp := newMockVCSProvider()
	vp.allowedStrategies = []string{}
	prStatus := &vcs.PRStatus{
		State:      vcs.PRStateOpen,
		Mergeable:  &mergeable,
		Rebaseable: &rebaseable,
	}

	if conflict, err := repairableConflictBlock(ctx, vp, repo, prStatus, zerolog.Nop(), "test"); err != nil || !conflict {
		t.Fatalf("plain merge conflict was masked by strategy resolution failure: conflict=%v err=%v", conflict, err)
	}
}

func TestCheckSession_EmitsReviewSubmittedWhenStateChanges_Sessions_AC245501(t *testing.T) {
	ctx := context.Background()
	sessions := newMockSessionStore()
	repos := newMockRepoStore()
	vp := newMockVCSProvider()
	logger := zerolog.Nop()

	prNum := 42
	repo := &models.Repo{ID: "repo-1", OriginURL: "owner/repo"}
	sess := &models.Session{
		ID:                      "sess-1",
		RepoID:                  "repo-1",
		State:                   machine.GreenDraft,
		PRNumber:                &prNum,
		LastObservedReviewState: int(vcs.ReviewStateUnspecified),
	}
	vp.nextPRStatus = &vcs.PRStatus{
		State:             vcs.PRStateOpen,
		Draft:             true,
		LatestReviewState: vcs.ReviewStateChangesRequested,
	}
	vp.nextReviewComments = []vcs.ReviewComment{{Body: "fix this"}}

	poller := NewPoller(sessions, repos, vp, time.Minute, DefaultPollTimeout, logger)
	ch := make(chan Event, 1)
	vp.nextPRStatus.Degraded = true
	poller.checkSession(ctx, ch, repo, sess)
	select {
	case ev := <-ch:
		t.Fatalf("degraded read emitted %T", ev.Event)
	default:
	}
	if sess.LastObservedReviewState != int(vcs.ReviewStateUnspecified) {
		t.Fatal("degraded read changed observed review state")
	}
	vp.nextPRStatus.Degraded = false
	poller.checkSession(ctx, ch, repo, sess)

	select {
	case ev := <-ch:
		if ev.SessionID != "sess-1" {
			t.Errorf("session = %q, want sess-1", ev.SessionID)
		}
		review, ok := ev.Event.(vcs.ReviewSubmitted)
		if !ok {
			t.Fatalf("event type = %T, want ReviewSubmitted", ev.Event)
		}
		if review.PRID != prNum || review.State != vcs.ReviewStateChangesRequested {
			t.Errorf("review = %+v, want PRID=%d State=ChangesRequested", review, prNum)
		}
		if len(review.Comments) != 1 || review.Comments[0].Body != "fix this" {
			t.Fatalf("review comments = %+v, want fetched review comments", review.Comments)
		}
	default:
		t.Fatal("expected ReviewSubmitted event")
	}
	if vp.getReviewCommentsCalls != 1 {
		t.Fatalf("GetReviewComments calls = %d, want 1", vp.getReviewCommentsCalls)
	}
}

func TestCheckSession_DoesNotEmitReviewSubmittedWhenCommentFetchFails(t *testing.T) {
	ctx := context.Background()
	sessions := newMockSessionStore()
	repos := newMockRepoStore()
	vp := newMockVCSProvider()
	logger := zerolog.Nop()

	prNum := 42
	repo := &models.Repo{ID: "repo-1", OriginURL: "owner/repo"}
	sess := &models.Session{
		ID:                      "sess-1",
		RepoID:                  "repo-1",
		State:                   machine.GreenDraft,
		PRNumber:                &prNum,
		LastObservedReviewState: int(vcs.ReviewStateUnspecified),
	}
	vp.nextPRStatus = &vcs.PRStatus{
		State:             vcs.PRStateOpen,
		Draft:             true,
		LatestReviewState: vcs.ReviewStateChangesRequested,
	}
	vp.reviewCommentsErr = errors.New("review comments unavailable")

	poller := NewPoller(sessions, repos, vp, time.Minute, DefaultPollTimeout, logger)
	ch := make(chan Event, 1)
	poller.checkSession(ctx, ch, repo, sess)

	select {
	case ev := <-ch:
		t.Fatalf("unexpected event: %+v", ev)
	default:
	}
	if vp.getReviewCommentsCalls != 1 {
		t.Fatalf("GetReviewComments calls = %d, want 1", vp.getReviewCommentsCalls)
	}
}

func TestCheckSession_EmitsReviewSubmittedWhenPassingChecksEventIsSkipped(t *testing.T) {
	ctx := context.Background()
	sessions := newMockSessionStore()
	repos := newMockRepoStore()
	vp := newMockVCSProvider()
	logger := zerolog.Nop()

	prNum := 42
	repo := &models.Repo{ID: "repo-1", OriginURL: "owner/repo"}
	sess := &models.Session{
		ID:                      "sess-1",
		RepoID:                  "repo-1",
		State:                   machine.GreenDraft,
		PRNumber:                &prNum,
		LastObservedReviewState: int(vcs.ReviewStateUnspecified),
	}
	success := vcs.CheckConclusionSuccess
	vp.nextPRStatus = &vcs.PRStatus{
		State:             vcs.PRStateOpen,
		Draft:             true,
		LatestReviewState: vcs.ReviewStateChangesRequested,
	}
	vp.nextCheckResults = []vcs.CheckResult{{Status: vcs.CheckStatusCompleted, Conclusion: &success}}
	vp.nextReviewComments = []vcs.ReviewComment{{Body: "fix green PR"}}

	poller := NewPoller(sessions, repos, vp, time.Minute, DefaultPollTimeout, logger)
	ch := make(chan Event, 1)
	poller.checkSession(ctx, ch, repo, sess)

	select {
	case ev := <-ch:
		review, ok := ev.Event.(vcs.ReviewSubmitted)
		if !ok {
			t.Fatalf("event type = %T, want ReviewSubmitted", ev.Event)
		}
		if len(review.Comments) != 1 || review.Comments[0].Body != "fix green PR" {
			t.Fatalf("review comments = %+v, want fetched review comments", review.Comments)
		}
	default:
		t.Fatal("expected ReviewSubmitted event")
	}
}

func TestCheckSession_DoesNotEmitReviewSubmittedWithActionableCIEvent(t *testing.T) {
	ctx := context.Background()
	sessions := newMockSessionStore()
	repos := newMockRepoStore()
	vp := newMockVCSProvider()
	logger := zerolog.Nop()

	prNum := 42
	repo := &models.Repo{ID: "repo-1", OriginURL: "owner/repo"}
	sess := &models.Session{
		ID:                      "sess-1",
		RepoID:                  "repo-1",
		State:                   machine.GreenDraft,
		PRNumber:                &prNum,
		LastObservedReviewState: int(vcs.ReviewStateUnspecified),
	}
	vp.nextPRStatus = &vcs.PRStatus{
		State:             vcs.PRStateOpen,
		LatestReviewState: vcs.ReviewStateChangesRequested,
	}
	failure := vcs.CheckConclusionFailure
	vp.nextCheckResults = []vcs.CheckResult{
		{Status: vcs.CheckStatusCompleted, Conclusion: &failure},
	}

	poller := NewPoller(sessions, repos, vp, time.Minute, DefaultPollTimeout, logger)
	ch := make(chan Event, 2)
	poller.checkSession(ctx, ch, repo, sess)

	select {
	case ev := <-ch:
		if _, ok := ev.Event.(vcs.ChecksFailed); !ok {
			t.Fatalf("event type = %T, want ChecksFailed", ev.Event)
		}
	default:
		t.Fatal("expected ChecksFailed event")
	}
	select {
	case ev := <-ch:
		t.Fatalf("unexpected second event %T", ev.Event)
	default:
	}
}

// hungVCSProvider wraps mockVCSProvider so GetPRStatus blocks on ctx,
// letting tests verify the per-poll timeout bounds a stuck provider call.
type hungVCSProvider struct {
	*mockVCSProvider
	prStatusCalls int64
}

func (h *hungVCSProvider) GetPRStatus(ctx context.Context, _ string, _ int) (*vcs.PRStatus, error) {
	atomic.AddInt64(&h.prStatusCalls, 1)
	<-ctx.Done()
	return nil, ctx.Err()
}

// syncBuf is a threadsafe buffer for zerolog output.
type syncBuf struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (s *syncBuf) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.buf.Write(p)
}

func (s *syncBuf) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.buf.String()
}

// waitForBoundedPolls blocks until the hung provider has recorded at least want
// GetPRStatus calls and the poller has logged at least one timeout warning.
//
// Both conditions are exactly what the caller asserts afterwards, so an outcome
// that never arrives still fails the test -- just at the deadline rather than
// instantly.
func waitForBoundedPolls(t *testing.T, vp *hungVCSProvider, logBuf *syncBuf, want int64) {
	t.Helper()

	deadline := time.Now().Add(1500 * time.Millisecond)
	for {
		calls := atomic.LoadInt64(&vp.prStatusCalls)
		logged := strings.Contains(logBuf.String(), "exceeded timeout")
		if calls >= want && logged {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %d bounded poll iterations: GetPRStatus calls = %d, timeout warning logged = %t", want, calls, logged)
		}
		time.Sleep(time.Millisecond)
	}
}

func TestPollerPollTimeoutBoundsHungProvider(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	sessions := newMockSessionStore()
	repos := newMockRepoStore()
	vp := &hungVCSProvider{mockVCSProvider: newMockVCSProvider()}

	var logBuf syncBuf
	logger := zerolog.New(&logBuf)

	prNum := 42
	repos.repos["repo-1"] = &models.Repo{ID: "repo-1", OriginURL: "owner/repo"}
	sessions.sessions["sess-1"] = &models.Session{
		ID:       "sess-1",
		RepoID:   "repo-1",
		State:    machine.AwaitingChecks,
		PRNumber: &prNum,
	}

	// Tight timeout + interval so we can observe several iterations.
	poller := NewPoller(sessions, repos, vp, 25*time.Millisecond, 20*time.Millisecond, logger)
	_ = poller.Run(ctx)

	// Wait for the observable outcome instead of a fixed settle delay. Two
	// GetPRStatus calls prove a second tick fired after the first poll's budget
	// expired, and the warning proves that poll bounded itself rather than
	// returning early. A flat 200ms sleep was both slower (paid every run) and
	// weaker: on a loaded machine the assertions below could read a single
	// recorded call and fail spuriously.
	waitForBoundedPolls(t, vp, &logBuf, 2)
	cancel()
	<-poller.Done()

	calls := atomic.LoadInt64(&vp.prStatusCalls)
	if calls < 2 {
		t.Fatalf("expected >=2 GetPRStatus calls after multiple timeouts, got %d", calls)
	}
	if !strings.Contains(logBuf.String(), "exceeded timeout") {
		t.Errorf("expected timeout warning in logs, got %q", logBuf.String())
	}
}

// TestPollerHungSessionDoesNotStarveOthers pins the fix for the chronic
// poll-iteration timeout: a single hung provider call must bound itself to
// the per-session budget and let the sweep proceed to the remaining
// sessions, rather than consuming a single shared iteration budget and
// skipping everyone after the slow session. Two sessions are polled in one
// sweep with a provider whose GetPRStatus blocks forever; both must still
// receive a GetPRStatus call.
func TestPollerHungSessionDoesNotStarveOthers(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	sessions := newMockSessionStore()
	repos := newMockRepoStore()
	vp := &hungVCSProvider{mockVCSProvider: newMockVCSProvider()}
	logger := zerolog.Nop()

	repos.repos["repo-1"] = &models.Repo{ID: "repo-1", OriginURL: "owner/repo"}
	pr1, pr2 := 1, 2
	sessions.sessions["sess-1"] = &models.Session{
		ID: "sess-1", RepoID: "repo-1", State: machine.AwaitingChecks, PRNumber: &pr1,
	}
	sessions.sessions["sess-2"] = &models.Session{
		ID: "sess-2", RepoID: "repo-1", State: machine.AwaitingChecks, PRNumber: &pr2,
	}

	// Tight per-session timeout so each hung call is bounded quickly; the
	// sweep itself runs under the generous parent ctx.
	poller := NewPoller(sessions, repos, vp, time.Minute, 20*time.Millisecond, logger)
	ch := make(chan Event, 4)
	poller.poll(ctx, ch)

	if got := atomic.LoadInt64(&vp.prStatusCalls); got != 2 {
		t.Fatalf("GetPRStatus calls = %d, want 2 (both sessions polled despite first hanging)", got)
	}
}

// blockingRepoStore makes List block until its context is cancelled, modelling
// a wedged store read (a locked or stuck SQLite connection). It returns
// ctx.Err() so the caller observes the timeout rather than a successful empty
// list.
type blockingRepoStore struct {
	*mockRepoStore
}

func (b *blockingRepoStore) List(ctx context.Context) ([]*models.Repo, error) {
	<-ctx.Done()
	return nil, ctx.Err()
}

// blockingSessionStore makes ListActive block until its context is cancelled,
// modelling the same wedged-store-read failure on the per-repo session read.
type blockingSessionStore struct {
	*mockSessionStore
}

func (b *blockingSessionStore) ListActive(ctx context.Context, _ string) ([]*models.Session, error) {
	<-ctx.Done()
	return nil, ctx.Err()
}

// TestPollerListPhaseIsBounded pins the fix for the unbounded sweep list phase.
// The per-session-timeout change bounded the VCS calls but left the store reads
// (repos.List / sessions.ListActive) running on the parent Run context, which
// only cancels on shutdown — so a wedged store read would block the poller
// goroutine indefinitely. Each list read must now time out on the per-session
// budget, letting poll return instead of hanging until the parent ctx ends.
func TestPollerListPhaseIsBounded(t *testing.T) {
	t.Run("repos.List hang is bounded", func(t *testing.T) {
		// Generous parent ctx so a return proves the budget bounded the read,
		// not the parent deadline.
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()

		repos := &blockingRepoStore{mockRepoStore: newMockRepoStore()}
		sessions := newMockSessionStore()
		vp := newMockVCSProvider()

		var logBuf syncBuf
		logger := zerolog.New(&logBuf)

		poller := NewPoller(sessions, repos, vp, time.Minute, 20*time.Millisecond, logger)
		ch := make(chan Event, 4)

		done := make(chan struct{})
		go func() {
			poller.poll(ctx, ch)
			close(done)
		}()

		select {
		case <-done:
		case <-time.After(2 * time.Second):
			t.Fatal("poll did not return; repos.List phase is not bounded")
		}

		if !strings.Contains(logBuf.String(), "poller: list repos") {
			t.Errorf("expected list-repos error to be logged, got %q", logBuf.String())
		}
	})

	t.Run("sessions.ListActive hang is bounded", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()

		repos := newMockRepoStore()
		repos.repos["repo-1"] = &models.Repo{ID: "repo-1", OriginURL: "owner/repo"}
		sessions := &blockingSessionStore{mockSessionStore: newMockSessionStore()}
		vp := newMockVCSProvider()

		var logBuf syncBuf
		logger := zerolog.New(&logBuf)

		poller := NewPoller(sessions, repos, vp, time.Minute, 20*time.Millisecond, logger)
		ch := make(chan Event, 4)

		done := make(chan struct{})
		go func() {
			poller.poll(ctx, ch)
			close(done)
		}()

		select {
		case <-done:
		case <-time.After(2 * time.Second):
			t.Fatal("poll did not return; sessions.ListActive phase is not bounded")
		}

		if !strings.Contains(logBuf.String(), "poller: list sessions") {
			t.Errorf("expected list-sessions error to be logged, got %q", logBuf.String())
		}
	})
}

func TestPollerSkipsNonPollableStates(t *testing.T) {
	// Pre-PR and terminal-ish states must never be polled — there is no PR
	// to ask about, or the lifecycle has moved past CI/review (Finalizing,
	// Blocked, Merged, Closed). ImplementingPlan is the canonical pre-PR
	// case; the rest follow from the same filter.
	skipStates := []machine.State{
		machine.CreatingWorktree,
		machine.StartingAgent,
		machine.ImplementingPlan,
		machine.PushingBranch,
		machine.OpeningDraftPR,
		machine.Finalizing,
		machine.Blocked,
	}
	for _, st := range skipStates {
		t.Run(st.String(), func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
			defer cancel()

			sessions := newMockSessionStore()
			repos := newMockRepoStore()
			vp := newMockVCSProvider()
			logger := zerolog.Nop()

			prNum := 42
			repos.repos["repo-1"] = &models.Repo{ID: "repo-1", OriginURL: "owner/repo"}
			sessions.sessions["sess-1"] = &models.Session{
				ID:       "sess-1",
				RepoID:   "repo-1",
				State:    st,
				PRNumber: &prNum,
			}
			mergeable := false
			vp.nextPRStatus = &vcs.PRStatus{State: vcs.PRStateOpen, Mergeable: &mergeable}

			poller := NewPoller(sessions, repos, vp, 50*time.Millisecond, DefaultPollTimeout, logger)
			ch := poller.Run(ctx)

			select {
			case ev := <-ch:
				if ev.Event != nil {
					t.Errorf("unexpected event from %s: %T", st, ev.Event)
				}
			case <-ctx.Done():
				// Expected — no events.
			}
		})
	}
}

// TestPollerEmitsConflictDetectedFromPollableStates verifies the poller
// catches conflicts that appear after checks have passed (GreenDraft /
// ReadyForReview). Without this, conflicts that surface post-AwaitingChecks
// leave the session stuck — the display poller updates display_status but
// the state machine never advances to FixingChecks because no event is
// emitted.
//
// FixingChecks is intentionally not in this set: see
// TestFixingChecksRejectsConflictDetected (state machine) and
// TestPollerSkipsConflictDetectedFromFixingChecks (poller). Re-emitting
// from FixingChecks would self-transition and inflate AttemptCount on
// every poll cycle.
func TestPollerEmitsConflictDetectedFromPollableStates(t *testing.T) {
	tests := []struct {
		name              string
		state             machine.State
		repoMergeStrategy models.MergeStrategy
		setup             func(*mockVCSProvider)
	}{
		{
			name:  "GreenDraft mergeable false",
			state: machine.GreenDraft,
			setup: func(vp *mockVCSProvider) {
				mergeable := false
				vp.nextPRStatus = &vcs.PRStatus{State: vcs.PRStateOpen, Mergeable: &mergeable}
			},
		},
		{
			name:  "ReadyForReview mergeable false",
			state: machine.ReadyForReview,
			setup: func(vp *mockVCSProvider) {
				mergeable := false
				vp.nextPRStatus = &vcs.PRStatus{State: vcs.PRStateOpen, Mergeable: &mergeable}
			},
		},
		{
			name:              "GreenDraft rebaseable false with rebase strategy",
			state:             machine.GreenDraft,
			repoMergeStrategy: models.MergeStrategyRebase,
			setup: func(vp *mockVCSProvider) {
				mergeable := true
				rebaseable := false
				vp.nextPRStatus = &vcs.PRStatus{
					State:      vcs.PRStateOpen,
					Mergeable:  &mergeable,
					Rebaseable: &rebaseable,
				}
				vp.allowedStrategies = []string{"merge", "rebase"}
			},
		},
		{
			name:              "ReadyForReview rebaseable false with rebase strategy",
			state:             machine.ReadyForReview,
			repoMergeStrategy: models.MergeStrategyRebase,
			setup: func(vp *mockVCSProvider) {
				mergeable := true
				rebaseable := false
				vp.nextPRStatus = &vcs.PRStatus{
					State:      vcs.PRStateOpen,
					Mergeable:  &mergeable,
					Rebaseable: &rebaseable,
				}
				vp.allowedStrategies = []string{"rebase"}
			},
		},
		{
			name:              "ReadyForReview rebaseable false with resolved rebase strategy",
			state:             machine.ReadyForReview,
			repoMergeStrategy: models.MergeStrategyMerge,
			setup: func(vp *mockVCSProvider) {
				mergeable := true
				rebaseable := false
				vp.nextPRStatus = &vcs.PRStatus{
					State:      vcs.PRStateOpen,
					Mergeable:  &mergeable,
					Rebaseable: &rebaseable,
				}
				vp.allowedStrategies = []string{"rebase"}
			},
		},
		{
			name:  "ReadyForReview mergeable and rebaseable false with no allowed strategies",
			state: machine.ReadyForReview,
			setup: func(vp *mockVCSProvider) {
				mergeable := false
				rebaseable := false
				vp.nextPRStatus = &vcs.PRStatus{
					State:      vcs.PRStateOpen,
					Mergeable:  &mergeable,
					Rebaseable: &rebaseable,
				}
				vp.allowedStrategies = []string{}
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()

			sessions := newMockSessionStore()
			repos := newMockRepoStore()
			vp := newMockVCSProvider()
			logger := zerolog.Nop()

			prNum := 42
			repos.repos["repo-1"] = &models.Repo{
				ID:            "repo-1",
				OriginURL:     "owner/repo",
				MergeStrategy: tt.repoMergeStrategy,
			}
			sessions.sessions["sess-1"] = &models.Session{
				ID:       "sess-1",
				RepoID:   "repo-1",
				State:    tt.state,
				PRNumber: &prNum,
			}
			tt.setup(vp)

			poller := NewPoller(sessions, repos, vp, 50*time.Millisecond, DefaultPollTimeout, logger)
			ch := poller.Run(ctx)

			select {
			case ev := <-ch:
				if _, ok := ev.Event.(vcs.ConflictDetected); !ok {
					t.Errorf("event type from %s = %T, want ConflictDetected", tt.state, ev.Event)
				}
			case <-ctx.Done():
				t.Fatalf("timed out waiting for ConflictDetected from %s", tt.state)
			}
		})
	}
}

func TestPollerTreatsRebaseOnlyBlockAsConflictOnlyForRebaseStrategy(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	sessions := newMockSessionStore()
	repos := newMockRepoStore()
	vp := newMockVCSProvider()
	logger := zerolog.Nop()

	prNum := 42
	repos.repos["repo-1"] = &models.Repo{
		ID:            "repo-1",
		OriginURL:     "owner/repo",
		MergeStrategy: models.MergeStrategyMerge,
	}
	sessions.sessions["sess-1"] = &models.Session{
		ID:       "sess-1",
		RepoID:   "repo-1",
		State:    machine.AwaitingChecks,
		PRNumber: &prNum,
	}

	mergeable := true
	rebaseable := false
	vp.nextPRStatus = &vcs.PRStatus{
		State:      vcs.PRStateOpen,
		Mergeable:  &mergeable,
		Rebaseable: &rebaseable,
	}
	success := vcs.CheckConclusionSuccess
	vp.nextCheckResults = []vcs.CheckResult{
		{Status: vcs.CheckStatusCompleted, Conclusion: &success},
	}

	poller := NewPoller(sessions, repos, vp, 50*time.Millisecond, DefaultPollTimeout, logger)
	ch := poller.Run(ctx)

	select {
	case ev := <-ch:
		if _, ok := ev.Event.(vcs.ChecksPassed); !ok {
			t.Errorf("event type = %T, want ChecksPassed", ev.Event)
		}
	case <-ctx.Done():
		t.Fatal("timed out waiting for ChecksPassed")
	}
}

// TestPollerIgnoresRebaseOnlyBlockWhenSquashCanLandIt reproduces PR #3220: a
// rebase-strategy repo, a PR GitHub calls mergeable but cannot rebase, and
// squash enabled upstream. MergeSession retries a rebase refusal with squash,
// so nothing blocks the merge and no conflict may be detected.
func TestPollerIgnoresRebaseOnlyBlockWhenSquashCanLandIt(t *testing.T) {
	ctx := context.Background()
	mergeable := true
	rebaseable := false
	repo := &models.Repo{ID: "repo-1", OriginURL: "owner/repo", MergeStrategy: models.MergeStrategyRebase}
	vp := newMockVCSProvider()
	vp.allowedStrategies = []string{"merge", "squash", "rebase"}
	prStatus := &vcs.PRStatus{
		State:            vcs.PRStateOpen,
		Mergeable:        &mergeable,
		Rebaseable:       &rebaseable,
		MergeStateStatus: vcs.MergeStateStatusClean,
	}

	if conflict, err := repairableConflictBlock(ctx, vp, repo, prStatus, zerolog.Nop(), "test"); err != nil || conflict {
		t.Fatalf("a rebase-only block the squash fallback lands was classified as a repairable conflict: conflict=%v err=%v", conflict, err)
	}
}

// TestPollerWaitsWhenAllowedStrategiesCannotBeRead covers PR #3266's follow-up:
// a rebase-strategy repo, a PR GitHub cannot rebase, and one failed read of the
// allowed merge strategies. Whether squash could land it is unknown, so the
// poller emits nothing this poll, and above all no conflict_detected that would
// start a repair with nothing to fix.
func TestPollerWaitsWhenAllowedStrategiesCannotBeRead(t *testing.T) {
	ctx := context.Background()
	sessions := newMockSessionStore()
	repos := newMockRepoStore()
	vp := newMockVCSProvider()

	prNumber := 42
	repo := &models.Repo{ID: "repo-1", OriginURL: "owner/repo", MergeStrategy: models.MergeStrategyRebase}
	repos.repos["repo-1"] = repo
	sessions.sessions["sess-1"] = &models.Session{
		ID:         "sess-1",
		RepoID:     "repo-1",
		PRNumber:   &prNumber,
		State:      machine.AwaitingChecks,
		BranchName: "feature",
	}
	vp.allowedErr = errors.New("gh api: secondary rate limit")
	vp.nextPRStatus = &vcs.PRStatus{
		State:            vcs.PRStateOpen,
		Mergeable:        boolPtr(true),
		Rebaseable:       boolPtr(false),
		MergeStateStatus: vcs.MergeStateStatusClean,
		HeadSHA:          "abc123",
	}
	success := vcs.CheckConclusionSuccess
	vp.nextCheckResults = []vcs.CheckResult{{Status: vcs.CheckStatusCompleted, Conclusion: &success}}

	poller := NewPoller(sessions, repos, vp, time.Minute, DefaultPollTimeout, zerolog.Nop())
	ch := make(chan Event, 1)
	poller.checkSession(ctx, ch, repo, sessions.sessions["sess-1"])

	select {
	case ev := <-ch:
		if _, ok := ev.Event.(vcs.ConflictDetected); ok {
			t.Fatal("one failed allowed-strategies read emitted conflict_detected")
		}
		t.Fatalf("emitted %T while the conflict answer was unknown, want no event until the next poll", ev.Event)
	default:
	}
}

// TestPollerSkipsEventsNotPermittedByState pins the dispatcher-vs-poller
// invariant: the poller must never emit an event the state machine cannot
// fire. Otherwise the dispatcher logs "fire X failed" on every poll cycle
// (~2min default) and, for self-transitions like ConflictDetected from
// FixingChecks, also inflates AttemptCount until the session is Blocked.
//
// Each subtest sets up a session in a state where the candidate event is
// NOT permitted, configures the mock provider to surface the corresponding
// PR signal, and asserts the poller channel receives nothing.
func TestPollerSkipsEventsNotPermittedByState(t *testing.T) {
	tests := []struct {
		name      string
		state     machine.State
		setupVCS  func(*mockVCSProvider)
		eventDesc string
	}{
		{
			name:  "GreenDraft+passing checks does not emit ChecksPassed",
			state: machine.GreenDraft,
			setupVCS: func(vp *mockVCSProvider) {
				success := vcs.CheckConclusionSuccess
				vp.nextPRStatus = &vcs.PRStatus{State: vcs.PRStateOpen, Draft: true}
				vp.nextCheckResults = []vcs.CheckResult{
					{Status: vcs.CheckStatusCompleted, Conclusion: &success},
				}
			},
			eventDesc: "ChecksPassed (not permitted from GreenDraft)",
		},
		{
			name:  "ReadyForReview+passing checks does not emit ChecksPassed",
			state: machine.ReadyForReview,
			setupVCS: func(vp *mockVCSProvider) {
				success := vcs.CheckConclusionSuccess
				vp.nextPRStatus = &vcs.PRStatus{State: vcs.PRStateOpen}
				vp.nextCheckResults = []vcs.CheckResult{
					{Status: vcs.CheckStatusCompleted, Conclusion: &success},
				}
			},
			eventDesc: "ChecksPassed (not permitted from ReadyForReview)",
		},
		{
			name:  "GreenDraft+review-required block does not emit ConflictDetected",
			state: machine.GreenDraft,
			setupVCS: func(vp *mockVCSProvider) {
				mergeable := true
				rebaseable := false
				vp.nextPRStatus = &vcs.PRStatus{
					State:             vcs.PRStateOpen,
					Draft:             true,
					Mergeable:         &mergeable,
					Rebaseable:        &rebaseable,
					MergeStateStatus:  vcs.MergeStateStatusBlocked,
					LatestReviewState: vcs.ReviewStateRequired,
				}
			},
			eventDesc: "ConflictDetected for review-only branch protection",
		},
		{
			name:  "ReadyForReview+review-required block does not emit ConflictDetected",
			state: machine.ReadyForReview,
			setupVCS: func(vp *mockVCSProvider) {
				mergeable := true
				rebaseable := false
				vp.nextPRStatus = &vcs.PRStatus{
					State:             vcs.PRStateOpen,
					Mergeable:         &mergeable,
					Rebaseable:        &rebaseable,
					MergeStateStatus:  vcs.MergeStateStatusBlocked,
					LatestReviewState: vcs.ReviewStateRequired,
				}
			},
			eventDesc: "ConflictDetected for review-only branch protection",
		},
		{
			name:  "FixingChecks+conflict does not re-emit ConflictDetected",
			state: machine.FixingChecks,
			setupVCS: func(vp *mockVCSProvider) {
				mergeable := false
				vp.nextPRStatus = &vcs.PRStatus{State: vcs.PRStateOpen, Mergeable: &mergeable}
			},
			eventDesc: "ConflictDetected (would inflate AttemptCount on every poll)",
		},
		{
			name:  "FixingChecks+passing checks does not emit ChecksPassed",
			state: machine.FixingChecks,
			setupVCS: func(vp *mockVCSProvider) {
				success := vcs.CheckConclusionSuccess
				vp.nextPRStatus = &vcs.PRStatus{State: vcs.PRStateOpen}
				vp.nextCheckResults = []vcs.CheckResult{
					{Status: vcs.CheckStatusCompleted, Conclusion: &success},
				}
			},
			eventDesc: "ChecksPassed (FIX_COMPLETE is the legitimate exit, not poll observation)",
		},
		{
			name:  "FixingChecks+failing checks does not re-emit ChecksFailed",
			state: machine.FixingChecks,
			setupVCS: func(vp *mockVCSProvider) {
				failure := vcs.CheckConclusionFailure
				vp.nextPRStatus = &vcs.PRStatus{State: vcs.PRStateOpen}
				vp.nextCheckResults = []vcs.CheckResult{
					{Status: vcs.CheckStatusCompleted, Conclusion: &failure},
				}
			},
			eventDesc: "ChecksFailed (not permitted from FixingChecks)",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
			defer cancel()

			sessions := newMockSessionStore()
			repos := newMockRepoStore()
			vp := newMockVCSProvider()
			logger := zerolog.Nop()

			prNum := 42
			repos.repos["repo-1"] = &models.Repo{ID: "repo-1", OriginURL: "owner/repo"}
			sessions.sessions["sess-1"] = &models.Session{
				ID:       "sess-1",
				RepoID:   "repo-1",
				State:    tt.state,
				PRNumber: &prNum,
			}
			tt.setupVCS(vp)

			poller := NewPoller(sessions, repos, vp, 25*time.Millisecond, DefaultPollTimeout, logger)
			ch := poller.Run(ctx)

			select {
			case ev := <-ch:
				if ev.Event != nil {
					t.Errorf("emitted unexpected %T from %s; want no emission for %s", ev.Event, tt.state, tt.eventDesc)
				}
			case <-ctx.Done():
				// Expected — no events.
			}
		})
	}
}

// A green PR out of draft moves a GreenDraft session on, whoever readied it;
// a draft PR, or a session in any other state, emits nothing for it.
func TestPollerEmitsPRReadyForReviewOnlyForAGreenDraftOutOfDraft(t *testing.T) {
	success := vcs.CheckConclusionSuccess
	for _, tc := range []struct {
		name  string
		state machine.State
		draft bool
		want  bool
	}{
		{"green draft, PR readied", machine.GreenDraft, false, true},
		{"green draft, PR still draft", machine.GreenDraft, true, false},
		{"already ready for review", machine.ReadyForReview, false, false},
		{"awaiting checks, PR readied", machine.AwaitingChecks, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			vp := newMockVCSProvider()
			vp.nextPRStatus = &vcs.PRStatus{State: vcs.PRStateOpen, Draft: tc.draft}
			// Green for GreenDraft and ReadyForReview; pending for
			// AwaitingChecks, so ChecksPassed does not mask the case.
			if tc.state == machine.AwaitingChecks {
				vp.nextCheckResults = []vcs.CheckResult{{Status: vcs.CheckStatusInProgress}}
			} else {
				vp.nextCheckResults = []vcs.CheckResult{{Status: vcs.CheckStatusCompleted, Conclusion: &success}}
			}
			prNum := 42
			sess := &models.Session{ID: "sess-1", RepoID: "repo-1", State: tc.state, PRNumber: &prNum}
			poller := NewPoller(newMockSessionStore(), newMockRepoStore(), vp, time.Minute, DefaultPollTimeout, zerolog.Nop())
			ch := make(chan Event, 4)
			poller.checkSession(context.Background(), ch, &models.Repo{ID: "repo-1", OriginURL: "owner/repo"}, sess)
			close(ch)

			var got bool
			for ev := range ch {
				if ready, ok := ev.Event.(vcs.PRReadyForReview); ok {
					got = true
					if ready.PRID != prNum {
						t.Errorf("PRID = %d, want %d", ready.PRID, prNum)
					}
				}
			}
			if got != tc.want {
				t.Errorf("emitted PRReadyForReview = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestPollerDefersConflictWhenParkedForSignOff(t *testing.T) {
	success := vcs.CheckConclusionSuccess
	failure := vcs.CheckConclusionFailure
	greenCI := vcs.CheckResult{Name: "ci", Status: vcs.CheckStatusCompleted, Conclusion: &success}
	parkedVerify := vcs.CheckResult{
		Name:        vcs.VerifyStatusContext,
		Status:      vcs.CheckStatusQueued,
		Description: "needs human: always-human-path",
	}
	failedVerify := vcs.CheckResult{
		Name:        vcs.VerifyStatusContext,
		Status:      vcs.CheckStatusCompleted,
		Conclusion:  &failure,
		Description: "blocked: conflict with base",
	}

	tests := []struct {
		name              string
		state             machine.State
		repoMergeStrategy models.MergeStrategy
		allowedStrategies []string
		prStatus          *vcs.PRStatus
		checks            []vcs.CheckResult
		checkResultsErr   error
		wantEvent         string
		wantCheckCalls    int
		wantDebugDeferred bool
	}{
		{
			name:  "parked conflicted non-draft ReadyForReview emits no ConflictDetected",
			state: machine.ReadyForReview,
			prStatus: &vcs.PRStatus{
				State:     vcs.PRStateOpen,
				Mergeable: boolPtr(false),
				HeadSHA:   "sha-parked",
			},
			checks:            []vcs.CheckResult{greenCI, parkedVerify},
			wantEvent:         "",
			wantCheckCalls:    1,
			wantDebugDeferred: true,
		},
		{
			name:  "parked conflicted non-draft AwaitingChecks continues check read and emits ChecksPassed",
			state: machine.AwaitingChecks,
			prStatus: &vcs.PRStatus{
				State:     vcs.PRStateOpen,
				Mergeable: boolPtr(false),
				HeadSHA:   "sha-parked",
			},
			checks:            []vcs.CheckResult{greenCI, parkedVerify},
			wantEvent:         "passed",
			wantCheckCalls:    1,
			wantDebugDeferred: true,
		},
		{
			name:              "parked rebase-only conflict defers ConflictDetected",
			state:             machine.ReadyForReview,
			repoMergeStrategy: models.MergeStrategyRebase,
			allowedStrategies: []string{"rebase"},
			prStatus: &vcs.PRStatus{
				State:            vcs.PRStateOpen,
				Mergeable:        boolPtr(true),
				Rebaseable:       boolPtr(false),
				MergeStateStatus: vcs.MergeStateStatusClean,
				HeadSHA:          "sha-parked",
			},
			checks:            []vcs.CheckResult{greenCI, parkedVerify},
			wantEvent:         "",
			wantCheckCalls:    1,
			wantDebugDeferred: true,
		},
		{
			name:  "park replaced by verify failure emits ConflictDetected",
			state: machine.ReadyForReview,
			prStatus: &vcs.PRStatus{
				State:     vcs.PRStateOpen,
				Mergeable: boolPtr(false),
				HeadSHA:   "sha-failed",
			},
			checks:         []vcs.CheckResult{greenCI, failedVerify},
			wantEvent:      "conflict",
			wantCheckCalls: 1,
		},
		{
			name:  "unparked conflicted non-draft PR emits ConflictDetected",
			state: machine.ReadyForReview,
			prStatus: &vcs.PRStatus{
				State:     vcs.PRStateOpen,
				Mergeable: boolPtr(false),
				HeadSHA:   "sha-unparked",
			},
			checks:         []vcs.CheckResult{greenCI},
			wantEvent:      "conflict",
			wantCheckCalls: 1,
		},
		{
			name:  "draft PR with conflict and park still emits ConflictDetected",
			state: machine.GreenDraft,
			prStatus: &vcs.PRStatus{
				State:     vcs.PRStateOpen,
				Draft:     true,
				Mergeable: boolPtr(false),
				HeadSHA:   "sha-draft",
			},
			checks:         []vcs.CheckResult{greenCI, parkedVerify},
			wantEvent:      "conflict",
			wantCheckCalls: 0,
		},
		{
			name:  "check read error on conflicted non-draft PR waits instead of emitting ConflictDetected",
			state: machine.ReadyForReview,
			prStatus: &vcs.PRStatus{
				State:     vcs.PRStateOpen,
				Mergeable: boolPtr(false),
				HeadSHA:   "sha-err",
			},
			checkResultsErr: errors.New("API rate limited"),
			wantEvent:       "",
			wantCheckCalls:  1,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			vp := newMockVCSProvider()
			vp.nextPRStatus = tc.prStatus
			vp.nextCheckResults = tc.checks
			vp.checkResultsErr = tc.checkResultsErr
			if tc.allowedStrategies != nil {
				vp.allowedStrategies = tc.allowedStrategies
			}
			repo := &models.Repo{
				ID:            "repo-1",
				OriginURL:     "owner/repo",
				MergeStrategy: tc.repoMergeStrategy,
			}
			prNum := 42
			sess := &models.Session{
				ID:       "sess-1",
				RepoID:   repo.ID,
				State:    tc.state,
				PRNumber: &prNum,
			}
			var logBuf bytes.Buffer
			logger := zerolog.New(&logBuf).Level(zerolog.DebugLevel)
			poller := NewPoller(newMockSessionStore(), newMockRepoStore(), vp, time.Minute, DefaultPollTimeout, logger)
			ch := make(chan Event, 4)

			poller.checkSession(context.Background(), ch, repo, sess)
			close(ch)

			var gotEvents []vcs.Event
			for ev := range ch {
				gotEvents = append(gotEvents, ev.Event)
			}

			switch tc.wantEvent {
			case "":
				if len(gotEvents) != 0 {
					t.Fatalf("emitted %+v, want no event", gotEvents)
				}
			case "conflict":
				if len(gotEvents) != 1 {
					t.Fatalf("emitted %+v, want 1 ConflictDetected", gotEvents)
				}
				got, ok := gotEvents[0].(vcs.ConflictDetected)
				if !ok || got.PRID != prNum || got.HeadSHA != tc.prStatus.HeadSHA {
					t.Fatalf("event = %#v, want ConflictDetected{PRID:%d, HeadSHA:%q}", gotEvents[0], prNum, tc.prStatus.HeadSHA)
				}
			case "passed":
				if len(gotEvents) != 1 {
					t.Fatalf("emitted %+v, want 1 ChecksPassed", gotEvents)
				}
				got, ok := gotEvents[0].(vcs.ChecksPassed)
				if !ok || got.HeadSHA != tc.prStatus.HeadSHA {
					t.Fatalf("event = %#v, want ChecksPassed{HeadSHA:%q}", gotEvents[0], tc.prStatus.HeadSHA)
				}
			}

			if vp.getCheckResultsCalls != tc.wantCheckCalls {
				t.Errorf("GetCheckResults calls = %d, want %d", vp.getCheckResultsCalls, tc.wantCheckCalls)
			}
			logged := strings.Contains(logBuf.String(), "conflict deferred: head is parked for sign-off")
			if logged != tc.wantDebugDeferred {
				t.Errorf("debug log contains conflict deferred = %v, want %v (logs=%s)", logged, tc.wantDebugDeferred, logBuf.String())
			}
		})
	}
}
