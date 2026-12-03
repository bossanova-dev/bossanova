package server

import (
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/rs/zerolog"

	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/kit/vcs"
	"github.com/recurser/bossalib/machine"
	"github.com/recurser/bossalib/models"
	"github.com/recurser/bossd/internal/domain"
	"github.com/recurser/bossd/internal/evidence"
	"github.com/recurser/bossd/internal/status"
)

// The daemon's own record of the pages it published serves a session's page
// for its current head whenever the PR's comments name none there: after a
// restart, before any comment read. It never displaces a page the comments
// name for that head, and never serves one head's page for another.
func TestLocalProofPage_ServedForTheCurrentHeadOnly(t *testing.T) {
	const (
		localPage   = "https://review.example/review/acme/widgets/12?head=" + timelineHead + "#k=daemon-key"
		commentPage = "https://review.example/review/acme/widgets/12?head=" + timelineHead
	)
	older := strings.Repeat("b", 40)
	restarted := evidence.NewReader(nil, zerolog.Nop())
	withRecord := func(proof, latest evidence.ProofRecord) EvidenceSource {
		return latestProofEvidence{attentionProofEvidence: attentionProofEvidence{record: proof}, latest: &latest}
	}
	noPage := evidence.ProofRecord{Head: timelineHead, Level: "moderate", Summary: "## Verify"}
	olderPage := evidence.ProofRecord{Head: older, Page: commentPage}
	for _, tc := range []struct {
		name     string
		evidence EvidenceSource
		linkHead string
		wantURL  string
	}{
		{"a restarted daemon with the page only in its own record", restarted, timelineHead, localPage},
		{"the comments name a page for the head", withRecord(evidence.ProofRecord{Head: timelineHead, Page: commentPage}, evidence.ProofRecord{Head: timelineHead, Page: commentPage}), timelineHead, commentPage},
		{"the comments record the head without a page", withRecord(noPage, noPage), timelineHead, localPage},
		{"the comments name a page for an older head", withRecord(olderPage, olderPage), timelineHead, localPage},
		{"the daemon's own record is for an older head", restarted, older, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			n := 12
			row := &models.Session{ID: "s", RepoID: "r", State: machine.ReadyForReview, PRNumber: &n, UpdatedAt: time.Now()}
			tracker := status.NewDisplayTracker()
			tracker.Set(row.ID, vcs.DisplayInfo{Status: vcs.DisplayStatusNeedsHuman, VerifyReason: "human-review:security", HeadSHA: timelineHead})
			s := newListSessionsDisplayStatusTestServer([]*models.Session{row}, nil, tracker, nil)
			s.evidence = tc.evidence
			links := &memoryProofPageLinks{}
			if err := links.Upsert(t.Context(), domain.ProofPageLink{RepoID: "r", PRNumber: n, HeadSHA: tc.linkHead, PageURL: localPage}); err != nil {
				t.Fatal(err)
			}
			s.proofPageLinks = links
			listed, err := s.ListSessions(t.Context(), connect.NewRequest(&pb.ListSessionsRequest{}))
			if err != nil {
				t.Fatal(err)
			}
			s.sessions = &sessionStoreFake{sess: row}
			streamed := &pb.Session{Id: row.ID}
			s.HydrateAttentionForStream(t.Context(), streamed)
			for _, got := range []*pb.Session{onlySession(t, listed.Msg.Sessions), streamed} {
				if got.GetPrProofUrl() != tc.wantURL || got.GetAttention().GetProofUrl() != tc.wantURL {
					t.Fatalf("pr_proof_url = %q, attention proof_url = %q; want %q", got.GetPrProofUrl(), got.GetAttention().GetProofUrl(), tc.wantURL)
				}
				if tc.wantURL != "" && got.GetPrProofHeadSha() != timelineHead {
					t.Fatalf("pr_proof_head_sha = %q; want the current head", got.GetPrProofHeadSha())
				}
			}
		})
	}
}
