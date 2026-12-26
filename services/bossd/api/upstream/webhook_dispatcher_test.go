package upstream

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/kit/safego"
	"github.com/recurser/bossalib/kit/vcs"
	"github.com/rs/zerolog"
)

type refreshCall struct {
	repoOriginURL string
	prNumber      int
}

type fakePRRefresher struct {
	calls []refreshCall
	err   error
}

func (f *fakePRRefresher) RefreshPR(_ context.Context, repoOriginURL string, prNumber int) error {
	f.calls = append(f.calls, refreshCall{
		repoOriginURL: repoOriginURL,
		prNumber:      prNumber,
	})
	return f.err
}

func TestWebhookDispatcherRoutesPRPullRequestEvent(t *testing.T) {
	refresher := &fakePRRefresher{}
	dispatcher := NewWebhookDispatcher(refresher, zerolog.Nop()).WithCloudControl(fixedCloudControl("full")).WithWebhookTargets(webhookTargetFixture{repo: "repo"})

	err := dispatcher.Dispatch(context.Background(), &pb.WebhookEvent{
		EventType:     "pull_request",
		RepoOriginUrl: "https://github.com/owner/repo",
		PullRequest:   42,
	})
	if err != nil {
		t.Fatalf("Dispatch returned error: %v", err)
	}
	if len(refresher.calls) != 1 {
		t.Fatalf("RefreshPR call count = %d, want 1", len(refresher.calls))
	}
	if got := refresher.calls[0]; got.repoOriginURL != "https://github.com/owner/repo" || got.prNumber != 42 {
		t.Fatalf("RefreshPR call = %+v, want repo URL and PR 42", got)
	}
}

// TestDispatch_FullModeChoosesThePRToRead pins the only thing a full-mode
// delivery's payload says about a PR: which one to read when the envelope names
// none. An envelope PR number wins over the payload's.
func TestDispatch_FullModeChoosesThePRToRead(t *testing.T) {
	for _, tc := range []struct {
		name     string
		envelope int32
		want     int
	}{
		{"payload names the PR", 0, 345},
		{"envelope wins", 42, 42},
	} {
		t.Run(tc.name, func(t *testing.T) {
			refresher := &fakePRRefresher{}
			dispatcher := NewWebhookDispatcher(refresher, zerolog.Nop()).WithCloudControl(fixedCloudControl("full")).WithWebhookTargets(webhookTargetFixture{repo: "repo"})

			if err := dispatcher.Dispatch(context.Background(), &pb.WebhookEvent{
				EventType:     "pull_request",
				RepoOriginUrl: "https://github.com/owner/repo",
				PullRequest:   tc.envelope,
				Payload:       loadFixture(t, "pull_request_closed_merged.json"),
			}); err != nil {
				t.Fatalf("Dispatch: %v", err)
			}
			want := refreshCall{repoOriginURL: "https://github.com/owner/repo", prNumber: tc.want}
			if len(refresher.calls) != 1 || refresher.calls[0] != want {
				t.Fatalf("RefreshPR calls = %+v, want %+v", refresher.calls, want)
			}
		})
	}
}

