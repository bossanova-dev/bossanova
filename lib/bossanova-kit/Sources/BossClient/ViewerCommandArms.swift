import BossProto
import Foundation
import SwiftProtobuf

/// The arms bosso relays for the rest of the Mac's signed procedures. Each builder copies the
/// request the way its bosso handler does, so the signed arm `proto.Equal`s the relayed one
/// (`verifyViewerCommandArm` in `services/bossd/internal/streamseal/command.go`). A sealed request
/// is built from after sealing: its body fields are gone and `sealedBody` is what bosso relays.
extension ViewerCommand {
  // MARK: Sessions (`services/bosso/api/orchestrator/sessions`)

  /// Mirrors `ProxyResurrectSession` in `proxy.go`.
  public static func resurrectSession(
    _ request: Bossanova_V1_ProxyResurrectSessionRequest
  ) -> Bossanova_V1_OrchestratorCommand {
    var arm = Bossanova_V1_ResurrectSessionCommand()
    arm.sessionID = request.id
    var command = Bossanova_V1_OrchestratorCommand()
    command.resurrectSession = arm
    return command
  }

  /// Mirrors `ProxyRemoveSession` in `proxy.go`.
  public static func removeSession(_ request: Bossanova_V1_ProxyRemoveSessionRequest) -> Bossanova_V1_OrchestratorCommand {
    var arm = Bossanova_V1_RemoveSessionCommand()
    arm.sessionID = request.id
    arm.shouldDiscardFiles = request.shouldDiscardFiles
    var command = Bossanova_V1_OrchestratorCommand()
    command.removeSession = arm
    return command
  }

  /// Mirrors `TransferSession` in `transfer.go`.
  public static func transferSession(_ request: Bossanova_V1_TransferSessionRequest) -> Bossanova_V1_OrchestratorCommand {
    var arm = Bossanova_V1_TransferSessionCommand()
    arm.sessionID = request.sessionID
    arm.sourceDaemonID = request.sourceDaemonID
    arm.targetDaemonID = request.targetDaemonID
    var command = Bossanova_V1_OrchestratorCommand()
    command.transfer = arm
    return command
  }

  /// Mirrors `ProxyRunMergeOrder`.
  public static func runMergeOrder(_ request: Bossanova_V1_ProxyRunMergeOrderRequest) -> Bossanova_V1_OrchestratorCommand {
    var arm = Bossanova_V1_RunMergeOrderCommand()
    arm.repoID = request.repoID
    arm.picks = request.picks
    arm.shouldStop = request.shouldStop
    var command = Bossanova_V1_OrchestratorCommand()
    command.runMergeOrder = arm
    return command
  }

  /// Mirrors `ProxyEmptyTrash` in `proxy.go` and `emptyTrashOnDaemon` in `empty_trash.go`, which
  /// relay only `older_than`.
  public static func emptyTrash(_ request: Bossanova_V1_ProxyEmptyTrashRequest) -> Bossanova_V1_OrchestratorCommand {
    var arm = Bossanova_V1_EmptyTrashCommand()
    if request.hasOlderThan { arm.olderThan = request.olderThan }
    var command = Bossanova_V1_OrchestratorCommand()
    command.emptyTrash = arm
    return command
  }

  /// Mirrors `ProxyGetSessionTimeline` in `proxy.go`.
  public static func getSessionTimeline(
    _ request: Bossanova_V1_ProxyGetSessionTimelineRequest
  ) -> Bossanova_V1_OrchestratorCommand {
    var arm = Bossanova_V1_GetSessionTimelineCommand()
    arm.sessionID = request.sessionID
    var command = Bossanova_V1_OrchestratorCommand()
    command.getSessionTimeline = arm
    return command
  }

  /// Mirrors `ProxySendBackToRepair` in `proxy_attention_actions.go`.
  public static func sendBackToRepair(
    _ request: Bossanova_V1_ProxySendBackToRepairRequest
  ) -> Bossanova_V1_OrchestratorCommand {
    var arm = Bossanova_V1_SendBackToRepairCommand()
    arm.sessionID = request.id
    arm.expectedHeadSha = request.expectedHeadSha
    arm.expectedProofDigest = request.expectedProofDigest
    arm.note = request.note
    var command = Bossanova_V1_OrchestratorCommand()
    command.sendBackToRepair = arm
    return command
  }

