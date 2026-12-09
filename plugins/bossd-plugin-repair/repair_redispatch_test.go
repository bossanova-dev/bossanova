package main

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	bossanovav1 "github.com/recurser/bossalib/gen/bossanova/v1"
)

const redispatchTestOrigin = "git@github.com:recurser/bossanova.git"

func redispatchTestSession(state bossanovav1.SessionState, displayStatus bossanovav1.DisplayStatus, hasFailures bool, headSHA string) *bossanovav1.Session {
	prNumber := int32(42)
	return &bossanovav1.Session{
		Id:                 "s1",
		State:              state,
		DisplayStatus:      displayStatus,
		DisplayHasFailures: hasFailures,
		RepoOriginUrl:      redispatchTestOrigin,
		PrNumber:           &prNumber,
		PrDisplayHeadSha:   headSHA,
	}
}

func redispatchReviewComment(state bossanovav1.ReviewState, author, body string) *bossanovav1.ReviewComment {
	path := "pkg/example.go"
	line := int32(10)
	return &bossanovav1.ReviewComment{
		Author: author,
		Body:   body,
		Path:   &path,
		Line:   &line,
		State:  state,
	}
}

func TestRepairSession_FailingResidualReviewFingerprintChangeStopsAfterOneRun(t *testing.T) {
	mock := newTestMock()
	mock.sessionSequences = [][]*bossanovav1.Session{
		{redispatchTestSession(bossanovav1.SessionState_SESSION_STATE_FIXING_CHECKS, bossanovav1.DisplayStatus_DISPLAY_STATUS_UNSPECIFIED, false, "abc123")},
		{redispatchTestSession(bossanovav1.SessionState_SESSION_STATE_FIXING_CHECKS, bossanovav1.DisplayStatus_DISPLAY_STATUS_FAILING, true, "abc123")},
	}
	mock.reviewCommentsResp = &bossanovav1.GetReviewCommentsResponse{
		Comments: []*bossanovav1.ReviewComment{
			redispatchReviewComment(bossanovav1.ReviewState_REVIEW_STATE_COMMENTED, "repair-bot", "failing check is inherited from main"),
		},
	}
	rm := newTestMonitor(mock)
	rm.config = &repairConfig{PostRepairPollMilliseconds: 1, PostRepairWaitMilliseconds: 20}

	rm.repairSession(
		context.Background(),
		"s1", "repo", "session-name",
		bossanovav1.DisplayStatus_DISPLAY_STATUS_FAILING,
		true,
		"abc123",
		"",
		time.Time{},
		"baseline-fingerprint",
		true,
		"",
	)

	startCalls, waitCalls, fireCalls, _ := mock.snapshot()
	require.Equal(t, 1, startCalls)
	require.Equal(t, 1, waitCalls)
	require.Equal(t, 1, fireCalls)
}

func TestRepairSession_FailingResidualReviewAvailabilityFlipStopsAfterOneRun(t *testing.T) {
	mock := newTestMock()
	mock.sessionSequences = [][]*bossanovav1.Session{
		{redispatchTestSession(bossanovav1.SessionState_SESSION_STATE_FIXING_CHECKS, bossanovav1.DisplayStatus_DISPLAY_STATUS_UNSPECIFIED, false, "abc123")},
		{redispatchTestSession(bossanovav1.SessionState_SESSION_STATE_FIXING_CHECKS, bossanovav1.DisplayStatus_DISPLAY_STATUS_FAILING, true, "abc123")},
	}
	mock.reviewCommentsErr = errors.New("RESOURCE_EXHAUSTED: rate limit exceeded")
	rm := newTestMonitor(mock)
	rm.config = &repairConfig{PostRepairPollMilliseconds: 1, PostRepairWaitMilliseconds: 20}

	rm.repairSession(
		context.Background(),
		"s1", "repo", "session-name",
		bossanovav1.DisplayStatus_DISPLAY_STATUS_FAILING,
		true,
		"abc123",
		"",
		time.Time{},
		"baseline-fingerprint",
		true,
		"",
	)

	startCalls, waitCalls, fireCalls, _ := mock.snapshot()
	require.Equal(t, 1, startCalls)
	require.Equal(t, 1, waitCalls)
	require.Equal(t, 1, fireCalls)
}

