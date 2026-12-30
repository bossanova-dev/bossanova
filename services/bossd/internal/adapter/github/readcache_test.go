package github

import (
	"context"
	"errors"
	"fmt"
	"runtime"
	"sync"
	"testing"
	"time"

	"github.com/rs/zerolog"

	"github.com/recurser/bossalib/kit/vcs"
)

func countingPRView() *scriptedGH {
	var mu sync.Mutex
	title := 0
	gh := &scriptedGH{reply: func(args []string) (string, error) {
		if !isPRView(args) {
			return "", fmt.Errorf("unexpected gh call %v", args)
		}
		mu.Lock()
		title++
		n := title
		mu.Unlock()
		return fmt.Sprintf(`{"state":"OPEN","isDraft":true,"title":"v%d","headRefName":"h","baseRefName":"main","headRefOid":"abc","mergeable":"MERGEABLE","mergeStateStatus":"DRAFT","reviewDecision":"","reviews":[]}`, n), nil
	}}
	return gh
}

// TestCachedReadsShareOneFetch is the point of the cache: background callers
// reading the same PR inside the TTL cost one GitHub call between them.
func TestCachedReadsShareOneFetch(t *testing.T) {
	clock := newFakeClock()
	gh := countingPRView()
	p := New(zerolog.Nop(), WithRunGH(perPRFixtureGH(gh.run)), WithNowFunc(clock.Now))
	bg := vcs.WithCachedReads(context.Background())

	for i := 0; i < 4; i++ {
		status, err := p.GetPRStatus(bg, "o/r", 7)
		if err != nil {
			t.Fatalf("read %d: %v", i, err)
		}
		if status.Title != "v1" {
			t.Fatalf("read %d title = %q, want the cached v1", i, status.Title)
		}
	}
	if got := gh.count(isPRView); got != 1 {
		t.Fatalf("gh pr view ran %d times, want 1", got)
	}

	clock.Advance(defaultReadCacheTTL)
	if status, _ := p.GetPRStatus(bg, "o/r", 7); status.Title != "v2" {
		t.Fatalf("title after TTL = %q, want a fresh v2", status.Title)
	}
}

// TestUncachedReadAlwaysFetchesAndRefreshes pins the safety side: a caller that
// did not opt in (the merge gate) always reads GitHub, and what it reads is
// what background callers see next.
func TestUncachedReadAlwaysFetchesAndRefreshes(t *testing.T) {
	clock := newFakeClock()
	gh := countingPRView()
	p := New(zerolog.Nop(), WithRunGH(perPRFixtureGH(gh.run)), WithNowFunc(clock.Now))
	bg := vcs.WithCachedReads(context.Background())

	_, _ = p.GetPRStatus(bg, "o/r", 7) // v1, cached
	fresh, err := p.GetPRStatus(context.Background(), "o/r", 7)
	if err != nil || fresh.Title != "v2" {
		t.Fatalf("uncached read = %+v, %v; want a fresh v2", fresh, err)
	}
	if status, _ := p.GetPRStatus(bg, "o/r", 7); status.Title != "v2" {
		t.Fatalf("background read after a fresh read = %q, want v2", status.Title)
	}
	if got := gh.count(isPRView); got != 2 {
		t.Fatalf("gh pr view ran %d times, want 2", got)
	}
}

// TestInvalidatePRDropsCachedState pins the webhook hook: after InvalidatePR the
// next background read goes to GitHub even inside the TTL.
func TestInvalidatePRDropsCachedState(t *testing.T) {
	clock := newFakeClock()
	gh := countingPRView()
	p := New(zerolog.Nop(), WithRunGH(perPRFixtureGH(gh.run)), WithNowFunc(clock.Now))
	bg := vcs.WithCachedReads(context.Background())

	_, _ = p.GetPRStatus(bg, "o/r", 7)
	// Keyed by name-with-owner, so a URL spelling of the same repo invalidates it.
	p.InvalidatePR("https://github.com/O/R.git", 7)
	if status, _ := p.GetPRStatus(bg, "o/r", 7); status.Title != "v2" {
		t.Fatalf("title after invalidation = %q, want a fresh v2", status.Title)
	}
	// Another PR's entry is untouched.
	_, _ = p.GetPRStatus(bg, "o/r", 8)
	p.InvalidatePR("o/r", 7)
	before := gh.count(isPRView)
	_, _ = p.GetPRStatus(bg, "o/r", 8)
	if gh.count(isPRView) != before {
		t.Fatal("invalidating PR 7 dropped PR 8's cached status")
	}
}

