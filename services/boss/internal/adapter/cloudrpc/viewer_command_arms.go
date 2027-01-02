package cloudrpc

import (
	"strings"

	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/gen/bossanova/v1/bossanovav1connect"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
)

type commandBuilder func(proto.Message) (*pb.OrchestratorCommand, bool)

const (
	unsignedObserveRPC   = "observe or cloud-read RPC"
	unsignedNotSentByCLI = "not sent by the CLI"
)

type viewerCommandDecision struct {
	arm              protoreflect.Name
	builder          commandBuilder
	target           targetResolver
	fleetPairs       bool
	refuseUnresolved bool
	unsignedReason   string
}

var viewerCommandDecisions = map[string]viewerCommandDecision{
	bossanovav1connect.OrchestratorServiceProxySendChatMessageProcedure:     {arm: "send_chat_message", builder: buildSendChatMessageCommand, target: targetSendChatMessage},
	bossanovav1connect.OrchestratorServiceProxyGetChatTranscriptProcedure:   {arm: "get_chat_transcript", builder: buildGetChatTranscriptCommand, target: targetSessionOrChat[*pb.ProxyGetChatTranscriptRequest]()},
	bossanovav1connect.OrchestratorServiceProxyCreateCronJobProcedure:       {arm: "create_cron_job", builder: buildCreateCronJobCommand, target: targetDaemonByField[*pb.ProxyCreateCronJobRequest]()},
	bossanovav1connect.OrchestratorServiceProxyUpdateCronJobProcedure:       {arm: "update_cron_job", builder: buildUpdateCronJobCommand, target: targetCronJob[*pb.ProxyUpdateCronJobRequest](), fleetPairs: true},
	bossanovav1connect.OrchestratorServiceProxyListCronJobsProcedure:        {arm: "list_cron_jobs", builder: buildListCronJobsCommand, fleetPairs: true},
	bossanovav1connect.OrchestratorServiceProxyGetCronJobProcedure:          {arm: "get_cron_job", builder: buildGetCronJobCommand, fleetPairs: true},
	bossanovav1connect.OrchestratorServiceProxyGetNoteProcedure:             {arm: "get_note", builder: buildGetNoteCommand, target: targetRepoByField[*pb.ProxyGetNoteRequest](), fleetPairs: true},
	bossanovav1connect.OrchestratorServiceProxyListNotesProcedure:           {arm: "list_notes", builder: buildListNotesCommand, target: targetListNotes, fleetPairs: true},
	bossanovav1connect.OrchestratorServiceProxyCreateNoteProcedure:          {arm: "create_note", builder: buildCreateNoteCommand, target: targetRepoByField[*pb.ProxyCreateNoteRequest](), fleetPairs: true},
	bossanovav1connect.OrchestratorServiceProxyUpdateNoteProcedure:          {arm: "update_note", builder: buildUpdateNoteCommand, target: targetRepoByField[*pb.ProxyUpdateNoteRequest](), fleetPairs: true},
	bossanovav1connect.OrchestratorServiceProxyListGitHubCallbacksProcedure: {arm: "list_github_callbacks", builder: buildListGitHubCallbacksCommand, target: targetChatByTargetField[*pb.ProxyListGitHubCallbacksRequest](), fleetPairs: true},

	bossanovav1connect.OrchestratorServiceProxyStopSessionProcedure:          {arm: "stop", builder: typedCommandBuilder(buildStopSessionCommand), target: targetSessionByID[*pb.ProxyStopSessionRequest](), refuseUnresolved: true},
	bossanovav1connect.OrchestratorServiceProxyPauseSessionProcedure:         {arm: "pause", builder: typedCommandBuilder(buildPauseSessionCommand), target: targetSessionByID[*pb.ProxyPauseSessionRequest](), refuseUnresolved: true},
	bossanovav1connect.OrchestratorServiceProxyResumeSessionProcedure:        {arm: "resume", builder: typedCommandBuilder(buildResumeSessionCommand), target: targetSessionByID[*pb.ProxyResumeSessionRequest](), refuseUnresolved: true},
	bossanovav1connect.OrchestratorServiceProxyMergeSessionProcedure:         {arm: "merge", builder: typedCommandBuilder(buildMergeSessionCommand), target: targetSessionByID[*pb.ProxyMergeSessionRequest](), refuseUnresolved: true},
	bossanovav1connect.OrchestratorServiceProxyOperatorMergeSessionProcedure: {arm: "operator_merge_session", builder: typedCommandBuilder(buildOperatorMergeSessionCommand), target: targetSessionByID[*pb.ProxyOperatorMergeSessionRequest](), refuseUnresolved: true},
	bossanovav1connect.OrchestratorServiceProxyUpdateSessionProcedure:        {arm: "update_session", builder: typedCommandBuilder(buildUpdateSessionCommand), target: targetSessionByID[*pb.ProxyUpdateSessionRequest](), refuseUnresolved: true},
	bossanovav1connect.OrchestratorServiceProxyCloseSessionProcedure:         {arm: "close_session", builder: typedCommandBuilder(buildCloseSessionCommand), target: targetSessionByID[*pb.ProxyCloseSessionRequest](), refuseUnresolved: true},
	bossanovav1connect.OrchestratorServiceProxyResurrectSessionProcedure:     {arm: "resurrect_session", builder: typedCommandBuilder(buildResurrectSessionCommand), target: targetSessionByID[*pb.ProxyResurrectSessionRequest](), refuseUnresolved: true},
	bossanovav1connect.OrchestratorServiceProxyRemoveSessionProcedure:        {arm: "remove_session", builder: typedCommandBuilder(buildRemoveSessionCommand), target: targetSessionByID[*pb.ProxyRemoveSessionRequest](), refuseUnresolved: true},
	bossanovav1connect.OrchestratorServiceProxyRetrySessionProcedure:         {arm: "retry_session", builder: typedCommandBuilder(buildRetrySessionCommand), target: targetSessionByID[*pb.ProxyRetrySessionRequest](), refuseUnresolved: true},
	bossanovav1connect.OrchestratorServiceProxyLinkSessionPRProcedure:        {arm: "link_session_pr", builder: typedCommandBuilder(buildLinkSessionPRCommand), target: targetSessionByID[*pb.ProxyLinkSessionPRRequest](), refuseUnresolved: true},
	bossanovav1connect.OrchestratorServiceProxyDismissSessionAlertProcedure:  {arm: "dismiss_session_alert", builder: typedCommandBuilder(buildDismissSessionAlertCommand), target: targetSessionByID[*pb.ProxyDismissSessionAlertRequest](), refuseUnresolved: true},
	bossanovav1connect.OrchestratorServiceProxyResumeSessionRunProcedure:     {arm: "resume_session_run", builder: typedCommandBuilder(buildResumeSessionRunCommand), target: targetSessionByID[*pb.ProxyResumeSessionRunRequest](), refuseUnresolved: true},
	bossanovav1connect.OrchestratorServiceProxyMarkDraftReadyProcedure:       {arm: "mark_draft_ready", builder: typedCommandBuilder(buildMarkDraftReadyCommand), target: targetSessionByID[*pb.ProxyMarkDraftReadyRequest](), refuseUnresolved: true},

	bossanovav1connect.OrchestratorServiceProxyDeleteChatProcedure:                {arm: "delete_chat", builder: typedCommandBuilder(buildDeleteChatCommand), target: targetSessionOrChat[*pb.ProxyDeleteChatRequest](), refuseUnresolved: true},
	bossanovav1connect.OrchestratorServiceProxySwitchSessionAgentAccountProcedure: {arm: "switch_account", builder: typedCommandBuilder(buildSwitchSessionAgentAccountCommand), target: targetSessionOrChat[*pb.ProxySwitchSessionAgentAccountRequest](), refuseUnresolved: true},

	bossanovav1connect.OrchestratorServiceProxyRestoreChatProcedure:        {arm: "restore_chat", builder: typedCommandBuilder(buildRestoreChatCommand), target: targetSessionByField[*pb.ProxyRestoreChatRequest](), refuseUnresolved: true},
	bossanovav1connect.OrchestratorServiceProxySetSessionLabelsProcedure:   {arm: "set_session_labels", builder: typedCommandBuilder(buildSetSessionLabelsCommand), target: targetSessionByField[*pb.ProxySetSessionLabelsRequest](), refuseUnresolved: true},
	bossanovav1connect.OrchestratorServiceProxyGetSessionTimelineProcedure: {arm: "get_session_timeline", builder: typedCommandBuilder(buildGetSessionTimelineCommand), target: targetSessionByField[*pb.ProxyGetSessionTimelineRequest](), refuseUnresolved: true},

	bossanovav1connect.OrchestratorServiceProxyAnswerHumanTaskProcedure: {arm: "answer_human_task", builder: typedCommandBuilder(buildAnswerHumanTaskCommand), target: targetSessionByField[*pb.ProxyAnswerHumanTaskRequest](), refuseUnresolved: true},
	bossanovav1connect.OrchestratorServiceProxyCancelHumanTaskProcedure: {arm: "cancel_human_task", builder: typedCommandBuilder(buildCancelHumanTaskCommand), target: targetSessionByField[*pb.ProxyCancelHumanTaskRequest](), refuseUnresolved: true},
	bossanovav1connect.OrchestratorServiceProxyAssignHumanTaskProcedure: {arm: "assign_human_task", builder: typedCommandBuilder(buildAssignHumanTaskCommand), target: targetSessionByField[*pb.ProxyAssignHumanTaskRequest](), refuseUnresolved: true},
	bossanovav1connect.OrchestratorServiceProxyWakeChatProcedure:        {arm: "wake_chat", builder: typedCommandBuilder(buildWakeChatCommand), target: targetChatByField[*pb.ProxyWakeChatRequest](), refuseUnresolved: true},
	bossanovav1connect.OrchestratorServiceProxyUpdateChatTitleProcedure: {arm: "update_chat_title", builder: typedCommandBuilder(buildUpdateChatTitleCommand), target: targetChatByField[*pb.ProxyUpdateChatTitleRequest](), refuseUnresolved: true},

	bossanovav1connect.OrchestratorServiceProxyUpdateRepoProcedure:         {arm: "update_repo", builder: typedCommandBuilder(buildUpdateRepoCommand), target: targetDaemonByField[*pb.ProxyUpdateRepoRequest](), refuseUnresolved: true},
	bossanovav1connect.OrchestratorServiceProxyRemoveRepoProcedure:         {arm: "remove_repo", builder: typedCommandBuilder(buildRemoveRepoCommand), target: targetDaemonByField[*pb.ProxyRemoveRepoRequest](), refuseUnresolved: true},
	bossanovav1connect.OrchestratorServiceProxyCreateSessionLabelProcedure: {arm: "create_session_label", builder: typedCommandBuilder(buildCreateSessionLabelCommand), target: targetDaemonByField[*pb.ProxyCreateSessionLabelRequest](), refuseUnresolved: true},
	bossanovav1connect.OrchestratorServiceProxyUpdateSessionLabelProcedure: {arm: "update_session_label", builder: typedCommandBuilder(buildUpdateSessionLabelCommand), target: targetDaemonByField[*pb.ProxyUpdateSessionLabelRequest](), refuseUnresolved: true},
	bossanovav1connect.OrchestratorServiceProxyDeleteSessionLabelProcedure: {arm: "delete_session_label", builder: typedCommandBuilder(buildDeleteSessionLabelCommand), target: targetDaemonByField[*pb.ProxyDeleteSessionLabelRequest](), refuseUnresolved: true},
	bossanovav1connect.OrchestratorServiceProxyEmptyTrashProcedure:         {arm: "empty_trash", builder: typedCommandBuilder(buildEmptyTrashCommand), target: targetDaemonByField[*pb.ProxyEmptyTrashRequest](), refuseUnresolved: true},

	bossanovav1connect.OrchestratorServiceProxyRunCronJobNowProcedure: {arm: "run_cron_job_now", builder: typedCommandBuilder(buildRunCronJobNowCommand), target: targetCronJob[*pb.ProxyRunCronJobNowRequest](), refuseUnresolved: true},
	bossanovav1connect.OrchestratorServiceProxyDeleteCronJobProcedure: {arm: "delete_cron_job", builder: typedCommandBuilder(buildDeleteCronJobCommand), target: targetCronJob[*pb.ProxyDeleteCronJobRequest](), refuseUnresolved: true},

	bossanovav1connect.OrchestratorServiceProxyDeleteNoteProcedure:           {arm: "delete_note", builder: typedCommandBuilder(buildDeleteNoteCommand), target: targetRepoByField[*pb.ProxyDeleteNoteRequest](), refuseUnresolved: true},
	bossanovav1connect.OrchestratorServiceProxyCreateGitHubCallbackProcedure: {arm: "create_github_callback", builder: typedCommandBuilder(buildCreateGitHubCallbackCommand), target: targetChatByTargetField[*pb.ProxyCreateGitHubCallbackRequest](), refuseUnresolved: true},
	bossanovav1connect.OrchestratorServiceProxyDeleteGitHubCallbackProcedure: {arm: "delete_github_callback", builder: typedCommandBuilder(buildDeleteGitHubCallbackCommand), target: targetChatByTargetField[*pb.ProxyDeleteGitHubCallbackRequest](), refuseUnresolved: true},
	bossanovav1connect.OrchestratorServiceProxyReportChatStatusProcedure:     {arm: "report_chat_status", builder: typedCommandBuilder(buildReportChatStatusCommand), target: targetReportChatStatus, refuseUnresolved: true},

	bossanovav1connect.OrchestratorServiceProxyReadChatFileProcedure:          {arm: "read_chat_file", unsignedReason: unsignedNotSentByCLI},
	bossanovav1connect.OrchestratorServiceProxyCreateSessionProcedure:         {arm: "create_session", unsignedReason: unsignedNotSentByCLI},
	bossanovav1connect.OrchestratorServiceProxyArchiveSessionProcedure:        {arm: "archive", unsignedReason: unsignedNotSentByCLI},
	bossanovav1connect.OrchestratorServiceProxyRecordChatProcedure:            {arm: "record_chat", unsignedReason: unsignedNotSentByCLI},
	bossanovav1connect.OrchestratorServiceProxyAnswerChatQuestionProcedure:    {arm: "answer_chat_question", unsignedReason: unsignedNotSentByCLI},
	bossanovav1connect.OrchestratorServiceProxyStopChatProcedure:              {arm: "stop_chat", unsignedReason: unsignedNotSentByCLI},
	bossanovav1connect.OrchestratorServiceProxyWithdrawHeldReplyProcedure:     {arm: "withdraw_held_reply", unsignedReason: unsignedNotSentByCLI},
	bossanovav1connect.OrchestratorServiceProxyUpdateDaemonSettingsProcedure:  {arm: "update_daemon_settings", unsignedReason: unsignedNotSentByCLI},
	bossanovav1connect.OrchestratorServiceProxyAddAgentAccountProcedure:       {arm: "add_account", unsignedReason: unsignedNotSentByCLI},
	bossanovav1connect.OrchestratorServiceProxySaveAgentProcedure:             {arm: "save_agent", unsignedReason: unsignedNotSentByCLI},
	bossanovav1connect.OrchestratorServiceProxyRemoveAgentProcedure:           {arm: "remove_agent", unsignedReason: unsignedNotSentByCLI},
	bossanovav1connect.OrchestratorServiceProxyUpdateDaemonSoftwareProcedure:  {arm: "update_daemon_software", unsignedReason: unsignedNotSentByCLI},
	bossanovav1connect.OrchestratorServiceProxyRunMergeOrderProcedure:         {arm: "run_merge_order", unsignedReason: unsignedNotSentByCLI},
	bossanovav1connect.OrchestratorServiceProxyRestartDaemonProcedure:         {arm: "restart_daemon", unsignedReason: unsignedNotSentByCLI},
	bossanovav1connect.OrchestratorServiceProxyRefreshAgentAccountProcedure:   {arm: "refresh_account", unsignedReason: unsignedNotSentByCLI},
	bossanovav1connect.OrchestratorServiceProxyUpdateAgentAccountProcedure:    {arm: "update_account", unsignedReason: unsignedNotSentByCLI},
	bossanovav1connect.OrchestratorServiceProxyRemoveAgentAccountProcedure:    {arm: "remove_account", unsignedReason: unsignedNotSentByCLI},
	bossanovav1connect.OrchestratorServiceProxyTestAgentAccountProcedure:      {arm: "test_account", unsignedReason: unsignedNotSentByCLI},
	bossanovav1connect.OrchestratorServiceProxyMoveSessionProcedure:           {arm: "move_session", unsignedReason: unsignedNotSentByCLI},
	bossanovav1connect.OrchestratorServiceProxySendBackToRepairProcedure:      {arm: "send_back_to_repair", unsignedReason: unsignedNotSentByCLI},
	bossanovav1connect.OrchestratorServiceProxyStartSessionServeProcedure:     {arm: "start_session_serve", unsignedReason: unsignedNotSentByCLI},
	bossanovav1connect.OrchestratorServiceProxyStopSessionServeProcedure:      {arm: "stop_session_serve", unsignedReason: unsignedNotSentByCLI},
	bossanovav1connect.OrchestratorServiceProxyStartAgentSignInProcedure:      {arm: "start_agent_sign_in", unsignedReason: unsignedNotSentByCLI},
	bossanovav1connect.OrchestratorServiceProxySubmitAgentSignInCodeProcedure: {arm: "submit_agent_sign_in_code", unsignedReason: unsignedNotSentByCLI},
	bossanovav1connect.OrchestratorServiceProxyCancelAgentSignInProcedure:     {arm: "cancel_agent_sign_in", unsignedReason: unsignedNotSentByCLI},

	bossanovav1connect.OrchestratorServiceProxyStreamSessionsProcedure:                  {unsignedReason: unsignedObserveRPC},
	bossanovav1connect.OrchestratorServiceProxyListSessionsProcedure:                    {unsignedReason: unsignedObserveRPC},
	bossanovav1connect.OrchestratorServiceProxyListSessionsAcrossOrganizationsProcedure: {unsignedReason: unsignedObserveRPC},
	bossanovav1connect.OrchestratorServiceProxyGetSessionProcedure:                      {unsignedReason: unsignedObserveRPC},
	bossanovav1connect.OrchestratorServiceProxyListReviewQueueProcedure:                 {unsignedReason: unsignedObserveRPC},
	bossanovav1connect.OrchestratorServiceProxyAttachSessionProcedure:                   {arm: "attach", unsignedReason: unsignedObserveRPC},
	bossanovav1connect.OrchestratorServiceProxyListAgentAccountsProcedure:               {arm: "list_accounts", unsignedReason: unsignedObserveRPC},
	bossanovav1connect.OrchestratorServiceProxyListReposAggregatedProcedure:             {unsignedReason: unsignedObserveRPC},
	bossanovav1connect.OrchestratorServiceProxyListAgentsProcedure:                      {arm: "list_agents", unsignedReason: unsignedObserveRPC},
	bossanovav1connect.OrchestratorServiceProxyListAgentModelsProcedure:                 {arm: "list_agent_models", unsignedReason: unsignedObserveRPC},
	bossanovav1connect.OrchestratorServiceProxyGetDaemonSettingsProcedure:               {arm: "get_daemon_settings", unsignedReason: unsignedObserveRPC},
	bossanovav1connect.OrchestratorServiceProxyListAddableAgentsProcedure:               {arm: "list_addable_agents", unsignedReason: unsignedObserveRPC},
	bossanovav1connect.OrchestratorServiceProxyGetDaemonSoftwareProcedure:               {arm: "get_daemon_software", unsignedReason: unsignedObserveRPC},
	bossanovav1connect.OrchestratorServiceProxyGetAgentSignInProcedure:                  {arm: "get_agent_sign_in", unsignedReason: unsignedObserveRPC},
	bossanovav1connect.OrchestratorServiceProxyListRepoPRsProcedure:                     {arm: "list_repo_prs", unsignedReason: unsignedObserveRPC},
	bossanovav1connect.OrchestratorServiceProxyListTrackerIssuesProcedure:               {arm: "list_tracker_issues", unsignedReason: unsignedObserveRPC},
	bossanovav1connect.OrchestratorServiceProxyGetRepoProcedure:                         {arm: "get_repo", unsignedReason: unsignedObserveRPC},
	bossanovav1connect.OrchestratorServiceProxyGetRepoSetupProcedure:                    {arm: "get_repo_setup", unsignedReason: unsignedObserveRPC},
	bossanovav1connect.OrchestratorServiceProxyCheckSessionMovesProcedure:               {arm: "check_session_moves", unsignedReason: unsignedObserveRPC},
	bossanovav1connect.OrchestratorServiceProxyGetMergeOrderProcedure:                   {arm: "get_merge_order", unsignedReason: unsignedObserveRPC},
	bossanovav1connect.OrchestratorServiceProxyManageListAgentAccountsProcedure:         {arm: "list_accounts", unsignedReason: unsignedObserveRPC},
	bossanovav1connect.OrchestratorServiceProxyListChatsProcedure:                       {arm: "list_chats", unsignedReason: unsignedObserveRPC},
	bossanovav1connect.OrchestratorServiceProxyListTrashedChatsProcedure:                {arm: "list_trashed_chats", unsignedReason: unsignedObserveRPC},
	bossanovav1connect.OrchestratorServiceProxyGetChatStatusesProcedure:                 {arm: "get_chat_statuses", unsignedReason: unsignedObserveRPC},
	bossanovav1connect.OrchestratorServiceProxyGetSessionStatusesProcedure:              {arm: "get_session_statuses", unsignedReason: unsignedObserveRPC},
	bossanovav1connect.OrchestratorServiceProxyListCheckSnapshotsProcedure:              {arm: "list_check_snapshots", unsignedReason: unsignedObserveRPC},
	bossanovav1connect.OrchestratorServiceProxyListAgentsAggregatedProcedure:            {unsignedReason: unsignedObserveRPC},
	bossanovav1connect.OrchestratorServiceProxyListPluginsProcedure:                     {arm: "list_plugins", unsignedReason: unsignedObserveRPC},
	bossanovav1connect.OrchestratorServiceProxyRepairDoctorProcedure:                    {arm: "repair_doctor", unsignedReason: unsignedObserveRPC},
	bossanovav1connect.OrchestratorServiceProxyListSessionLabelsProcedure:               {arm: "list_session_labels", unsignedReason: unsignedObserveRPC},
	bossanovav1connect.OrchestratorServiceProxyStreamChatsProcedure:                     {unsignedReason: unsignedObserveRPC},
}