func TestRepairSession_FailingResidualConflictReviewFingerprintChangeStopsAfterOneRun(t *testing.T) {
	mock := newTestMock()
	mock.sessionSequences = [][]*bossanovav1.Session{
		{redispatchTestSession(bossanovav1.SessionState_SESSION_STATE_FIXING_CHECKS, bossanovav1.DisplayStatus_DISPLAY_STATUS_UNSPECIFIED, false, "abc123")},
		{redispatchTestSession(bossanovav1.SessionState_SESSION_STATE_FIXING_CHECKS, bossanovav1.DisplayStatus_DISPLAY_STATUS_CONFLICT, false, "abc123")},
	}
	mock.reviewCommentsResp = &bossanovav1.GetReviewCommentsResponse{
		Comments: []*bossanovav1.ReviewComment{
			redispatchReviewComment(bossanovav1.ReviewState_REVIEW_STATE_COMMENTED, "repair-bot", "conflict remains unresolved"),
		},
	}
	rm := newTestMonitor(mock)
	rm.config = &repairConfig{PostRepairPollMilliseconds: 1, PostRepairWaitMilliseconds: 20}

	rm.repairSession(
		context.Background(),
		"s1", "repo", "session-name",
		bossanovav1.DisplayStatus_DISPLAY_STATUS_CONFLICT,
		false,
		"abc123",
		"",
		time.Time{},
		"baseline-fingerprint",
		true,
		"",
	)

	startCalls, waitCalls, fireCalls, _ := mock.snapshot()
	require.Equal(t, 1, startCalls)
	require.Equal(t, 1, waitCalls)
	require.Equal(t, 1, fireCalls)
}

func TestRepairSession_FailingHeadMovesStartsSecondRun(t *testing.T) {
	mock := newTestMock()
	mock.sessionSequences = [][]*bossanovav1.Session{
		{redispatchTestSession(bossanovav1.SessionState_SESSION_STATE_FIXING_CHECKS, bossanovav1.DisplayStatus_DISPLAY_STATUS_UNSPECIFIED, false, "abc123")},
		{redispatchTestSession(bossanovav1.SessionState_SESSION_STATE_FIXING_CHECKS, bossanovav1.DisplayStatus_DISPLAY_STATUS_FAILING, true, "def456")},
		{redispatchTestSession(bossanovav1.SessionState_SESSION_STATE_FIXING_CHECKS, bossanovav1.DisplayStatus_DISPLAY_STATUS_UNSPECIFIED, false, "def456")},
		{redispatchTestSession(bossanovav1.SessionState_SESSION_STATE_READY_FOR_REVIEW, bossanovav1.DisplayStatus_DISPLAY_STATUS_PASSING, false, "def456")},
	}
	rm := newTestMonitor(mock)
	rm.config = &repairConfig{PostRepairPollMilliseconds: 1, PostRepairWaitMilliseconds: 100}

	rm.repairSession(
		context.Background(),
		"s1", "repo", "session-name",
		bossanovav1.DisplayStatus_DISPLAY_STATUS_FAILING,
		true,
		"abc123",
		"",
		time.Time{},
		"",
		true,
		"",
	)

	startCalls, waitCalls, fireCalls, _ := mock.snapshot()
	require.Equal(t, 2, startCalls)
	require.Equal(t, 2, waitCalls)
	require.Equal(t, 2, fireCalls)
}