// TestInvalidationBeatsAnInFlightFetch pins the generation guard: a fetch that
// started before a webhook must not repopulate the cache with its pre-webhook
// answer after the invalidation.
func TestInvalidationBeatsAnInFlightFetch(t *testing.T) {
	clock := newFakeClock()
	release := make(chan struct{})
	started := make(chan struct{})
	var once sync.Once
	n := 0
	var mu sync.Mutex
	gh := &scriptedGH{reply: func(args []string) (string, error) {
		mu.Lock()
		n++
		call := n
		mu.Unlock()
		if call == 1 {
			once.Do(func() { close(started) })
			<-release
		}
		return fmt.Sprintf(`{"state":"OPEN","isDraft":true,"title":"v%d","reviews":[]}`, call), nil
	}}
	p := New(zerolog.Nop(), WithRunGH(perPRFixtureGH(gh.run)), WithNowFunc(clock.Now))
	bg := vcs.WithCachedReads(context.Background())

	done := make(chan struct{})
	go func() {
		defer close(done)
		_, _ = p.GetPRStatus(bg, "o/r", 7)
	}()
	<-started
	p.InvalidatePR("o/r", 7)
	close(release)
	<-done

	if status, _ := p.GetPRStatus(bg, "o/r", 7); status.Title != "v2" {
		t.Fatalf("title = %q: the pre-invalidation fetch repopulated the cache", status.Title)
	}
}

// TestCachedReadsCoalesceConcurrentCallers pins singleflight: concurrent
// background readers of one PR share a single in-flight call.
func TestCachedReadsCoalesceConcurrentCallers(t *testing.T) {
	clock := newFakeClock()
	release := make(chan struct{})
	gh := &scriptedGH{reply: func(args []string) (string, error) {
		<-release
		return emptySnapshot, nil
	}}
	p := New(zerolog.Nop(), WithRunGH(perPRFixtureGH(gh.run)), WithNowFunc(clock.Now))
	bg := vcs.WithCachedReads(context.Background())

	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := p.ListOpenPRs(bg, "o/r"); err != nil {
				t.Errorf("ListOpenPRs: %v", err)
			}
		}()
	}
	// Let every goroutine reach the flight before the fetch returns.
	time.Sleep(50 * time.Millisecond)
	close(release)
	wg.Wait()
	if got := gh.count(func([]string) bool { return true }); got != 1 {
		t.Fatalf("gh ran %d times for 8 concurrent readers, want 1", got)
	}
}

// TestCachedReadErrorsAreNotCached pins that a failure is retried by the next
// caller instead of being served for a TTL.
func TestCachedReadErrorsAreNotCached(t *testing.T) {
	clock := newFakeClock()
	fail := true
	gh := &scriptedGH{reply: func(args []string) (string, error) {
		if fail {
			return "", errors.New("gh: HTTP 500")
		}
		return emptySnapshot, nil
	}}
	p := New(zerolog.Nop(), WithRunGH(perPRFixtureGH(gh.run)), WithNowFunc(clock.Now))
	bg := vcs.WithCachedReads(context.Background())

	if _, err := p.ListOpenPRs(bg, "o/r"); err == nil {
		t.Fatal("want the first read to fail")
	}
	fail = false
	if _, err := p.ListOpenPRs(bg, "o/r"); err != nil {
		t.Fatalf("second read served the cached failure: %v", err)
	}
}

// TestCachedReadsReturnIndependentCopies pins that one caller mutating its
// result cannot corrupt what the next caller is served.
func TestCachedReadsReturnIndependentCopies(t *testing.T) {
	clock := newFakeClock()
	gh := countingPRView()
	p := New(zerolog.Nop(), WithRunGH(perPRFixtureGH(gh.run)), WithNowFunc(clock.Now))
	bg := vcs.WithCachedReads(context.Background())

	first, _ := p.GetPRStatus(bg, "o/r", 7)
	first.Title = "mutated"
	if second, _ := p.GetPRStatus(bg, "o/r", 7); second.Title != "v1" {
		t.Fatalf("second read title = %q, want v1", second.Title)
	}
}

