package apiversion

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/recurser/bossalib/displaystatus"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/gen/bossanova/v1/bossanovav1connect"
	"google.golang.org/protobuf/types/known/timestamppb"
)

type responseProbe struct {
	procedure string
	build     func() any
	mutated   func(any) bool
}

func TestProductionChanges_CoverDerivedCarrierProcedures(t *testing.T) {
	changes := ProductionChanges()
	asserted := 0
	for _, change := range changes.changes {
		probes := productionCoverageProbes(change)
		if len(probes) == 0 {
			if _, ok := change.(ErrorTransform); ok {
				continue
			}
			if _, ok := change.(ErrorRecoveryTransform); ok {
				continue
			}
			t.Fatalf("%T has no response coverage probe", change)
		}
		for _, probe := range probes {
			asserted++
			t.Run(fmt.Sprintf("%T/%s", change, procedureMethod(probe.procedure)), func(t *testing.T) {
				msg := probe.build()
				change.TransformResponse(probe.procedure, msg)
				if !probe.mutated(msg) {
					t.Fatalf("%T did not mutate carrier for %s", change, probe.procedure)
				}
			})
		}
	}
	if asserted == 0 {
		t.Fatal("production coverage asserted zero transform/procedure pairs")
	}
}

func productionCoverageProbes(change VersionChange) []responseProbe {
	switch change.(type) {
	case SealedPersonalStoresChange:
		return sealedPersonalStoresProbes()
	case SealedSessionBodiesChange:
		return sessionProbes(func() *pb.Session {
			return &pb.Session{Title: "stray", SealedBody: &pb.SealedBody{Ciphertext: []byte("ciphertext")}}
		}, func(s *pb.Session) bool { return s.GetTitle() == "" && s.GetSealedBody() == nil })
	case ServePinnedActionChange:
		return []responseProbe{
			{procedure: bossanovav1connect.OrchestratorServiceGetUserPreferencesProcedure,
				build: func() any {
					return &pb.GetUserPreferencesResponse{Preferences: &pb.UserPreferences{PinnedActions: []string{"serve", "chat"}}}
				},
				mutated: func(msg any) bool {
					return slices.Equal(msg.(*pb.GetUserPreferencesResponse).Preferences.PinnedActions, []string{"chat"})
				}},
			{procedure: bossanovav1connect.OrchestratorServiceUpdateUserPreferencesProcedure,
				build: func() any {
					return &pb.UpdateUserPreferencesResponse{Preferences: &pb.UserPreferences{PinnedActions: []string{"serve", "chat"}}}
				},
				mutated: func(msg any) bool {
					return slices.Equal(msg.(*pb.UpdateUserPreferencesResponse).Preferences.PinnedActions, []string{"chat"})
				}},
		}
	case SupersededCredentialClassChange:
		return accountProbes(func() *pb.AgentAccount {
			return &pb.AgentAccount{
				Id:        "acct-superseded",
				AuthCheck: &pb.AuthCheck{Outcome: authOutcomeHealthy, FailureClass: authFailureClassCredentialSuperseded},
			}
		}, func(a *pb.AgentAccount) bool {
			return a.GetAuthCheck().GetOutcome() == authOutcomeHealthy && a.GetAuthCheck().GetFailureClass() == ""
		})
	case StaleCheckStateChange:
		return sessionProbes(func() *pb.Session {
			return &pb.Session{
				LastCheckState:         pb.ChecksOverall_CHECKS_OVERALL_UNSPECIFIED,
				LastCheckStateObserved: pb.ChecksOverall_CHECKS_OVERALL_FAILED,
			}
		}, func(s *pb.Session) bool {
			return s.GetLastCheckState() == pb.ChecksOverall_CHECKS_OVERALL_FAILED
		})
	case OrphanedStateChange:
		sess := func() *pb.Session {
			return &pb.Session{State: pb.SessionState_SESSION_STATE_ORPHANED}
		}
		return sessionProbes(sess, func(s *pb.Session) bool {
			return s.GetState() == pb.SessionState_SESSION_STATE_IMPLEMENTING_PLAN
		})
	case AgentAuthFailedChange:
		sess := func() *pb.Session {
			reason := "agent auth failed"
			return &pb.Session{
				BlockedReason: &reason,
				AttentionStatus: &pb.AttentionStatus{
					NeedsAttention: true,
					Reason:         pb.AttentionReason_ATTENTION_REASON_AGENT_AUTH_FAILED,
				},
			}
		}
		return sessionProbes(sess, func(s *pb.Session) bool {
			return s.GetAttentionStatus() == nil && s.GetBlockedReason() == ""
		})
	case UnmanagedLabelChange:
		label := unmanagedLocalCredentialsLabel
		probes := sessionProbes(func() *pb.Session {
			return &pb.Session{AccountLabel: &label}
		}, func(s *pb.Session) bool {
			return s.GetAccountLabel() == systemDefaultAccountLabel
		})
		return append(probes, responseProbe{
			procedure: bossanovav1connect.OrchestratorServiceProxySwitchSessionAgentAccountProcedure,
			build: func() any {
				return &pb.ProxySwitchSessionAgentAccountResponse{TargetLabel: unmanagedLocalCredentialsLabel}
			},
			mutated: func(msg any) bool {
				return msg.(*pb.ProxySwitchSessionAgentAccountResponse).GetTargetLabel() == systemDefaultAccountLabel
			},
		})
	case LimitedChatStatusChange:
		probes := sessionProbes(func() *pb.Session {
			return &pb.Session{
				DisplayLabel:  "usage-limited (resets soon)",
				DisplayIntent: pb.DisplayIntent_DISPLAY_INTENT_WARNING,
			}
		}, func(s *pb.Session) bool {
			return !strings.HasPrefix(s.GetDisplayLabel(), "usage-limited")
		})
		return append(probes, statusProbes(
			pb.ChatStatus_CHAT_STATUS_LIMITED,
			"",
			func(status pb.ChatStatus, waitingReason string) bool {
				return status == pb.ChatStatus_CHAT_STATUS_IDLE && waitingReason == ""
			},
		)...)
	case NoEligibleAccountChange:
		return sessionProbes(func() *pb.Session {
			return &pb.Session{RotationEvents: []*pb.RotationEvent{{Outcome: pb.RotationOutcome_ROTATION_OUTCOME_STATUS_ONLY_NO_ELIGIBLE_ACCOUNT}}}
		}, func(s *pb.Session) bool {
			return s.GetRotationEvents()[0].GetOutcome() == pb.RotationOutcome_ROTATION_OUTCOME_STATUS_ONLY_NO_CAPABILITY
		})
	case ErroredStatusChange:
		return sessionProbes(func() *pb.Session {
			return &pb.Session{
				State:          pb.SessionState_SESSION_STATE_BLOCKED,
				DisplayLabel:   "working",
				DisplayIntent:  pb.DisplayIntent_DISPLAY_INTENT_DANGER,
				DisplaySpinner: true,
			}
		}, func(s *pb.Session) bool {
			return s.GetDisplayIntent() != pb.DisplayIntent_DISPLAY_INTENT_DANGER
		})
	case RespawnSameAccountOutcomeChange:
		return sessionProbes(func() *pb.Session {
			return &pb.Session{RotationEvents: []*pb.RotationEvent{{Outcome: pb.RotationOutcome_ROTATION_OUTCOME_RESPAWNED_SAME_ACCOUNT}}}
		}, func(s *pb.Session) bool {
			return s.GetRotationEvents()[0].GetOutcome() == pb.RotationOutcome_ROTATION_OUTCOME_STATUS_ONLY_NO_CAPABILITY
		})
	case AgentStalledChange:
		reason := "agent-stalled"
		return sessionProbes(func() *pb.Session {
			return &pb.Session{
				BlockedReason: &reason,
				AttentionStatus: &pb.AttentionStatus{
					NeedsAttention: true,
					Reason:         pb.AttentionReason_ATTENTION_REASON_AGENT_STALLED,
				},
			}
		}, func(s *pb.Session) bool {
			return s.GetAttentionStatus() == nil && s.GetBlockedReason() == ""
		})
	case WaitingChatStatusChange:
		probes := sessionProbes(func() *pb.Session {
			return &pb.Session{
				DisplayLabel:  "waiting",
				DisplayIntent: pb.DisplayIntent_DISPLAY_INTENT_INFO,
			}
		}, func(s *pb.Session) bool {
			return s.GetDisplayLabel() == "working"
		})
		return append(probes, statusProbes(
			pb.ChatStatus_CHAT_STATUS_WAITING,
			"callback",
			func(status pb.ChatStatus, waitingReason string) bool {
				return status == pb.ChatStatus_CHAT_STATUS_WORKING && waitingReason == ""
			},
		)...)
	case DraftPRFailureLabelChange:
		reason := draftPRFailureReasonForCoverage()
		return append([]responseProbe{
			{
				procedure: bossanovav1connect.OrchestratorServiceProxyCreateSessionProcedure,
				build: func() any {
					return &pb.ProxyCreateSessionResponse{
						Body: &pb.ProxyCreateSessionResponse_Created{Created: draftPRFailureSession(reason)},
					}
				},
				mutated: func(msg any) bool {
					body := msg.(*pb.ProxyCreateSessionResponse).GetBody().(*pb.ProxyCreateSessionResponse_Created)
					return body.Created.GetDisplayLabel() == "? PR failed"
				},
			},
		}, sessionProbes(func() *pb.Session {
			return draftPRFailureSession(reason)
		}, func(s *pb.Session) bool {
			return s.GetDisplayLabel() == "? PR failed"
		})...)
	case GateFailedOutcomeChange:
		return gateFailedProbes()
	case AbandonedCheckoutStatusChange:
		return abandonedCheckoutProbes()
	case CloudAccessOrganizationChange:
		return cloudAccessOrganizationProbes()
	case PendingInvitationResponseChange:
		return []responseProbe{
			{
				procedure: bossanovav1connect.OrchestratorServiceInviteOrganizationMemberProcedure,
				build: func() any {
					return &pb.InviteOrganizationMemberResponse{Member: &pb.OrganizationMember{IsInvitePending: true}}
				},
				mutated: func(msg any) bool {
					return !msg.(*pb.InviteOrganizationMemberResponse).GetMember().GetIsInvitePending()
				},
			},
			{
				procedure: bossanovav1connect.OrchestratorServiceListOrganizationMembersProcedure,
				build: func() any {
					return &pb.ListOrganizationMembersResponse{Members: []*pb.OrganizationMember{{UserId: "active"}, {IsInvitePending: true}}}
				},
				mutated: func(msg any) bool {
					return len(msg.(*pb.ListOrganizationMembersResponse).GetMembers()) == 1
				},
			},
		}
	case RefreshChainUnprovenOutcomeChange:
		return refreshChainUnprovenProbes()
	case SessionListRankOrderChange:
		return sessionListRankOrderProbes()
	case WaitingDemotionLabelChange:
		// A marked row whose PR-derived label replaced "waiting". The probe
		// asserts the label was RESTORED rather than the mark cleared (KTD-4),
		// which is the whole point of the transform.
		return sessionProbes(func() *pb.Session {
			return &pb.Session{
				DisplayStatus:    pb.DisplayStatus_DISPLAY_STATUS_PASSING,
				DisplayLabel:     "✓ passing",
				DisplayIntent:    pb.DisplayIntent_DISPLAY_INTENT_SUCCESS,
				IsWaitingDemoted: true,
			}
		}, func(s *pb.Session) bool {
			return s.GetDisplayLabel() == displaystatus.WaitingLabel &&
				s.GetDisplayIntent() == pb.DisplayIntent_DISPLAY_INTENT_INFO &&
				s.GetDisplaySpinner() &&
				s.GetIsWaitingDemoted()
		})
	case NeedsHumanWaitDemotionChange:
		return sessionProbes(demotedNeedsHumanSession, func(s *pb.Session) bool {
			return s.GetDisplayLabel() == displaystatus.WaitingLabel &&
				s.GetDisplayIntent() == pb.DisplayIntent_DISPLAY_INTENT_INFO &&
				s.GetDisplaySpinner() &&
				s.GetIsWaitingDemoted()
		})
	case WorkingOverWaitingChange:
		probes := sessionProbes(workingOverWaitingSession, func(s *pb.Session) bool {
			return s.GetDisplayLabel() == displaystatus.WaitingLabel && !s.GetIsWorkingOverWaiting()
		})
		return append(probes, statusProbes(
			pb.ChatStatus_CHAT_STATUS_WORKING,
			"callback",
			func(status pb.ChatStatus, waitingReason string) bool {
				return status == pb.ChatStatus_CHAT_STATUS_WAITING && waitingReason == "callback"
			},
		)...)
	case VerifyParkSplitChange:
		return sessionProbes(func() *pb.Session { return parkSplitSession(displaystatus.BlockedLabel) }, func(s *pb.Session) bool {
			return s.GetDisplayLabel() == displaystatus.NeedsHumanLabel &&
				s.GetDisplayIntent() == pb.DisplayIntent_DISPLAY_INTENT_WARNING
		})
	case ReadyDisplayLabelChange:
		return sessionProbes(func() *pb.Session {
			return &pb.Session{DisplayLabel: displaystatus.ReadyLabel, DisplayStatus: pb.DisplayStatus_DISPLAY_STATUS_PASSING, DisplayIntent: pb.DisplayIntent_DISPLAY_INTENT_SUCCESS, HasBuildReceipt: true}
		}, func(s *pb.Session) bool { return s.GetDisplayLabel() == "✓ passing" && s.GetHasBuildReceipt() })
	case VerifyDisplayStatusChange:
		verifySession := func() *pb.Session {
			return &pb.Session{
				State:         pb.SessionState_SESSION_STATE_AWAITING_CHECKS,
				DisplayStatus: pb.DisplayStatus_DISPLAY_STATUS_NEEDS_HUMAN,
				DisplayLabel:  displaystatus.NeedsHumanLabel,
				DisplayIntent: pb.DisplayIntent_DISPLAY_INTENT_WARNING,
				MergeBlock:    &pb.MergeBlock{Gate: pb.MergeBlock_GATE_PENDING, DisplayStatus: pb.DisplayStatus_DISPLAY_STATUS_NEEDS_HUMAN},
				AttentionStatus: &pb.AttentionStatus{
					NeedsAttention: true,
					Reason:         pb.AttentionReason_ATTENTION_REASON_AWAITING_HUMAN_INPUT,
				},
			}
		}
		downconverted := func(s *pb.Session) bool {
			return s.GetDisplayStatus() == pb.DisplayStatus_DISPLAY_STATUS_CHECKING &&
				s.GetMergeBlock().GetDisplayStatus() == pb.DisplayStatus_DISPLAY_STATUS_CHECKING &&
				s.GetDisplayLabel() == "checking" &&
				s.GetAttentionStatus() == nil
		}
		return append([]responseProbe{{
			procedure: bossanovav1connect.OrchestratorServiceProxyCreateSessionProcedure,
			build: func() any {
				return &pb.ProxyCreateSessionResponse{
					Body: &pb.ProxyCreateSessionResponse_Created{Created: verifySession()},
				}
			},
			mutated: func(msg any) bool {
				body := msg.(*pb.ProxyCreateSessionResponse).GetBody().(*pb.ProxyCreateSessionResponse_Created)
				return downconverted(body.Created)
			},
		}}, sessionProbes(verifySession, downconverted)...)
	case DeadBootstrapAttentionChange:
		return sessionProbes(deadBootstrapSession, func(s *pb.Session) bool {
			return slices.Contains(s.GetAttention().GetActions(), pb.AttentionAction_ATTENTION_ACTION_OPEN_CHAT)
		})
	case WaitingForVerifyLabelChange:
		return sessionProbes(func() *pb.Session {
			s := waitingForVerifySession()
			s.Attention.ProgressLabel = "waiting for verify"
			return s
		}, func(s *pb.Session) bool {
			return s.GetAttention().GetProgressLabel() == "stopped"
		})
	case VerifyHoldLabelChange:
		return sessionProbes(func() *pb.Session {
			s := waitingForVerifySession()
			s.Attention.ProgressLabel = "needs In Review"
			return s
		}, func(s *pb.Session) bool {
			return s.GetAttention().GetProgressLabel() == "outside verify: ticket not in review"
		})
	case VerifyAdmissionLabelChange:
		return sessionProbes(func() *pb.Session {
			s := waitingForVerifySession()
			s.Attention.ProgressLabel = "outside verify: ticket not in review"
			return s
		}, func(s *pb.Session) bool {
			return s.GetAttention().GetProgressLabel() == waitingForVerifySession().GetAttention().GetProgressLabel()
		})
	case StateEndingErroredIntentChange:
		return sessionProbes(func() *pb.Session {
			return &pb.Session{State: pb.SessionState_SESSION_STATE_BLOCKED, DisplayLabel: "merging", DisplayIntent: pb.DisplayIntent_DISPLAY_INTENT_INFO, DisplaySpinner: true}
		}, func(s *pb.Session) bool { return s.GetDisplayIntent() == pb.DisplayIntent_DISPLAY_INTENT_DANGER })
	case ShortWaitLabelChange:
		return sessionProbes(waitingForVerifySession, func(s *pb.Session) bool {
			return s.GetAttention().GetProgressLabel() == "waiting for verify"
		})
	case RunBlockedLabelChange:
		return sessionProbes(runBlockedSession, func(s *pb.Session) bool {
			return s.GetAttention().GetSentence() == "Run blocked: run blocked: MAD-1751 implemented"
		})
	case ParkMergeAttentionChange:
		return sessionProbes(signOffParkSession, func(s *pb.Session) bool {
			return slices.Contains(s.GetAttention().GetActions(), pb.AttentionAction_ATTENTION_ACTION_APPROVE) &&
				!slices.Contains(s.GetAttention().GetActions(), pb.AttentionAction_ATTENTION_ACTION_MERGE)
		})
	case NoVerifyStageMergeAttentionChange:
		return sessionProbes(noVerifyStageMergeSession, func(s *pb.Session) bool {
			return s.GetAttention().GetKind() == pb.AttentionKind_ATTENTION_KIND_REVIEW
		})
	case ProofAttentionChange:
		return sessionProbes(func() *pb.Session {
			return &pb.Session{Attention: &pb.SessionAttention{ConfidenceLevel: pb.ConfidenceLevel_CONFIDENCE_LEVEL_MODERATE, Asks: []string{"Migrations"}, ProofUrl: "https://proof.test/page", LoweredBy: []string{"Needs review"}, EvidenceUrl: "https://video.test/clip", Actions: []pb.AttentionAction{pb.AttentionAction_ATTENTION_ACTION_PROOF}}}
		}, func(s *pb.Session) bool {
			a := s.GetAttention()
			return a.GetConfidenceLevel() == pb.ConfidenceLevel_CONFIDENCE_LEVEL_UNSPECIFIED && len(a.GetAsks()) == 0 && a.GetProofUrl() == "" && len(a.GetLoweredBy()) == 0 && slices.Equal(a.GetActions(), []pb.AttentionAction{pb.AttentionAction_ATTENTION_ACTION_VIDEO})
		})
	case CandidateHoldLabelChange:
		return sessionProbes(func() *pb.Session {
			return &pb.Session{Attention: &pb.SessionAttention{Kind: pb.AttentionKind_ATTENTION_KIND_IN_PROGRESS, ProgressLabel: "CI red to verify", StatusPhrase: "CI red to verify"}}
		}, func(s *pb.Session) bool {
			a := s.GetAttention()
			return a.GetProgressLabel() == "queued" && a.GetStatusPhrase() == "queued"
		})
	case StatusPhraseChange:
		return sessionProbes(func() *pb.Session {
			return &pb.Session{Attention: &pb.SessionAttention{Kind: pb.AttentionKind_ATTENTION_KIND_IN_PROGRESS, ProgressLabel: "repairing", StatusPhrase: "repairing 1 P2", StatusDetail: "in a.go"}}
		}, func(s *pb.Session) bool {
			a := s.GetAttention()
			return a.GetStatusPhrase() == "" && a.GetStatusDetail() == "" && a.GetProgressLabel() == "repairing"
		})
	case ParkVerdictSentenceChange:
		return sessionProbes(noReceiptParkSession, func(s *pb.Session) bool {
			return s.GetAttention().GetSentence() == "No review of the latest commit" && s.GetAttention().GetParkLabel() == ""
		})
	case FactoryReviewParkSentenceChange:
		return sessionProbes(func() *pb.Session { return downconvertParkVerdictSentence(noReceiptParkSession()) }, func(s *pb.Session) bool {
			return s.GetAttention().GetSentence() == "Built by hand, no factory review"
		})
	case VerifiedNotMergedChange:
		return sessionProbes(func() *pb.Session {
			return sinceSession(sinceShape{}, verifiedNotMergedInput(true, pb.ChatStatus_CHAT_STATUS_IDLE, ""))
		}, func(s *pb.Session) bool {
			return s.GetAttention().GetKind() == pb.AttentionKind_ATTENTION_KIND_IN_PROGRESS
		})
	case ResumeGaveUpSentenceChange:
		return sessionProbes(resumeGaveUpSession, func(s *pb.Session) bool {
			return s.GetAttention().GetSentence() == resumeGaveUpOldSentence
		})
	case EndedBlockHintChange:
		return sessionProbes(endedBlockSession, func(s *pb.Session) bool {
			return s.GetAttentionStatus().GetReason() == pb.AttentionReason_ATTENTION_REASON_BLOCKED_MAX_ATTEMPTS
		})
	case ParkSinceChange:
		return sessionProbes(func() *pb.Session {
			return sinceSession(sinceShape{}, parkInput(false, "human-review:ui"))
		}, func(s *pb.Session) bool {
			return s.GetAttention().GetSince().AsTime().Equal(sinceStateEntered)
		})
	case ReviewOnlyParkChange:
		return sessionProbes(func() *pb.Session {
			return reviewOnlyParkSession("ui+unproven", "human-review:ui", "human-review:unproven")
		}, func(s *pb.Session) bool {
			return s.GetAttention().GetKind() == pb.AttentionKind_ATTENTION_KIND_FIX && s.GetDisplayLabel() == displaystatus.BlockedLabel
		})
	case UnverifiedMergeAttentionChange:
		return sessionProbes(unverifiedMergeSession, func(s *pb.Session) bool {
			return s.GetAttention().GetKind() == pb.AttentionKind_ATTENTION_KIND_MERGE
		})
	case BlockedParkAttentionChange:
		return sessionProbes(blockedParkSession, func(s *pb.Session) bool {
			return s.GetAttention().GetKind() == pb.AttentionKind_ATTENTION_KIND_REVIEW &&
				slices.Contains(s.GetAttention().GetActions(), pb.AttentionAction_ATTENTION_ACTION_APPROVE)
		})
	case ResumeAttentionActionsChange:
		return sessionProbes(func() *pb.Session {
			return &pb.Session{Attention: &pb.SessionAttention{Kind: pb.AttentionKind_ATTENTION_KIND_FIX}}
		}, func(s *pb.Session) bool {
			for _, a := range s.GetAttention().GetActions() {
				if a == pb.AttentionAction_ATTENTION_ACTION_RESUME {
					return true
				}
			}
			return false
		})
	case SessionAttentionChange:
		cleared := func(s *pb.Session) bool { return s.GetAttention() == nil }
		return append([]responseProbe{{
			procedure: bossanovav1connect.OrchestratorServiceProxyCreateSessionProcedure,
			build: func() any {
				return &pb.ProxyCreateSessionResponse{
					Body: &pb.ProxyCreateSessionResponse_Created{Created: attentionSession()},
				}
			},
			mutated: func(msg any) bool {
				return cleared(msg.(*pb.ProxyCreateSessionResponse).GetCreated())
			},
		}}, sessionProbes(attentionSession, cleared)...)
	case AcceptedInvitationResponseChange:
		return []responseProbe{{
			procedure: bossanovav1connect.OrchestratorServiceListOrganizationMembersProcedure,
			build: func() any {
				return &pb.ListOrganizationMembersResponse{Members: []*pb.OrganizationMember{{UserId: "active"}, {IsInviteAccepted: true}}}
			},
			mutated: func(msg any) bool {
				return len(msg.(*pb.ListOrganizationMembersResponse).GetMembers()) == 1
			},
		}}
	case SealedOrganizationNotesChange:
		return sealedOrganizationNotesProbes()
	case DeviceJoinOrganizationOwnerChange:
		return []responseProbe{
			{
				procedure: bossanovav1connect.OrchestratorServiceListDeviceJoinRequestsProcedure,
				build: func() any {
					return &pb.ListDeviceJoinRequestsResponse{
						JoinRequests: []*pb.DeviceJoinRequest{
							{Id: "jr-own", IsOtherUser: false},
							{Id: "jr-other", IsOtherUser: true},
						},
					}
				},
				mutated: func(msg any) bool {
					return len(msg.(*pb.ListDeviceJoinRequestsResponse).GetJoinRequests()) == 1
				},
			},
			{
				procedure: bossanovav1connect.OrchestratorServiceListDaemonDeviceJoinRequestsProcedure,
				build: func() any {
					return &pb.ListDaemonDeviceJoinRequestsResponse{
						JoinRequests: []*pb.DeviceJoinRequest{
							{Id: "jr-own", IsOtherUser: false},
							{Id: "jr-other", IsOtherUser: true},
						},
					}
				},
				mutated: func(msg any) bool {
					return len(msg.(*pb.ListDaemonDeviceJoinRequestsResponse).GetJoinRequests()) == 1
				},
			},
		}
	default:
		return nil
	}
}

