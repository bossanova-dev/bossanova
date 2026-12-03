package evidence_test

import (
	"context"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/rs/zerolog"

	"github.com/recurser/bossalib/kit/vcs"
	"github.com/recurser/bossd/internal/evidence"
)

// postingFinder serves the comments posted so far and counts the reads that
// reached it. Trailing reads run on their own goroutine, so it locks.
type postingFinder struct {
	mu       sync.Mutex
	comments []vcs.PRComment
	reads    int
}

func (f *postingFinder) FindPRCommentsWithMarker(context.Context, string, int, string) ([]vcs.PRComment, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.reads++
	return append([]vcs.PRComment(nil), f.comments...), nil
}

func (f *postingFinder) post(body string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.comments = append(f.comments, ownerComment(body))
}

func (f *postingFinder) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.reads
}

// heldObservation is a poll of PR 4842 while verify holds sha.
func heldObservation(comment bool) evidence.Observation {
	return evidence.Observation{SessionID: "s", RepoPath: "https://github.com/acme/widgets", PRNumber: 4842, HeadSHA: sha, IsPROpen: true, IsVerifyActive: true, IsCommentEvent: comment}
}

func servedPage(r *evidence.Reader) string {
	latest, _ := r.LatestProof("s")
	return latest.Page
}

// Replays the incident on PR 4842: verify posts four comments in twenty-two
// seconds, the page-bearing one last, each announced by a webhook inside the
// refresh window the first one opened, and no poll follows for an hour. The
// page is served seconds after its comment, not after the next poll.
func TestReader_ReadsTheLastCommentOfABurstWithinSeconds(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := &postingFinder{}
		r := evidence.NewReader(f, zerolog.Nop())
		bodies := []string{"extension record", "summary", "policy record", proofWithPage(t, sha, publishedPage)}
		for i, body := range bodies {
			if i > 0 {
				time.Sleep(7 * time.Second)
			}
			f.post(body)
			r.Observe(t.Context(), heldObservation(true))
		}
		time.Sleep(5 * time.Second)
		synctest.Wait()
		if got := servedPage(r); got != publishedPage {
			t.Fatalf("page 5s after the last comment = %q; want %q", got, publishedPage)
		}
		reads := f.count()
		time.Sleep(time.Hour)
		synctest.Wait()
		if got := servedPage(r); got != publishedPage || f.count() != reads {
			t.Fatalf("an hour later: page %q, reads %d (were %d); want the page kept with no read and no poll", got, f.count(), reads)
		}
	})
}

// A poll the throttle skips while verify holds the head is read when the
// refresh window ends, though no poll comes after it.
func TestReader_ASkippedPollIsReadWhenTheWindowEnds(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := &postingFinder{}
		r := evidence.NewReader(f, zerolog.Nop())
		f.post("summary")
		r.Observe(t.Context(), heldObservation(false))
		time.Sleep(time.Minute)
		f.post(proofWithPage(t, sha, publishedPage))
		r.Observe(t.Context(), heldObservation(false))
		synctest.Wait()
		if got := servedPage(r); got != "" || f.count() != 1 {
			t.Fatalf("inside the window: page %q, reads %d; want the throttle to hold the read", got, f.count())
		}
		time.Sleep(evidence.DefaultRefreshInterval)
		synctest.Wait()
		if got := servedPage(r); got != publishedPage || f.count() != 2 {
			t.Fatalf("after the window: page %q, reads %d; want one trailing read serving the page", got, f.count())
		}
		time.Sleep(time.Hour)
		synctest.Wait()
		if f.count() != 2 {
			t.Fatalf("reads = %d an hour later; want no read without an observation", f.count())
		}
	})
}

// Comment webhooks arriving together share one trailing read.
func TestReader_ABurstOfCommentWebhooksSharesOneRead(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := &postingFinder{}
		r := evidence.NewReader(f, zerolog.Nop())
		r.Observe(t.Context(), heldObservation(true))
		for range 4 {
			time.Sleep(500 * time.Millisecond)
			r.Observe(t.Context(), heldObservation(true))
		}
		time.Sleep(time.Minute)
		synctest.Wait()
		if f.count() != 2 {
			t.Fatalf("reads = %d; want the first read and one trailing read for the burst", f.count())
		}
	})
}

// A new head drops the old head's owed read with the rest of its state.
func TestReader_ANewHeadCancelsTheOldHeadsTrailingRead(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := &postingFinder{}
		r := evidence.NewReader(f, zerolog.Nop())
		r.Observe(t.Context(), heldObservation(true))
		r.Observe(t.Context(), heldObservation(true))
		next := heldObservation(false)
		next.HeadSHA = strings.Repeat("e", 40)
		r.Observe(t.Context(), next)
		time.Sleep(time.Minute)
		synctest.Wait()
		if f.count() != 2 {
			t.Fatalf("reads = %d; want one read per head and none owed to the replaced head", f.count())
		}
	})
}
