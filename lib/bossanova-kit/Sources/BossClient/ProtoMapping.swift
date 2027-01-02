import BossCore
import BossCrypto
import BossProto
import Foundation
import SwiftProtobuf

// bossd and bosso both speak `bossanova.v1.Session`, so both backends share this mapping.

extension Google_Protobuf_Timestamp {
  public var dateValue: Date { Date(timeIntervalSince1970: TimeInterval(seconds) + TimeInterval(nanos) / 1e9) }
}

extension AttentionKind {
  init(_ k: Bossanova_V1_AttentionKind) {
    switch k {
    case .fix: self = .fix
    case .question: self = .question
    case .review: self = .review
    case .merge: self = .merge
    case .inProgress: self = .inProgress
    case .done: self = .done
    default: self = .unspecified
    }
  }
}

extension DisplayIntent {
  init(_ i: Bossanova_V1_DisplayIntent) {
    switch i {
    case .success: self = .success
    case .warning: self = .warning
    case .danger: self = .danger
    case .muted: self = .muted
    case .info: self = .info
    default: self = .unspecified
    }
  }
}

extension Confidence {
  init(_ c: Bossanova_V1_ConfidenceLevel) {
    switch c {
    case .high: self = .high
    case .moderate: self = .moderate
    case .low: self = .low
    case .blocked: self = .blocked
    case .cannotAssess: self = .cannotAssess
    default: self = .unspecified
    }
  }
}

extension ChecksState {
  init(_ c: Bossanova_V1_ChecksOverall) {
    switch c {
    case .pending: self = .pending
    case .passed: self = .passed
    case .failed: self = .failed
    default: self = .unknown
    }
  }
}

extension Attention {
  init(_ a: Bossanova_V1_SessionAttention) {
    self.init(
      kind: AttentionKind(a.kind), sentence: a.sentence, since: a.hasSince ? a.since.dateValue : nil,
      progressLabel: a.progressLabel, targetChatID: a.targetChatID, proofURL: a.proofURL,
      isUnverified: a.isUnverified, shouldShowDisplayLabel: a.shouldShowDisplayLabel,
      confidence: Confidence(a.confidenceLevel), loweredBy: a.loweredBy, asks: a.asks,
      statusPhrase: a.statusPhrase, statusDetail: PlainErrors.words(a.statusDetail), alertKey: a.alertKey,
      actions: a.actions.compactMap(AskFactAction.init), parkCodes: a.parkCodes, humanTaskID: a.humanTaskID)
  }
}

extension HumanTask {
  init(_ t: Bossanova_V1_HumanTask) {
    self.init(
      id: t.id, chatID: t.agentSessionID, title: t.title, body: t.body, options: t.options,
      createdAt: t.hasCreatedAt ? t.createdAt.dateValue : nil, assigneeUserID: t.assigneeUserID,
      assigneeName: t.assigneeName)
  }
}

extension AskFactAction {
  init?(_ a: Bossanova_V1_AttentionAction) {
    switch a {
    case .answer: self = .answer
    case .merge: self = .merge
    case .resume: self = .resume
    case .openChat: self = .openChat
    case .markReady: self = .markReady
    default: return nil
    }
  }
}

extension Bossanova_V1_Session {
  /// Older daemons leave `has_active_chat` unset on what they stream, and count the chats at work.
  var hasRunningChat: Bool { hasActiveChat_p || workingChatCount > 0 }
}

extension Session {
  public init(_ p: Bossanova_V1_Session) {
    self.init(fields: p)
    prProofDigest = p.prProofDigest
    prProofURL = p.prProofURL
    prProofHeadSHA = p.prProofHeadSha
    accountID = p.accountID
    isOrchestrator = p.isOrchestrator
    // Encrypted too, so one that can't be opened says nothing of it.
    isRepairPaused = !p.isAutomationEnabled && !p.hasSealedBody
    parentSessionID = p.parentSessionID
    parentTrackerID = p.parentTrackerID
    parentArchivedMergedCount = Int(p.parentArchivedMergedCount)
    isStateMerged = p.state == .merged
    prState =
      switch p.displayStatus {
      case .conflict: "conflict"
      case .failing: "failing"
      case .rejected: "rejected"
      default: ""
      }
    autoArchiveReason = AutoArchiveReason(p.autoArchiveReason)
    autoArchiveHold = AutoArchiveHold(p.autoArchiveHold)
    let park = p.hasVerifyPark ? p.verifyPark : p.attention
    verifyParkKind = AttentionKind(park.kind)
    verifyParkCodes = park.parkCodes
    isPROpen = p.hasPrNumber && p.displayStatus != .merged && p.displayStatus != .closed
    prBaseBranch = p.prBaseBranch
    repoDefaultBranch = p.repoDefaultBranch
    stackedOn = p.prStackedOn.map { StackedOnPR(number: Int($0.prNumber), title: $0.title, isBaseBranch: $0.isBaseBranch) }
    splitFromSessionID = p.splitFromSessionID
    sameCode = p.hasSameCode ? SameCode(p.sameCode) : nil
    move = p.hasMove ? SessionMove(p.move) : nil
    isOpenedOutside = p.isOpenedOutside
    prBuilder = p.hasPrBuilder ? PRBuilder(p.prBuilder) : nil
  }

