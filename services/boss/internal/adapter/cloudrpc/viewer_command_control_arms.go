package cloudrpc

import (
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/kit/vcs"
	"google.golang.org/protobuf/proto"
)

func typedCommandBuilder[T proto.Message](fn func(T) *pb.OrchestratorCommand) commandBuilder {
	return func(msg proto.Message) (*pb.OrchestratorCommand, bool) {
		req, ok := msg.(T)
		if !ok || !req.ProtoReflect().IsValid() {
			return nil, false
		}
		return fn(req), true
	}
}

func buildStopSessionCommand(req *pb.ProxyStopSessionRequest) *pb.OrchestratorCommand {
	return &pb.OrchestratorCommand{Cmd: &pb.OrchestratorCommand_Stop{Stop: &pb.StopSessionCommand{
		SessionId: req.GetId(),
	}}}
}

func buildPauseSessionCommand(req *pb.ProxyPauseSessionRequest) *pb.OrchestratorCommand {
	return &pb.OrchestratorCommand{Cmd: &pb.OrchestratorCommand_Pause{Pause: &pb.PauseSessionCommand{
		SessionId: req.GetId(),
	}}}
}

func buildResumeSessionCommand(req *pb.ProxyResumeSessionRequest) *pb.OrchestratorCommand {
	return &pb.OrchestratorCommand{Cmd: &pb.OrchestratorCommand_Resume{Resume: &pb.ResumeSessionCommand{
		SessionId: req.GetId(),
	}}}
}

func buildMergeSessionCommand(req *pb.ProxyMergeSessionRequest) *pb.OrchestratorCommand {
	pin := req.GetExpectedHeadSha()
	if normalized, ok := vcs.NormalizeHeadSHA(pin); ok {
		pin = normalized
	}
	return &pb.OrchestratorCommand{Cmd: &pb.OrchestratorCommand_Merge{Merge: &pb.MergeSessionCommand{
		SessionId:       req.GetId(),
		ExpectedHeadSha: pin,
	}}}
}

func buildOperatorMergeSessionCommand(req *pb.ProxyOperatorMergeSessionRequest) *pb.OrchestratorCommand {
	return &pb.OrchestratorCommand{Cmd: &pb.OrchestratorCommand_OperatorMergeSession{OperatorMergeSession: &pb.OperatorMergeSessionCommand{
		SessionId:       req.GetId(),
		ExpectedHeadSha: req.GetExpectedHeadSha(),
		ShouldApprove:   req.GetShouldApprove(),
		Waives:          req.GetWaives(),
	}}}
}

func buildUpdateSessionCommand(req *pb.ProxyUpdateSessionRequest) *pb.OrchestratorCommand {
	return &pb.OrchestratorCommand{Cmd: &pb.OrchestratorCommand_UpdateSession{UpdateSession: &pb.UpdateSessionCommand{
		SessionId:       req.GetId(),
		Title:           req.Title,
		TrackerUrl:      req.TrackerUrl,
		TrackerId:       req.TrackerId,
		IsOrchestrator:  req.IsOrchestrator,
		StackOnPrNumber: req.StackOnPrNumber,
		ShouldFold:      req.GetShouldFold(),
		SameCode:        req.GetSameCode(),
	}}}
}

func buildCloseSessionCommand(req *pb.ProxyCloseSessionRequest) *pb.OrchestratorCommand {
	return &pb.OrchestratorCommand{Cmd: &pb.OrchestratorCommand_CloseSession{CloseSession: &pb.CloseSessionCommand{
		SessionId: req.GetId(),
	}}}
}

func buildResurrectSessionCommand(req *pb.ProxyResurrectSessionRequest) *pb.OrchestratorCommand {
	return &pb.OrchestratorCommand{Cmd: &pb.OrchestratorCommand_ResurrectSession{ResurrectSession: &pb.ResurrectSessionCommand{
		SessionId: req.GetId(),
	}}}
}

func buildRemoveSessionCommand(req *pb.ProxyRemoveSessionRequest) *pb.OrchestratorCommand {
	return &pb.OrchestratorCommand{Cmd: &pb.OrchestratorCommand_RemoveSession{RemoveSession: &pb.RemoveSessionCommand{
		SessionId:          req.GetId(),
		ShouldDiscardFiles: req.GetShouldDiscardFiles(),
	}}}
}