func TestRepairSession_RejectedFingerprintChangeStartsSecondRun(t *testing.T) {
	mock := newTestMock()
	mock.sessionSequences = [][]*bossanovav1.Session{
		{redispatchTestSession(bossanovav1.SessionState_SESSION_STATE_FIXING_CHECKS, bossanovav1.DisplayStatus_DISPLAY_STATUS_UNSPECIFIED, false, "abc123")},
		{redispatchTestSession(bossanovav1.SessionState_SESSION_STATE_READY_FOR_REVIEW, bossanovav1.DisplayStatus_DISPLAY_STATUS_REJECTED, false, "abc123")},
		{redispatchTestSession(bossanovav1.SessionState_SESSION_STATE_FIXING_CHECKS, bossanovav1.DisplayStatus_DISPLAY_STATUS_UNSPECIFIED, false, "abc123")},
		{redispatchTestSession(bossanovav1.SessionState_SESSION_STATE_READY_FOR_REVIEW, bossanovav1.DisplayStatus_DISPLAY_STATUS_PASSING, false, "abc123")},
	}
	mock.reviewCommentsResp = &bossanovav1.GetReviewCommentsResponse{
		Comments: []*bossanovav1.ReviewComment{
			redispatchReviewComment(bossanovav1.ReviewState_REVIEW_STATE_CHANGES_REQUESTED, "reviewer", "please tighten this edge case"),
		},
	}
	rm := newTestMonitor(mock)
	rm.config = &repairConfig{PostRepairPollMilliseconds: 1, PostRepairWaitMilliseconds: 100}

	rm.repairSession(
		context.Background(),
		"s1", "repo", "session-name",
		bossanovav1.DisplayStatus_DISPLAY_STATUS_REJECTED,
		false,
		"abc123",
		"",
		time.Time{},
		"baseline-fingerprint",
		true,
		"",
	)

	startCalls, waitCalls, fireCalls, _ := mock.snapshot()
	require.Equal(t, 2, startCalls)
	require.Equal(t, 2, waitCalls)
	require.Equal(t, 2, fireCalls)
}

func TestRepairSession_RejectedFingerprintAvailabilityFlipStopsAfterOneRun(t *testing.T) {
	mock := newTestMock()
	mock.sessionSequences = [][]*bossanovav1.Session{
		{redispatchTestSession(bossanovav1.SessionState_SESSION_STATE_FIXING_CHECKS, bossanovav1.DisplayStatus_DISPLAY_STATUS_UNSPECIFIED, false, "abc123")},
		{redispatchTestSession(bossanovav1.SessionState_SESSION_STATE_READY_FOR_REVIEW, bossanovav1.DisplayStatus_DISPLAY_STATUS_REJECTED, false, "abc123")},
	}
	mock.reviewCommentsErr = errors.New("RESOURCE_EXHAUSTED: rate limit exceeded")
	rm := newTestMonitor(mock)
	rm.config = &repairConfig{PostRepairPollMilliseconds: 1, PostRepairWaitMilliseconds: 20}

	rm.repairSession(
		context.Background(),
		"s1", "repo", "session-name",
		bossanovav1.DisplayStatus_DISPLAY_STATUS_REJECTED,
		false,
		"abc123",
		"",
		time.Time{},
		"baseline-fingerprint",
		true,
		"",
	)

	startCalls, waitCalls, fireCalls, _ := mock.snapshot()
	require.Equal(t, 1, startCalls)
	require.Equal(t, 1, waitCalls)
	require.Equal(t, 1, fireCalls)
}

func TestPostRepairInputMoved_ReviewIsInputOnUnchangedPassingHead(t *testing.T) {
	upgraded := postRepairAssessment{
		Status:                     postRepairStatusClean,
		DisplayStatus:              bossanovav1.DisplayStatus_DISPLAY_STATUS_PASSING,
		HeadSHA:                    "abc123",
		ReviewFingerprint:          "fp-2",
		ReviewFingerprintAvailable: true,
	}.withReviewComparison("fp-1", true)

	require.True(t, upgraded.ReviewIsInput, "withReviewComparison must mark new-feedback upgrades with ReviewIsInput")
	require.True(t, postRepairInputMoved(
		bossanovav1.DisplayStatus_DISPLAY_STATUS_PASSING,
		false,
		"abc123",
		"fp-1",
		true,
		upgraded,
	), "a new-feedback upgrade on an already-PASSING head must count as a move")

	withoutReviewInput := upgraded
	withoutReviewInput.ReviewIsInput = false
	require.False(t, postRepairInputMoved(
		bossanovav1.DisplayStatus_DISPLAY_STATUS_PASSING,
		false,
		"abc123",
		"fp-1",
		true,
		withoutReviewInput,
	), "without ReviewIsInput, a fingerprint difference on non-REJECTED status must not count as a move")
}