  init(fields p: Bossanova_V1_Session) {
    self.init(
      id: p.id, title: p.title, repoID: p.repoID, repoDisplayName: p.repoDisplayName,
      repoOriginURL: p.repoOriginURL, organizationID: p.organizationID, daemonID: p.daemonID,
      branchName: p.branchName, baseBranch: p.baseBranch,
      prNumber: p.hasPrNumber ? Int(p.prNumber) : nil, prURL: p.hasPrURL ? p.prURL : nil,
      prAuthorLogin: p.prAuthorLogin, prTargetBranch: p.prTargetBranch,
      prHeadSHA: p.prDisplayHeadSha, prAddedLines: Int(p.prAddedLineCount),
      prDeletedLines: Int(p.prDeletedLineCount), prChangedFiles: Int(p.prChangedFileCount),
      checks: ChecksState(p.lastCheckState), mergedConfidence: Confidence(p.mergedConfidenceLevel),
      trackerID: p.hasTrackerID ? p.trackerID : nil, trackerURL: p.hasTrackerURL ? p.trackerURL : nil,
      agentName: p.agentName, model: p.effectiveModel, hasActiveChat: p.hasRunningChat,
      chatCount: p.hasChatCount ? Int(p.chatCount) : nil,
      workingChatCount: p.hasWorkingChatCount ? Int(p.workingChatCount) : nil,
      displayLabel: p.displayLabel, displayIntent: DisplayIntent(p.displayIntent),
      displaySpinner: p.displaySpinner, attention: p.hasAttention ? Attention(p.attention) : Attention(),
      labels: p.labels.map { SessionLabel(id: $0.id, name: $0.name, color: $0.color) },
      serviceLinks: p.serviceLinks.map { ServiceLink(label: $0.name, url: $0.url) },
      hasServeCommand: p.hasServeCommand_p, isServeRunning: p.isServeRunning, serveError: PlainErrors.words(p.serveError),
      archivePending: p.archivePending, isMerging: p.displayMerging,
      snoozedUntilChange: p.hasCallerSnooze,
      createdAt: p.hasCreatedAt ? p.createdAt.dateValue : nil,
      updatedAt: p.hasUpdatedAt ? p.updatedAt.dateValue : nil,
      archivedAt: p.hasArchivedAt ? p.archivedAt.dateValue : nil)
    snooze = p.hasCallerSnooze ? SnoozeTerm(p.callerSnooze) : nil
    humanTasks = p.humanTasks.map { HumanTask($0) }
    callerUserID = p.callerUserID
    ownerUserID = p.ownerUserID
    // The server points the ask at the reader's own task without being able to read its title.
    if let asked = humanTasks.first(where: { $0.id == attention.humanTaskID }) { attention.sentence = asked.title }
    agentActiveAt = p.hasLastAgentActivityAt && !p.hasRunningChat ? p.lastAgentActivityAt.dateValue : nil
  }
}

extension PRBuilder {
  init(_ p: Bossanova_V1_PRBuilder) {
    self.init(
      sessionID: p.sessionID, chatID: p.agentSessionID, sessionTitle: p.sessionTitle, chatTitle: p.chatTitle,
      finishedAt: p.hasFinishedAt ? p.finishedAt.dateValue : nil)
  }
}