  /// Mirrors `ProxySwitchSessionAgentAccount`.
  public static func switchAccount(
    _ request: Bossanova_V1_ProxySwitchSessionAgentAccountRequest
  ) -> Bossanova_V1_OrchestratorCommand {
    var arm = Bossanova_V1_SwitchAgentAccountCommand()
    (arm.sessionID, arm.agentSessionID, arm.accountID, arm.force) = (request.sessionID, request.agentSessionID, request.accountID, request.force)
    arm.continueWithAgent = request.continueWithAgent
    var command = Bossanova_V1_OrchestratorCommand()
    command.switchAccount = arm
    return command
  }

  /// Mirrors `ProxyStartSessionServe` in `proxy_serve.go`.
  public static func startSessionServe(
    _ request: Bossanova_V1_ProxyStartSessionServeRequest
  ) -> Bossanova_V1_OrchestratorCommand {
    var arm = Bossanova_V1_StartSessionServeCommand()
    arm.sessionID = request.id
    var command = Bossanova_V1_OrchestratorCommand()
    command.startSessionServe = arm
    return command
  }

  /// Mirrors `ProxyStopSessionServe` in `proxy_serve.go`.
  public static func stopSessionServe(
    _ request: Bossanova_V1_ProxyStopSessionServeRequest
  ) -> Bossanova_V1_OrchestratorCommand {
    var arm = Bossanova_V1_StopSessionServeCommand()
    arm.sessionID = request.id
    var command = Bossanova_V1_OrchestratorCommand()
    command.stopSessionServe = arm
    return command
  }

  /// Mirrors `ProxyCreateSession` in `create.go`. Optional fields keep their presence.
  public static func createSession(_ request: Bossanova_V1_ProxyCreateSessionRequest) -> Bossanova_V1_OrchestratorCommand {
    var arm = Bossanova_V1_CreateSessionCommand()
    arm.repoID = request.repoID
    arm.title = request.title
    arm.plan = request.plan
    arm.baseBranch = request.baseBranch
    arm.isQuickChat = request.isQuickChat
    arm.agentName = request.agentName
    if request.hasPrNumber { arm.prNumber = request.prNumber }
    if request.hasBranchName { arm.branchName = request.branchName }
    if request.hasTrackerID { arm.trackerID = request.trackerID }
    if request.hasTrackerURL { arm.trackerURL = request.trackerURL }
    if request.hasTrackerIssue { arm.trackerIssue = request.trackerIssue }
    if request.hasTrackerSource { arm.trackerSource = request.trackerSource }
    if request.hasAccountID { arm.accountID = request.accountID }
    arm.force = request.force
    arm.forceBranch = request.forceBranch
    arm.detach = request.detach
    if request.hasModel { arm.model = request.model }
    if request.hasEffort { arm.effort = request.effort }
    arm.isTmuxUnattended = request.isTmuxUnattended
    arm.deferPr = request.deferPr
    arm.isVerifyOnly = request.isVerifyOnly
    if request.hasSealedBody { arm.sealedBody = request.sealedBody }
    var command = Bossanova_V1_OrchestratorCommand()
    command.createSession = arm
    return command
  }

  // MARK: Chats (`services/bosso/api/orchestrator/chats`)

  /// Mirrors `ProxyUpdateChatTitle` in `proxy.go`.
  public static func updateChatTitle(
    _ request: Bossanova_V1_ProxyUpdateChatTitleRequest
  ) -> Bossanova_V1_OrchestratorCommand {
    var arm = Bossanova_V1_UpdateChatTitleCommand()
    arm.agentSessionID = request.agentSessionID
    arm.title = request.title
    var command = Bossanova_V1_OrchestratorCommand()
    command.updateChatTitle = arm
    return command
  }

  /// Mirrors `ProxySendChatMessage` in `proxy.go`: an omitted `submit` relays as true, and the
  /// acting user travels only with attachments (`attachmentUploader`).
  public static func sendChatMessage(
    _ request: Bossanova_V1_ProxySendChatMessageRequest
  ) -> Bossanova_V1_OrchestratorCommand {
    var arm = Bossanova_V1_SendChatMessageCommand()
    arm.agentSessionID = request.agentSessionID
    arm.message = request.message
    arm.wakeIfAsleep = request.wakeIfAsleep
    arm.submit = request.hasSubmit ? request.submit : true
    arm.attachmentUploadIds = request.attachmentUploadIds
    arm.actingUserID = request.attachmentUploadIds.isEmpty ? "" : request.actingUserID
    if request.hasSealedBody { arm.sealedBody = request.sealedBody }
    arm.shouldHoldIfBlocked = request.shouldHoldIfBlocked
    arm.requesterAgentSessionID = request.requesterAgentSessionID
    arm.isScript = request.isScript
    var command = Bossanova_V1_OrchestratorCommand()
    command.sendChatMessage = arm
    return command
  }