func sessionProbes(buildSession func() *pb.Session, mutated func(*pb.Session) bool) []responseProbe {
	var probes []responseProbe
	for _, procedure := range UnaryProceduresContainingCarrier(
		(&pb.Session{}).ProtoReflect().Descriptor().FullName(),
		"OrchestratorService",
	) {
		procedure := procedure
		probes = append(probes, responseProbe{
			procedure: procedure,
			build: func() any {
				msg, _ := sessionResponse(procedure, buildSession())
				return msg
			},
			mutated: func(msg any) bool {
				_, get := sessionResponse(procedure, nil)
				return mutated(get(msg))
			},
		})
	}
	return probes
}

func sessionResponse(procedure string, sess *pb.Session) (any, func(any) *pb.Session) {
	switch procedure {
	case bossanovav1connect.OrchestratorServiceProxyArchiveSessionProcedure:
		return &pb.ProxyArchiveSessionResponse{Session: sess}, func(msg any) *pb.Session { return msg.(*pb.ProxyArchiveSessionResponse).GetSession() }
	case bossanovav1connect.OrchestratorServiceProxyCloseSessionProcedure:
		return &pb.ProxyCloseSessionResponse{Session: sess}, func(msg any) *pb.Session { return msg.(*pb.ProxyCloseSessionResponse).GetSession() }
	case bossanovav1connect.OrchestratorServiceProxyGetSessionProcedure:
		return &pb.ProxyGetSessionResponse{Session: sess}, func(msg any) *pb.Session { return msg.(*pb.ProxyGetSessionResponse).GetSession() }
	case bossanovav1connect.OrchestratorServiceProxyMoveSessionProcedure:
		return &pb.ProxyMoveSessionResponse{Session: sess}, func(msg any) *pb.Session { return msg.(*pb.ProxyMoveSessionResponse).GetSession() }
	case bossanovav1connect.OrchestratorServiceProxyDismissSessionAlertProcedure:
		return &pb.ProxyDismissSessionAlertResponse{Session: sess}, func(msg any) *pb.Session { return msg.(*pb.ProxyDismissSessionAlertResponse).GetSession() }
	case bossanovav1connect.OrchestratorServiceProxyResumeSessionRunProcedure:
		return &pb.ProxyResumeSessionRunResponse{Session: sess}, func(msg any) *pb.Session { return msg.(*pb.ProxyResumeSessionRunResponse).GetSession() }
	case bossanovav1connect.OrchestratorServiceProxyOperatorMergeSessionProcedure:
		return &pb.ProxyOperatorMergeSessionResponse{Session: sess}, func(msg any) *pb.Session { return msg.(*pb.ProxyOperatorMergeSessionResponse).GetSession() }
	case bossanovav1connect.OrchestratorServiceProxyLinkSessionPRProcedure:
		return &pb.ProxyLinkSessionPRResponse{Session: sess}, func(msg any) *pb.Session { return msg.(*pb.ProxyLinkSessionPRResponse).GetSession() }
	case bossanovav1connect.OrchestratorServiceProxyListReviewQueueProcedure:
		return &pb.ProxyListReviewQueueResponse{Rows: []*pb.ReviewQueueRow{{Session: sess}}}, func(msg any) *pb.Session {
			return msg.(*pb.ProxyListReviewQueueResponse).GetRows()[0].GetSession()
		}
	case bossanovav1connect.OrchestratorServiceProxyListSessionsProcedure:
		return &pb.ProxyListSessionsResponse{Sessions: []*pb.Session{sess}}, func(msg any) *pb.Session { return msg.(*pb.ProxyListSessionsResponse).GetSessions()[0] }
	case bossanovav1connect.OrchestratorServiceProxyListSessionsAcrossOrganizationsProcedure:
		//nolint:staticcheck // Coverage must keep exercising the deprecated wire response.
		return &pb.ProxyListSessionsAcrossOrganizationsResponse{Sessions: []*pb.Session{sess}}, func(msg any) *pb.Session {
			//nolint:staticcheck // Coverage must keep exercising the deprecated wire response.
			return msg.(*pb.ProxyListSessionsAcrossOrganizationsResponse).GetSessions()[0]
		}
	case bossanovav1connect.OrchestratorServiceProxyMergeSessionProcedure:
		return &pb.ProxyMergeSessionResponse{Session: sess}, func(msg any) *pb.Session { return msg.(*pb.ProxyMergeSessionResponse).GetSession() }
	case bossanovav1connect.OrchestratorServiceProxyPauseSessionProcedure:
		return &pb.ProxyPauseSessionResponse{Session: sess}, func(msg any) *pb.Session { return msg.(*pb.ProxyPauseSessionResponse).GetSession() }
	case bossanovav1connect.OrchestratorServiceProxyResumeSessionProcedure:
		return &pb.ProxyResumeSessionResponse{Session: sess}, func(msg any) *pb.Session { return msg.(*pb.ProxyResumeSessionResponse).GetSession() }
	case bossanovav1connect.OrchestratorServiceProxyResurrectSessionProcedure:
		return &pb.ProxyResurrectSessionResponse{Session: sess}, func(msg any) *pb.Session { return msg.(*pb.ProxyResurrectSessionResponse).GetSession() }
	case bossanovav1connect.OrchestratorServiceProxyRetrySessionProcedure:
		return &pb.ProxyRetrySessionResponse{Session: sess}, func(msg any) *pb.Session { return msg.(*pb.ProxyRetrySessionResponse).GetSession() }
	case bossanovav1connect.OrchestratorServiceProxyRunCronJobNowProcedure:
		return &pb.ProxyRunCronJobNowResponse{Session: sess}, func(msg any) *pb.Session { return msg.(*pb.ProxyRunCronJobNowResponse).GetSession() }
	case bossanovav1connect.OrchestratorServiceProxySetSessionLabelsProcedure:
		return &pb.ProxySetSessionLabelsResponse{Session: sess}, func(msg any) *pb.Session { return msg.(*pb.ProxySetSessionLabelsResponse).GetSession() }
	case bossanovav1connect.OrchestratorServiceProxyStopSessionProcedure:
		return &pb.ProxyStopSessionResponse{Session: sess}, func(msg any) *pb.Session { return msg.(*pb.ProxyStopSessionResponse).GetSession() }
	case bossanovav1connect.OrchestratorServiceProxyUpdateSessionProcedure:
		return &pb.ProxyUpdateSessionResponse{Session: sess}, func(msg any) *pb.Session { return msg.(*pb.ProxyUpdateSessionResponse).GetSession() }
	case bossanovav1connect.OrchestratorServiceTransferSessionProcedure:
		return &pb.TransferSessionResponse{Session: sess}, func(msg any) *pb.Session { return msg.(*pb.TransferSessionResponse).GetSession() }
	default:
		panic("unhandled session procedure: " + procedure)
	}
}