extension SameCode {
  init?(_ p: Bossanova_V1_SameCode) {
    let state: State
    switch p.state {
    case .found: state = .found
    case .stacking: state = .stacking
    case .stacked: state = .stacked
    default: return nil
    }
    self.init(
      otherSessionID: p.otherSessionID, otherTitle: p.otherTitle, prNumber: Int(p.prNumber), functionName: p.functionName,
      file: p.file, state: state, isTold: p.isTold, isOtherTold: p.isOtherTold, isReviewed: p.isReviewed)
  }
}

extension SessionMove {
  init?(_ p: Bossanova_V1_SessionMove) {
    let state: State
    switch p.state {
    case .moving, .gone: state = .moving
    case .failed: state = .failed
    case .arrived: state = .arrived
    default: return nil
    }
    self.init(
      state: state, computerName: p.computerName, changedAt: p.hasChangedAt ? p.changedAt.dateValue : nil, error: p.error)
  }
}

extension AutoArchiveReason {
  init?(_ r: Bossanova_V1_AutoArchiveReason) {
    switch r {
    case .prClosed: self = .prClosed
    case .idle: self = .idle
    default: return nil
    }
  }
}

extension AutoArchiveHold {
  init?(_ h: Bossanova_V1_AutoArchiveHold) {
    switch h {
    case .uncommittedChanges: self = .uncommittedChanges
    case .unpushedCommits: self = .unpushedCommits
    case .localFiles: self = .localFiles
    case .worktreeState: self = .worktreeState
    case .checkFailed: self = .checkFailed
    default: return nil
    }
  }
}

extension SnoozeTerm {
  init(_ p: Bossanova_V1_SessionSnooze) {
    self.init(expiresAt: p.hasExpiresAt ? p.expiresAt.dateValue : nil, isUntilPush: p.isUntilPush)
  }
}

extension ChatStatus {
  public init(_ s: Bossanova_V1_ChatStatus) {
    switch s {
    case .working: self = .working
    case .idle: self = .idle
    case .stopped: self = .stopped
    case .question: self = .question
    case .limited: self = .limited
    case .waiting: self = .waiting
    default: self = .unknown
    }
  }
}

extension Chat {
  public init(_ c: Bossanova_V1_AgentChat) {
    self.init(
      id: c.agentSessionID, sessionID: c.sessionID, title: c.title, agentName: c.agentName,
      createdAt: c.hasCreatedAt ? c.createdAt.dateValue : nil,
      tmuxSessionName: c.tmuxSessionName.isEmpty ? nil : c.tmuxSessionName, role: ChatRole(c.role))
  }

  public init(_ c: Bossanova_V1_AgentChatMetadata) {
    self.init(
      id: c.agentSessionID, sessionID: c.sessionID, title: c.title, agentName: c.agentName,
      preview: c.lastMessagePreview, createdAt: c.hasCreatedAt ? c.createdAt.dateValue : nil,
      updatedAt: c.hasUpdatedAt ? c.updatedAt.dateValue : nil, role: ChatRole(c.role))
  }

  /// Applies a status entry to the chat it names.
  public mutating func apply(_ s: Bossanova_V1_ChatStatusEntry) {
    status = ChatStatus(s.status)
    waitingReason = s.waitingReason
    lastOutputAt = s.hasLastOutputAt ? s.lastOutputAt.dateValue : lastOutputAt
  }
}

extension ChatMessage {
  public init(index: Int, _ m: Bossanova_V1_ChatMessage) {
    let role: Role
    switch m.role {
    case "user": role = .user
    case "assistant": role = .assistant
    case "system": role = .system
    default: role = m.hasStep ? .tool : (m.hasEvent ? .event : .assistant)
    }
    var question: ChatQuestion?
    if m.hasQuestion {
      let q = m.question
      question = ChatQuestion(
        id: q.id, title: q.title, text: q.text, options: q.options, isAnswerable: q.isAnswerable,
        isMultiSelect: q.isMultiSelect, hasFreeText: q.hasFreeText_p, kind: q.kind, detail: q.detail,
        warning: q.warning, isDetailTruncated: q.isDetailTruncated,
        selectedOptionIndexes: q.selectedOptionIndexes.map(Int.init), freeText: q.freeText)
    }
    self.init(
      id: index, role: m.hasStep ? .tool : role, text: m.hasEvent && m.text.isEmpty ? m.event.text : m.text,
      timestamp: m.timestamp, stepVerb: m.hasStep ? m.step.verb : nil, stepObject: m.hasStep ? m.step.object : nil,
      isError: m.hasStep && m.step.isError, question: question, kind: m.kind,
      stepResult: m.hasStep ? m.step.result : nil, eventSource: m.hasEvent ? m.event.source : nil,
      eventURL: m.hasEvent ? m.event.url : nil, handover: m.hasEvent && m.event.hasHandover ? ChatHandover(m.event.handover) : nil,
      sender: m.hasSender ? ChatSender(chatID: m.sender.chatID, name: m.sender.name, isScript: m.sender.isScript) : nil,
      agentTurns: m.hasAgentTurns ? AgentTurns(m.agentTurns) : nil)
  }
}

