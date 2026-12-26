package testharness

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/kit/vcs"
	pluginpkg "github.com/recurser/bossd/internal/plugin"
)

type observedStatusChange struct {
	sessionID     string
	displayStatus pb.DisplayStatus
	hasFailures   bool
}

type statusChangeObserver struct {
	changes chan observedStatusChange
}

var _ pluginpkg.WorkflowService = (*statusChangeObserver)(nil)

func newStatusChangeObserver() *statusChangeObserver {
	return &statusChangeObserver{changes: make(chan observedStatusChange, 8)}
}

func (o *statusChangeObserver) GetInfo(context.Context) (*pb.PluginInfo, error) {
	return &pb.PluginInfo{Name: "status-change-observer"}, nil
}

func (o *statusChangeObserver) StartWorkflow(context.Context, *pb.StartWorkflowRequest) (*pb.StartWorkflowResponse, error) {
	return &pb.StartWorkflowResponse{}, nil
}

func (o *statusChangeObserver) PauseWorkflow(context.Context, string) (*pb.WorkflowStatusInfo, error) {
	return &pb.WorkflowStatusInfo{}, nil
}

func (o *statusChangeObserver) ResumeWorkflow(context.Context, string) (*pb.WorkflowStatusInfo, error) {
	return &pb.WorkflowStatusInfo{}, nil
}

func (o *statusChangeObserver) CancelWorkflow(context.Context, string) (*pb.WorkflowStatusInfo, error) {
	return &pb.WorkflowStatusInfo{}, nil
}

func (o *statusChangeObserver) GetWorkflowStatus(context.Context, string) (*pb.WorkflowStatusInfo, error) {
	return &pb.WorkflowStatusInfo{}, nil
}

func (o *statusChangeObserver) NotifyStatusChange(_ context.Context, sessionID string, displayStatus pb.DisplayStatus, hasFailures bool) error {
	o.changes <- observedStatusChange{
		sessionID:     sessionID,
		displayStatus: displayStatus,
		hasFailures:   hasFailures,
	}
	return nil
}

func fixture(t *testing.T, name string) []byte {
	t.Helper()
	body, err := os.ReadFile(filepath.Join("..", "api", "upstream", "testdata", name))
	if err != nil {
		t.Fatalf("read fixture %s: %v", name, err)
	}
	return body
}

// openPR answers as an open, mergeable PR with the given latest review state.
func openPR(review vcs.ReviewState) *vcs.PRStatus {
	mergeable := true
	return &vcs.PRStatus{State: vcs.PRStateOpen, Mergeable: &mergeable, LatestReviewState: review}
}

func failingCheck() []vcs.CheckResult {
	failure := vcs.CheckConclusionFailure
	return []vcs.CheckResult{{ID: "ci", Name: "ci", Status: vcs.CheckStatusCompleted, Conclusion: &failure}}
}

func commentedCodexReviewFixture(t *testing.T) []byte {
	t.Helper()
	var payload map[string]any
	if err := json.Unmarshal(fixture(t, "pull_request_review_changes_requested.json"), &payload); err != nil {
		t.Fatalf("unmarshal review fixture: %v", err)
	}
	review := payload["review"].(map[string]any)
	review["state"] = "commented"
	review["body"] = ""
	user := review["user"].(map[string]any)
	user["login"] = "chatgpt-codex-connector[bot]"
	body, err := json.Marshal(payload)
	if err != nil {
		t.Fatalf("marshal review fixture: %v", err)
	}
	return body
}

func TestE2E_IssueComment_RefreshesDisplay(t *testing.T) {
	h := New(t)
	repoURL := "https://github.com/recurser/bossanova"
	repoID := h.SeedRepo(t, repoURL)
	sessionID := h.SeedSession(t, repoID, 345, pb.SessionState_SESSION_STATE_GREEN_DRAFT)
	// Still a draft, so the state poll has nothing to move.
	draft := openPR(vcs.ReviewStateUnspecified)
	draft.Draft = true
	h.Provider.SetPRStatus(345, draft)

	h.PostGitHubWebhook(t, "issue_comment", fixture(t, "issue_comment_pr.json"), 345, repoURL)

	time.Sleep(100 * time.Millisecond)
	sess, err := h.Sessions.Get(h.Ctx(), sessionID)
	if err != nil {
		t.Fatalf("get session: %v", err)
	}
	if got := pb.SessionState(sess.State); got != pb.SessionState_SESSION_STATE_GREEN_DRAFT {
		t.Errorf("state = %v, want GREEN_DRAFT (unchanged)", got)
	}

	if calls := h.Provider.CallCounts(); calls.GetPRStatus != 2 {
		t.Errorf("provider.GetPRStatus call count = %d, want 2 (display refresh and state poll)", calls.GetPRStatus)
	}
}