func buildRetrySessionCommand(req *pb.ProxyRetrySessionRequest) *pb.OrchestratorCommand {
	return &pb.OrchestratorCommand{Cmd: &pb.OrchestratorCommand_RetrySession{RetrySession: &pb.RetrySessionCommand{
		SessionId: req.GetId(),
	}}}
}

func buildLinkSessionPRCommand(req *pb.ProxyLinkSessionPRRequest) *pb.OrchestratorCommand {
	return &pb.OrchestratorCommand{Cmd: &pb.OrchestratorCommand_LinkSessionPr{LinkSessionPr: &pb.LinkSessionPRCommand{
		SessionId: req.GetId(),
		Pr:        req.GetPr(),
	}}}
}

func buildDismissSessionAlertCommand(req *pb.ProxyDismissSessionAlertRequest) *pb.OrchestratorCommand {
	return &pb.OrchestratorCommand{Cmd: &pb.OrchestratorCommand_DismissSessionAlert{DismissSessionAlert: &pb.DismissSessionAlertCommand{
		SessionId: req.GetId(),
		AlertKey:  req.GetAlertKey(),
	}}}
}

func buildResumeSessionRunCommand(req *pb.ProxyResumeSessionRunRequest) *pb.OrchestratorCommand {
	return &pb.OrchestratorCommand{Cmd: &pb.OrchestratorCommand_ResumeSessionRun{ResumeSessionRun: &pb.ResumeSessionRunCommand{
		SessionId: req.GetId(),
	}}}
}

func buildMarkDraftReadyCommand(req *pb.ProxyMarkDraftReadyRequest) *pb.OrchestratorCommand {
	return &pb.OrchestratorCommand{Cmd: &pb.OrchestratorCommand_MarkDraftReady{MarkDraftReady: &pb.MarkDraftReadyCommand{
		SessionId: req.GetId(),
	}}}
}

func buildDeleteChatCommand(req *pb.ProxyDeleteChatRequest) *pb.OrchestratorCommand {
	return &pb.OrchestratorCommand{Cmd: &pb.OrchestratorCommand_DeleteChat{DeleteChat: &pb.DeleteChatCommand{
		SessionId:      req.GetSessionId(),
		AgentSessionId: req.GetAgentSessionId(),
	}}}
}

func buildSwitchSessionAgentAccountCommand(req *pb.ProxySwitchSessionAgentAccountRequest) *pb.OrchestratorCommand {
	return &pb.OrchestratorCommand{Cmd: &pb.OrchestratorCommand_SwitchAccount{SwitchAccount: &pb.SwitchAgentAccountCommand{
		SessionId:         req.GetSessionId(),
		AgentSessionId:    req.GetAgentSessionId(),
		AccountId:         req.GetAccountId(),
		Force:             req.GetForce(),
		ContinueWithAgent: req.GetContinueWithAgent(),
	}}}
}

func buildRestoreChatCommand(req *pb.ProxyRestoreChatRequest) *pb.OrchestratorCommand {
	return &pb.OrchestratorCommand{Cmd: &pb.OrchestratorCommand_RestoreChat{RestoreChat: &pb.RestoreChatCommand{
		SessionId:      req.GetSessionId(),
		AgentSessionId: req.GetAgentSessionId(),
	}}}
}

func buildSetSessionLabelsCommand(req *pb.ProxySetSessionLabelsRequest) *pb.OrchestratorCommand {
	return &pb.OrchestratorCommand{Cmd: &pb.OrchestratorCommand_SetSessionLabels{SetSessionLabels: &pb.SetSessionLabelsCommand{
		SessionId: req.GetSessionId(),
		LabelIds:  req.GetLabelIds(),
	}}}
}

func buildGetSessionTimelineCommand(req *pb.ProxyGetSessionTimelineRequest) *pb.OrchestratorCommand {
	return &pb.OrchestratorCommand{Cmd: &pb.OrchestratorCommand_GetSessionTimeline{GetSessionTimeline: &pb.GetSessionTimelineCommand{
		SessionId: req.GetSessionId(),
	}}}
}

func buildAnswerHumanTaskCommand(req *pb.ProxyAnswerHumanTaskRequest) *pb.OrchestratorCommand {
	return &pb.OrchestratorCommand{Cmd: &pb.OrchestratorCommand_AnswerHumanTask{AnswerHumanTask: &pb.AnswerHumanTaskCommand{
		AgentSessionId: req.GetAgentSessionId(), HumanTaskId: req.GetHumanTaskId(),
		Answer: req.GetAnswer(), ConfidenceReason: req.GetConfidenceReason(), SealedBody: req.GetSealedBody(),
	}}}
}