  /// Mirrors `answerCommand` in `proxy_chat_agent.go`. A sealed answer's words travel in its sealed
  /// body, so only an option or choices are relayed in the clear (`sealedAnswerCommand`); bosso
  /// folds an unsealed typed answer onto one line (`answerText`), which this Mac never sends
  /// signed, since it seals whenever it can sign.
  public static func answerChatQuestion(
    _ request: Bossanova_V1_ProxyAnswerChatQuestionRequest
  ) -> Bossanova_V1_OrchestratorCommand {
    var arm = Bossanova_V1_AnswerChatQuestionCommand()
    arm.agentSessionID = request.agentSessionID
    arm.questionID = request.questionID
    if request.hasSealedBody { arm.sealedBody = request.sealedBody }
    switch request.answer {
    case .optionIndex(let index):
      arm.optionIndex = index
    case .choices(let choices):
      arm.choices.optionIndexes = choices.optionIndexes
    case .text(let text):
      if !request.hasSealedBody { arm.text = text }
    case nil:
      break
    }
    var command = Bossanova_V1_OrchestratorCommand()
    command.answerChatQuestion = arm
    return command
  }

  /// Mirrors `ProxyAnswerHumanTask` in `chats/human_task.go`. The words travel in the sealed body.
  public static func answerHumanTask(
    _ request: Bossanova_V1_ProxyAnswerHumanTaskRequest
  ) -> Bossanova_V1_OrchestratorCommand {
    var arm = Bossanova_V1_AnswerHumanTaskCommand()
    arm.agentSessionID = request.agentSessionID
    arm.humanTaskID = request.humanTaskID
    arm.answer = request.answer
    arm.confidenceReason = request.confidenceReason
    if request.hasSealedBody { arm.sealedBody = request.sealedBody }
    var command = Bossanova_V1_OrchestratorCommand()
    command.answerHumanTask = arm
    return command
  }

  /// Mirrors `ProxyCancelHumanTask` in `chats/human_task.go`.
  public static func cancelHumanTask(
    _ request: Bossanova_V1_ProxyCancelHumanTaskRequest
  ) -> Bossanova_V1_OrchestratorCommand {
    var arm = Bossanova_V1_CancelHumanTaskCommand()
    arm.agentSessionID = request.agentSessionID
    arm.humanTaskID = request.humanTaskID
    var command = Bossanova_V1_OrchestratorCommand()
    command.cancelHumanTask = arm
    return command
  }

  /// Mirrors `ProxyAssignHumanTask` in `chats/human_task.go`.
  public static func assignHumanTask(
    _ request: Bossanova_V1_ProxyAssignHumanTaskRequest
  ) -> Bossanova_V1_OrchestratorCommand {
    var arm = Bossanova_V1_AssignHumanTaskCommand()
    arm.agentSessionID = request.agentSessionID
    arm.humanTaskID = request.humanTaskID
    arm.assignee = request.assignee
    var command = Bossanova_V1_OrchestratorCommand()
    command.assignHumanTask = arm
    return command
  }

  // MARK: Cron (`services/bosso/api/orchestrator/cron`)

  /// Mirrors `readCronJobsInOrganization` in `proxy_cross_org_cron.go`: the arm carries nothing.
  public static func listCronJobs(_ request: Bossanova_V1_ProxyListCronJobsRequest) -> Bossanova_V1_OrchestratorCommand {
    var command = Bossanova_V1_OrchestratorCommand()
    command.listCronJobs = Bossanova_V1_ListCronJobsCommand()
    return command
  }