// TestWebhookDispatcherSkipsEventsWithoutPR pins the PR-less path: no PR is
// refreshed, invalidated or polled, and the repo's cached reads are marked
// stale once when the read invalidator supports it.
func TestWebhookDispatcherSkipsEventsWithoutPR(t *testing.T) {
	const origin = "https://github.com/owner/repo"
	for _, eventType := range []string{"push", "status", "check_suite", "pull_request"} {
		t.Run(eventType, func(t *testing.T) {
			for _, tc := range []struct {
				name        string
				invalidator func(*orderLog) vcs.ReadInvalidator
				want        []string
			}{
				{"repo invalidator", func(l *orderLog) vcs.ReadInvalidator { return orderedRepoInvalidator{orderedInvalidator{l}} },
					[]string{"invalidate-repo " + origin}},
				{"PR-only invalidator", func(l *orderLog) vcs.ReadInvalidator { return orderedInvalidator{l} }, nil},
				{"no invalidator", func(*orderLog) vcs.ReadInvalidator { return nil }, nil},
			} {
				t.Run(tc.name, func(t *testing.T) {
					log := &orderLog{}
					dispatcher := NewWebhookDispatcher(orderedRefresher{log}, zerolog.Nop()).WithCloudControl(fixedCloudControl("full")).WithWebhookTargets(webhookTargetFixture{repo: "repo"}).
						WithPRPoller(orderedPRPoller{log})
					if inv := tc.invalidator(log); inv != nil {
						dispatcher = dispatcher.WithReadInvalidator(inv)
					}
					err := dispatcher.Dispatch(context.Background(), &pb.WebhookEvent{
						EventType:     eventType,
						RepoOriginUrl: origin,
						PullRequest:   0,
					})
					if err != nil {
						t.Fatalf("Dispatch returned error: %v", err)
					}
					if steps := log.snapshot(); !slices.Equal(steps, tc.want) {
						t.Fatalf("steps = %v, want only %v (no refresh, PR invalidation or poll)", steps, tc.want)
					}
				})
			}
		})
	}
}

func TestWebhookDispatcherWarnsWhenNoPRNumber(t *testing.T) {
	refresher := &fakePRRefresher{}
	var logs strings.Builder
	dispatcher := NewWebhookDispatcher(refresher, zerolog.New(&logs)).WithCloudControl(fixedCloudControl("full")).WithWebhookTargets(webhookTargetFixture{repo: "repo"})

	err := dispatcher.Dispatch(context.Background(), &pb.WebhookEvent{
		EventType:     "pull_request",
		RepoOriginUrl: "https://github.com/owner/repo",
	})
	if err != nil {
		t.Fatalf("Dispatch returned error: %v", err)
	}

	if len(refresher.calls) != 0 {
		t.Fatalf("RefreshPR called %d times, want 0 when no PR number", len(refresher.calls))
	}
	if !strings.Contains(logs.String(), "no PR number") {
		t.Fatalf("expected warning about missing PR number, got: %s", logs.String())
	}
	if !strings.Contains(logs.String(), `"level":"warn"`) {
		t.Fatalf("expected WARN level for PR-scoped event missing a PR number, got: %s", logs.String())
	}
}

func TestWebhookDispatcherDebugsNonPREventWithoutPRNumber(t *testing.T) {
	refresher := &fakePRRefresher{}
	var logs strings.Builder
	dispatcher := NewWebhookDispatcher(refresher, zerolog.New(&logs)).WithCloudControl(fixedCloudControl("full")).WithWebhookTargets(webhookTargetFixture{repo: "repo"})

	// check_suite/check_run fire on non-PR refs (e.g. CI on the default
	// branch) and legitimately resolve to no PR number. Those must not
	// emit WARN-level noise on routine traffic.
	err := dispatcher.Dispatch(context.Background(), &pb.WebhookEvent{
		EventType:     "check_suite",
		RepoOriginUrl: "https://github.com/owner/repo",
	})
	if err != nil {
		t.Fatalf("Dispatch returned error: %v", err)
	}

	if len(refresher.calls) != 0 {
		t.Fatalf("RefreshPR called %d times, want 0 when no PR number", len(refresher.calls))
	}
	if strings.Contains(logs.String(), `"level":"warn"`) {
		t.Fatalf("non-PR event without a PR number should not WARN, got: %s", logs.String())
	}
	if !strings.Contains(logs.String(), `"level":"debug"`) {
		t.Fatalf("expected DEBUG level for non-PR event missing a PR number, got: %s", logs.String())
	}
}