func buildCancelHumanTaskCommand(req *pb.ProxyCancelHumanTaskRequest) *pb.OrchestratorCommand {
	return &pb.OrchestratorCommand{Cmd: &pb.OrchestratorCommand_CancelHumanTask{CancelHumanTask: &pb.CancelHumanTaskCommand{
		AgentSessionId: req.GetAgentSessionId(), HumanTaskId: req.GetHumanTaskId(),
	}}}
}

func buildAssignHumanTaskCommand(req *pb.ProxyAssignHumanTaskRequest) *pb.OrchestratorCommand {
	return &pb.OrchestratorCommand{Cmd: &pb.OrchestratorCommand_AssignHumanTask{AssignHumanTask: &pb.AssignHumanTaskCommand{
		AgentSessionId: req.GetAgentSessionId(), HumanTaskId: req.GetHumanTaskId(), Assignee: req.GetAssignee(),
	}}}
}

func buildWakeChatCommand(req *pb.ProxyWakeChatRequest) *pb.OrchestratorCommand {
	return &pb.OrchestratorCommand{Cmd: &pb.OrchestratorCommand_WakeChat{WakeChat: &pb.WakeChatCommand{
		AgentSessionId: req.GetAgentSessionId(),
		ForceFresh:     req.GetForceFresh(),
	}}}
}

func buildUpdateChatTitleCommand(req *pb.ProxyUpdateChatTitleRequest) *pb.OrchestratorCommand {
	return &pb.OrchestratorCommand{Cmd: &pb.OrchestratorCommand_UpdateChatTitle{UpdateChatTitle: &pb.UpdateChatTitleCommand{
		AgentSessionId: req.GetAgentSessionId(),
		Title:          req.GetTitle(),
	}}}
}

func buildUpdateRepoCommand(req *pb.ProxyUpdateRepoRequest) *pb.OrchestratorCommand {
	return &pb.OrchestratorCommand{Cmd: &pb.OrchestratorCommand_UpdateRepo{UpdateRepo: &pb.UpdateRepoCommand{
		RepoId:                            req.GetRepoId(),
		DisplayName:                       req.DisplayName,
		SetupScript:                       req.SetupScript,
		ServeScript:                       req.ServeScript,
		MergeStrategy:                     req.MergeStrategy,
		CanAutoMerge:                      req.CanAutoMerge,
		CanAutoMergeDependabot:            req.CanAutoMergeDependabot,
		CanAutoRepair:                     req.CanAutoRepair,
		ShouldArchiveSessionsAfterMerge:   req.ShouldArchiveSessionsAfterMerge,
		ShouldKeepBranchesCurrent:         req.ShouldKeepBranchesCurrent,
		CanAutoDeleteBranches:             req.CanAutoDeleteBranches,
		CanAutoRotate:                     req.CanAutoRotate,
		DefaultSubagentPool:               req.DefaultSubagentPool,
		SentryOrg:                         req.SentryOrg,
		LinearKey:                         req.LinearKey,
		SentryKey:                         req.SentryKey,
		ExpectedUpdatedAt:                 req.ExpectedUpdatedAt,
		ShouldArchiveSessionsAfterPrClose: req.ShouldArchiveSessionsAfterPrClose,
		ShouldArchiveIdleSessions:         req.ShouldArchiveIdleSessions,
		ShouldCopyEnvFiles:                req.ShouldCopyEnvFiles,
		ShouldStackSameCode:               req.ShouldStackSameCode,
		LookAfterPrs:                      req.LookAfterPrs,
		MergeRuleChange:                   req.MergeRuleChange,
	}}}
}

func buildRemoveRepoCommand(req *pb.ProxyRemoveRepoRequest) *pb.OrchestratorCommand {
	return &pb.OrchestratorCommand{Cmd: &pb.OrchestratorCommand_RemoveRepo{RemoveRepo: &pb.RemoveRepoCommand{
		RepoId:             req.GetRepoId(),
		ShouldDiscardFiles: req.GetShouldDiscardFiles(),
	}}}
}