func buildSendChatMessageCommand(msg proto.Message) (*pb.OrchestratorCommand, bool) {
	req, ok := msg.(*pb.ProxySendChatMessageRequest)
	if !ok || req == nil {
		return nil, false
	}
	submit := true
	if req.Submit != nil {
		submit = req.GetSubmit()
	}
	actingUserID := ""
	if len(req.GetAttachmentUploadIds()) > 0 {
		actingUserID = req.GetActingUserId()
	}
	return &pb.OrchestratorCommand{Cmd: &pb.OrchestratorCommand_SendChatMessage{SendChatMessage: &pb.SendChatMessageCommand{
		AgentSessionId:          req.GetAgentSessionId(),
		Message:                 req.GetMessage(),
		WakeIfAsleep:            req.GetWakeIfAsleep(),
		Submit:                  submit,
		AttachmentUploadIds:     req.GetAttachmentUploadIds(),
		ActingUserId:            actingUserID,
		SealedBody:              req.GetSealedBody(),
		ShouldHoldIfBlocked:     req.GetShouldHoldIfBlocked(),
		RequesterAgentSessionId: req.GetRequesterAgentSessionId(),
		IsScript:                req.GetIsScript(),
	}}}, true
}

func buildGetChatTranscriptCommand(msg proto.Message) (*pb.OrchestratorCommand, bool) {
	req, ok := msg.(*pb.ProxyGetChatTranscriptRequest)
	if !ok || req == nil {
		return nil, false
	}
	return &pb.OrchestratorCommand{Cmd: &pb.OrchestratorCommand_GetChatTranscript{GetChatTranscript: &pb.GetChatTranscriptCommand{
		SessionId:             req.GetSessionId(),
		AgentSessionId:        req.GetAgentSessionId(),
		MaxMessages:           req.GetMaxMessages(),
		ShouldIncludeActivity: req.GetShouldIncludeActivity(),
		KnownRevision:         req.GetKnownRevision(),
		MaxWaitMs:             req.GetMaxWaitMs(),
		ShouldFoldAgentTurns:  req.GetShouldFoldAgentTurns(),
		AgentTurnsId:          req.GetAgentTurnsId(),
	}}}, true
}