func statusProbes(status pb.ChatStatus, waitingReason string, mutated func(pb.ChatStatus, string) bool) []responseProbe {
	procedures := append(
		UnaryProceduresContainingCarrier((&pb.ChatStatusEntry{}).ProtoReflect().Descriptor().FullName(), "OrchestratorService", "DaemonService"),
		UnaryProceduresContainingCarrier((&pb.SessionStatusEntry{}).ProtoReflect().Descriptor().FullName(), "OrchestratorService", "DaemonService")...,
	)
	var probes []responseProbe
	for _, procedure := range procedures {
		procedure := procedure
		probes = append(probes, responseProbe{
			procedure: procedure,
			build: func() any {
				switch procedure {
				case bossanovav1connect.DaemonServiceGetChatStatusesProcedure:
					return &pb.GetChatStatusesResponse{Statuses: []*pb.ChatStatusEntry{{Status: status, WaitingReason: waitingReason}}}
				case bossanovav1connect.OrchestratorServiceProxyGetChatStatusesProcedure:
					return &pb.ProxyGetChatStatusesResponse{Statuses: []*pb.ChatStatusEntry{{Status: status, WaitingReason: waitingReason}}}
				case bossanovav1connect.DaemonServiceGetSessionStatusesProcedure:
					return &pb.GetSessionStatusesResponse{Statuses: []*pb.SessionStatusEntry{{Status: status, WaitingReason: waitingReason}}}
				case bossanovav1connect.OrchestratorServiceProxyGetSessionStatusesProcedure:
					return &pb.ProxyGetSessionStatusesResponse{Statuses: []*pb.SessionStatusEntry{{Status: status, WaitingReason: waitingReason}}}
				default:
					panic("unhandled status procedure: " + procedure)
				}
			},
			mutated: func(msg any) bool {
				switch m := msg.(type) {
				case *pb.GetChatStatusesResponse:
					return mutated(m.GetStatuses()[0].GetStatus(), m.GetStatuses()[0].GetWaitingReason())
				case *pb.ProxyGetChatStatusesResponse:
					return mutated(m.GetStatuses()[0].GetStatus(), m.GetStatuses()[0].GetWaitingReason())
				case *pb.GetSessionStatusesResponse:
					return mutated(m.GetStatuses()[0].GetStatus(), m.GetStatuses()[0].GetWaitingReason())
				case *pb.ProxyGetSessionStatusesResponse:
					return mutated(m.GetStatuses()[0].GetStatus(), m.GetStatuses()[0].GetWaitingReason())
				default:
					panic(fmt.Sprintf("unhandled status message: %T", msg))
				}
			},
		})
	}
	return probes
}

