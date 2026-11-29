package taskorchestrator

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/recurser/bossalib/machine"
	"github.com/recurser/bossalib/models"
	"github.com/recurser/bossd/internal/agent"
	"github.com/recurser/bossd/internal/db"
	"github.com/recurser/bossd/internal/session"
)

// --- mock session store for liveness tests ---

type mockSessionStoreLiveness struct {
	sessions map[string]*models.Session
}

func (m *mockSessionStoreLiveness) Create(_ context.Context, _ db.CreateSessionParams) (*models.Session, error) {
	return nil, nil
}
func (m *mockSessionStoreLiveness) Get(_ context.Context, id string) (*models.Session, error) {
	if s, ok := m.sessions[id]; ok {
		return s, nil
	}
	return nil, fmt.Errorf("session not found")
}
func (m *mockSessionStoreLiveness) List(_ context.Context, _ string) ([]*models.Session, error) {
	return nil, nil
}
func (m *mockSessionStoreLiveness) ListActive(_ context.Context, _ string) ([]*models.Session, error) {
	return nil, nil
}
func (m *mockSessionStoreLiveness) ListActiveWithRepo(_ context.Context, _ string) ([]*db.SessionWithRepo, error) {
	return nil, nil
}
func (m *mockSessionStoreLiveness) ListWithRepo(_ context.Context, _ string) ([]*db.SessionWithRepo, error) {
	return nil, nil
}
func (m *mockSessionStoreLiveness) ListByRepoAndPR(_ context.Context, _ string, _ int) ([]*db.SessionWithRepo, error) {
	return nil, nil
}
func (m *mockSessionStoreLiveness) ListArchived(_ context.Context, _ string) ([]*models.Session, error) {
	return nil, nil
}

// ListTmuxNames satisfies db.SessionStore (BOS-846). No test in this
// package drives the orphaned-tmux reaper, so an empty whitelist is correct.
func (m *mockSessionStoreLiveness) ListTmuxNames(_ context.Context) ([]string, error) {
	return nil, nil
}

// SetListRanks satisfies db.SessionStore (BOS-1230). No test in this file
// exercises the manual list rank, so the stub is inert.
func (m *mockSessionStoreLiveness) SetListRanks(_ context.Context, _ map[string]*int64) (int, error) {
	return 0, nil
}
func (m *mockSessionStoreLiveness) Update(_ context.Context, _ string, _ db.UpdateSessionParams) (*models.Session, error) {
	return nil, nil
}
func (m *mockSessionStoreLiveness) MarkArchived(_ context.Context, _ string) error { return nil }
func (m *mockSessionStoreLiveness) MarkResurrected(_ context.Context, _ string) (bool, error) {
	return false, nil
}
func (m *mockSessionStoreLiveness) SetResurrectedState(_ context.Context, _ string, _ int) (bool, error) {
	return false, nil
}
func (m *mockSessionStoreLiveness) SetFailedResurrectRolledBack(_ context.Context, _ string, _ time.Time, _, _ int) (bool, error) {
	return false, nil
}
func (m *mockSessionStoreLiveness) Delete(_ context.Context, _ string) error { return nil }
func (m *mockSessionStoreLiveness) MarkOrphansArchived(_ context.Context) (int64, error) {
	return 0, nil
}
func (m *mockSessionStoreLiveness) UpdateStateConditional(_ context.Context, _ string, _, _ int) (bool, error) {
	return false, nil
}
func (m *mockSessionStoreLiveness) SetTrackerIfUnlinked(context.Context, string, string, string, string) (bool, error) {
	return false, nil
}
func (m *mockSessionStoreLiveness) ListByState(_ context.Context, _ int) ([]*models.Session, error) {
	return nil, nil
}
func (m *mockSessionStoreLiveness) ListByStates(_ context.Context, _ []int) ([]*models.Session, error) {
	return nil, nil
}
func (m *mockSessionStoreLiveness) UpdateStateConditionalFrom(_ context.Context, _ string, _ int, _ []int) (bool, error) {
	return false, nil
}
func (m *mockSessionStoreLiveness) UpdateRepairDiagnostics(_ context.Context, _ db.UpdateRepairDiagnosticsParams) error {
	return nil
}

func (m *mockSessionStoreLiveness) UpdateRepairBlocked(_ context.Context, _ string, _ time.Time, _ string) error {
	return nil
}