func buildCreateCronJobCommand(msg proto.Message) (*pb.OrchestratorCommand, bool) {
	req, ok := msg.(*pb.ProxyCreateCronJobRequest)
	if !ok || req == nil {
		return nil, false
	}
	return &pb.OrchestratorCommand{Cmd: &pb.OrchestratorCommand_CreateCronJob{CreateCronJob: &pb.CreateCronJobCommand{
		RepoId:                  req.GetRepoId(),
		Name:                    req.GetName(),
		Prompt:                  req.GetPrompt(),
		Schedule:                req.GetSchedule(),
		Timezone:                req.GetTimezone(),
		IsEnabled:               req.GetIsEnabled(),
		AgentName:               req.GetAgentName(),
		Model:                   req.GetModel(),
		Effort:                  req.GetEffort(),
		GateCommand:             req.GetGateCommand(),
		ShouldRunSetupCommand:   req.ShouldRunSetupCommand,
		IsZeroOutput:            req.IsZeroOutput,
		ConcurrencyPolicy:       req.ConcurrencyPolicy,
		ManagedBy:               req.GetManagedBy(),
		SealedBody:              req.GetSealedBody(),
		TargetChatId:            req.GetTargetChatId(),
		MaxConcurrentRunCount:   req.GetMaxConcurrentRunCount(),
		ShouldRespectSystemLoad: req.GetShouldRespectSystemLoad(),
	}}}, true
}