// abandonedCheckoutProbes derives its procedure list from the proto descriptors
// rather than hard-coding it, so a fourth response that starts carrying a
// CloudAccessStatus fails this test until AbandonedCheckoutStatusChange covers
// it too.
func abandonedCheckoutProbes() []responseProbe {
	var probes []responseProbe
	for _, procedure := range UnaryProceduresContainingCarrier(
		(&pb.CloudAccessStatus{}).ProtoReflect().Descriptor().FullName(),
		"OrchestratorService",
	) {
		procedure := procedure
		probes = append(probes, responseProbe{
			procedure: procedure,
			build: func() any {
				msg, _ := cloudAccessResponse(procedure, abandonedCheckoutStatus())
				return msg
			},
			mutated: func(msg any) bool {
				_, get := cloudAccessResponse(procedure, nil)
				st := get(msg)
				return st.GetState() == pb.CloudAccessState_CLOUD_ACCESS_STATE_PENDING_ENTITLEMENT_REFRESH &&
					st.GetMessage() == cloudActivatingMessage &&
					!st.GetCanCreateCheckout() &&
					st.GetCheckoutStarted() &&
					st.GetDenialReason() == cloudPendingEntitlementDenialReason
			},
		})
	}
	return probes
}

// cloudAccessOrganizationProbes derives its procedure list from the proto
// descriptors for the same reason abandonedCheckoutProbes does: a fourth response
// that starts carrying a CloudAccessStatus fails this test until
// CloudAccessOrganizationChange covers it too.
func cloudAccessOrganizationProbes() []responseProbe {
	var probes []responseProbe
	for _, procedure := range UnaryProceduresContainingCarrier(
		(&pb.CloudAccessStatus{}).ProtoReflect().Descriptor().FullName(),
		"OrchestratorService",
	) {
		procedure := procedure
		probes = append(probes, responseProbe{
			procedure: procedure,
			build: func() any {
				msg, _ := cloudAccessResponse(procedure, &pb.CloudAccessStatus{
					State:       pb.CloudAccessState_CLOUD_ACCESS_STATE_NEEDS_SUBSCRIPTION,
					WorkosOrgId: "org_01COVERAGE",
				})
				return msg
			},
			mutated: func(msg any) bool {
				_, get := cloudAccessResponse(procedure, nil)
				return get(msg).GetWorkosOrgId() == ""
			},
		})
	}
	return probes
}