func TestWebhookDispatcherSurfacesRefreshError(t *testing.T) {
	refreshErr := errors.New("refresh failed")
	refresher := &fakePRRefresher{err: refreshErr}
	dispatcher := NewWebhookDispatcher(refresher, zerolog.Nop()).WithCloudControl(fixedCloudControl("full")).WithWebhookTargets(webhookTargetFixture{repo: "repo"})

	err := dispatcher.Dispatch(context.Background(), &pb.WebhookEvent{
		EventType:     "pull_request",
		RepoOriginUrl: "https://github.com/owner/repo",
		PullRequest:   42,
	})
	if !errors.Is(err, refreshErr) {
		t.Fatalf("Dispatch error = %v, want wrapped refresh error", err)
	}
	if len(refresher.calls) != 1 {
		t.Fatalf("RefreshPR call count = %d, want 1", len(refresher.calls))
	}
}

func TestWebhookDispatcherRejectsNilEvent(t *testing.T) {
	dispatcher := NewWebhookDispatcher(&fakePRRefresher{}, zerolog.Nop()).WithCloudControl(fixedCloudControl("full")).WithWebhookTargets(webhookTargetFixture{repo: "repo"})

	if err := dispatcher.Dispatch(context.Background(), nil); err == nil {
		t.Fatal("Dispatch returned nil error, want error")
	}
}

func TestWebhookDispatcherRejectsPREventWithoutRepoOriginURL(t *testing.T) {
	refresher := &fakePRRefresher{}
	dispatcher := NewWebhookDispatcher(refresher, zerolog.Nop()).WithCloudControl(fixedCloudControl("full")).WithWebhookTargets(webhookTargetFixture{repo: "repo"})

	err := dispatcher.Dispatch(context.Background(), &pb.WebhookEvent{
		EventType:   "pull_request",
		PullRequest: 42,
	})
	if err == nil {
		t.Fatal("Dispatch returned nil error, want error")
	}
	if len(refresher.calls) != 0 {
		t.Fatalf("RefreshPR call count = %d, want 0", len(refresher.calls))
	}
}

func TestWebhookDispatcherRejectsPREventWithNilRefresher(t *testing.T) {
	dispatcher := NewWebhookDispatcher(nil, zerolog.Nop()).WithCloudControl(fixedCloudControl("full")).WithWebhookTargets(webhookTargetFixture{repo: "repo"})

	err := dispatcher.Dispatch(context.Background(), &pb.WebhookEvent{
		EventType:     "pull_request",
		RepoOriginUrl: "https://github.com/owner/repo",
		PullRequest:   42,
	})
	if err == nil {
		t.Fatal("Dispatch returned nil error, want error")
	}
	if !strings.Contains(err.Error(), "webhook dispatcher refresher not wired") {
		t.Fatalf("Dispatch error = %v, want refresher not wired error", err)
	}
}

// blockingEvaluator blocks EvaluatePR until release is closed, so a test can
// assert Dispatch (and thus the webhook ACK path) does not wait for it.
type blockingEvaluator struct {
	started  chan struct{}
	release  chan struct{}
	finished chan struct{}
	calls    []evalCall
}

type evalCall struct {
	owner    string
	name     string
	prNumber int
}

func (e *blockingEvaluator) EvaluatePR(_ context.Context, owner, name string, prNumber int) error {
	e.calls = append(e.calls, evalCall{owner: owner, name: name, prNumber: prNumber})
	close(e.started)
	<-e.release
	close(e.finished)
	return nil
}

// captureEvalDone returns a hook that records each detached evaluation's done
// channel, letting a test await goroutine completion without the production
// path ever blocking on it.
func captureEvalDone(t *testing.T) (func(<-chan struct{}), func()) {
	t.Helper()
	var done <-chan struct{}
	set := make(chan struct{})
	hook := func(d <-chan struct{}) {
		done = d
		close(set)
	}
	wait := func() {
		<-set
		<-done
	}
	return hook, wait
}