func TestE2E_PullRequestSynchronize_ConflictDetectedRealtime(t *testing.T) {
	h := New(t)
	repoURL := "https://github.com/recurser/bossanova"
	repoID := h.SeedRepo(t, repoURL)

	// Let the harness's initial empty poll finish before seeding the session.
	time.Sleep(10 * time.Millisecond)

	sessionID := h.SeedSession(t, repoID, 345, pb.SessionState_SESSION_STATE_GREEN_DRAFT)
	payload := fixture(t, "pull_request_synchronize_conflict.json")
	mergeable := false
	h.Provider.SetPRStatus(345, &vcs.PRStatus{State: vcs.PRStateOpen, Mergeable: &mergeable})

	start := time.Now()
	h.PostGitHubWebhook(t, "pull_request", payload, 345, repoURL)
	h.WaitForSessionState(t, sessionID, pb.SessionState_SESSION_STATE_FIXING_CHECKS, 200*time.Millisecond)

	latency := time.Since(start)
	t.Logf("pull_request synchronize conflict detected in %s", latency)

	if calls := h.Provider.CallCounts(); calls.GetPRStatus > 2 {
		t.Errorf("provider.GetPRStatus call count = %d, want <= 2 (display refresh and state poll)", calls.GetPRStatus)
	}
}

func TestE2E_PullRequestSynchronize_DraftConflictNotifiesWorkflowPluginRealtime(t *testing.T) {
	var payload map[string]any
	if err := json.Unmarshal(fixture(t, "pull_request_synchronize_conflict.json"), &payload); err != nil {
		t.Fatalf("unmarshal synchronize fixture: %v", err)
	}
	payload["pull_request"].(map[string]any)["draft"] = true
	body, err := json.Marshal(payload)
	if err != nil {
		t.Fatalf("marshal draft synchronize fixture: %v", err)
	}

	for _, tc := range []struct {
		name  string
		state pb.SessionState
		want  pb.DisplayStatus
	}{
		{"held draft", pb.SessionState_SESSION_STATE_FIXING_CHECKS, pb.DisplayStatus_DISPLAY_STATUS_CONFLICT},
		{"ready for review draft", pb.SessionState_SESSION_STATE_READY_FOR_REVIEW, pb.DisplayStatus_DISPLAY_STATUS_DRAFT},
	} {
		t.Run(tc.name, func(t *testing.T) {
			observer := newStatusChangeObserver()
			h := NewWithOptions(t, Options{WorkflowServices: []pluginpkg.WorkflowService{observer}})
			repoURL := "https://github.com/recurser/bossanova"
			repoID := h.SeedRepo(t, repoURL)
			sessionID := h.SeedSession(t, repoID, 345, tc.state)
			mergeable := false
			h.Provider.SetPRStatus(345, &vcs.PRStatus{
				State: vcs.PRStateOpen, Draft: true, Mergeable: &mergeable,
			})

			h.PostGitHubWebhook(t, "pull_request", body, 345, repoURL)

			deadline := time.After(500 * time.Millisecond)
			notified := false
			for {
				select {
				case got := <-observer.changes:
					if got.sessionID != sessionID {
						continue
					}
					if got.displayStatus != tc.want {
						t.Fatalf("workflow notification = %v, want %v", got.displayStatus, tc.want)
					}
					if got.hasFailures {
						t.Fatal("conflicting draft without checks reported check failures")
					}
					notified = true
					if tc.want == pb.DisplayStatus_DISPLAY_STATUS_CONFLICT {
						return
					}
				case <-deadline:
					if !notified {
						t.Fatalf("workflow plugin did not receive %v within 500ms", tc.want)
					}
					return
				}
			}
		})
	}
}