  /// Mirrors `ProxyCreateCronJob` in `proxy.go`.
  public static func createCronJob(_ request: Bossanova_V1_ProxyCreateCronJobRequest) -> Bossanova_V1_OrchestratorCommand {
    var arm = Bossanova_V1_CreateCronJobCommand()
    arm.repoID = request.repoID
    arm.name = request.name
    arm.prompt = request.prompt
    arm.schedule = request.schedule
    arm.timezone = request.timezone
    arm.isEnabled = request.isEnabled
    arm.agentName = request.agentName
    arm.model = request.model
    arm.gateCommand = request.gateCommand
    if request.hasShouldRunSetupCommand { arm.shouldRunSetupCommand = request.shouldRunSetupCommand }
    if request.hasIsZeroOutput { arm.isZeroOutput = request.isZeroOutput }
    if request.hasConcurrencyPolicy { arm.concurrencyPolicy = request.concurrencyPolicy }
    arm.managedBy = request.managedBy
    if request.hasSealedBody { arm.sealedBody = request.sealedBody }
    arm.targetChatID = request.targetChatID
    arm.maxConcurrentRunCount = request.maxConcurrentRunCount
    arm.shouldRespectSystemLoad = request.shouldRespectSystemLoad
    var command = Bossanova_V1_OrchestratorCommand()
    command.createCronJob = arm
    return command
  }

  /// Mirrors `ProxyUpdateCronJob` in `proxy.go`. Optional fields keep their presence.
  public static func updateCronJob(_ request: Bossanova_V1_ProxyUpdateCronJobRequest) -> Bossanova_V1_OrchestratorCommand {
    var arm = Bossanova_V1_UpdateCronJobCommand()
    arm.id = request.id
    if request.hasName { arm.name = request.name }
    if request.hasPrompt { arm.prompt = request.prompt }
    if request.hasSchedule { arm.schedule = request.schedule }
    if request.hasTimezone { arm.timezone = request.timezone }
    if request.hasIsEnabled { arm.isEnabled = request.isEnabled }
    if request.hasAgentName { arm.agentName = request.agentName }
    if request.hasModel { arm.model = request.model }
    if request.hasGateCommand { arm.gateCommand = request.gateCommand }
    if request.hasShouldRunSetupCommand { arm.shouldRunSetupCommand = request.shouldRunSetupCommand }
    if request.hasIsZeroOutput { arm.isZeroOutput = request.isZeroOutput }
    if request.hasConcurrencyPolicy { arm.concurrencyPolicy = request.concurrencyPolicy }
    if request.hasManagedBy { arm.managedBy = request.managedBy }
    if request.hasSealedBody { arm.sealedBody = request.sealedBody }
    if request.hasTargetChatID { arm.targetChatID = request.targetChatID }
    if request.hasMaxConcurrentRunCount { arm.maxConcurrentRunCount = request.maxConcurrentRunCount }
    if request.hasShouldRespectSystemLoad { arm.shouldRespectSystemLoad = request.shouldRespectSystemLoad }
    var command = Bossanova_V1_OrchestratorCommand()
    command.updateCronJob = arm
    return command
  }

  /// Mirrors `ProxyDeleteCronJob` in `proxy.go`.
  public static func deleteCronJob(_ request: Bossanova_V1_ProxyDeleteCronJobRequest) -> Bossanova_V1_OrchestratorCommand {
    var arm = Bossanova_V1_DeleteCronJobCommand()
    arm.id = request.id
    var command = Bossanova_V1_OrchestratorCommand()
    command.deleteCronJob = arm
    return command
  }

  /// Mirrors `ProxyRunCronJobNow` in `proxy.go`.
  public static func runCronJobNow(_ request: Bossanova_V1_ProxyRunCronJobNowRequest) -> Bossanova_V1_OrchestratorCommand {
    var arm = Bossanova_V1_RunCronJobNowCommand()
    arm.id = request.id
    var command = Bossanova_V1_OrchestratorCommand()
    command.runCronJobNow = arm
    return command
  }

  // MARK: Repositories and machines (`services/bosso/api/orchestrator/repos`, `daemons`)

  /// Mirrors `ProxyListTrackerIssues` in `repos/proxy.go`.
  public static func listTrackerIssues(
    _ request: Bossanova_V1_ProxyListTrackerIssuesRequest
  ) -> Bossanova_V1_OrchestratorCommand {
    var arm = Bossanova_V1_ListTrackerIssuesCommand()
    arm.repoID = request.repoID
    arm.query = request.query
    if request.hasSource { arm.source = request.source }
    var command = Bossanova_V1_OrchestratorCommand()
    command.listTrackerIssues = arm
    return command
  }

