package session

import (
	"testing"

	"github.com/recurser/bossalib/kit/vcs"
)

func TestDisplayPollerCarriedReceiptRepeatsReviewDisabled(t *testing.T) {
	f := newCarryFixture(t, true)
	disabled := receiptOnHead
	disabled.ReceiptUnreviewed = true
	f.tick(t, carryHeadA, disabled, false)

	f.tick(t, carryHeadB, vcs.CheckSet{}, false)

	want := "carried by bossd from " + carryHeadA[:12] + "; " + vcs.ReviewDisabledReceipt + "; checked by CI only"
	if len(f.provider.posts) != 1 || f.provider.posts[0].status.Description != want {
		t.Fatalf("posts = %+v, want one carry described %q", f.provider.posts, want)
	}
	if e := f.tracker.Get(f.sess.ID); !e.ReceiptUnreviewed {
		t.Fatalf("tracker entry = %+v, want the note latched with the carried head", e)
	}
}
