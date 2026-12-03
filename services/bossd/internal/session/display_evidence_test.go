package session

import (
	"context"
	"errors"
	"testing"

	"github.com/recurser/bossalib/kit/vcs"
	"github.com/recurser/bossd/internal/evidence"
)

func TestDisplayPoller_ACommentRefreshIsACommentEvent(t *testing.T) {
	poller, obs := newEvidencePoller(t, &vcs.PRStatus{State: vcs.PRStateOpen, HeadSHA: "head-1"}, parkedChecks())

	if err := poller.RefreshPRComments(context.Background(), "owner/repo", 2979); err != nil {
		t.Fatalf("RefreshPRComments: %v", err)
	}
	if err := poller.RefreshPR(context.Background(), "owner/repo", 2979); err != nil {
		t.Fatalf("RefreshPR: %v", err)
	}

	got := obs.all()
	if len(got) != 2 || !got[0].IsCommentEvent || got[1].IsCommentEvent {
		t.Fatalf("observations = %+v; want the comment refresh's alone marked a comment event", got)
	}
}

// After a restart the first cycle reports every open PR's restored head to
// the evidence reader, even for a session whose poll fails: a parked
// session's next poll can be an hour away, and pages other daemons published
// reach this one only through the comments. Later cycles leave a failed poll
// to its retry.
func TestDisplayPoller_TheFirstCycleObservesARestoredHeadWhosePollFails(t *testing.T) {
	poller, obs := newEvidencePoller(t, nil, nil)
	vp := poller.provider.(*mockVCSProvider)
	vp.prStatusErr = errors.New("gh: HTTP 502")
	poller.tracker.Set("sess-1", vcs.DisplayInfo{Status: vcs.DisplayStatusNeedsHuman, HeadSHA: "head-1"})

	poller.poll(context.Background())
	want := evidence.Observation{SessionID: "sess-1", RepoPath: "owner/repo", PRNumber: 2979, HeadSHA: "head-1", IsPROpen: true, IsVerifyActive: true}
	if got := obs.all(); len(got) != 1 || got[0] != want {
		t.Fatalf("first cycle observations = %+v; want %+v", got, want)
	}

	elapsePollInterval(poller)
	poller.poll(context.Background())
	if got := obs.all(); len(got) != 1 {
		t.Fatalf("observations after a later failed cycle = %+v; want none added", got)
	}
}