func cloudAccessResponse(procedure string, st *pb.CloudAccessStatus) (any, func(any) *pb.CloudAccessStatus) {
	switch procedure {
	case bossanovav1connect.OrchestratorServiceGetCloudAccessStatusProcedure:
		return &pb.GetCloudAccessStatusResponse{Status: st}, func(msg any) *pb.CloudAccessStatus {
			return msg.(*pb.GetCloudAccessStatusResponse).GetStatus()
		}
	case bossanovav1connect.OrchestratorServiceCreateCheckoutSessionProcedure:
		return &pb.CreateCheckoutSessionResponse{Status: st}, func(msg any) *pb.CloudAccessStatus {
			return msg.(*pb.CreateCheckoutSessionResponse).GetStatus()
		}
	case bossanovav1connect.OrchestratorServiceRefreshCloudEntitlementsProcedure:
		return &pb.RefreshCloudEntitlementsResponse{Status: st}, func(msg any) *pb.CloudAccessStatus {
			return msg.(*pb.RefreshCloudEntitlementsResponse).GetStatus()
		}
	case bossanovav1connect.OrchestratorServiceTakeFreeClientPlaceProcedure:
		return &pb.TakeFreeClientPlaceResponse{Status: st}, func(msg any) *pb.CloudAccessStatus {
			return msg.(*pb.TakeFreeClientPlaceResponse).GetStatus()
		}
	case bossanovav1connect.OrchestratorServiceTakeFreeDaemonPlaceProcedure:
		return &pb.TakeFreeDaemonPlaceResponse{Status: st}, func(msg any) *pb.CloudAccessStatus {
			return msg.(*pb.TakeFreeDaemonPlaceResponse).GetStatus()
		}
	default:
		panic("apiversion: unhandled CloudAccessStatus carrier procedure " + procedure)
	}
}