func buildUpdateCronJobCommand(msg proto.Message) (*pb.OrchestratorCommand, bool) {
	req, ok := msg.(*pb.ProxyUpdateCronJobRequest)
	if !ok || req == nil {
		return nil, false
	}
	return &pb.OrchestratorCommand{Cmd: &pb.OrchestratorCommand_UpdateCronJob{UpdateCronJob: &pb.UpdateCronJobCommand{
		Id:                      req.GetId(),
		Name:                    req.Name,
		Prompt:                  req.Prompt,
		Schedule:                req.Schedule,
		Timezone:                req.Timezone,
		IsEnabled:               req.IsEnabled,
		AgentName:               req.AgentName,
		Model:                   req.Model,
		Effort:                  req.Effort,
		GateCommand:             req.GateCommand,
		ShouldRunSetupCommand:   req.ShouldRunSetupCommand,
		IsZeroOutput:            req.IsZeroOutput,
		ConcurrencyPolicy:       req.ConcurrencyPolicy,
		ManagedBy:               req.ManagedBy,
		SealedBody:              req.GetSealedBody(),
		TargetChatId:            req.TargetChatId,
		MaxConcurrentRunCount:   req.MaxConcurrentRunCount,
		ShouldRespectSystemLoad: req.ShouldRespectSystemLoad,
	}}}, true
}