func TestRepairSession_VerifyHeldNeedsHumanStopsCleanOnNewComment(t *testing.T) {
	mock := newTestMock()
	mock.sessionSequences = [][]*bossanovav1.Session{
		{redispatchTestSession(bossanovav1.SessionState_SESSION_STATE_FIXING_CHECKS, bossanovav1.DisplayStatus_DISPLAY_STATUS_UNSPECIFIED, false, "abc123")},
		{redispatchTestSession(bossanovav1.SessionState_SESSION_STATE_READY_FOR_REVIEW, bossanovav1.DisplayStatus_DISPLAY_STATUS_NEEDS_HUMAN, false, "abc123")},
	}
	mock.reviewCommentsResp = &bossanovav1.GetReviewCommentsResponse{
		Comments: []*bossanovav1.ReviewComment{
			redispatchReviewComment(bossanovav1.ReviewState_REVIEW_STATE_COMMENTED, "repair-bot", "parked for human review"),
		},
	}
	rm := newTestMonitor(mock)
	rm.config = &repairConfig{PostRepairPollMilliseconds: 1, PostRepairWaitMilliseconds: 100}

	rm.repairSession(
		context.Background(),
		"s1", "repo", "session-name",
		bossanovav1.DisplayStatus_DISPLAY_STATUS_FAILING,
		true,
		"abc123",
		"",
		time.Time{},
		"baseline-fingerprint",
		true,
		"",
	)

	startCalls, waitCalls, fireCalls, _ := mock.snapshot()
	require.Equal(t, 1, startCalls)
	require.Equal(t, 1, waitCalls)
	require.Equal(t, 1, fireCalls)
	mock.mu.Lock()
	require.Equal(t, 2, mock.listSessCalls)
	require.Equal(t, 2, mock.sessionSeqIndex)
	mock.mu.Unlock()
}

func TestRepairSession_VerifyHeldVerifyingStopsCleanOnNewComment(t *testing.T) {
	mock := newTestMock()
	mock.sessionSequences = [][]*bossanovav1.Session{
		{redispatchTestSession(bossanovav1.SessionState_SESSION_STATE_FIXING_CHECKS, bossanovav1.DisplayStatus_DISPLAY_STATUS_UNSPECIFIED, false, "abc123")},
		{redispatchTestSession(bossanovav1.SessionState_SESSION_STATE_READY_FOR_REVIEW, bossanovav1.DisplayStatus_DISPLAY_STATUS_VERIFYING, false, "abc123")},
	}
	mock.reviewCommentsResp = &bossanovav1.GetReviewCommentsResponse{
		Comments: []*bossanovav1.ReviewComment{
			redispatchReviewComment(bossanovav1.ReviewState_REVIEW_STATE_COMMENTED, "repair-bot", "verify is running"),
		},
	}
	rm := newTestMonitor(mock)
	rm.config = &repairConfig{PostRepairPollMilliseconds: 1, PostRepairWaitMilliseconds: 100}

	rm.repairSession(
		context.Background(),
		"s1", "repo", "session-name",
		bossanovav1.DisplayStatus_DISPLAY_STATUS_FAILING,
		true,
		"abc123",
		"",
		time.Time{},
		"baseline-fingerprint",
		true,
		"",
	)

	startCalls, waitCalls, fireCalls, _ := mock.snapshot()
	require.Equal(t, 1, startCalls)
	require.Equal(t, 1, waitCalls)
	require.Equal(t, 1, fireCalls)
	mock.mu.Lock()
	require.Equal(t, 2, mock.listSessCalls)
	require.Equal(t, 2, mock.sessionSeqIndex)
	mock.mu.Unlock()
}