func TestE2E_PullRequestClosed_MergedRealtime(t *testing.T) {
	h := New(t)
	repoURL := "https://github.com/recurser/bossanova"
	repoID := h.SeedRepo(t, repoURL)
	sessionID := h.SeedSession(t, repoID, 345, pb.SessionState_SESSION_STATE_GREEN_DRAFT)
	h.Provider.SetPRStatus(345, &vcs.PRStatus{State: vcs.PRStateMerged})

	h.PostGitHubWebhook(t, "pull_request", fixture(t, "pull_request_closed_merged.json"), 345, repoURL)

	h.WaitForSessionState(t, sessionID, pb.SessionState_SESSION_STATE_MERGED, 200*time.Millisecond)
}

func TestE2E_PullRequestClosed_UnmergedRealtime(t *testing.T) {
	h := New(t)
	repoURL := "https://github.com/recurser/bossanova"
	repoID := h.SeedRepo(t, repoURL)
	sessionID := h.SeedSession(t, repoID, 345, pb.SessionState_SESSION_STATE_GREEN_DRAFT)
	h.Provider.SetPRStatus(345, &vcs.PRStatus{State: vcs.PRStateClosed})

	h.PostGitHubWebhook(t, "pull_request", fixture(t, "pull_request_closed_unmerged.json"), 345, repoURL)

	h.WaitForSessionState(t, sessionID, pb.SessionState_SESSION_STATE_CLOSED, 200*time.Millisecond)
}

func TestE2E_PullRequestClosed_DraftUnmergedRealtime(t *testing.T) {
	h := New(t)
	repoURL := "https://github.com/IKHOR/wondercanvas-mono"
	repoID := h.SeedRepo(t, repoURL)
	sessionID := h.SeedSession(t, repoID, 203, pb.SessionState_SESSION_STATE_GREEN_DRAFT)
	h.Provider.SetPRStatus(203, &vcs.PRStatus{State: vcs.PRStateClosed, Draft: true})

	h.PostGitHubWebhook(t, "pull_request", fixture(t, "pull_request_closed_draft_203.json"), 203, repoURL)

	h.WaitForSessionState(t, sessionID, pb.SessionState_SESSION_STATE_CLOSED, 200*time.Millisecond)
	deadline := time.After(200 * time.Millisecond)
	for {
		entry := h.DisplayTracker.Get(sessionID)
		if entry != nil {
			got := pb.DisplayStatus(entry.Status)
			if got != pb.DisplayStatus_DISPLAY_STATUS_CLOSED {
				t.Fatalf("display status = %v, want CLOSED", got)
			}
			return
		}
		select {
		case <-deadline:
			t.Fatal("timed out waiting for closed display status")
		default:
			time.Sleep(time.Millisecond)
		}
	}
}

func TestE2E_PullRequestReview_ChangesRequestedRealtime(t *testing.T) {
	h := New(t)
	repoURL := "https://github.com/recurser/bossanova"
	repoID := h.SeedRepo(t, repoURL)
	sessionID := h.SeedSession(t, repoID, 345, pb.SessionState_SESSION_STATE_READY_FOR_REVIEW)
	h.Provider.SetPRStatus(345, openPR(vcs.ReviewStateChangesRequested))

	h.PostGitHubWebhook(t, "pull_request_review", fixture(t, "pull_request_review_changes_requested.json"), 345, repoURL)

	h.WaitForSessionState(t, sessionID, pb.SessionState_SESSION_STATE_FIXING_CHECKS, 200*time.Millisecond)
}