func buildListCronJobsCommand(msg proto.Message) (*pb.OrchestratorCommand, bool) {
	if req, ok := msg.(*pb.ProxyListCronJobsRequest); !ok || req == nil {
		return nil, false
	}
	return listCronJobsCommand(), true
}

func listCronJobsCommand() *pb.OrchestratorCommand {
	return &pb.OrchestratorCommand{Cmd: &pb.OrchestratorCommand_ListCronJobs{ListCronJobs: &pb.ListCronJobsCommand{}}}
}

func buildGetCronJobCommand(msg proto.Message) (*pb.OrchestratorCommand, bool) {
	req, ok := msg.(*pb.ProxyGetCronJobRequest)
	if !ok || req == nil {
		return nil, false
	}
	return getCronJobCommand(req.GetId()), true
}

func getCronJobCommand(id string) *pb.OrchestratorCommand {
	return &pb.OrchestratorCommand{Cmd: &pb.OrchestratorCommand_GetCronJob{GetCronJob: &pb.GetCronJobCommand{Id: id}}}
}

func buildGetNoteCommand(msg proto.Message) (*pb.OrchestratorCommand, bool) {
	req, ok := msg.(*pb.ProxyGetNoteRequest)
	if !ok || req == nil {
		return nil, false
	}
	return &pb.OrchestratorCommand{Cmd: &pb.OrchestratorCommand_GetNote{GetNote: &pb.GetNoteCommand{
		Id: req.GetId(),
	}}}, true
}