func TestDispatch_EvaluatorRunsDetachedOffAckPath(t *testing.T) {
	refresher := &fakePRRefresher{}
	ev := &blockingEvaluator{
		started:  make(chan struct{}),
		release:  make(chan struct{}),
		finished: make(chan struct{}),
	}
	dispatcher := NewWebhookDispatcher(refresher, zerolog.Nop()).WithEvaluator(ev).WithCloudControl(fixedCloudControl("full")).WithWebhookTargets(webhookTargetFixture{repo: "repo"})
	hook, waitEval := captureEvalDone(t)
	dispatcher.evalDoneHook = hook

	// Dispatch must return before the (blocked) evaluator finishes: the
	// evaluation is off the acknowledgement path.
	err := dispatcher.Dispatch(context.Background(), &pb.WebhookEvent{
		EventType:     "pull_request",
		RepoOriginUrl: "https://github.com/owner/repo",
		PullRequest:   42,
	})
	if err != nil {
		t.Fatalf("Dispatch returned error: %v", err)
	}

	// The evaluator has begun but is still blocked — proving Dispatch did not
	// wait for it. RefreshPR (the rest of Dispatch) already ran.
	<-ev.started
	select {
	case <-ev.finished:
		t.Fatal("evaluator finished before release; Dispatch blocked on the ACK path")
	default:
	}
	if len(refresher.calls) != 1 {
		t.Fatalf("RefreshPR call count = %d, want 1", len(refresher.calls))
	}

	close(ev.release)
	waitEval()
	if len(ev.calls) != 1 || ev.calls[0].owner != "owner" || ev.calls[0].name != "repo" || ev.calls[0].prNumber != 42 {
		t.Fatalf("evaluator calls = %+v, want one owner/repo#42 call", ev.calls)
	}
}

func TestDispatch_NoEvaluatorSkipsEvaluation(t *testing.T) {
	refresher := &fakePRRefresher{}
	dispatcher := NewWebhookDispatcher(refresher, zerolog.Nop()).WithCloudControl(fixedCloudControl("full")).WithWebhookTargets(webhookTargetFixture{repo: "repo"})
	called := false
	dispatcher.evalDoneHook = func(<-chan struct{}) { called = true }

	err := dispatcher.Dispatch(context.Background(), &pb.WebhookEvent{
		EventType:     "pull_request",
		RepoOriginUrl: "https://github.com/owner/repo",
		PullRequest:   42,
	})
	if err != nil {
		t.Fatalf("Dispatch returned error: %v", err)
	}
	if called {
		t.Fatal("evalDoneHook fired with no evaluator wired")
	}
}

func TestDispatch_NonGitHubOriginSkipsEvaluation(t *testing.T) {
	refresher := &fakePRRefresher{}
	ev := &blockingEvaluator{
		started:  make(chan struct{}),
		release:  make(chan struct{}),
		finished: make(chan struct{}),
	}
	dispatcher := NewWebhookDispatcher(refresher, zerolog.Nop()).WithEvaluator(ev).WithCloudControl(fixedCloudControl("full")).WithWebhookTargets(webhookTargetFixture{repo: "repo"})
	called := false
	dispatcher.evalDoneHook = func(<-chan struct{}) { called = true }

	err := dispatcher.Dispatch(context.Background(), &pb.WebhookEvent{
		EventType:     "pull_request",
		RepoOriginUrl: "https://gitlab.example.com/owner/repo",
		PullRequest:   42,
	})
	if err != nil {
		t.Fatalf("Dispatch returned error: %v", err)
	}
	if called {
		t.Fatal("evalDoneHook fired for a non-GitHub origin URL")
	}
	if len(ev.calls) != 0 {
		t.Fatalf("evaluator calls = %d, want 0 for non-GitHub origin", len(ev.calls))
	}
}

// orderLog records the order the dispatcher's collaborators run in.
type orderLog struct {
	mu    sync.Mutex
	steps []string
}