func TestRepairSession_VerifyHeldChangesRequestedStopsAfterSecondRun(t *testing.T) {
	mock := newTestMock()
	needsHumanChangesRequested := func() *bossanovav1.Session {
		sess := redispatchTestSession(
			bossanovav1.SessionState_SESSION_STATE_READY_FOR_REVIEW,
			bossanovav1.DisplayStatus_DISPLAY_STATUS_NEEDS_HUMAN,
			false,
			"abc123",
		)
		sess.DisplayHasChangesRequested = true
		return sess
	}
	mock.sessionSequences = [][]*bossanovav1.Session{
		{redispatchTestSession(bossanovav1.SessionState_SESSION_STATE_FIXING_CHECKS, bossanovav1.DisplayStatus_DISPLAY_STATUS_UNSPECIFIED, false, "abc123")},
		{needsHumanChangesRequested()},
		{redispatchTestSession(bossanovav1.SessionState_SESSION_STATE_FIXING_CHECKS, bossanovav1.DisplayStatus_DISPLAY_STATUS_UNSPECIFIED, false, "abc123")},
		{needsHumanChangesRequested()},
	}
	mock.reviewCommentsResp = &bossanovav1.GetReviewCommentsResponse{
		Comments: []*bossanovav1.ReviewComment{
			redispatchReviewComment(bossanovav1.ReviewState_REVIEW_STATE_CHANGES_REQUESTED, "reviewer", "please tighten this edge case"),
		},
	}
	mock.startFunc = func(_ *bossanovav1.StartChatRunHostRequest) (*bossanovav1.StartChatRunHostResponse, error) {
		mock.mu.Lock()
		calls := mock.startCalls
		if calls == 2 {
			mock.reviewCommentsResp = &bossanovav1.GetReviewCommentsResponse{
				Comments: []*bossanovav1.ReviewComment{
					redispatchReviewComment(bossanovav1.ReviewState_REVIEW_STATE_CHANGES_REQUESTED, "reviewer", "please tighten this edge case"),
					redispatchReviewComment(bossanovav1.ReviewState_REVIEW_STATE_COMMENTED, "repair-bot", "replied to review feedback"),
				},
			}
		}
		resp := mock.startResp
		mock.mu.Unlock()
		return resp, nil
	}
	rm := newTestMonitor(mock)
	rm.config = &repairConfig{PostRepairPollMilliseconds: 1, PostRepairWaitMilliseconds: 20}

	rm.repairSession(
		context.Background(),
		"s1", "repo", "session-name",
		bossanovav1.DisplayStatus_DISPLAY_STATUS_FAILING,
		true,
		"abc123",
		"",
		time.Time{},
		"baseline-fingerprint",
		true,
		"",
	)

	startCalls, waitCalls, fireCalls, _ := mock.snapshot()
	require.Equal(t, 2, startCalls)
	require.Equal(t, 2, waitCalls)
	require.Equal(t, 2, fireCalls)
	mock.mu.Lock()
	require.GreaterOrEqual(t, mock.reviewCommentsCalls, 2)
	mock.mu.Unlock()
}

func TestPostRepairAssessment_VerifyHeldPassingUpgradesOnChangedFingerprint(t *testing.T) {
	t.Parallel()

	got := assessPostRepairStatus(&bossanovav1.Session{
		Id:            "s1",
		DisplayStatus: bossanovav1.DisplayStatus_DISPLAY_STATUS_PASSING,
	})
	got.ReviewFingerprint = "new-fingerprint"
	got.ReviewFingerprintAvailable = true
	got = got.withReviewComparison("old-fingerprint", true)

	require.Equal(t, postRepairStatusNeedsRepair, got.Status)
	require.Equal(t, "new review feedback", got.Reason)
	require.True(t, got.ReviewIsInput)
}

func TestPostRepairAssessment_VerifyHeldNeedsHumanStaysCleanOnChangedFingerprint(t *testing.T) {
	t.Parallel()

	got := assessPostRepairStatus(&bossanovav1.Session{
		Id:            "s1",
		DisplayStatus: bossanovav1.DisplayStatus_DISPLAY_STATUS_NEEDS_HUMAN,
	})
	got.ReviewFingerprint = "new-fingerprint"
	got.ReviewFingerprintAvailable = true
	got = got.withReviewComparison("old-fingerprint", true)

	require.Equal(t, postRepairStatusClean, got.Status)
	require.Equal(t, "parked for a human", got.Reason)
	require.False(t, got.ReviewIsInput)
}