  /// Mirrors `ProxyUpdateRepo` in `repos/proxy.go`. Optional fields keep their presence.
  public static func updateRepo(_ request: Bossanova_V1_ProxyUpdateRepoRequest) -> Bossanova_V1_OrchestratorCommand {
    var arm = Bossanova_V1_UpdateRepoCommand()
    arm.repoID = request.repoID
    if request.hasDisplayName { arm.displayName = request.displayName }
    if request.hasSetupScript { arm.setupScript = request.setupScript }
    if request.hasServeScript { arm.serveScript = request.serveScript }
    if request.hasMergeStrategy { arm.mergeStrategy = request.mergeStrategy }
    if request.hasCanAutoMerge { arm.canAutoMerge = request.canAutoMerge }
    if request.hasCanAutoMergeDependabot { arm.canAutoMergeDependabot = request.canAutoMergeDependabot }
    if request.hasCanAutoRepair { arm.canAutoRepair = request.canAutoRepair }
    if request.hasShouldArchiveSessionsAfterMerge {
      arm.shouldArchiveSessionsAfterMerge = request.shouldArchiveSessionsAfterMerge
    }
    if request.hasShouldArchiveSessionsAfterPrClose {
      arm.shouldArchiveSessionsAfterPrClose = request.shouldArchiveSessionsAfterPrClose
    }
    if request.hasShouldArchiveIdleSessions { arm.shouldArchiveIdleSessions = request.shouldArchiveIdleSessions }
    if request.hasShouldCopyEnvFiles { arm.shouldCopyEnvFiles = request.shouldCopyEnvFiles }
    if request.hasShouldStackSameCode { arm.shouldStackSameCode = request.shouldStackSameCode }
    if request.hasShouldKeepBranchesCurrent { arm.shouldKeepBranchesCurrent = request.shouldKeepBranchesCurrent }
    if request.hasCanAutoDeleteBranches { arm.canAutoDeleteBranches = request.canAutoDeleteBranches }
    if request.hasCanAutoRotate { arm.canAutoRotate = request.canAutoRotate }
    if request.hasSentryOrg { arm.sentryOrg = request.sentryOrg }
    if request.hasLinearKey { arm.linearKey = request.linearKey }
    if request.hasSentryKey { arm.sentryKey = request.sentryKey }
    if request.hasExpectedUpdatedAt { arm.expectedUpdatedAt = request.expectedUpdatedAt }
    if request.hasLookAfterPrs { arm.lookAfterPrs = request.lookAfterPrs }
    if request.hasMergeRuleChange { arm.mergeRuleChange = request.mergeRuleChange }
    var command = Bossanova_V1_OrchestratorCommand()
    command.updateRepo = arm
    return command
  }

  /// Mirrors `ProxyUpdateDaemonSettings` in `daemons/daemon_settings.go`.
  public static func updateDaemonSettings(
    _ request: Bossanova_V1_ProxyUpdateDaemonSettingsRequest
  ) -> Bossanova_V1_OrchestratorCommand {
    var arm = Bossanova_V1_UpdateDaemonSettingsCommand()
    if request.hasUpdate { arm.update = request.update }
    var command = Bossanova_V1_OrchestratorCommand()
    command.updateDaemonSettings = arm
    return command
  }

  // MARK: Added agents (`services/bosso/api/orchestrator/daemons/added_agents.go`)

  /// Mirrors `ProxySaveAgent`: a sealed request relays no command or key in the clear.
  public static func saveAgent(_ request: Bossanova_V1_ProxySaveAgentRequest) -> Bossanova_V1_OrchestratorCommand {
    var arm = Bossanova_V1_SaveAgentCommand()
    arm.name = request.name
    arm.isFromRegistry = request.isFromRegistry
    if request.hasSealedBody {
      arm.sealedBody = request.sealedBody
    } else {
      arm.command = request.command
      arm.variableName = request.variableName
      arm.variableValue = request.variableValue
    }
    var command = Bossanova_V1_OrchestratorCommand()
    command.saveAgent = arm
    return command
  }

  public static func removeAgent(_ request: Bossanova_V1_ProxyRemoveAgentRequest) -> Bossanova_V1_OrchestratorCommand {
    var arm = Bossanova_V1_RemoveAgentCommand()
    arm.name = request.name
    var command = Bossanova_V1_OrchestratorCommand()
    command.removeAgent = arm
    return command
  }

  // MARK: A computer's software (`services/bosso/api/orchestrator/daemons/daemon_software.go`)

