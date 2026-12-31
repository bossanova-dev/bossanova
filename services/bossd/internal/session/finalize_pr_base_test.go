package session

import (
	"context"
	"testing"

	"github.com/recurser/bossalib/kit/vcs"
	"github.com/recurser/bossalib/machine"
	"github.com/recurser/bossalib/models"
	"github.com/rs/zerolog"
)

func TestFinalizeSession_MeasuresFromThePRsOwnBase_Sessions_AC569301(t *testing.T) {
	sessions, repos := newMockSessionStore(), newMockRepoStore()
	wt := &mockWorktreeManager{commitSubjects: []string{"feat(x): work"}, hasDiffAgainstBase: true, hasDiffAgainstBaseOK: true}
	vp := newMockVCSProvider()
	vp.nextOpenPRs = []vcs.PRSummary{{Number: 95, HeadBranch: "part-1", State: vcs.PRStateOpen}}
	repos.repos["repo-1"] = &models.Repo{ID: "repo-1", LocalPath: "/tmp/repo-main", OriginURL: "git@github.com:owner/repo.git"}
	pr := 95
	sessions.sessions["sess-1"] = &models.Session{
		ID: "sess-1", RepoID: "repo-1", WorktreePath: "/tmp/wt-sess1", BranchName: "part-1",
		BaseBranch: "main", PRNumber: &pr, PRTargetBranch: "next", State: machine.ImplementingPlan,
	}
	lc := newFinalizeChatLifecycle(t, sessions, repos, &recordingAgentChatStore{}, &recordingCronJobStore{}, wt, vp, zerolog.Nop())
	if _, err := lc.FinalizeSession(context.Background(), "sess-1"); err != nil {
		t.Fatalf("FinalizeSession: %v", err)
	}
	if len(wt.injectPRNumbersCalls) != 1 || wt.injectPRNumbersCalls[0].baseRef != "refs/remotes/origin/next" {
		t.Fatalf("InjectPRNumbers calls = %+v, want one from origin/next", wt.injectPRNumbersCalls)
	}
}