// A bot's COMMENTED review with inline feedback shows as rejected because
// GitHub's review comments say so (the provider applies the thread-freshness
// gate), which is what dispatches repair. The session state is the state
// poller's, and a commented review does not move it.
func TestE2E_PullRequestReview_CommentedCodexReviewRejectedRealtime(t *testing.T) {
	h := New(t)
	repoURL := "https://github.com/recurser/bossanova"
	repoID := h.SeedRepo(t, repoURL)
	sessionID := h.SeedSession(t, repoID, 345, pb.SessionState_SESSION_STATE_READY_FOR_REVIEW)

	success := vcs.CheckConclusionSuccess
	h.Provider.SetPRStatus(345, openPR(vcs.ReviewStateCommented))
	h.Provider.SetCheckResults(345, []vcs.CheckResult{{
		ID:         "ci",
		Name:       "ci",
		Status:     vcs.CheckStatusCompleted,
		Conclusion: &success,
	}})
	h.Provider.SetReviewComments(345, []vcs.ReviewComment{{
		Author: "chatgpt-codex-connector[bot]",
		Body:   "handle the nil case",
		State:  vcs.ReviewStateChangesRequested,
	}})

	h.PostGitHubWebhook(t, "pull_request_review", commentedCodexReviewFixture(t), 345, repoURL)

	// The display refresh runs before Dispatch returns.
	entry := h.DisplayTracker.Get(sessionID)
	if entry == nil || entry.Status != vcs.DisplayStatusRejected {
		t.Fatalf("display entry = %+v, want rejected", entry)
	}
	h.WaitForSessionState(t, sessionID, pb.SessionState_SESSION_STATE_READY_FOR_REVIEW, 200*time.Millisecond)
}

func TestE2E_CheckRunCompleted_FailureRealtime(t *testing.T) {
	h := New(t)
	repoURL := "https://github.com/recurser/bossanova"
	repoID := h.SeedRepo(t, repoURL)
	sessionID := h.SeedSession(t, repoID, 345, pb.SessionState_SESSION_STATE_AWAITING_CHECKS)
	h.Provider.SetCheckResults(345, failingCheck())

	h.PostGitHubWebhook(t, "check_run", fixture(t, "check_run_completed_failure.json"), 345, repoURL)

	h.WaitForSessionState(t, sessionID, pb.SessionState_SESSION_STATE_FIXING_CHECKS, 200*time.Millisecond)
}

func TestE2E_CheckRunCompleted_FailureNotifiesWorkflowPluginRealtime(t *testing.T) {
	observer := newStatusChangeObserver()
	h := NewWithOptions(t, Options{
		WorkflowServices: []pluginpkg.WorkflowService{observer},
	})
	repoURL := "https://github.com/recurser/bossanova"
	repoID := h.SeedRepo(t, repoURL)

	// Let the harness's initial empty poll finish before seeding the session.
	time.Sleep(10 * time.Millisecond)

	sessionID := h.SeedSession(t, repoID, 345, pb.SessionState_SESSION_STATE_AWAITING_CHECKS)
	h.Provider.SetCheckResults(345, failingCheck())

	for {
		select {
		case <-observer.changes:
		default:
			goto drained
		}
	}

drained:
	beforeCalls := h.Provider.CallCounts()
	h.PostGitHubWebhook(t, "check_run", fixture(t, "check_run_completed_failure.json"), 345, repoURL)

	deadline := time.After(500 * time.Millisecond)
	for {
		select {
		case got := <-observer.changes:
			if got.sessionID != sessionID {
				continue
			}
			if got.displayStatus != pb.DisplayStatus_DISPLAY_STATUS_FAILING {
				continue
			}
			goto notified
		case <-deadline:
			t.Fatal("workflow plugin did not receive failing check status notification within 500ms")
		}
	}

notified:
	h.WaitForSessionState(t, sessionID, pb.SessionState_SESSION_STATE_FIXING_CHECKS, 200*time.Millisecond)

	afterCalls := h.Provider.CallCounts()
	if got, want := afterCalls.GetCheckResults, beforeCalls.GetCheckResults+2; got != want {
		t.Fatalf("provider.GetCheckResults call count = %d, want %d (display refresh and state poll)", got, want)
	}
}

func TestE2E_CheckSuiteCompleted_SuccessRealtime(t *testing.T) {
	h := New(t)
	repoURL := "https://github.com/recurser/bossanova"
	repoID := h.SeedRepo(t, repoURL)
	sessionID := h.SeedSession(t, repoID, 345, pb.SessionState_SESSION_STATE_AWAITING_CHECKS)

	h.PostGitHubWebhook(t, "check_suite", fixture(t, "check_suite_completed_success.json"), 345, repoURL)

	time.Sleep(100 * time.Millisecond)
	sess, err := h.Sessions.Get(h.Ctx(), sessionID)
	if err != nil {
		t.Fatalf("get session: %v", err)
	}
	if got := pb.SessionState(sess.State); got != pb.SessionState_SESSION_STATE_AWAITING_CHECKS {
		t.Fatalf("state = %v, want AWAITING_CHECKS", got)
	}
}