// abandonedCheckoutStatus is the V20260904 shape for a Stripe Checkout session
// that was created and never completed.
func abandonedCheckoutStatus() *pb.CloudAccessStatus {
	return &pb.CloudAccessStatus{
		State:             pb.CloudAccessState_CLOUD_ACCESS_STATE_NEEDS_SUBSCRIPTION,
		Message:           "Checkout has not been completed. Resume checkout to activate Bossanova Cloud.",
		CanCreateCheckout: true,
		CheckoutStarted:   true,
		DenialReason:      "subscription_required",
	}
}

// sessionListRankOrderProbes covers the ONE carrier shape V20260915 reorders:
// the session list. It is deliberately NOT derived from the Session descriptor
// the way sessionProbes is — every Session-bearing response would be in that
// set, and this change targets only the two procedures that return a LIST whose
// order it changed. A derived list here would demand the transform re-sort
// single-session responses that have no order to restore.
func sessionListRankOrderProbes() []responseProbe {
	// Two ranked sessions that the CURRENT order puts first (rank ascending)
	// and the legacy order puts last (they are the oldest), so a probe can only
	// pass if the transform actually re-sorted.
	build := func() []*pb.Session {
		low, high := int64(100), int64(200)
		return []*pb.Session{
			{Id: "ranked-low", ListRank: &low, CreatedAt: timestamppb.New(time.Date(2026, time.January, 1, 0, 0, 0, 0, time.UTC))},
			{Id: "ranked-high", ListRank: &high, CreatedAt: timestamppb.New(time.Date(2026, time.January, 2, 0, 0, 0, 0, time.UTC))},
			{Id: "unranked", CreatedAt: timestamppb.New(time.Date(2026, time.January, 9, 0, 0, 0, 0, time.UTC))},
		}
	}
	legacyOrdered := func(sessions []*pb.Session) bool {
		if len(sessions) != 3 {
			return false
		}
		return sessions[0].GetId() == "unranked" &&
			sessions[1].GetId() == "ranked-high" &&
			sessions[2].GetId() == "ranked-low"
	}
	return []responseProbe{
		{
			procedure: bossanovav1connect.OrchestratorServiceProxyListSessionsProcedure,
			build:     func() any { return &pb.ProxyListSessionsResponse{Sessions: build()} },
			mutated: func(msg any) bool {
				return legacyOrdered(msg.(*pb.ProxyListSessionsResponse).GetSessions())
			},
		},
		{
			procedure: bossanovav1connect.OrchestratorServiceProxyListSessionsAcrossOrganizationsProcedure,
			build: func() any {
				//nolint:staticcheck // The deprecated RPC remains supported for pinned clients.
				return &pb.ProxyListSessionsAcrossOrganizationsResponse{Sessions: build()}
			},
			mutated: func(msg any) bool {
				//nolint:staticcheck // The deprecated RPC remains supported for pinned clients.
				return legacyOrdered(msg.(*pb.ProxyListSessionsAcrossOrganizationsResponse).GetSessions())
			},
		},
	}
}

func gateFailedProbes() []responseProbe {
	return []responseProbe{
		{
			procedure: bossanovav1connect.OrchestratorServiceProxyListCronJobsProcedure,
			build: func() any {
				return &pb.ProxyListCronJobsResponse{Jobs: []*pb.CronJobWithDaemon{{Job: gateFailedCronJob()}}}
			},
			mutated: func(msg any) bool {
				return msg.(*pb.ProxyListCronJobsResponse).GetJobs()[0].GetJob().GetLastRunOutcome() == cronOutcomeGated
			},
		},
		{
			procedure: bossanovav1connect.OrchestratorServiceProxyCreateCronJobProcedure,
			build:     func() any { return &pb.ProxyCreateCronJobResponse{Job: gateFailedCronJob()} },
			mutated: func(msg any) bool {
				return msg.(*pb.ProxyCreateCronJobResponse).GetJob().GetLastRunOutcome() == cronOutcomeGated
			},
		},
		{
			procedure: bossanovav1connect.OrchestratorServiceProxyUpdateCronJobProcedure,
			build:     func() any { return &pb.ProxyUpdateCronJobResponse{Job: gateFailedCronJob()} },
			mutated: func(msg any) bool {
				return msg.(*pb.ProxyUpdateCronJobResponse).GetJob().GetLastRunOutcome() == cronOutcomeGated
			},
		},
		{
			procedure: bossanovav1connect.OrchestratorServiceProxyGetCronJobProcedure,
			build:     func() any { return &pb.ProxyGetCronJobResponse{CronJob: gateFailedCronJob()} },
			mutated: func(msg any) bool {
				return msg.(*pb.ProxyGetCronJobResponse).GetCronJob().GetLastRunOutcome() == cronOutcomeGated
			},
		},
		{
			procedure: bossanovav1connect.OrchestratorServiceProxyRunCronJobNowProcedure,
			build:     func() any { return &pb.ProxyRunCronJobNowResponse{SkippedReason: cronOutcomeGateFailed} },
			mutated: func(msg any) bool {
				return msg.(*pb.ProxyRunCronJobNowResponse).GetSkippedReason() == cronOutcomeGated
			},
		},
	}
}

func gateFailedCronJob() *pb.CronJob {
	return &pb.CronJob{
		LastRunOutcome: cronOutcomeGateFailed,
		LastRunStatus:  pb.CronJobStatus_CRON_JOB_STATUS_FAILED,
	}
}

