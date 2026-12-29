package server

import (
	"context"
	"strings"
	"testing"

	"connectrpc.com/connect"
	"github.com/recurser/bossalib/kit/vcs"
)

// baseSyncWorktrees records the branch each post-merge sync targets.
type baseSyncWorktrees struct {
	mergePolicyWorktrees
	synced []string
}

func (w *baseSyncWorktrees) SyncBaseBranch(_ context.Context, _, base string) error {
	w.synced = append(w.synced, base)
	return nil
}

// A stacked PR's base moves when the one below it merges, so the merge syncs
// the base the PR has now, not the one its session was created with.
func TestMergeSessionSyncsTheLiveBase_Sessions_AC558904(t *testing.T) {
	st := openCleanPRStatus()
	st.HeadSHA, st.BaseBranch = headPin, "release"
	wt := &baseSyncWorktrees{mergePolicyWorktrees: mergePolicyWorktrees{isAncestor: true}}
	prov := &mergeGateProvider{prStatus: st, checks: livePassingChecks(), mergeCommitSHA: "abc"}
	srv := mergeGateServer(t, prov, vcs.DisplayStatusPassing, withMergeWorktrees(wt))

	if _, err := srv.MergeSession(context.Background(), pinnedMergeRequest(headPin)); err != nil {
		t.Fatal(err)
	}
	if len(wt.synced) != 1 || wt.synced[0] != "release" {
		t.Fatalf("synced %v; want release", wt.synced)
	}
}

// Waiting for the PR below is a precondition, not a fault drivers retry.
func TestMergeSessionStackedAboveOpenPR_Sessions_AC558902(t *testing.T) {
	st := openCleanPRStatus()
	st.HeadSHA = headPin
	prov := &mergeGateProvider{prStatus: st, checks: livePassingChecks(), mergeErr: &vcs.StackedBelowError{PR: 8, Below: []int{7}}}
	srv := mergeGateServer(t, prov, vcs.DisplayStatusPassing, withMergeWorktrees(&mergePolicyWorktrees{isAncestor: true}))

	_, err := srv.MergeSession(context.Background(), pinnedMergeRequest(headPin))
	if connect.CodeOf(err) != connect.CodeFailedPrecondition || !strings.Contains(err.Error(), "stacked on #7") {
		t.Fatalf("err = %v; want FailedPrecondition naming #7", err)
	}
	if len(prov.mergeStrategies) != 1 {
		t.Fatalf("merge attempts = %v; want one", prov.mergeStrategies)
	}
}