// TestCachedBranchHeadReadsShareOneFetchPerBranch pins the repair sweep's cost:
// every conflicted session on one base branch shares one tip read per TTL, and
// a different branch or an expired entry reads again.
func TestCachedBranchHeadReadsShareOneFetchPerBranch(t *testing.T) {
	clock := newFakeClock()
	var mu sync.Mutex
	reads := 0
	gh := &scriptedGH{reply: func(args []string) (string, error) {
		if !isRESTCall(args) {
			return "", fmt.Errorf("unexpected gh call %v", args)
		}
		mu.Lock()
		reads++
		n := reads
		mu.Unlock()
		return fmt.Sprintf(`{"object":{"sha":"tip-%d"}}`, n), nil
	}}
	p := New(zerolog.Nop(), WithRunGH(perPRFixtureGH(gh.run)), WithNowFunc(clock.Now))
	bg := vcs.WithCachedReads(context.Background())

	for i := 0; i < 3; i++ {
		sha, err := p.GetBranchHeadSHA(bg, "o/r", "main")
		if err != nil {
			t.Fatalf("read %d: %v", i, err)
		}
		if sha != "tip-1" {
			t.Fatalf("read %d sha = %q, want the cached tip-1", i, sha)
		}
	}
	if got := gh.count(isRESTCall); got != 1 {
		t.Fatalf("branch head REST reads = %d, want 1", got)
	}
	if sha, _ := p.GetBranchHeadSHA(bg, "o/r", "Main"); sha != "tip-2" {
		t.Fatalf("other-case branch sha = %q, want its own read tip-2", sha)
	}
	clock.Advance(defaultReadCacheTTL)
	if sha, _ := p.GetBranchHeadSHA(bg, "o/r", "main"); sha != "tip-3" {
		t.Fatalf("sha after TTL = %q, want a fresh tip-3", sha)
	}
}

// TestReserveReadDoesNotJoinRefusedStandardFlight_Callbacks_AC222201 pins the flight split: a
// reserve-tier read that arrives while a standard-tier flight for the same PR
// is in flight runs its own fetch, so the standard tier's floor refusal at 30%
// does not reach it.
func TestReserveReadDoesNotJoinRefusedStandardFlight_Callbacks_AC222201(t *testing.T) {
	clock := newFakeClock()
	var p *Provider
	probing := make(chan struct{})
	standardDone := make(chan struct{})
	var holdFirstProbe sync.Once
	gh := &scriptedGH{reply: func(args []string) (string, error) {
		switch {
		case isRateLimitProbe(args):
			// Hold the standard flight's probe until the reserve read waits
			// on it from a flight of its own.
			holdFirstProbe.Do(func() {
				close(probing)
				deadline := time.Now().Add(10 * time.Second)
				for p.quotas.waitingCount() < 2 && time.Now().Before(deadline) {
					runtime.Gosched()
				}
			})
			return graphQLAt(clock, 1500, time.Hour), nil
		case isRESTCall(args):
			return "", &rateLimitedError{quota: quotaCore}
		case isPRView(args):
			// Both tiers share the cached entry, so a reserve read that stores
			// its value first would answer the standard read from the cache.
			<-standardDone
			return draftPRView, nil
		}
		return "", fmt.Errorf("unexpected gh call %v", args)
	}}
	p = New(zerolog.Nop(), WithRunGH(perPRFixtureGH(gh.run)), WithNowFunc(clock.Now),
		WithBackgroundQuotaFloors(testStandardFloor, testReserveFloor))
	standard := vcs.WithCachedReads(context.Background())
	reserve := vcs.WithReserveQuotaReads(standard)

	var standardErr error
	var done sync.WaitGroup
	done.Go(func() {
		defer close(standardDone)
		_, standardErr = p.GetPRStatus(standard, "o/r", 7)
	})
	<-probing
	status, err := p.GetPRStatus(reserve, "o/r", 7)
	done.Wait()

	if !errors.Is(standardErr, vcs.ErrRateLimited) {
		t.Fatalf("standard-tier read err = %v, want the floor's refusal", standardErr)
	}
	if err != nil || status == nil {
		t.Fatalf("reserve-tier read = %+v, %v; want a value", status, err)
	}
}