extension AgentTurns {
  init(_ t: Bossanova_V1_ChatAgentTurns) {
    self.init(
      id: t.id, messageCount: Int(t.messageCount), senderCount: Int(t.senderCount), endedAt: t.endedTimestamp, lastText: t.lastText,
      contentBytes: t.contentBytes)
  }
}

extension Repository {
  public init(_ r: Bossanova_V1_Repo, machineID: String) {
    self.init(
      id: Repository.key(originURL: r.originURL.isEmpty ? r.localPath : r.originURL), displayName: r.displayName,
      originURL: r.originURL, defaultBranch: r.defaultBaseBranch.isEmpty ? "main" : r.defaultBaseBranch,
      machineRepoIDs: [machineID: r.id])
    if r.hasLookAfterPrs { lookAfter = [machineID: LookAfter(r.lookAfterPrs)] }
    if r.hasMergeRuleSuggestion_p { suggestingMachineIDs = [machineID] }
  }

  public init(_ r: Bossanova_V1_AggregatedRepo) {
    self.init(
      id: Repository.key(originURL: r.originURL), displayName: r.displayName, originURL: r.originURL,
      defaultBranch: r.defaultBaseBranch.isEmpty ? "main" : r.defaultBaseBranch, organizationID: r.organizationID,
      machineRepoIDs: Dictionary(r.daemons.map { ($0.daemonID, $0.repoID) }, uniquingKeysWith: { a, _ in a }))
    lookAfter = Dictionary(r.daemons.filter(\.hasLookAfterPrs).map { ($0.daemonID, LookAfter($0.lookAfterPrs)) }, uniquingKeysWith: { a, _ in a })
    suggestingMachineIDs = Set(r.daemons.filter(\.hasMergeRuleSuggestion_p).map(\.daemonID))
  }
}

extension Machine {
  public init(_ d: Bossanova_V1_DaemonInfo) {
    self.init(
      id: d.daemonID, hostname: d.hostname, isOnline: d.online, organizationID: d.organizationID,
      activeSessions: Int(d.activeSessions), isEncryptionRequired: d.isEncryptionRequired)
  }

  public init(offline d: Bossanova_V1_OrganizationDaemon) {
    self.init(
      id: d.daemonID, hostname: d.hostname.isEmpty ? d.daemonID : d.hostname, isOnline: false,
      lastConnectedAt: d.hasLastActiveAt ? d.lastActiveAt.dateValue : nil)
  }
}

extension Organization {
  public init(_ o: Bossanova_V1_Organization) {
    self.init(
      id: o.id, name: o.name, isPersonal: o.isPersonal, isOwner: o.callerRole == .owner,
      memberCount: Int(o.memberCount), isMemberSessionSharingEnabled: o.isMemberSessionSharingEnabled)
  }
}

extension TimelineStep {
  public init(index: Int, _ t: Bossanova_V1_TimelineStep) {
    let state: State
    switch t.state {
    case .done: state = .done
    case .current: state = .current
    case .failed: state = .failed
    default: state = .pending
    }
    self.init(
      id: index, at: t.hasAt ? t.at.dateValue : nil, title: t.title, detail: PlainErrors.words(t.detail), state: state)
  }
}

extension OrganizationMember {
  public init(_ m: Bossanova_V1_OrganizationMember) {
    self.init(
      id: m.userID.isEmpty ? m.invitationID : m.userID, name: m.displayName, email: m.email, isOwner: m.role == .owner,
      isInvitePending: m.isInvitePending, isInviteAccepted: m.isInviteAccepted, joinedAt: m.hasJoinedAt ? m.joinedAt.dateValue : nil,
      lastSeenAt: m.hasLastSeenAt ? m.lastSeenAt.dateValue : nil, userID: m.userID, workosMembershipID: m.workosMembershipID,
      invitationID: m.invitationID)
  }
}