func draftPRFailureSession(reason string) *pb.Session {
	return &pb.Session{
		BlockedReason:  &reason,
		DisplayLabel:   "working",
		DisplayIntent:  pb.DisplayIntent_DISPLAY_INTENT_SUCCESS,
		DisplaySpinner: true,
	}
}

func draftPRFailureReasonForCoverage() string {
	return "draft PR creation failed: create draft PR: gh pr create: authentication required"
}

func procedureMethod(procedure string) string {
	_, method, ok := strings.Cut(strings.TrimPrefix(procedure, "/"), "/")
	if !ok {
		return procedure
	}
	return method
}

// accountProbes builds one coverage probe per OrchestratorService procedure that
// carries an Account, so a new account-bearing procedure cannot quietly escape a
// transform that targets the embedded AuthCheck.
//
// The list is DERIVED from the generated descriptors, exactly as sessionProbes
// and its siblings are, and that is load-bearing rather than stylistic. A
// hand-maintained list makes this gate structurally blind to the one defect it
// exists to catch: BOS-1175 shipped a down-convert covering four of the six
// carriers, and a hardcoded four-entry list here reported full coverage of it,
// because the probe set and the transform had drifted in the same direction. A
// derived list fails instead — which is what a gate is for.
func accountProbes(buildAccount func() *pb.AgentAccount, mutated func(*pb.AgentAccount) bool) []responseProbe {
	var probes []responseProbe
	for _, procedure := range UnaryProceduresContainingCarrier(
		(&pb.AgentAccount{}).ProtoReflect().Descriptor().FullName(),
		"OrchestratorService",
	) {
		procedure := procedure
		probes = append(probes, responseProbe{
			procedure: procedure,
			build: func() any {
				msg, _ := accountResponse(procedure, buildAccount())
				return msg
			},
			mutated: func(msg any) bool {
				_, get := accountResponse(procedure, nil)
				return mutated(get(msg))
			},
		})
	}
	return probes
}

func accountResponse(procedure string, acct *pb.AgentAccount) (any, func(any) *pb.AgentAccount) {
	switch procedure {
	case bossanovav1connect.OrchestratorServiceProxyListAgentAccountsProcedure:
		return &pb.ProxyListAgentAccountsResponse{Accounts: []*pb.AgentAccount{acct}}, func(msg any) *pb.AgentAccount {
			return msg.(*pb.ProxyListAgentAccountsResponse).GetAccounts()[0]
		}
	case bossanovav1connect.OrchestratorServiceProxyManageListAgentAccountsProcedure:
		return &pb.ProxyManageListAgentAccountsResponse{Accounts: []*pb.AgentAccount{acct}}, func(msg any) *pb.AgentAccount {
			return msg.(*pb.ProxyManageListAgentAccountsResponse).GetAccounts()[0]
		}
	case bossanovav1connect.OrchestratorServiceProxyAddAgentAccountProcedure:
		return &pb.ProxyAddAgentAccountResponse{Account: acct}, func(msg any) *pb.AgentAccount {
			return msg.(*pb.ProxyAddAgentAccountResponse).GetAccount()
		}
	case bossanovav1connect.OrchestratorServiceProxyRefreshAgentAccountProcedure:
		return &pb.ProxyRefreshAgentAccountResponse{Account: acct}, func(msg any) *pb.AgentAccount {
			return msg.(*pb.ProxyRefreshAgentAccountResponse).GetAccount()
		}
	case bossanovav1connect.OrchestratorServiceProxyUpdateAgentAccountProcedure:
		return &pb.ProxyUpdateAgentAccountResponse{Account: acct}, func(msg any) *pb.AgentAccount {
			return msg.(*pb.ProxyUpdateAgentAccountResponse).GetAccount()
		}
	case bossanovav1connect.OrchestratorServiceProxyTestAgentAccountProcedure:
		return &pb.ProxyTestAgentAccountResponse{Account: acct}, func(msg any) *pb.AgentAccount {
			return msg.(*pb.ProxyTestAgentAccountResponse).GetAccount()
		}
	default:
		panic("unhandled account procedure: " + procedure)
	}
}

// refreshChainUnprovenProbes covers every OrchestratorService procedure that can
// carry an Account, by DERIVING the set from the generated descriptors through
// accountProbes above rather than listing it by hand.
//
// The hand-maintained list this replaces was the same defect accountProbes's own
// comment describes: it reported full coverage from a literal set that could not
// notice a procedure added later. Deriving it means a new Account-bearing
// response fails here instead of silently serving an older client a value it was
// never built to read.
func refreshChainUnprovenProbes() []responseProbe {
	return accountProbes(
		func() *pb.AgentAccount {
			return &pb.AgentAccount{AuthCheck: &pb.AuthCheck{
				Outcome:      "refresh_chain_unproven",
				FailureClass: "refresh_not_observed",
			}}
		},
		func(a *pb.AgentAccount) bool {
			return a.GetAuthCheck().GetOutcome() == "healthy" &&
				a.GetAuthCheck().GetFailureClass() == ""
		},
	)
}

func sealedPersonalStoresProbes() []responseProbe {
	var probes []responseProbe
	for _, procedure := range UnaryProceduresContainingCarrier(
		(&pb.SavedView{}).ProtoReflect().Descriptor().FullName(),
		"OrchestratorService",
	) {
		procedure := procedure
		probes = append(probes, responseProbe{
			procedure: procedure,
			build: func() any {
				msg, _ := savedViewResponse(procedure, &pb.SavedView{
					Id:         "view-1",
					Name:       "stray",
					SealedBody: &pb.SealedBody{Ciphertext: []byte("ct")},
				})
				return msg
			},
			mutated: func(msg any) bool {
				_, get := savedViewResponse(procedure, nil)
				v := get(msg)
				return v.GetName() == "" && v.GetSealedBody() == nil
			},
		})
	}
	for _, procedure := range UnaryProceduresContainingCarrier(
		(&pb.UserPreferences{}).ProtoReflect().Descriptor().FullName(),
		"OrchestratorService",
	) {
		procedure := procedure
		probes = append(probes, responseProbe{
			procedure: procedure,
			build: func() any {
				msg, _ := userPreferencesResponse(procedure, &pb.UserPreferences{
					Theme:      pb.UserTheme_USER_THEME_DARK,
					SealedBody: &pb.SealedBody{Ciphertext: []byte("ct")},
				})
				return msg
			},
			mutated: func(msg any) bool {
				_, get := userPreferencesResponse(procedure, nil)
				p := get(msg)
				return p.GetTheme() == pb.UserTheme_USER_THEME_UNSPECIFIED && p.GetSealedBody() == nil
			},
		})
	}
	for _, procedure := range UnaryProceduresContainingCarrier(
		(&pb.SyncedAgentAccount{}).ProtoReflect().Descriptor().FullName(),
		"OrchestratorService",
	) {
		procedure := procedure
		probes = append(probes, responseProbe{
			procedure: procedure,
			build: func() any {
				msg, _ := syncedAgentAccountResponse(procedure, &pb.SyncedAgentAccount{
					Id:         "sync-1",
					Label:      "stray",
					SealedBody: &pb.SealedBody{Ciphertext: []byte("ct")},
					Members: []*pb.SyncedAgentAccountMember{{
						DaemonId:      "d1",
						ReportedLabel: "stray",
						SealedBody:    &pb.SealedBody{Ciphertext: []byte("m-ct")},
					}},
				})
				return msg
			},
			mutated: func(msg any) bool {
				_, get := syncedAgentAccountResponse(procedure, nil)
				a := get(msg)
				return a.GetLabel() == "" && a.GetSealedBody() == nil &&
					a.GetMembers()[0].GetReportedLabel() == "" && a.GetMembers()[0].GetSealedBody() == nil
			},
		})
	}
	for _, procedure := range UnaryProceduresContainingCarrier(
		(&pb.CredentialAgentAccount{}).ProtoReflect().Descriptor().FullName(),
		"OrchestratorService",
	) {
		procedure := procedure
		probes = append(probes, responseProbe{
			procedure: procedure,
			build: func() any {
				return &pb.ListCredentialAgentAccountsResponse{
					Accounts: []*pb.CredentialAgentAccount{{
						SyncedAgentAccountId: "sync-1",
						Label:                "stray",
						IsInScope:            true,
						SealedBody:           &pb.SealedBody{Ciphertext: []byte("ct")},
					}},
				}
			},
			mutated: func(msg any) bool {
				a := msg.(*pb.ListCredentialAgentAccountsResponse).GetAccounts()[0]
				return a.GetLabel() == "" && a.GetSealedBody() == nil && !a.GetIsInScope()
			},
		})
	}
	return append(probes, accountProbes(
		func() *pb.AgentAccount {
			return &pb.AgentAccount{
				Id:                      "acct-1",
				Label:                   "stray",
				SealedBody:              &pb.SealedBody{Ciphertext: []byte("ct")},
				SyncedLabelSealedBody:   &pb.SealedBody{Ciphertext: []byte("s-ct")},
				ReportedLabelSealedBody: &pb.SealedBody{Ciphertext: []byte("r-ct")},
			}
		},
		func(a *pb.AgentAccount) bool {
			return a.GetLabel() == "" && a.GetSealedBody() == nil &&
				a.GetSyncedLabelSealedBody() == nil && a.GetReportedLabelSealedBody() == nil
		},
	)...)
}