func (m *mockSessionStoreLiveness) SetRepairAlertCleared(_ context.Context, _ string) error {
	return nil
}

// --- mock claude runner for liveness tests ---

type mockAgentRunnerLiveness struct {
	running map[string]bool
}

func (m *mockAgentRunnerLiveness) Start(_ context.Context, _, _ string, _ *string, _, _, _ string, _ map[string]string) (string, error) {
	return "", nil
}
func (m *mockAgentRunnerLiveness) Stop(_ string) error { return nil }
func (m *mockAgentRunnerLiveness) IsRunning(sessionID string) bool {
	return m.running[sessionID]
}
func (m *mockAgentRunnerLiveness) ExitError(_ string) error { return nil }
func (m *mockAgentRunnerLiveness) Subscribe(_ context.Context, _ string) (<-chan agent.OutputLine, error) {
	return nil, nil
}
func (m *mockAgentRunnerLiveness) History(_ string) []agent.OutputLine { return nil }

// constAgent returns a closure that hands the same runner back for every
// session — the common shape for tests that don't exercise per-session
// routing. Production wires a Dispatcher whose internal lookup does the
// per-session DB read.
func constAgent(r agent.Runner) func(*models.Session) agent.Runner {
	return func(*models.Session) agent.Runner { return r }
}

// --- tests ---

func TestLivenessChecker_SessionNotFound(t *testing.T) {
	checker := &defaultLivenessChecker{
		sessions:        &mockSessionStoreLiveness{sessions: map[string]*models.Session{}},
		agentForSession: constAgent(&mockAgentRunnerLiveness{running: map[string]bool{}}),
	}

	if got := checker.SessionLiveness(context.Background(), "nonexistent"); got != session.LivenessDead {
		t.Errorf("session not found: got %s, want dead", got)
	}
}

func TestLivenessChecker_SessionPastImplementingPlan(t *testing.T) {
	// All states beyond ImplementingPlan should be considered alive,
	// including PushingBranch and OpeningDraftPR which have lower
	// numeric values than ImplementingPlan in the iota ordering.
	aliveStates := []struct {
		name  string
		state machine.State
	}{
		{"PushingBranch", machine.PushingBranch},
		{"OpeningDraftPR", machine.OpeningDraftPR},
		{"AwaitingChecks", machine.AwaitingChecks},
		{"FixingChecks", machine.FixingChecks},
		{"GreenDraft", machine.GreenDraft},
		{"ReadyForReview", machine.ReadyForReview},
		{"Blocked", machine.Blocked},
		{"Merged", machine.Merged},
		{"Closed", machine.Closed},
	}

	for _, tt := range aliveStates {
		t.Run(tt.name, func(t *testing.T) {
			checker := &defaultLivenessChecker{
				sessions: &mockSessionStoreLiveness{
					sessions: map[string]*models.Session{
						"sess-1": {ID: "sess-1", State: tt.state},
					},
				},
				agentForSession: constAgent(&mockAgentRunnerLiveness{running: map[string]bool{}}),
			}

			if got := checker.SessionLiveness(context.Background(), "sess-1"); got != session.LivenessAlive {
				t.Errorf("%s state: got %s, want alive", tt.name, got)
			}
		})
	}
}

func TestLivenessChecker_NoProcessIdentifiers(t *testing.T) {
	// When neither ClaudeSessionID nor TmuxSessionName is set, the session
	// is still initializing (e.g. quick chat waiting for first attach).
	checker := &defaultLivenessChecker{
		sessions: &mockSessionStoreLiveness{
			sessions: map[string]*models.Session{
				"sess-2": {ID: "sess-2", State: machine.ImplementingPlan, AgentSessionID: nil, TmuxSessionName: nil},
			},
		},
		agentForSession: constAgent(&mockAgentRunnerLiveness{running: map[string]bool{}}),
	}

	if got := checker.SessionLiveness(context.Background(), "sess-2"); got != session.LivenessAlive {
		t.Errorf("no process identifiers (still initializing): got %s, want alive", got)
	}
}