func (o *orderLog) add(step string) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.steps = append(o.steps, step)
}

func (o *orderLog) snapshot() []string {
	o.mu.Lock()
	defer o.mu.Unlock()
	return append([]string(nil), o.steps...)
}

type orderedInvalidator struct{ log *orderLog }

func (i orderedInvalidator) InvalidatePR(repoPath string, prID int) {
	i.log.add(fmt.Sprintf("invalidate %s#%d", repoPath, prID))
}

type orderedRefresher struct{ log *orderLog }

func (r orderedRefresher) RefreshPR(_ context.Context, repoOriginURL string, prNumber int) error {
	r.log.add(fmt.Sprintf("refresh %s#%d", repoOriginURL, prNumber))
	return nil
}

type orderedPRPoller struct{ log *orderLog }

func (p orderedPRPoller) PollPR(_ context.Context, repoOriginURL string, prNumber int) {
	p.log.add(fmt.Sprintf("poll %s#%d", repoOriginURL, prNumber))
}

// TestDispatch_InvalidatesCacheThenPollsPR pins the webhook's three new duties:
// record the delivery as webhook health, drop the PR's cached reads BEFORE
// anything re-reads it, and run the state-machine poller for the PR (webhooks
// never carry ChecksPassed, so this is how a green PR advances promptly while
// its repo is on the slow safety-net poll).
func TestDispatch_InvalidatesCacheThenPollsPR(t *testing.T) {
	const origin = "https://github.com/owner/repo"
	log := &orderLog{}
	health := NewWebhookHealth(func() (time.Time, bool) { return time.Now().Add(-time.Hour), true })
	dispatcher := NewWebhookDispatcher(orderedRefresher{log}, zerolog.Nop()).WithCloudControl(fixedCloudControl("full")).WithWebhookTargets(webhookTargetFixture{repo: "repo"}).
		WithReadInvalidator(orderedRepoInvalidator{orderedInvalidator{log}}).
		WithPRPoller(orderedPRPoller{log}).
		WithWebhookHealth(health)
	hook, waitPoll := captureEvalDone(t)
	dispatcher.evalDoneHook = hook

	if health.WebhookDeliveryHealthy(origin) {
		t.Fatal("healthy before any delivery")
	}
	if err := dispatcher.Dispatch(context.Background(), &pb.WebhookEvent{
		EventType:     "check_suite",
		RepoOriginUrl: origin,
		PullRequest:   42,
	}); err != nil {
		t.Fatalf("Dispatch: %v", err)
	}
	waitPoll()

	if !health.WebhookDeliveryHealthy(origin) {
		t.Fatal("the delivery was not recorded as webhook health")
	}
	steps := log.snapshot()
	if len(steps) != 3 || steps[0] != "invalidate "+origin+"#42" {
		t.Fatalf("steps = %v, want invalidate first, then the poll and the refresh, and no repo invalidation", steps)
	}
	if !slices.Contains(steps, "poll "+origin+"#42") || !slices.Contains(steps, "refresh "+origin+"#42") {
		t.Fatalf("steps = %v, want both a poll and a refresh of #42", steps)
	}
}

type verifyNotifier struct {
	calls       chan int
	gateStarted chan struct{}
	release     chan struct{}
	done        <-chan struct{}
}

func (n *verifyNotifier) Notify(_ context.Context, _ *pb.WebhookEvent, pr int) {
	n.calls <- pr
	n.done = safego.Go(zerolog.Nop(), func() { close(n.gateStarted); <-n.release })
}