func savedViewResponse(procedure string, view *pb.SavedView) (any, func(any) *pb.SavedView) {
	switch procedure {
	case bossanovav1connect.OrchestratorServiceListSavedViewsProcedure:
		return &pb.ListSavedViewsResponse{Views: []*pb.SavedView{view}}, func(msg any) *pb.SavedView {
			return msg.(*pb.ListSavedViewsResponse).GetViews()[0]
		}
	case bossanovav1connect.OrchestratorServiceCreateSavedViewProcedure:
		return &pb.CreateSavedViewResponse{View: view}, func(msg any) *pb.SavedView {
			return msg.(*pb.CreateSavedViewResponse).GetView()
		}
	case bossanovav1connect.OrchestratorServiceUpdateSavedViewProcedure:
		return &pb.UpdateSavedViewResponse{View: view}, func(msg any) *pb.SavedView {
			return msg.(*pb.UpdateSavedViewResponse).GetView()
		}
	case bossanovav1connect.OrchestratorServiceReorderSavedViewsProcedure:
		return &pb.ReorderSavedViewsResponse{Views: []*pb.SavedView{view}}, func(msg any) *pb.SavedView {
			return msg.(*pb.ReorderSavedViewsResponse).GetViews()[0]
		}
	default:
		panic("unhandled saved view procedure: " + procedure)
	}
}

func userPreferencesResponse(procedure string, prefs *pb.UserPreferences) (any, func(any) *pb.UserPreferences) {
	switch procedure {
	case bossanovav1connect.OrchestratorServiceGetUserPreferencesProcedure:
		return &pb.GetUserPreferencesResponse{Preferences: prefs}, func(msg any) *pb.UserPreferences {
			return msg.(*pb.GetUserPreferencesResponse).GetPreferences()
		}
	case bossanovav1connect.OrchestratorServiceUpdateUserPreferencesProcedure:
		return &pb.UpdateUserPreferencesResponse{Preferences: prefs}, func(msg any) *pb.UserPreferences {
			return msg.(*pb.UpdateUserPreferencesResponse).GetPreferences()
		}
	default:
		panic("unhandled user preferences procedure: " + procedure)
	}
}

func syncedAgentAccountResponse(procedure string, acct *pb.SyncedAgentAccount) (any, func(any) *pb.SyncedAgentAccount) {
	switch procedure {
	case bossanovav1connect.OrchestratorServiceListSyncedAgentAccountsProcedure:
		return &pb.ListSyncedAgentAccountsResponse{Accounts: []*pb.SyncedAgentAccount{acct}}, func(msg any) *pb.SyncedAgentAccount {
			return msg.(*pb.ListSyncedAgentAccountsResponse).GetAccounts()[0]
		}
	case bossanovav1connect.OrchestratorServiceUpdateSyncedAgentAccountProcedure:
		return &pb.UpdateSyncedAgentAccountResponse{Account: acct}, func(msg any) *pb.SyncedAgentAccount {
			return msg.(*pb.UpdateSyncedAgentAccountResponse).GetAccount()
		}
	default:
		panic("unhandled synced agent account procedure: " + procedure)
	}
}

func sealedOrganizationNotesProbes() []responseProbe {
	var probes []responseProbe
	for _, procedure := range UnaryProceduresContainingCarrier(
		(&pb.OrganizationNote{}).ProtoReflect().Descriptor().FullName(),
		"OrchestratorService",
	) {
		procedure := procedure
		probes = append(probes, responseProbe{
			procedure: procedure,
			build: func() any {
				msg, _ := organizationNoteResponse(procedure, &pb.OrganizationNote{
					Id:         "note-1",
					Body:       "stray-body",
					Tags:       []string{"stray-tag"},
					SealedBody: &pb.SealedBody{Ciphertext: []byte("ct")},
					TagHashes:  []string{"369eff0889bfc6c6886065d0c3f4ca70b8c5c6eeb6c1a2d2e701dc0ece9fb821"},
				})
				return msg
			},
			mutated: func(msg any) bool {
				_, get := organizationNoteResponse(procedure, nil)
				n := get(msg)
				return n.GetBody() == "" && len(n.GetTags()) == 0 && n.GetSealedBody() == nil && len(n.GetTagHashes()) == 0
			},
		})
	}
	return probes
}

func organizationNoteResponse(procedure string, note *pb.OrganizationNote) (any, func(any) *pb.OrganizationNote) {
	switch procedure {
	case bossanovav1connect.OrchestratorServiceCreateOrganizationNoteProcedure:
		return &pb.CreateOrganizationNoteResponse{Note: note}, func(msg any) *pb.OrganizationNote {
			return msg.(*pb.CreateOrganizationNoteResponse).GetNote()
		}
	case bossanovav1connect.OrchestratorServiceGetOrganizationNoteProcedure:
		return &pb.GetOrganizationNoteResponse{Note: note}, func(msg any) *pb.OrganizationNote {
			return msg.(*pb.GetOrganizationNoteResponse).GetNote()
		}
	case bossanovav1connect.OrchestratorServiceListOrganizationNotesProcedure:
		return &pb.ListOrganizationNotesResponse{Notes: []*pb.OrganizationNote{note}}, func(msg any) *pb.OrganizationNote {
			return msg.(*pb.ListOrganizationNotesResponse).GetNotes()[0]
		}
	case bossanovav1connect.OrchestratorServiceUpdateOrganizationNoteProcedure:
		return &pb.UpdateOrganizationNoteResponse{Note: note}, func(msg any) *pb.OrganizationNote {
			return msg.(*pb.UpdateOrganizationNoteResponse).GetNote()
		}
	default:
		panic("unhandled organization note procedure: " + procedure)
	}
}