  public static func updateDaemonSoftware(_: Bossanova_V1_ProxyUpdateDaemonSoftwareRequest) -> Bossanova_V1_OrchestratorCommand {
    var command = Bossanova_V1_OrchestratorCommand()
    command.updateDaemonSoftware = .init()
    return command
  }

  public static func restartDaemon(_: Bossanova_V1_ProxyRestartDaemonRequest) -> Bossanova_V1_OrchestratorCommand {
    var command = Bossanova_V1_OrchestratorCommand()
    command.restartDaemon = .init()
    return command
  }

  public static func startAgentSignIn(_ request: Bossanova_V1_ProxyStartAgentSignInRequest) -> Bossanova_V1_OrchestratorCommand {
    var arm = Bossanova_V1_StartAgentSignInCommand()
    arm.provider = request.provider
    arm.accountID = request.accountID
    var command = Bossanova_V1_OrchestratorCommand()
    command.startAgentSignIn = arm
    return command
  }

  public static func submitAgentSignInCode(
    _ request: Bossanova_V1_ProxySubmitAgentSignInCodeRequest
  ) -> Bossanova_V1_OrchestratorCommand {
    var arm = Bossanova_V1_SubmitAgentSignInCodeCommand()
    arm.id = request.id
    arm.code = request.code
    var command = Bossanova_V1_OrchestratorCommand()
    command.submitAgentSignInCode = arm
    return command
  }

  public static func cancelAgentSignIn(_ request: Bossanova_V1_ProxyCancelAgentSignInRequest) -> Bossanova_V1_OrchestratorCommand {
    var arm = Bossanova_V1_CancelAgentSignInCommand()
    arm.id = request.id
    var command = Bossanova_V1_OrchestratorCommand()
    command.cancelAgentSignIn = arm
    return command
  }

  // MARK: Agent accounts (`services/bosso/api/orchestrator/agentaccounts/proxy.go`)

  /// Mirrors `ProxyAddAgentAccount`: a sealed request relays no label or credential in the clear.
  public static func addAccount(_ request: Bossanova_V1_ProxyAddAgentAccountRequest) -> Bossanova_V1_OrchestratorCommand {
    var arm = Bossanova_V1_AddAgentAccountCommand()
    arm.provider = request.provider
    arm.priority = request.priority
    if request.hasSealedBody {
      arm.sealedBody = request.sealedBody
    } else {
      arm.label = request.label
      arm.credential = request.credential
    }
    var command = Bossanova_V1_OrchestratorCommand()
    command.addAccount = arm
    return command
  }

  /// Mirrors `ProxyUpdateAgentAccount`: a sealed request relays no label or allowed models in the
  /// clear. Optional fields keep their presence.
  public static func updateAccount(
    _ request: Bossanova_V1_ProxyUpdateAgentAccountRequest
  ) -> Bossanova_V1_OrchestratorCommand {
    var arm = Bossanova_V1_UpdateAgentAccountCommand()
    arm.id = request.id
    if request.hasPriority { arm.priority = request.priority }
    if request.hasStatus { arm.status = request.status }
    if request.hasSealedBody {
      arm.sealedBody = request.sealedBody
    } else {
      if request.hasLabel { arm.label = request.label }
      arm.allowedModels = request.allowedModels
      if request.hasPlanLeftAnswer { arm.planLeftAnswer = request.planLeftAnswer }
    }
    var command = Bossanova_V1_OrchestratorCommand()
    command.updateAccount = arm
    return command
  }

  /// Mirrors `ProxyRemoveAgentAccount`. The removal scope bosso also relays is not in the Mac's
  /// generated bindings yet, so a Mac request relays the unset scope the arm carries by default.
  public static func removeAccount(
    _ request: Bossanova_V1_ProxyRemoveAgentAccountRequest
  ) -> Bossanova_V1_OrchestratorCommand {
    var arm = Bossanova_V1_RemoveAgentAccountCommand()
    arm.id = request.id
    var command = Bossanova_V1_OrchestratorCommand()
    command.removeAccount = arm
    return command
  }

  /// Mirrors `ProxyTestAgentAccount`.
  public static func testAccount(_ request: Bossanova_V1_ProxyTestAgentAccountRequest) -> Bossanova_V1_OrchestratorCommand {
    var arm = Bossanova_V1_TestAgentAccountCommand()
    arm.id = request.id
    var command = Bossanova_V1_OrchestratorCommand()
    command.testAccount = arm
    return command
  }
}