func TestPostRepairAssessment_VerifyHeldVerifyingStaysCleanOnChangedFingerprint(t *testing.T) {
	t.Parallel()

	got := assessPostRepairStatus(&bossanovav1.Session{
		Id:            "s1",
		DisplayStatus: bossanovav1.DisplayStatus_DISPLAY_STATUS_VERIFYING,
	})
	got.ReviewFingerprint = "new-fingerprint"
	got.ReviewFingerprintAvailable = true
	got = got.withReviewComparison("old-fingerprint", true)

	require.Equal(t, postRepairStatusClean, got.Status)
	require.Equal(t, "checks passed; verification in progress", got.Reason)
	require.False(t, got.ReviewIsInput)
}

func TestMaybeRepair_LiveStatusNeedsHumanSkipsStaleTrigger(t *testing.T) {
	mock := newTestMock()
	mock.sessions = []*bossanovav1.Session{
		redispatchTestSession(
			bossanovav1.SessionState_SESSION_STATE_READY_FOR_REVIEW,
			bossanovav1.DisplayStatus_DISPLAY_STATUS_NEEDS_HUMAN,
			false,
			"abc123",
		),
	}
	rm := newTestMonitor(mock)
	rm.config = &repairConfig{PostRepairPollMilliseconds: 1, PostRepairWaitMilliseconds: 20}

	rm.maybeRepair("s1", bossanovav1.DisplayStatus_DISPLAY_STATUS_FAILING, true)
	rm.wg.Wait()

	startCalls, _, _, _ := mock.snapshot()
	require.Equal(t, 0, startCalls)
	mock.mu.Lock()
	require.Equal(t, 0, mock.reviewCommentsCalls)
	mock.mu.Unlock()
}

func TestMaybeRepair_LiveStatusVerifyingSkipsStaleTrigger(t *testing.T) {
	mock := newTestMock()
	mock.sessions = []*bossanovav1.Session{
		redispatchTestSession(
			bossanovav1.SessionState_SESSION_STATE_READY_FOR_REVIEW,
			bossanovav1.DisplayStatus_DISPLAY_STATUS_VERIFYING,
			false,
			"abc123",
		),
	}
	rm := newTestMonitor(mock)
	rm.config = &repairConfig{PostRepairPollMilliseconds: 1, PostRepairWaitMilliseconds: 20}

	rm.maybeRepair("s1", bossanovav1.DisplayStatus_DISPLAY_STATUS_FAILING, true)
	rm.wg.Wait()

	startCalls, _, _, _ := mock.snapshot()
	require.Equal(t, 0, startCalls)
	mock.mu.Lock()
	require.Equal(t, 0, mock.reviewCommentsCalls)
	mock.mu.Unlock()
}

func TestMaybeRepair_LiveStatusPassingSkipsStaleTrigger(t *testing.T) {
	mock := newTestMock()
	mock.sessions = []*bossanovav1.Session{
		redispatchTestSession(
			bossanovav1.SessionState_SESSION_STATE_READY_FOR_REVIEW,
			bossanovav1.DisplayStatus_DISPLAY_STATUS_PASSING,
			false,
			"abc123",
		),
	}
	rm := newTestMonitor(mock)
	rm.config = &repairConfig{PostRepairPollMilliseconds: 1, PostRepairWaitMilliseconds: 20}

	rm.maybeRepair("s1", bossanovav1.DisplayStatus_DISPLAY_STATUS_FAILING, true)
	rm.wg.Wait()

	startCalls, _, _, _ := mock.snapshot()
	require.Equal(t, 0, startCalls)
	mock.mu.Lock()
	require.Equal(t, 0, mock.reviewCommentsCalls)
	mock.mu.Unlock()
}

