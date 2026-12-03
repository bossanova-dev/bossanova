package server

import (
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/recurser/bossalib/attention"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/kit/vcs"
	"github.com/recurser/bossalib/machine"
	"github.com/recurser/bossalib/models"
	"github.com/recurser/bossalib/sessionreason"
	"github.com/recurser/bossd/internal/db"
	"github.com/recurser/bossd/internal/domain"
	"github.com/recurser/bossd/internal/sessionattention"
	"github.com/recurser/bossd/internal/status"
	"google.golang.org/protobuf/types/known/timestamppb"
)

func TestAlertKeysFromEveryEmissionPath(t *testing.T) {
	now := time.Now()
	prNum := 42
	no := false

	hydrateViaList := func(t *testing.T, row *models.Session, info vcs.DisplayInfo, canAutoRepair bool, repairLoaded bool) *pb.SessionAttention {
		t.Helper()
		tracker := status.NewDisplayTracker()
		tracker.Set(row.ID, info)
		s := newListSessionsDisplayStatusTestServer([]*models.Session{row}, nil, tracker, nil)
		s.repos = &listSessionsRepoStoreFake{repos: map[string]*models.Repo{
			row.RepoID: {ID: row.RepoID, CanAutoRepair: canAutoRepair},
		}}
		s.repairLease = status.NewRepairLeaseManager()
		s.repairWorkflowLoaded = func() bool { return repairLoaded }
		resp, err := s.ListSessions(t.Context(), connect.NewRequest(&pb.ListSessionsRequest{}))
		if err != nil {
			t.Fatalf("ListSessions: %v", err)
		}
		return onlySession(t, resp.Msg.Sessions).GetAttention()
	}

	daemonCases := []struct {
		name string
		emit func(t *testing.T) *pb.SessionAttention
		want string
	}{
		{
			name: "blocked",
			emit: func(t *testing.T) *pb.SessionAttention {
				reason := "manual intervention required"
				row := &models.Session{IsAutomationEnabled: true, ID: "s", RepoID: "r", State: machine.Blocked, BlockedReason: &reason, UpdatedAt: now}
				p := SessionToProto(row)
				(&Server{}).hydrateAttention(t.Context(), p, attentionDeps{row: row})
				return p.GetAttention()
			},
			want: "blocked:blocked",
		},
		{
			name: "bootstrap-stranded blocked",
			emit: func(t *testing.T) *pb.SessionAttention {
				reason := sessionreason.BootstrapStranded()
				row := &models.Session{IsAutomationEnabled: true, ID: "s", RepoID: "r", State: machine.Blocked, BlockedReason: &reason, UpdatedAt: now}
				p := SessionToProto(row)
				(&Server{}).hydrateAttention(t.Context(), p, attentionDeps{row: row})
				return p.GetAttention()
			},
			want: "blocked:blocked",
		},
		{
			name: "orphaned",
			emit: func(t *testing.T) *pb.SessionAttention {
				row := &models.Session{IsAutomationEnabled: true, ID: "s", RepoID: "r", State: machine.Orphaned, UpdatedAt: now}
				p := SessionToProto(row)
				(&Server{}).hydrateAttention(t.Context(), p, attentionDeps{row: row})
				return p.GetAttention()
			},
			want: "blocked:orphaned",
		},
		{
			name: "repair exhausted",
			emit: func(t *testing.T) *pb.SessionAttention {
				row := &models.Session{IsAutomationEnabled: true,
					ID:                     "s",
					RepoID:                 "r",
					State:                  machine.FixingChecks,
					PRNumber:               &prNum,
					LastRepairAttemptCount: repairExhaustedAttempts,
					UpdatedAt:              now,
				}
				p := SessionToProto(row)
				(&Server{}).hydrateAttention(t.Context(), p, attentionDeps{row: row})
				return p.GetAttention()
			},
			want: "repair-exhausted",
		},
		{
			name: "repair paused",
			emit: func(t *testing.T) *pb.SessionAttention {
				row := &models.Session{ID: "s", RepoID: "r", State: machine.ReadyForReview, PRNumber: &prNum, UpdatedAt: now}
				return hydrateViaList(t, row, vcs.DisplayInfo{Status: vcs.DisplayStatusFailing, HasFailures: true}, true, true)
			},
			want: "repair-paused",
		},
		{
			name: "auth wedge",
			emit: func(t *testing.T) *pb.SessionAttention {
				row := &models.Session{IsAutomationEnabled: true, ID: "s", RepoID: "r", State: machine.ImplementingPlan, UpdatedAt: now}
				p := SessionToProto(row)
				p.RotationEvents = []*pb.RotationEvent{{
					Trigger:   pb.RotationTrigger_ROTATION_TRIGGER_AUTH_INVALIDATED,
					Outcome:   pb.RotationOutcome_ROTATION_OUTCOME_RESPAWN_CAP_EXHAUSTED,
					CreatedAt: timestamppb.New(now),
				}}
				(&Server{}).hydrateAttention(t.Context(), p, attentionDeps{row: row})
				return p.GetAttention()
			},
			want: "auth-wedge",
		},
		{
			name: "merge conflict/auto-repair disabled",
			emit: func(t *testing.T) *pb.SessionAttention {
				row := &models.Session{IsAutomationEnabled: true, ID: "s", RepoID: "r", State: machine.ReadyForReview, PRNumber: &prNum, UpdatedAt: now}
				info := vcs.DisplayInfo{Status: vcs.DisplayStatusConflict, Mergeable: &no, HeadSHA: timelineHead}
				return hydrateViaList(t, row, info, false, true)
			},
			want: "merge-conflict",
		},
		{
			name: "merge conflict/repair workflow unloaded",
			emit: func(t *testing.T) *pb.SessionAttention {
				row := &models.Session{IsAutomationEnabled: true, ID: "s", RepoID: "r", State: machine.ReadyForReview, PRNumber: &prNum, UpdatedAt: now}
				info := vcs.DisplayInfo{Status: vcs.DisplayStatusConflict, Mergeable: &no, HeadSHA: timelineHead}
				return hydrateViaList(t, row, info, true, false)
			},
			want: "merge-conflict",
		},
		{
			name: "merge conflict/non-repairable state",
			emit: func(t *testing.T) *pb.SessionAttention {
				row := &models.Session{IsAutomationEnabled: true, ID: "s", RepoID: "r", State: machine.ImplementingPlan, PRNumber: &prNum, UpdatedAt: now}
				info := vcs.DisplayInfo{Status: vcs.DisplayStatusConflict, Mergeable: &no, HeadSHA: timelineHead}
				return hydrateViaList(t, row, info, true, true)
			},
			want: "merge-conflict",
		},
		{
			name: "merge conflict/finished repair on head",
			emit: func(t *testing.T) *pb.SessionAttention {
				row := &models.Session{IsAutomationEnabled: true,
					ID:                      "s",
					RepoID:                  "r",
					State:                   machine.ReadyForReview,
					PRNumber:                &prNum,
					LastRepairHeadSHA:       timelineHead,
					LastRepairDisplayStatus: int32(pb.DisplayStatus_DISPLAY_STATUS_CONFLICT),
					UpdatedAt:               now,
				}
				info := vcs.DisplayInfo{Status: vcs.DisplayStatusConflict, Mergeable: &no, HeadSHA: timelineHead}
				return hydrateViaList(t, row, info, true, true)
			},
			want: "merge-conflict",
		},
		{
			name: "resume failure/auth_expired",
			emit: func(t *testing.T) *pb.SessionAttention {
				chatID := "run-auth"
				row := &models.Session{IsAutomationEnabled: true, ID: "s", RepoID: "r", State: machine.Blocked, AgentSessionID: &chatID, UpdatedAt: now}
				ledger := &attentionResumeStore{rows: []*domain.ResumeAttempt{
					{AttemptedAt: at(10), FailureClass: "auth_expired"},
					{AttemptedAt: at(12), FailureClass: "auth_expired"},
				}}
				p := SessionToProto(row)
				(&Server{resumeAttempts: ledger}).hydrateAttention(t.Context(), p, attentionDeps{row: row})
				return p.GetAttention()
			},
			want: "resume:auth_expired",
		},
		{
			name: "resume failure/crash",
			emit: func(t *testing.T) *pb.SessionAttention {
				chatID := "run-crash"
				row := &models.Session{IsAutomationEnabled: true, ID: "s", RepoID: "r", State: machine.Blocked, AgentSessionID: &chatID, UpdatedAt: now}
				ledger := &attentionResumeStore{rows: []*domain.ResumeAttempt{
					{AttemptedAt: at(10), FailureClass: "crash"},
					{AttemptedAt: at(12), FailureClass: "crash"},
					{AttemptedAt: at(20), FailureClass: "crash"},
				}}
				p := SessionToProto(row)
				(&Server{resumeAttempts: ledger}).hydrateAttention(t.Context(), p, attentionDeps{row: row})
				return p.GetAttention()
			},
			want: "resume:crash",
		},
		{
			name: "stuck wait/valid head",
			emit: func(t *testing.T) *pb.SessionAttention {
				s := stuckWaitServer(t, vcs.DisplayInfo{Status: vcs.DisplayStatusConflict, Mergeable: &no, HeadSHA: "77390726"}, "none", "checks_passed_ready")
				return listStuckAttention(t, s)
			},
			want: "stuck-wait:conflict:77390726",
		},
		{
			name: "stuck wait/empty head",
			emit: func(t *testing.T) *pb.SessionAttention {
				s := stuckWaitServer(t, vcs.DisplayInfo{Status: vcs.DisplayStatusConflict, Mergeable: &no, HeadSHA: ""}, "none", "checks_passed_ready")
				return listStuckAttention(t, s)
			},
			want: "stuck-wait:conflict:unknown",
		},
		{
			name: "stuck wait/invalid head",
			emit: func(t *testing.T) *pb.SessionAttention {
				s := stuckWaitServer(t, vcs.DisplayInfo{Status: vcs.DisplayStatusConflict, Mergeable: &no, HeadSHA: "not a head sha!"}, "none", "checks_passed_ready")
				return listStuckAttention(t, s)
			},
			want: "stuck-wait:conflict:unknown",
		},
	}

	for _, tc := range daemonCases {
		t.Run("daemon/"+tc.name, func(t *testing.T) {
			got := tc.emit(t)
			if got.GetKind() != pb.AttentionKind_ATTENTION_KIND_FIX {
				t.Fatalf("kind = %v, want FIX (attention = %v)", got.GetKind(), got)
			}
			key := got.GetAlertKey()
			if !attention.ValidAlertKey(key) {
				t.Fatalf("ValidAlertKey(%q) = false, want true", key)
			}
			if key != tc.want {
				t.Fatalf("alert_key = %q, want %q", key, tc.want)
			}
		})
	}

	deriveCases := []struct {
		name  string
		facts sessionattention.Facts
		want  string
	}{
		{
			name: "rotation/auth_invalidated",
			facts: sessionattention.Facts{
				RotationEvents: []db.RotationEvent{{
					Trigger:   pb.RotationTrigger_ROTATION_TRIGGER_AUTH_INVALIDATED.String(),
					Outcome:   pb.RotationOutcome_ROTATION_OUTCOME_RESPAWN_CAP_EXHAUSTED.String(),
					CreatedAt: at(10),
				}},
			},
			want: "rotation:auth_invalidated",
		},
		{
			name: "rotation/usage_limited",
			facts: sessionattention.Facts{
				RotationEvents: []db.RotationEvent{{
					Trigger:   pb.RotationTrigger_ROTATION_TRIGGER_USAGE_LIMITED.String(),
					Outcome:   pb.RotationOutcome_ROTATION_OUTCOME_FAILED.String(),
					CreatedAt: at(10),
				}},
			},
			want: "rotation:usage_limited",
		},
		{
			name: "repair/failed",
			facts: sessionattention.Facts{
				Repair: &sessionattention.Repair{
					Current:  true,
					Attempts: 2,
					FailedAt: at(10),
				},
			},
			want: "repair:failed",
		},
		{
			name: "repair/refused",
			facts: sessionattention.Facts{
				Repair: &sessionattention.Repair{
					Current:       true,
					RefusedReason: "repository does not allow auto-repair",
					RefusedAt:     at(10),
				},
			},
			want: "repair:refused",
		},
		{
			name: "blocked",
			facts: sessionattention.Facts{
				Blocked: &sessionattention.Blocked{
					Since:  at(10),
					Reason: "needs operator",
				},
			},
			want: "blocked",
		},
	}

	for _, tc := range deriveCases {
		t.Run("sessionattention/"+tc.name, func(t *testing.T) {
			ans := sessionattention.Derive(tc.facts)
			if ans.Fix == nil {
				t.Fatalf("Derive(%+v).Fix = nil, want fix row", tc.facts)
			}
			if !attention.ValidAlertKey(ans.Fix.AlertKey) {
				t.Fatalf("ValidAlertKey(%q) = false, want true", ans.Fix.AlertKey)
			}
			if ans.Fix.AlertKey != tc.want {
				t.Fatalf("Fix.AlertKey = %q, want %q", ans.Fix.AlertKey, tc.want)
			}
			computed := attention.Compute(ans.Input)
			if computed.GetKind() != pb.AttentionKind_ATTENTION_KIND_FIX {
				t.Fatalf("Compute kind = %v, want FIX (%v)", computed.GetKind(), computed)
			}
			if !attention.ValidAlertKey(computed.GetAlertKey()) {
				t.Fatalf("ValidAlertKey(%q) = false, want true", computed.GetAlertKey())
			}
			if computed.GetAlertKey() != tc.want {
				t.Fatalf("computed alert_key = %q, want %q", computed.GetAlertKey(), tc.want)
			}
		})
	}
}