extension NoteQuota {
  public init(_ q: Bossanova_V1_OrganizationNoteQuota) {
    self.init(hourlyLimit: Int(q.hourlyLimit), usedCount: Int(q.usedCount), resetsAt: q.hasWindowResetsAt ? q.windowResetsAt.dateValue : nil)
  }
}

extension OrganizationNote {
  public init(_ n: Bossanova_V1_OrganizationNote) {
    self.init(id: n.id, body: n.body, createdAt: n.hasCreatedAt ? n.createdAt.dateValue : nil)
  }
}

extension ScheduledJob {
  public init(_ j: Bossanova_V1_CronJob, machineID: String, machineName: String) {
    let last: LastRun
    switch j.lastRunStatus {
    case .idle: last = .idle
    case .running: last = .running
    case .failed: last = .failed
    case .gated: last = .gated
    case .gating: last = .gating
    case .waitingForSystem: last = .waiting
    default: last = .none
    }
    self.init(
      id: j.id, machineID: machineID, machineName: machineName, repoID: j.repoID, name: j.name, prompt: j.prompt,
      schedule: j.schedule, timezone: j.timezone, isEnabled: j.isEnabled, lastRun: last,
      lastRunAt: j.hasLastRunAt ? j.lastRunAt.dateValue : nil, nextRunAt: j.hasNextRunAt ? j.nextRunAt.dateValue : nil)
    managedBy = j.managedBy
    targetChatID = j.targetChatID
    storedTargetChatID = j.targetChatID
    disabledReason = j.disabledReason
    cancelsInProgress = j.concurrencyPolicy == .cancelInProgress
    mostRuns = j.concurrencyPolicy == .allowConcurrent ? Int(j.maxConcurrentRunCount) : 1
    storedMostRuns = mostRuns
    respectsSystemLoad = j.shouldRespectSystemLoad
  }
}

extension RepoSettings {
  public init(_ r: Bossanova_V1_RepoSettings) {
    let strategy: MergeStrategy
    switch r.mergeStrategy {
    case .rebase: strategy = .rebase
    case .squash: strategy = .squash
    default: strategy = .merge
    }
    self.init(
      displayName: r.displayName, mergeStrategy: strategy, canAutoMerge: r.canAutoMerge,
      canAutoMergeDependabot: r.canAutoMergeDependabot, canAutoRepair: r.canAutoRepair,
      shouldKeepBranchesCurrent: r.shouldKeepBranchesCurrent,
      shouldArchiveSessionsAfterMerge: r.shouldArchiveSessionsAfterMerge, canAutoDeleteBranches: r.canAutoDeleteBranches,
      canAutoRotate: r.canAutoRotate, isTrusted: r.isTrusted, setupScript: r.hasSetupScript ? r.setupScript : "",
      serveScript: r.hasServeScript ? r.serveScript : "", hasSealedScripts: r.hasSealedBody,
      updatedAt: r.hasUpdatedAt ? r.updatedAt.dateValue : nil)
    shouldArchiveSessionsAfterPrClose = r.shouldArchiveSessionsAfterPrClose
    shouldArchiveIdleSessions = r.shouldArchiveIdleSessions
    shouldCopyEnvFiles = r.shouldCopyEnvFiles
    shouldStackSameCode = r.hasShouldStackSameCode ? r.shouldStackSameCode : nil
    lookAfter = r.hasLookAfterPrs ? LookAfter(r.lookAfterPrs) : nil
    mergeRules = r.hasMergeRules ? MergeRules(r.mergeRules) : nil
  }
}

extension Google_Protobuf_Timestamp {
  /// A concurrency token sent back exactly as the server stored it. bossd keeps updated_at to the
  /// millisecond and compares the echoed value as text, but a Date's Double cannot hold a recent
  /// instant to the nanosecond (.668 comes back as .667999983), so the token is rounded to its
  /// millisecond with integer arithmetic.
  public init(millisecondsOf d: Date) {
    let ms = Int64((d.timeIntervalSince1970 * 1000).rounded())
    let (seconds, rest) = ms.quotientAndRemainder(dividingBy: 1000)
    self.init(seconds: seconds, nanos: Int32(rest) * 1_000_000)
  }
}