func TestLivenessChecker_UnattendedSessionWithoutProcessIdentifiersIsDead(t *testing.T) {
	cronJobID := "cron-1"
	checker := &defaultLivenessChecker{
		sessions: &mockSessionStoreLiveness{
			sessions: map[string]*models.Session{
				"cron-session": {
					ID:        "cron-session",
					State:     machine.CreatingWorktree,
					CronJobID: &cronJobID,
				},
			},
		},
		agentForSession: constAgent(&mockAgentRunnerLiveness{running: map[string]bool{}}),
	}

	// Still DEAD, not parked: the carve-out is scoped to sessions with no chat
	// row at all, so the BOS-884 parked verdict cannot swallow it.
	if got := checker.SessionLiveness(context.Background(), "cron-session"); got != session.LivenessDead {
		t.Errorf("unattended session without process identifiers: got %s, want dead", got)
	}
}

// TestLivenessChecker_DetachSessionWithoutProcessIdentifiersIsDead pins BOS-428:
// a tmux-hosted detach run (Detach=true) is included in the raw pre-agent reap
// disjunction, exactly like cron / tmux_unattended. With no process identifiers
// set (a daemon restart cannot leave its pre-agent work running), it reads dead
// so recovery can reap it rather than treating a still-initializing row as live.
func TestLivenessChecker_DetachSessionWithoutProcessIdentifiersIsDead(t *testing.T) {
	checker := &defaultLivenessChecker{
		sessions: &mockSessionStoreLiveness{
			sessions: map[string]*models.Session{
				"detach-session": {
					ID:     "detach-session",
					State:  machine.CreatingWorktree,
					Detach: true,
				},
			},
		},
		agentForSession: constAgent(&mockAgentRunnerLiveness{running: map[string]bool{}}),
	}

	if got := checker.SessionLiveness(context.Background(), "detach-session"); got != session.LivenessDead {
		t.Errorf("detach session without process identifiers (raw pre-agent reap): got %s, want dead", got)
	}
}

func TestLivenessChecker_ClaudeDead(t *testing.T) {
	agentSessionID := "claude-123"
	checker := &defaultLivenessChecker{
		sessions: &mockSessionStoreLiveness{
			sessions: map[string]*models.Session{
				"sess-3": {ID: "sess-3", State: machine.ImplementingPlan, AgentSessionID: &agentSessionID},
			},
		},
		agentForSession: constAgent(&mockAgentRunnerLiveness{running: map[string]bool{"claude-123": false}}),
	}

	if got := checker.SessionLiveness(context.Background(), "sess-3"); got != session.LivenessDead {
		t.Errorf("Claude process dead: got %s, want dead", got)
	}
}

func TestLivenessChecker_ClaudeRunning(t *testing.T) {
	agentSessionID := "claude-456"
	checker := &defaultLivenessChecker{
		sessions: &mockSessionStoreLiveness{
			sessions: map[string]*models.Session{
				"sess-4": {ID: "sess-4", State: machine.ImplementingPlan, AgentSessionID: &agentSessionID},
			},
		},
		agentForSession: constAgent(&mockAgentRunnerLiveness{running: map[string]bool{"claude-456": true}}),
	}

	if got := checker.SessionLiveness(context.Background(), "sess-4"); got != session.LivenessAlive {
		t.Errorf("Claude process running: got %s, want alive", got)
	}
}

// TestLivenessChecker_AgentForSessionNil verifies the new contract: when
// agentForSession returns nil (the session's agent plugin isn't loaded),
// the checker skips the runner check rather than panicking, falling
// through to tmux/chat liveness signals. Without any other liveness
// signal the session reads as dead — which is the correct outcome.
func TestLivenessChecker_AgentForSessionNil(t *testing.T) {
	agentSessionID := "agent-789"
	checker := &defaultLivenessChecker{
		sessions: &mockSessionStoreLiveness{
			sessions: map[string]*models.Session{
				"sess-5": {ID: "sess-5", State: machine.ImplementingPlan, AgentSessionID: &agentSessionID},
			},
		},
		agentForSession: func(*models.Session) agent.Runner { return nil },
	}

	if got := checker.SessionLiveness(context.Background(), "sess-5"); got != session.LivenessDead {
		t.Errorf("agentForSession nil and no other liveness signal: got %s, want dead", got)
	}
}

func (*mockSessionStoreLiveness) SetDismissedAlert(context.Context, string, string, time.Time) error {
	return nil
}

func (m *mockSessionStoreLiveness) SetTrackerRank(context.Context, string, string, *string, models.TrackerRank) (bool, error) {
	return false, nil
}