func TestWebhookDispatcherVerifyDoesNotWaitForGate(t *testing.T) {
	notifier := &verifyNotifier{calls: make(chan int, 1), gateStarted: make(chan struct{}), release: make(chan struct{})}
	dispatcher := NewWebhookDispatcher(&fakePRRefresher{}, zerolog.Nop()).WithVerifyEvents(notifier).WithCloudControl(fixedCloudControl("full")).WithWebhookTargets(webhookTargetFixture{repo: "repo"})
	returned := make(chan error, 1)
	dispatchDone := safego.Go(zerolog.Nop(), func() {
		returned <- dispatcher.Dispatch(context.Background(), &pb.WebhookEvent{
			RepoOriginUrl: "https://github.com/acme/repo", PullRequest: 42, EventType: "status", Payload: []byte(`{}`),
		})
	})
	defer func() {
		close(notifier.release)
		<-dispatchDone
		if notifier.done != nil {
			<-notifier.done
		}
	}()
	select {
	case err := <-returned:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		t.Fatal("dispatch waited for gate")
	}
	select {
	case pr := <-notifier.calls:
		if pr != 42 {
			t.Fatalf("PR = %d", pr)
		}
	default:
		t.Fatal("verify not notified")
	}
	<-notifier.gateStarted
	select {
	case <-notifier.done:
		t.Fatal("gate unexpectedly finished")
	default:
	}
}

type baseMoveCall struct{ repo, branch string }

type recordingBaseMoves struct {
	calls []baseMoveCall
	prs   []int
}

func (r *recordingBaseMoves) NoteBaseMoved(_ context.Context, repoOriginURL, branch string) []int {
	r.calls = append(r.calls, baseMoveCall{repoOriginURL, branch})
	return r.prs
}

// TestDispatch_PushNotesBaseMove pins the branch-push path: a live branch push
// reaches the base-move notifier with the bare branch name and drops the cached
// reads of every PR it marks due, without refreshing, polling or evaluating a
// PR; a tag push, a branch deletion or an unparsable payload reaches nothing.
func TestDispatch_PushNotesBaseMove(t *testing.T) {
	const origin = "https://github.com/owner/repo"
	for _, tc := range []struct {
		name    string
		payload string
		want    []baseMoveCall
	}{
		{"branch push", `{"ref":"refs/heads/main","deleted":false}`, []baseMoveCall{{origin, "main"}}},
		{"nested branch name", `{"ref":"refs/heads/release/2026"}`, []baseMoveCall{{origin, "release/2026"}}},
		{"tag push", `{"ref":"refs/tags/v1.0.0"}`, nil},
		{"branch deletion", `{"ref":"refs/heads/main","deleted":true}`, nil},
		{"unparsable payload", `{`, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			log := &orderLog{}
			moves := &recordingBaseMoves{prs: []int{7, 9}}
			evaluator := &blockingEvaluator{started: make(chan struct{})}
			dispatcher := NewWebhookDispatcher(orderedRefresher{log}, zerolog.Nop()).WithCloudControl(fixedCloudControl("full")).WithWebhookTargets(webhookTargetFixture{repo: "repo"}).
				WithReadInvalidator(orderedInvalidator{log}).
				WithPRPoller(orderedPRPoller{log}).
				WithEvaluator(evaluator).
				WithBaseMoves(moves)

			if err := dispatcher.Dispatch(context.Background(), &pb.WebhookEvent{
				EventType:     "push",
				RepoOriginUrl: origin,
				Payload:       []byte(tc.payload),
			}); err != nil {
				t.Fatalf("Dispatch: %v", err)
			}

			if !slices.Equal(moves.calls, tc.want) {
				t.Fatalf("NoteBaseMoved calls = %v, want %v", moves.calls, tc.want)
			}
			var wantSteps []string
			if tc.want != nil {
				wantSteps = []string{"invalidate " + origin + "#7", "invalidate " + origin + "#9"}
			}
			if steps := log.snapshot(); !slices.Equal(steps, wantSteps) {
				t.Fatalf("steps = %v, want only %v (no refresh or poll)", steps, wantSteps)
			}
			if len(evaluator.calls) != 0 {
				t.Fatalf("callback evaluator called %v, want never", evaluator.calls)
			}
		})
	}
}