func buildCreateSessionLabelCommand(req *pb.ProxyCreateSessionLabelRequest) *pb.OrchestratorCommand {
	return &pb.OrchestratorCommand{Cmd: &pb.OrchestratorCommand_CreateSessionLabel{CreateSessionLabel: &pb.CreateSessionLabelCommand{
		Name:        req.GetName(),
		Color:       req.GetColor(),
		Description: req.GetDescription(),
	}}}
}

func buildUpdateSessionLabelCommand(req *pb.ProxyUpdateSessionLabelRequest) *pb.OrchestratorCommand {
	return &pb.OrchestratorCommand{Cmd: &pb.OrchestratorCommand_UpdateSessionLabel{UpdateSessionLabel: &pb.UpdateSessionLabelCommand{
		Id:          req.GetId(),
		Name:        req.Name,
		Color:       req.Color,
		Description: req.Description,
	}}}
}

func buildDeleteSessionLabelCommand(req *pb.ProxyDeleteSessionLabelRequest) *pb.OrchestratorCommand {
	return &pb.OrchestratorCommand{Cmd: &pb.OrchestratorCommand_DeleteSessionLabel{DeleteSessionLabel: &pb.DeleteSessionLabelCommand{
		Id: req.GetId(),
	}}}
}

func buildEmptyTrashCommand(req *pb.ProxyEmptyTrashRequest) *pb.OrchestratorCommand {
	return &pb.OrchestratorCommand{Cmd: &pb.OrchestratorCommand_EmptyTrash{EmptyTrash: &pb.EmptyTrashCommand{
		OlderThan: req.OlderThan,
	}}}
}

func buildRunCronJobNowCommand(req *pb.ProxyRunCronJobNowRequest) *pb.OrchestratorCommand {
	return &pb.OrchestratorCommand{Cmd: &pb.OrchestratorCommand_RunCronJobNow{RunCronJobNow: &pb.RunCronJobNowCommand{
		Id: req.GetId(),
	}}}
}

func buildDeleteCronJobCommand(req *pb.ProxyDeleteCronJobRequest) *pb.OrchestratorCommand {
	return &pb.OrchestratorCommand{Cmd: &pb.OrchestratorCommand_DeleteCronJob{DeleteCronJob: &pb.DeleteCronJobCommand{
		Id: req.GetId(),
	}}}
}

func buildDeleteNoteCommand(req *pb.ProxyDeleteNoteRequest) *pb.OrchestratorCommand {
	return &pb.OrchestratorCommand{Cmd: &pb.OrchestratorCommand_DeleteNote{DeleteNote: &pb.DeleteNoteCommand{
		Id: req.GetId(),
	}}}
}

func buildCreateGitHubCallbackCommand(req *pb.ProxyCreateGitHubCallbackRequest) *pb.OrchestratorCommand {
	return &pb.OrchestratorCommand{Cmd: &pb.OrchestratorCommand_CreateGithubCallback{CreateGithubCallback: &pb.CreateGitHubCallbackCommand{
		GroupId:                 req.GroupId,
		TargetChatId:            req.GetTargetChatId(),
		RepoOwner:               req.GetRepoOwner(),
		RepoName:                req.GetRepoName(),
		PrNumber:                req.GetPrNumber(),
		Trigger:                 req.GetTrigger(),
		Message:                 req.GetMessage(),
		ExpiresAt:               req.ExpiresAt,
		ShouldRequireTransition: req.ShouldRequireTransition,
		IsIndependentWatch:      req.IsIndependentWatch,
	}}}
}

func buildDeleteGitHubCallbackCommand(req *pb.ProxyDeleteGitHubCallbackRequest) *pb.OrchestratorCommand {
	expectTargetChatID := req.GetTargetChatId()
	if req.ExpectTargetChatId != nil {
		expectTargetChatID = req.GetExpectTargetChatId()
	}
	return &pb.OrchestratorCommand{Cmd: &pb.OrchestratorCommand_DeleteGithubCallback{DeleteGithubCallback: &pb.DeleteGitHubCallbackCommand{
		Id:                 req.GetId(),
		ExpectTargetChatId: &expectTargetChatID,
	}}}
}

func buildReportChatStatusCommand(req *pb.ProxyReportChatStatusRequest) *pb.OrchestratorCommand {
	return &pb.OrchestratorCommand{Cmd: &pb.OrchestratorCommand_ReportChatStatus{ReportChatStatus: &pb.ReportChatStatusCommand{
		Reports: req.GetReports(),
	}}}
}
