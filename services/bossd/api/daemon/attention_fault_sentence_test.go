package server

import (
	"context"
	"slices"
	"testing"

	"connectrpc.com/connect"
	"github.com/recurser/bossalib/attention"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/kit/vcs"
	"github.com/recurser/bossalib/machine"
	"github.com/recurser/bossalib/models"
	"github.com/recurser/bossalib/sessionreason"
	"github.com/recurser/bossd/internal/domain"
	"github.com/recurser/bossd/internal/status"
)

func TestFailedCheckNamesAreTheFailedOnes(t *testing.T) {
	t.Parallel()
	failure, success := vcs.CheckConclusionFailure, vcs.CheckConclusionSuccess
	got := failedCheckNames([]vcs.CheckResult{
		{Name: "lint", Status: vcs.CheckStatusCompleted, Conclusion: &failure},
		{Name: "build", Status: vcs.CheckStatusCompleted, Conclusion: &success},
		{Name: "unit-tests", Status: vcs.CheckStatusCompleted, Conclusion: &failure},
		{Name: "e2e", Status: vcs.CheckStatusInProgress},
	})
	if want := []string{"lint", "unit-tests"}; !slices.Equal(got, want) {
		t.Fatalf("failed checks = %v, want %v", got, want)
	}
}

// Each fault a session with paused repair can be stuck on names the check or
// the branch, then why repair will not start.
func TestPausedRepairSentence_Sessions_AC306102_PerCause(t *testing.T) {
	t.Parallel()
	number := 7
	row := &models.Session{PRNumber: &number, BaseBranch: "develop", PRTargetBranch: "main", State: machine.FixingChecks}
	for _, tc := range []struct {
		status pb.DisplayStatus
		repo   *models.Repo
		loaded bool
		want   string
	}{
		{pb.DisplayStatus_DISPLAY_STATUS_FAILING, &models.Repo{CanAutoRepair: true}, true, "Its checks fail (lint). Automatic fixes are paused for this session."},
		{pb.DisplayStatus_DISPLAY_STATUS_REJECTED, &models.Repo{}, true, "Its review asked for changes. Agents don’t fix that by themselves in this repository."},
		{pb.DisplayStatus_DISPLAY_STATUS_CONFLICT, &models.Repo{CanAutoRepair: true}, false, "It conflicts with main, and no agent is resolving it."},
		{pb.DisplayStatus_DISPLAY_STATUS_PASSING, &models.Repo{CanAutoRepair: true}, true, ""},
	} {
		d := attentionDeps{row: row, repo: tc.repo, repairLoaded: tc.loaded, failingChecks: []string{"lint"}}
		if got := pausedRepairSentence(&pb.Session{DisplayStatus: tc.status}, d); got != tc.want {
			t.Errorf("%v: %q, want %q", tc.status, got, tc.want)
		}
	}
}

func TestExhaustedRepairSentence_Sessions_AC306102_NamesWhatStillFails(t *testing.T) {
	t.Parallel()
	d := attentionDeps{row: &models.Session{BaseBranch: "main"}, failingChecks: []string{"lint"}}
	for status, want := range map[pb.DisplayStatus]string{
		pb.DisplayStatus_DISPLAY_STATUS_FAILING:  "An agent tried 5 times and couldn’t fix the checks (lint).",
		pb.DisplayStatus_DISPLAY_STATUS_CONFLICT: "An agent tried 5 times and couldn’t resolve the conflict with main.",
	} {
		got := attention.RepairExhaustedSentence(repairFault(&pb.Session{DisplayStatus: status}, d), repairExhaustedAttempts)
		if got != want {
			t.Errorf("%v: %q, want %q", status, got, want)
		}
	}
}

// Bossanova's own review is a failed check to GitHub, and a review to a person.
func TestReviewProblemsSentence_Sessions_AC568001_CountsThem(t *testing.T) {
	t.Parallel()
	failure := vcs.CheckConclusionFailure
	checks := []vcs.CheckResult{{Name: vcs.VerifyStatusContext, Status: vcs.CheckStatusCompleted, Conclusion: &failure, Description: "defect: 2 finding(s)"}}
	d := attentionDeps{row: &models.Session{BaseBranch: "main"}, failingChecks: failedCheckNames(checks), reviewProblems: vcs.VerifyProblems(checks)}
	fault := repairFault(&pb.Session{DisplayStatus: pb.DisplayStatus_DISPLAY_STATUS_FAILING}, d)
	if got, want := attention.FaultSentence(fault, attention.NoFixerRunning), "The review found 2 problems, and no agent is fixing them."; got != want {
		t.Fatalf("%q, want %q", got, want)
	}
}

// The repair plugin blocks a session on its last failed attempt. The card then
// still says that an agent tried, and leads with the chat to tell what to do.
func TestAttentionBlockedByFailedRepairs_Sessions_AC568001(t *testing.T) {
	n := 5680
	reason := sessionreason.RepairGaveUp(5, timelineHead[:7], "boom")
	runChat := "run"
	row := &models.Session{IsAutomationEnabled: true, ID: "s", RepoID: "r", State: machine.Blocked, PRNumber: &n, BlockedReason: &reason, AgentSessionID: &runChat}
	tracker := status.NewDisplayTracker()
	tracker.Set("s", vcs.DisplayInfo{Status: vcs.DisplayStatusFailing, HeadSHA: timelineHead, HasFailures: true})
	s := newListSessionsDisplayStatusTestServer([]*models.Session{row}, nil, tracker, nil)
	s.agentChats = &listSessionsAgentChatStoreFake{chats: map[string][]*domain.AgentChat{"s": {{SessionID: "s", AgentSessionID: runChat}}}}
	s.chatStatus = status.NewTracker()
	resp, err := s.ListSessions(context.Background(), connect.NewRequest(&pb.ListSessionsRequest{}))
	if err != nil {
		t.Fatal(err)
	}
	got := onlySession(t, resp.Msg.Sessions).GetAttention()
	if got.GetAlertKey() != attention.RepairExhaustedAlertKey || got.GetSentence() != "An agent tried 5 times and couldn’t fix the checks." {
		t.Fatalf("attention = %v", got)
	}
	if !slices.Contains(got.GetActions(), pb.AttentionAction_ATTENTION_ACTION_OPEN_CHAT) {
		t.Fatalf("actions = %v; want Open chat among them", got.GetActions())
	}
}

func TestAttentionFailedPushIsPlain_Sessions_AC569303(t *testing.T) {
	reason := "finalize failed (pr_failed): inject PR tags and push: git push: exit status 1: HTTP 401"
	row := &models.Session{IsAutomationEnabled: true, ID: "s", RepoID: "r", State: machine.Blocked, BlockedReason: &reason}
	p := SessionToProto(row)
	(&Server{}).hydrateAttention(context.Background(), p, attentionDeps{row: row})
	if got, want := p.GetAttention().GetSentence(), "Its agent stopped, and its last commits couldn't be sent to GitHub."; got != want {
		t.Fatalf("sentence = %q, want %q", got, want)
	}
}