extension PullRequestOption {
  public init(_ p: Bossanova_V1_PRSummary) {
    self.init(
      number: Int(p.number), title: p.title, branch: p.headBranch, author: p.author, isDraft: p.isDraft,
      sessionID: p.sessionID.isEmpty ? nil : p.sessionID)
  }
}

extension IssueOption {
  public init(_ i: Bossanova_V1_TrackerIssue) {
    self.init(
      id: i.externalID, title: i.title, url: i.url, branch: i.existingBranch.isEmpty ? i.branchName : i.existingBranch,
      detail: i.description_p,
      // An opened issue has no sealed body left; an older computer's still has its real title.
      isUnreadable: i.hasSealedBody && i.title == SealedEnvelope.encryptedIssueTitle)
  }

  /// The proto form CreateSession takes.
  public var proto: Bossanova_V1_TrackerIssue {
    var t = Bossanova_V1_TrackerIssue()
    t.externalID = id
    t.title = title
    t.url = url
    t.branchName = branch
    t.description_p = detail
    return t
  }
}

extension AgentAccountInfo {
  public init(_ a: Bossanova_V1_AgentAccount) {
    self.init(
      id: a.id, provider: a.provider, label: a.label, status: a.status, health: a.health, tier: a.tier,
      priority: Int(a.priority), allowedModels: a.allowedModels,
      cooldownUntil: a.hasCooldownUntil ? a.cooldownUntil.dateValue : nil,
      lastUsedAt: a.hasLastUsedAt ? a.lastUsedAt.dateValue : nil, lastTestError: a.lastTestError,
      checkOutcome: a.hasAuthCheck ? a.authCheck.outcome : "", checkFailureClass: a.hasAuthCheck ? a.authCheck.failureClass : "",
      usage: a.hasUsage ? AccountUsage(a.usage) : nil)
    syncedID = a.syncedAgentAccountID
    planLeft = a.hasPlanLeft && a.planLeft.hasResetsAt ? PlanLeft(a.planLeft) : nil
  }
}

extension AccountUsage {
  public init(_ u: Bossanova_V1_UsageSnapshot) {
    self.init(
      util5h: u.util5H, util7d: u.util7D, reset5h: u.hasReset5H ? u.reset5H.dateValue : nil,
      reset7d: u.hasReset7D ? u.reset7D.dateValue : nil, status: u.status, fetchedAt: u.hasFetchedAt ? u.fetchedAt.dateValue : nil,
      modelWindows: u.modelWindows.map { ModelWindow(name: $0.modelName, util: $0.util, resetsAt: $0.hasResetsAt ? $0.resetsAt.dateValue : nil) })
  }
}

extension SyncedAgentAccount {
  public init(_ a: Bossanova_V1_SyncedAgentAccount) {
    self.init(
      id: a.id, provider: a.provider, label: a.label, desiredStatus: a.desiredStatus, priority: Int(a.priority), syncScope: a.syncScope,
      version: a.version, isQuarantined: a.isQuarantined,
      members: a.members.map { Member(machineID: $0.daemonID, localAccountID: $0.localAgentAccountID, isSelected: $0.isSelected) })
  }
}

extension SyncedAccounts {
  public init(_ r: Bossanova_V1_ListSyncedAgentAccountsResponse) {
    self.init(
      accounts: r.accounts.map(SyncedAgentAccount.init),
      suggestions: r.suggestions.map { Suggestion(firstID: $0.firstID, secondID: $0.secondID) })
  }
}

extension SendOutcome {
  public init(_ r: Bossanova_V1_SendChatMessageResponse) {
    self.init(
      delivered: r.delivered, deliveryState: r.deliveryState.rawValue, noticeText: r.noticeText, heldReplyID: r.heldReplyID)
  }

  public init(_ r: Bossanova_V1_ProxySendChatMessageResponse) {
    self.init(
      delivered: r.delivered, deliveryState: r.deliveryState.rawValue, noticeText: r.noticeText, heldReplyID: r.heldReplyID)
  }
}

extension HeldReply {
  public init(_ r: Bossanova_V1_HeldReply) {
    let state: State =
      switch r.state {
      case .delivering: .delivering
      case .failed: .failed
      case .unconfirmed: .unconfirmed
      case .waiting, .unspecified, .UNRECOGNIZED: .waiting
      }
    self.init(
      id: r.id, state: state, text: r.text,
      attachments: r.attachments.map { Attachment(uploadID: $0.uploadID, name: $0.name) }, reason: r.reason,
      createdAt: r.hasCreatedAt ? r.createdAt.dateValue : nil, isSealed: r.hasSealedBody)
  }
}

