package server

import (
	"context"
	"slices"
	"strings"
	"testing"

	"connectrpc.com/connect"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/kit/vcs"
	"github.com/recurser/bossalib/machine"
	"github.com/recurser/bossalib/models"
	"github.com/recurser/bossd/internal/db"
	"github.com/recurser/bossd/internal/domain"
	"github.com/recurser/bossd/internal/mergeorder"
	"github.com/recurser/bossd/internal/prstack"
	"github.com/recurser/bossd/internal/status"
)

// fakeTrials finds the given conflicts, and reads every rebase as the same change.
type fakeTrials [][2]string

func (f fakeTrials) TrialConflicts(context.Context, string, string, []string) ([][2]string, error) {
	return f, nil
}
func (f fakeTrials) IsSameChange(context.Context, string, string, string, string) bool { return true }

// snapsBySession serves each session its own check snapshots.
type snapsBySession struct{ fakeCheckSnapshotStore }

func (f *snapsBySession) ListBySession(ctx context.Context, id string, _ int) ([]db.CheckSnapshot, error) {
	return f.ListBySessionHead(ctx, id, strings.Repeat(id, 40))
}

// newMergeOrderWorld has #2 stacked on #1, and #3, which conflicts with #2, all
// ready to merge, and #4, whose checks still run.
func newMergeOrderWorld(t *testing.T) (*stackWorld, *Server, map[string]string) {
	t.Helper()
	w, srv, _ := newStackWorld(t)
	heads := map[string]string{}
	srv.displayTracker = status.NewDisplayTracker()
	snaps := &snapsBySession{}
	for i, name := range []string{"a", "b", "c", "d"} {
		n := i + 1
		heads[name] = strings.Repeat(name, 40)
		w.sessions[name] = &models.Session{ID: name, RepoID: "r", BranchName: name, BaseBranch: "main", WorktreePath: t.TempDir(), PRNumber: &n, State: machine.ReadyForReview, IsAutomationEnabled: true}
		if name == "d" {
			srv.displayTracker.Set(name, vcs.DisplayInfo{Status: vcs.DisplayStatusChecking, HeadSHA: heads[name]})
			continue
		}
		mergeable := true
		srv.displayTracker.Set(name, vcs.DisplayInfo{Status: vcs.DisplayStatusPassing, HeadSHA: heads[name], Mergeable: &mergeable})
		snaps.snaps = append(snaps.snaps, db.CheckSnapshot{SessionID: name, HeadSHA: heads[name], RawJSON: checksJSON(t, greenCI(2, ""))})
	}
	srv.checkSnapshots = snaps
	w.results["b"] = prstack.Result{PRNumber: 2, BaseBranch: "a", StackedOn: []prstack.Parent{{Number: 1, HeadBranch: "a", IsBaseBranch: true}}}
	srv.SetTrialMerger(fakeTrials{{heads["b"], heads["c"]}})
	return w, srv, heads
}

func TestGetMergeOrder_Sessions_AC559606(t *testing.T) {
	_, srv, heads := newMergeOrderWorld(t)
	got, err := srv.GetMergeOrder(t.Context(), connect.NewRequest(&pb.GetMergeOrderRequest{RepoId: "r"}))
	if err != nil {
		t.Fatal(err)
	}
	groups := got.Msg.GetOrder().GetGroups()
	if len(groups) != 1 || groups[0].GetKind() != pb.MergeOrderGroupKind_MERGE_ORDER_GROUP_KIND_OVERLAPPING || len(groups[0].GetItems()) != 3 {
		t.Fatalf("groups = %v; want the stack, then #3", groups)
	}
	last := groups[0].GetItems()[2]
	if last.GetPrNumber() != 3 || !slices.Equal(last.GetRebaseAfterPrNumbers(), []int32{2}) || last.GetHeadSha() != heads["c"] {
		t.Errorf("last = %v; want #3, rebased after #2", last)
	}

	for name, picks := range map[string][]*pb.MergePick{
		"changed since":        {{SessionId: "c", ExpectedHeadSha: heads["a"]}},
		"needs one not picked": {{SessionId: "b", ExpectedHeadSha: heads["b"]}},
		"not ready to merge":   {{SessionId: "d", ExpectedHeadSha: heads["d"]}},
		"nothing to merge":     nil,
	} {
		if _, err := srv.RunMergeOrder(t.Context(), connect.NewRequest(&pb.RunMergeOrderRequest{RepoId: "r", Picks: picks})); connect.CodeOf(err) != connect.CodeFailedPrecondition {
			t.Errorf("%s: err = %v; want FailedPrecondition", name, err)
		}
	}
}

// Both parts pass the gate and get their approval, then one merge takes both,
// aimed at the branch the stack merges into.
func TestMergeTogether_Sessions_AC559607(t *testing.T) {
	h := newOperatorMergeHarness(t, headPin)
	h.prov.checks = []vcs.CheckResult{{Name: "ci", Status: vcs.CheckStatusCompleted, Conclusion: checkConclusionPtr(vcs.CheckConclusionSuccess)}}
	h.prov.prStatus.BaseBranch = "main"
	one, two := 1, 2
	h.srv.sessions = &stackStore{sessions: map[string]*models.Session{
		"a": {ID: "a", RepoID: "r1", BranchName: "a", BaseBranch: "main", WorktreePath: t.TempDir(), PRNumber: &one, State: machine.ReadyForReview},
		"b": {ID: "b", RepoID: "r1", BranchName: "b", BaseBranch: "a", WorktreePath: t.TempDir(), PRNumber: &two, State: machine.ReadyForReview},
	}}
	repo, err := h.srv.repos.Get(t.Context(), "r1")
	if err != nil {
		t.Fatal(err)
	}
	prs := map[int]readyPR{1: {sessionID: "a"}, 2: {sessionID: "b"}}
	parts := []mergeorder.Pin{{Number: 1, Head: headPin}, {Number: 2, Head: headPin}}
	if n, err := h.srv.mergeTogether(t.Context(), repo, prs, parts, domain.CallerPrincipal{Kind: domain.CallerOperator}); err != nil || n != 2 {
		t.Fatalf("merged %d, %v; want both", n, err)
	}
	if want := []string{"approve", "approve", "merge"}; !slices.Equal(h.calls, want) {
		t.Errorf("calls = %v; want %v", h.calls, want)
	}
	if want := []vcs.PinnedPR{{Number: 1, ExpectedHeadSHA: headPin}}; !slices.Equal(h.prov.mergeOpts[0].Below, want) {
		t.Errorf("merged with %v below; want %v", h.prov.mergeOpts[0].Below, want)
	}
	for _, id := range []string{"a", "b"} {
		if _, ok := h.queue().row(id); !ok {
			t.Errorf("the ticket of %s was not handed on", id)
		}
	}
}