func buildListNotesCommand(msg proto.Message) (*pb.OrchestratorCommand, bool) {
	req, ok := msg.(*pb.ProxyListNotesRequest)
	if !ok || req == nil {
		return nil, false
	}
	repoID := req.RepoId
	if repoID != nil {
		trimmed := strings.TrimSpace(*repoID)
		if trimmed == "" {
			return nil, false
		}
		repoID = &trimmed
	}
	return &pb.OrchestratorCommand{Cmd: &pb.OrchestratorCommand_ListNotes{ListNotes: &pb.ListNotesCommand{
		RepoId:    repoID,
		SessionId: req.SessionId,
		ChatId:    req.ChatId,
		Tags:      req.GetTags(),
		Search:    req.Search,
		Limit:     req.GetLimit(),
	}}}, true
}

func buildCreateNoteCommand(msg proto.Message) (*pb.OrchestratorCommand, bool) {
	req, ok := msg.(*pb.ProxyCreateNoteRequest)
	if !ok || req == nil {
		return nil, false
	}
	return &pb.OrchestratorCommand{Cmd: &pb.OrchestratorCommand_CreateNote{CreateNote: &pb.CreateNoteCommand{
		RepoId:         req.GetRepoId(),
		SessionId:      req.SessionId,
		ChatId:         req.ChatId,
		Body:           req.GetBody(),
		Tags:           req.GetTags(),
		IdempotencyKey: req.IdempotencyKey,
		SealedBody:     req.GetSealedBody(),
	}}}, true
}

func buildUpdateNoteCommand(msg proto.Message) (*pb.OrchestratorCommand, bool) {
	req, ok := msg.(*pb.ProxyUpdateNoteRequest)
	if !ok || req == nil {
		return nil, false
	}
	return &pb.OrchestratorCommand{Cmd: &pb.OrchestratorCommand_UpdateNote{UpdateNote: &pb.UpdateNoteCommand{
		Id:         req.GetId(),
		Body:       req.Body,
		Tags:       req.Tags,
		SealedBody: req.GetSealedBody(),
	}}}, true
}

func buildListGitHubCallbacksCommand(msg proto.Message) (*pb.OrchestratorCommand, bool) {
	req, ok := msg.(*pb.ProxyListGitHubCallbacksRequest)
	if !ok || req == nil {
		return nil, false
	}
	return &pb.OrchestratorCommand{Cmd: &pb.OrchestratorCommand_ListGithubCallbacks{ListGithubCallbacks: &pb.ListGitHubCallbacksCommand{
		TargetChatId: req.TargetChatId,
		RepoOwner:    req.RepoOwner,
		RepoName:     req.RepoName,
		PrNumber:     req.PrNumber,
		Trigger:      req.Trigger,
		State:        req.State,
	}}}, true
}