extension QuestionAnswer {
  var choices: Bossanova_V1_QuestionChoices? {
    guard case .choices(let indexes, let text) = self else { return nil }
    var c = Bossanova_V1_QuestionChoices()
    c.optionIndexes = indexes.map { UInt32($0) }
    c.text = text
    return c
  }

  public func apply(to req: inout Bossanova_V1_AnswerChatRequest) {
    switch self {
    case .option(let i): req.optionIndex = UInt32(i)
    case .text(let t): req.text = t
    case .choices: req.choices = choices!
    }
  }

  public func apply(to req: inout Bossanova_V1_ProxyAnswerChatQuestionRequest) {
    switch self {
    case .option(let i): req.optionIndex = UInt32(i)
    case .text(let t): req.text = t
    case .choices: req.choices = choices!
    }
  }
}

extension MergeOutcome {
  public init(pr: Int?, _ r: Bossanova_V1_OperatorMergeSessionResponse) {
    self.init(
      pr: pr, isMerged: r.isMerged, refusal: r.approval.reason, refusalDetail: r.approval.detail,
      trackerWrites: r.trackerWrites, trackerTicket: r.trackerTicket)
  }

  public init(pr: Int?, _ r: Bossanova_V1_ProxyOperatorMergeSessionResponse) {
    self.init(
      pr: pr, isMerged: r.isMerged, refusal: r.approval.reason, refusalDetail: r.approval.detail,
      trackerWrites: r.trackerWrites, trackerTicket: r.trackerTicket)
  }
}

extension OrgTrigger {
  init(_ t: Bossanova_V1_Trigger) {
    let kind: Kind
    switch t.typeConfig {
    case .github(let g): kind = .github(eventTypes: g.eventTypes)
    default: kind = .http(endpointPath: t.endpointPath)
    }
    self.init(
      id: t.id, name: t.name, isEnabled: t.isEnabled, typeName: t.triggerType, kind: kind,
      repoOriginURL: t.repoOriginURL, managedBy: t.managedBy,
      lastRun: t.hasLastInvocation
        ? TriggerRun(
          id: "", status: TriggerRun.Status(rawValue: t.lastInvocation.status.rawValue) ?? .unknown,
          reason: t.lastInvocation.decisionReason,
          receivedAt: t.lastInvocation.hasReceivedAt ? t.lastInvocation.receivedAt.dateValue : nil,
          sessionID: t.lastInvocation.sessionID)
        : nil)
  }
}

extension TriggerRun {
  init(_ i: Bossanova_V1_TriggerInvocation) {
    self.init(
      id: i.id, status: Status(rawValue: i.status.rawValue) ?? .unknown, reason: i.decisionReason,
      eventType: i.eventType, receivedAt: i.hasReceivedAt ? i.receivedAt.dateValue : nil, sessionID: i.sessionID,
      daemonID: i.daemonID, attempts: Int(i.attemptCount), errorDetail: i.errorDetail)
  }
}

extension OrgWebhook {
  init(_ w: Bossanova_V1_SessionWebhook) {
    self.init(
      id: w.id, url: w.url, description: w.description_p, eventTypes: w.eventTypes, isEnabled: w.isEnabled,
      format: w.format, managedBy: w.managedBy, isRetireOnly: w.isRetireOnly,
      isFullContent: w.contentMode == .full)
  }
}

extension WebhookDelivery {
  init(_ d: Bossanova_V1_SessionWebhookDelivery) {
    self.init(
      id: d.id, eventType: d.eventType, isTest: d.isTest, status: d.status, attempts: Int(d.attemptCount),
      lastResponseCode: d.hasLastResponseStatusCode ? Int(d.lastResponseStatusCode) : nil, lastError: d.lastError,
      createdAt: d.hasCreatedAt ? d.createdAt.dateValue : nil)
  }
}

extension ChatRole {
  init(_ r: Bossanova_V1_ChatRole) {
    switch r {
    case .build: self = .build
    case .repair: self = .repair
    case .verify: self = .verify
    case .operator: self = .person
    case .coordinator: self = .coordinator
    default: self = .unspecified
    }
  }
}
