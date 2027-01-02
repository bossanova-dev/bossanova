package testharness_test

import (
	"context"
	"testing"
	"time"

	"connectrpc.com/connect"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/kit/vcs"
	"github.com/recurser/bossalib/machine"
	"github.com/recurser/bossalib/models"
	"github.com/recurser/bossd/internal/domain"
	"github.com/recurser/bossd/testharness"
)

// splitBranches answers for git, whose side of a split has its own tests.
type splitBranches struct{ folded [2]string }

func (*splitBranches) StackStarts(context.Context, string) (map[string]string, error) {
	return nil, nil
}
func (*splitBranches) ClearStackStart(context.Context, string, string) error { return nil }
func (*splitBranches) MoveBranch(context.Context, string, string, string, string) (*domain.RebaseResult, error) {
	return &domain.RebaseResult{}, nil
}

func (*splitBranches) SplitBranch(_ context.Context, _, _, _, next string) (string, error) {
	return next, nil
}
func (*splitBranches) UndoSplit(context.Context, string, string, string) error { return nil }
func (b *splitBranches) FoldBranch(_ context.Context, _, branch, below string) error {
	b.folded = [2]string{branch, below}
	return nil
}

type noStacks struct{}

func (noStacks) Refresh(context.Context, *models.Repo, []*models.Session) {}

// One chat ends its pull request and goes on in the next one: its session moves
// up, the finished pull request gets a session of its own, and folding makes
// one of the two again.
func TestE2E_SplitAndFold_Sessions_AC559802(t *testing.T) {
	h := testharness.New(t)
	ctx := t.Context()
	branches := &splitBranches{}
	h.Server.StackKeeper(noStacks{}, branches)
	repo := registerTestRepo(t, h, ctx)
	url := "https://linear.app/acme/issue/ACME-7"
	ticket := "ACME-7"
	first := createSessionFromStream(t, h, ctx, &pb.CreateSessionRequest{RepoId: repo, Title: "Checkout rounding", TrackerId: &ticket, TrackerUrl: &url})
	if err := h.Lifecycle.WaitForBackgroundDraftPR(ctx, first.Id); err != nil {
		t.Fatal(err)
	}
	get := func(id string) *models.Session {
		t.Helper()
		sess, err := h.Sessions.Get(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		return sess
	}
	before := get(first.Id)
	h.VCS.SetPRStatus(*before.PRNumber, &vcs.PRStatus{State: vcs.PRStateOpen, HeadBranch: before.BranchName, BaseBranch: "main"})

	update := func(req *pb.UpdateSessionRequest) error {
		req.Id = first.Id
		_, err := h.Client.UpdateSession(ctx, connect.NewRequest(req))
		return err
	}
	if err := update(&pb.UpdateSessionRequest{Split: &pb.SplitSessionRequest{FinishedTitle: "Add a rounding helper"}}); err != nil {
		t.Fatal(err)
	}
	next := get(first.Id)
	if next.BranchName != before.BranchName+"-2" || next.BaseBranch != before.BranchName || next.PRNumber == nil || *next.PRNumber == *before.PRNumber {
		t.Errorf("the chat's session is on %s over %s with PR %v", next.BranchName, next.BaseBranch, next.PRNumber)
	}
	rows, err := h.Sessions.ListByRepoAndPR(ctx, repo, *before.PRNumber)
	if err != nil || len(rows) != 1 {
		t.Fatalf("sessions of the finished PR = %d, %v; want one", len(rows), err)
	}
	part := get(rows[0].ID)
	if part.Title != "Add a rounding helper" || part.BranchName != before.BranchName || part.TrackerID != nil ||
		part.SplitFromSessionID == nil || *part.SplitFromSessionID != first.Id {
		t.Errorf("the finished part = %+v", part)
	}
	if len(h.VCS.MarkReadyForReviewCalls) != 1 || h.VCS.MarkReadyForReviewCalls[0].PRID != *before.PRNumber {
		t.Errorf("put up for review: %v; want the finished PR", h.VCS.MarkReadyForReviewCalls)
	}

	// Its worktree is made in the background, and a part without one is not folded.
	h.WaitForSession(t, part.ID, "a worktree", 10*time.Second, func(sess *models.Session) bool {
		return sess.WorktreePath != "" && sess.State != machine.CreatingWorktree
	})

	h.VCS.OpenPRs = []vcs.PRSummary{{Number: *before.PRNumber, HeadBranch: before.BranchName, BaseBranch: "main", State: vcs.PRStateOpen}}
	if err := update(&pb.UpdateSessionRequest{Fold: &pb.FoldSessionRequest{}}); err != nil {
		t.Fatal(err)
	}
	whole := get(first.Id)
	if whole.BranchName != before.BranchName || whole.BaseBranch != "main" || whole.PRNumber == nil || *whole.PRNumber != *before.PRNumber {
		t.Errorf("folded session is on %s over %s with PR %v; want it as it was", whole.BranchName, whole.BaseBranch, whole.PRNumber)
	}
	if part = get(part.ID); part.ArchivedAt == nil || part.SplitFromSessionID != nil {
		t.Errorf("the finished part's session is still there: %+v", part)
	}
	if branches.folded != [2]string{next.BranchName, before.BranchName} {
		t.Errorf("folded %v", branches.folded)
	}
	if err := update(&pb.UpdateSessionRequest{Fold: &pb.FoldSessionRequest{}}); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Errorf("folding one pull request = %v; want a refusal", err)
	}
}