func TestMaybeRepair_LiveStatusUnspecifiedStillStarts(t *testing.T) {
	mock := newTestMock()
	mock.sessionSequences = [][]*bossanovav1.Session{
		{redispatchTestSession(bossanovav1.SessionState_SESSION_STATE_READY_FOR_REVIEW, bossanovav1.DisplayStatus_DISPLAY_STATUS_UNSPECIFIED, false, "abc123")},
		{redispatchTestSession(bossanovav1.SessionState_SESSION_STATE_FIXING_CHECKS, bossanovav1.DisplayStatus_DISPLAY_STATUS_UNSPECIFIED, false, "abc123")},
		{redispatchTestSession(bossanovav1.SessionState_SESSION_STATE_READY_FOR_REVIEW, bossanovav1.DisplayStatus_DISPLAY_STATUS_PASSING, false, "abc123")},
	}
	rm := newTestMonitor(mock)
	rm.config = &repairConfig{PostRepairPollMilliseconds: 1, PostRepairWaitMilliseconds: 20}

	rm.maybeRepair("s1", bossanovav1.DisplayStatus_DISPLAY_STATUS_FAILING, true)
	rm.wg.Wait()

	startCalls, _, _, _ := mock.snapshot()
	require.Equal(t, 1, startCalls)
}

func TestMaybeRepair_LiveStatusConflictStartsWhenNotifiedFailing(t *testing.T) {
	mock := newTestMock()
	mock.sessionSequences = [][]*bossanovav1.Session{
		{redispatchTestSession(bossanovav1.SessionState_SESSION_STATE_READY_FOR_REVIEW, bossanovav1.DisplayStatus_DISPLAY_STATUS_CONFLICT, false, "abc123")},
		{redispatchTestSession(bossanovav1.SessionState_SESSION_STATE_FIXING_CHECKS, bossanovav1.DisplayStatus_DISPLAY_STATUS_UNSPECIFIED, false, "abc123")},
		{redispatchTestSession(bossanovav1.SessionState_SESSION_STATE_READY_FOR_REVIEW, bossanovav1.DisplayStatus_DISPLAY_STATUS_PASSING, false, "abc123")},
	}
	rm := newTestMonitor(mock)
	rm.config = &repairConfig{PostRepairPollMilliseconds: 1, PostRepairWaitMilliseconds: 20}

	rm.maybeRepair("s1", bossanovav1.DisplayStatus_DISPLAY_STATUS_FAILING, true)
	rm.wg.Wait()

	startCalls, _, _, _ := mock.snapshot()
	require.Equal(t, 1, startCalls)
}

func TestStaleRepairTrigger(t *testing.T) {
	t.Parallel()

	require.False(t, staleRepairTrigger(bossanovav1.DisplayStatus_DISPLAY_STATUS_UNSPECIFIED))
	require.False(t, staleRepairTrigger(bossanovav1.DisplayStatus_DISPLAY_STATUS_FAILING))
	require.False(t, staleRepairTrigger(bossanovav1.DisplayStatus_DISPLAY_STATUS_CONFLICT))
	require.False(t, staleRepairTrigger(bossanovav1.DisplayStatus_DISPLAY_STATUS_REJECTED))

	require.True(t, staleRepairTrigger(bossanovav1.DisplayStatus_DISPLAY_STATUS_NEEDS_HUMAN))
	require.True(t, staleRepairTrigger(bossanovav1.DisplayStatus_DISPLAY_STATUS_VERIFYING))
	require.True(t, staleRepairTrigger(bossanovav1.DisplayStatus_DISPLAY_STATUS_PASSING))
	require.True(t, staleRepairTrigger(bossanovav1.DisplayStatus_DISPLAY_STATUS_APPROVED))
	require.True(t, staleRepairTrigger(bossanovav1.DisplayStatus_DISPLAY_STATUS_REVIEW))
	require.True(t, staleRepairTrigger(bossanovav1.DisplayStatus_DISPLAY_STATUS_CHECKING))
	require.True(t, staleRepairTrigger(bossanovav1.DisplayStatus_DISPLAY_STATUS_MERGED))
}
