import Foundation

/// What a session asks of the operator, computed by the server (`lib/bossalib/attention`).
public enum AttentionKind: String, Sendable, Codable, CaseIterable {
  case unspecified, fix, question, review, merge, inProgress, done
}

/// The semantic colour a server-provided label carries; clients map it to styling.
public enum DisplayIntent: String, Sendable, Codable {
  case unspecified, success, warning, danger, muted, info
}

public enum ChecksState: String, Sendable, Codable {
  case unknown, pending, passed, failed
}

public enum Confidence: String, Sendable, Codable, CaseIterable {
  case unspecified, high, moderate, low, blocked, cannotAssess
}

public struct Attention: Sendable, Equatable, Codable {
  public var kind: AttentionKind
  public var sentence: String
  public var since: Date?
  public var progressLabel: String
  public var targetChatID: String
  public var proofURL: String
  public var isUnverified: Bool
  public var shouldShowDisplayLabel: Bool
  public var confidence: Confidence
  public var loweredBy: [String]
  public var asks: [String]
  /// The row's status as the server words it, at most 22 cells; render verbatim.
  public var statusPhrase: String
  public var alertKey: String = ""
  public var statusDetail: String
  /// The actions the server offers that a row's plan reads.
  public var actions: [AskFactAction] = []
  /// The verify sign-off codes the attention itself waits on.
  public var parkCodes: [String] = []
  /// The task the attention names, when it is one rather than the chat's own question.
  public var humanTaskID: String = ""

  public init(
    kind: AttentionKind = .unspecified, sentence: String = "", since: Date? = nil,
    progressLabel: String = "", targetChatID: String = "", proofURL: String = "",
    isUnverified: Bool = false, shouldShowDisplayLabel: Bool = false,
    confidence: Confidence = .unspecified, loweredBy: [String] = [], asks: [String] = [],
    statusPhrase: String = "", statusDetail: String = "", alertKey: String = "",
    actions: [AskFactAction] = [], parkCodes: [String] = [], humanTaskID: String = ""
  ) {
    self.kind = kind
    self.sentence = sentence
    self.since = since
    self.progressLabel = progressLabel
    self.targetChatID = targetChatID
    self.proofURL = proofURL
    self.isUnverified = isUnverified
    self.shouldShowDisplayLabel = shouldShowDisplayLabel
    self.confidence = confidence
    self.loweredBy = loweredBy
    self.asks = asks
    self.statusPhrase = statusPhrase
    self.statusDetail = statusDetail
    self.alertKey = alertKey
    self.actions = actions
    self.parkCodes = parkCodes
    self.humanTaskID = humanTaskID
  }

  public init(from decoder: any Decoder) throws {
    let values = try decoder.container(keyedBy: CodingKeys.self)
    self.kind = try values.decode(AttentionKind.self, forKey: .kind)
    self.sentence = try values.decode(String.self, forKey: .sentence)
    self.since = try values.decodeIfPresent(Date.self, forKey: .since)
    self.progressLabel = try values.decode(String.self, forKey: .progressLabel)
    self.targetChatID = try values.decode(String.self, forKey: .targetChatID)
    self.proofURL = try values.decode(String.self, forKey: .proofURL)
    self.isUnverified = try values.decode(Bool.self, forKey: .isUnverified)
    self.shouldShowDisplayLabel = try values.decode(Bool.self, forKey: .shouldShowDisplayLabel)
    self.confidence = try values.decode(Confidence.self, forKey: .confidence)
    self.loweredBy = try values.decode([String].self, forKey: .loweredBy)
    self.asks = try values.decode([String].self, forKey: .asks)
    self.statusPhrase = try values.decode(String.self, forKey: .statusPhrase)
    self.alertKey = try values.decodeIfPresent(String.self, forKey: .alertKey) ?? ""
    self.statusDetail = try values.decode(String.self, forKey: .statusDetail)
    self.actions = try values.decodeIfPresent([AskFactAction].self, forKey: .actions) ?? []
    self.parkCodes = try values.decodeIfPresent([String].self, forKey: .parkCodes) ?? []
    self.humanTaskID = try values.decodeIfPresent(String.self, forKey: .humanTaskID) ?? ""
  }
}

public struct SessionLabel: Sendable, Equatable, Hashable, Codable, Identifiable {
  public var id: String
  public var name: String
  /// A hex colour such as `#4b9df8`.
  public var color: String

  public init(id: String, name: String, color: String) {
    self.id = id
    self.name = name
    self.color = color
  }
}

public struct ServiceLink: Sendable, Equatable, Hashable, Codable {
  public var label: String
  public var url: String

  public init(label: String, url: String) {
    self.label = label
    self.url = url
  }
}

/// A session as every screen sees it, whichever backend it came from.
public struct Session: Sendable, Equatable, Identifiable, Codable {
  public var id: String
  public var title: String
  public var repoID: String
  public var repoDisplayName: String
  public var repoOriginURL: String
  public var organizationID: String
  public var daemonID: String
  public var branchName: String
  public var baseBranch: String
  public var prNumber: Int?
  public var prURL: String?
  public var prAuthorLogin: String
  public var prTargetBranch: String
  public var prHeadSHA: String
  /// The digest of the proof the review page shows; a send-back names it so a newer proof wins.
  public var prProofDigest: String = ""
  /// The PR's published review page, empty when its head has none.
  public var prProofURL: String = ""
  /// The head the published review page was made at; replies to it go to one chat per head.
  public var prProofHeadSHA: String = ""
  /// The verify park the PR's head waits under: the sign-off park the server serves whatever a
  /// chat is doing, else the attention's. A merge approves a REVIEW park and waives its codes.
  public var verifyParkKind: AttentionKind = .unspecified
  public var verifyParkCodes: [String] = []
  public var prAddedLines: Int
  public var prDeletedLines: Int
  public var prChangedFiles: Int
  public var checks: ChecksState
  /// The confidence the PR's proof carries; the attention's own level wins when it has one.
  public var mergedConfidence: Confidence
  public var trackerID: String?
  public var trackerURL: String?
  public var agentName: String
  public var model: String
  public var hasActiveChat: Bool
  public var chatCount: Int?
  public var workingChatCount: Int?
  public var displayLabel: String
  public var displayIntent: DisplayIntent
  public var displaySpinner: Bool
  public var attention: Attention
  public var labels: [SessionLabel]
  public var serviceLinks: [ServiceLink]
  public var hasServeCommand: Bool
  public var isServeRunning: Bool
  /// Why serving stopped by itself, or what its last links file got wrong.
  public var serveError: String
  public var archivePending: Bool
  public var isMerging: Bool
  /// Set while the caller has the session snoozed; snoozed sessions stay off lists. `snooze` says
  /// how long for at most.
  public var snoozedUntilChange: Bool
  public var snooze: SnoozeTerm?
  public var createdAt: Date?
  public var updatedAt: Date?
  /// When an agent that has since stopped last did something; nil while one works, so that its
  /// every step is not a change to the session.
  public var agentActiveAt: Date?
  /// When the session went to the Trash; nil while it is live.
  public var archivedAt: Date?
  /// The rotation account the session is bound to on its machine; empty when none is.
  public var accountID: String = ""
  /// Designated the operator's orchestrator: it leads every list in its own Orchestrator group.
  public var isOrchestrator: Bool = false
  public var isRepairPaused: Bool = false
  /// The PR's state where it is `conflict`, `failing` or `rejected`, else empty.
  public var prState: String = ""
  /// Why an automatic archiving rule archived the session; nil when a person or agent did.
  public var autoArchiveReason: AutoArchiveReason?
  /// Why an automatic archive left the live session alone; nil when none did.
  public var autoArchiveHold: AutoArchiveHold?
  /// The session this one is a sub-session of, among its machine's own; empty when it has none.
  public var parentSessionID: String = ""
  /// The ticket this one is a sub-session of; empty when it has none.
  public var parentTrackerID: String = ""
  /// Sub-sessions of this session's parent, or of this one when it is a parent itself, that its
  /// machine merged and archived, so no list holds them.
  public var parentArchivedMergedCount: Int = 0
  /// Its lifecycle reached merged, whatever its status says now.
  public var isStateMerged: Bool = false
  /// What its chats registered that they need the person for, oldest first.
  public var humanTasks: [HumanTask] = []
  /// Who reads the session, said only where a task was handed to a member.
  public var callerUserID: String = ""
  /// The account its machine is signed in to.
  public var ownerUserID: String = ""
  /// Its pull request is neither merged nor closed.
  public var isPROpen: Bool = false
  /// The branch its pull request goes to, and the repository's own; `prTargetBranch` wins.
  public var prBaseBranch: String = ""
  public var repoDefaultBranch: String = ""
  /// The open pull requests its own is stacked on, nearest first.
  public var stackedOn: [StackedOnPR] = []
  /// The session whose chat wrote this finished part before it went on with the next.
  public var splitFromSessionID: String = ""
  public var sameCode: SameCode?
  public var move: SessionMove?
  /// Its pull request was opened outside Bossanova, which only looks after it.
  public var isOpenedOutside: Bool = false
  /// The chat of another session that opened its pull request.
  public var prBuilder: PRBuilder?
  /// Its names are encrypted, and the key to them is on its way to this device. Not stored: a list
  /// read from disk is replaced by one that knows.
  public var isNameLoading = false

  private enum CodingKeys: String, CodingKey {
    case id, title, repoID, repoDisplayName, repoOriginURL, organizationID, daemonID, branchName, baseBranch, prNumber
    case prURL, prAuthorLogin, prTargetBranch, prHeadSHA, prProofDigest, prProofURL, prProofHeadSHA, verifyParkKind
    case verifyParkCodes, prAddedLines, prDeletedLines, prChangedFiles, checks, mergedConfidence, trackerID
    case trackerURL, agentName, model, hasActiveChat, chatCount, workingChatCount, displayLabel, displayIntent
    case displaySpinner, attention, labels, serviceLinks, hasServeCommand, isServeRunning, serveError, archivePending
    case isMerging, snoozedUntilChange, snooze, createdAt, updatedAt, agentActiveAt, archivedAt, accountID
    case isOrchestrator, isRepairPaused, prState, autoArchiveReason, autoArchiveHold, parentSessionID, parentTrackerID
    case parentArchivedMergedCount, isStateMerged, humanTasks, callerUserID, ownerUserID
    case isPROpen, prBaseBranch, repoDefaultBranch, stackedOn, splitFromSessionID, sameCode, move, isOpenedOutside, prBuilder
  }

  public init(
    id: String, title: String, repoID: String = "", repoDisplayName: String = "",
    repoOriginURL: String = "", organizationID: String = "", daemonID: String = "",
    branchName: String = "", baseBranch: String = "", prNumber: Int? = nil, prURL: String? = nil,
    prAuthorLogin: String = "", prTargetBranch: String = "", prHeadSHA: String = "",
    prAddedLines: Int = 0, prDeletedLines: Int = 0, prChangedFiles: Int = 0,
    checks: ChecksState = .unknown, mergedConfidence: Confidence = .unspecified, trackerID: String? = nil, trackerURL: String? = nil,
    agentName: String = "", model: String = "", hasActiveChat: Bool = false,
    chatCount: Int? = nil, workingChatCount: Int? = nil, displayLabel: String = "",
    displayIntent: DisplayIntent = .unspecified, displaySpinner: Bool = false,
    attention: Attention = Attention(), labels: [SessionLabel] = [],
    serviceLinks: [ServiceLink] = [], hasServeCommand: Bool = false, isServeRunning: Bool = false, serveError: String = "",
    archivePending: Bool = false, isMerging: Bool = false, snoozedUntilChange: Bool = false,
    createdAt: Date? = nil, updatedAt: Date? = nil, archivedAt: Date? = nil
  ) {
    self.id = id
    self.title = title
    self.repoID = repoID
    self.repoDisplayName = repoDisplayName
    self.repoOriginURL = repoOriginURL
    self.organizationID = organizationID
    self.daemonID = daemonID
    self.branchName = branchName
    self.baseBranch = baseBranch
    self.prNumber = prNumber
    self.prURL = prURL
    self.prAuthorLogin = prAuthorLogin
    self.prTargetBranch = prTargetBranch
    self.prHeadSHA = prHeadSHA
    self.prAddedLines = prAddedLines
    self.prDeletedLines = prDeletedLines
    self.prChangedFiles = prChangedFiles
    self.checks = checks
    self.mergedConfidence = mergedConfidence
    self.trackerID = trackerID
    self.trackerURL = trackerURL
    self.agentName = agentName
    self.model = model
    self.hasActiveChat = hasActiveChat
    self.chatCount = chatCount
    self.workingChatCount = workingChatCount
    self.displayLabel = displayLabel
    self.displayIntent = displayIntent
    self.displaySpinner = displaySpinner
    self.attention = attention
    self.labels = labels
    self.serviceLinks = serviceLinks
    self.hasServeCommand = hasServeCommand
    self.isServeRunning = isServeRunning
    self.serveError = serveError
    self.archivePending = archivePending
    self.isMerging = isMerging
    self.snoozedUntilChange = snoozedUntilChange
    self.createdAt = createdAt
    self.updatedAt = updatedAt
    self.archivedAt = archivedAt
  }

  public init(from decoder: any Decoder) throws {
    let values = try decoder.container(keyedBy: CodingKeys.self)
    self.id = try values.decode(String.self, forKey: .id)
    self.title = try values.decode(String.self, forKey: .title)
    self.repoID = try values.decode(String.self, forKey: .repoID)
    self.repoDisplayName = try values.decode(String.self, forKey: .repoDisplayName)
    self.repoOriginURL = try values.decode(String.self, forKey: .repoOriginURL)
    self.organizationID = try values.decode(String.self, forKey: .organizationID)
    self.daemonID = try values.decode(String.self, forKey: .daemonID)
    self.branchName = try values.decode(String.self, forKey: .branchName)
    self.baseBranch = try values.decode(String.self, forKey: .baseBranch)
    self.prNumber = try values.decodeIfPresent(Int.self, forKey: .prNumber)
    self.prURL = try values.decodeIfPresent(String.self, forKey: .prURL)
    self.prAuthorLogin = try values.decode(String.self, forKey: .prAuthorLogin)
    self.prTargetBranch = try values.decode(String.self, forKey: .prTargetBranch)
    self.prHeadSHA = try values.decode(String.self, forKey: .prHeadSHA)
    self.prProofDigest = try values.decode(String.self, forKey: .prProofDigest)
    self.prProofURL = try values.decode(String.self, forKey: .prProofURL)
    self.prProofHeadSHA = try values.decode(String.self, forKey: .prProofHeadSHA)
    self.verifyParkKind = try values.decode(AttentionKind.self, forKey: .verifyParkKind)
    self.verifyParkCodes = try values.decode([String].self, forKey: .verifyParkCodes)
    self.prAddedLines = try values.decode(Int.self, forKey: .prAddedLines)
    self.prDeletedLines = try values.decode(Int.self, forKey: .prDeletedLines)
    self.prChangedFiles = try values.decode(Int.self, forKey: .prChangedFiles)
    self.checks = try values.decode(ChecksState.self, forKey: .checks)
    self.mergedConfidence = try values.decode(Confidence.self, forKey: .mergedConfidence)
    self.trackerID = try values.decodeIfPresent(String.self, forKey: .trackerID)
    self.trackerURL = try values.decodeIfPresent(String.self, forKey: .trackerURL)
    self.agentName = try values.decode(String.self, forKey: .agentName)
    self.model = try values.decode(String.self, forKey: .model)
    self.hasActiveChat = try values.decode(Bool.self, forKey: .hasActiveChat)
    self.chatCount = try values.decodeIfPresent(Int.self, forKey: .chatCount)
    self.workingChatCount = try values.decodeIfPresent(Int.self, forKey: .workingChatCount)
    self.displayLabel = try values.decode(String.self, forKey: .displayLabel)
    self.displayIntent = try values.decode(DisplayIntent.self, forKey: .displayIntent)
    self.displaySpinner = try values.decode(Bool.self, forKey: .displaySpinner)
    self.attention = try values.decode(Attention.self, forKey: .attention)
    self.labels = try values.decode([SessionLabel].self, forKey: .labels)
    self.serviceLinks = try values.decode([ServiceLink].self, forKey: .serviceLinks)
    self.hasServeCommand = try values.decode(Bool.self, forKey: .hasServeCommand)
    self.isServeRunning = try values.decode(Bool.self, forKey: .isServeRunning)
    self.serveError = try values.decodeIfPresent(String.self, forKey: .serveError) ?? ""
    self.archivePending = try values.decode(Bool.self, forKey: .archivePending)
    self.isMerging = try values.decode(Bool.self, forKey: .isMerging)
    self.snoozedUntilChange = try values.decode(Bool.self, forKey: .snoozedUntilChange)
    self.snooze = try values.decodeIfPresent(SnoozeTerm.self, forKey: .snooze)
    self.createdAt = try values.decodeIfPresent(Date.self, forKey: .createdAt)
    self.updatedAt = try values.decodeIfPresent(Date.self, forKey: .updatedAt)
    self.agentActiveAt = try values.decodeIfPresent(Date.self, forKey: .agentActiveAt)
    self.archivedAt = try values.decodeIfPresent(Date.self, forKey: .archivedAt)
    self.accountID = try values.decode(String.self, forKey: .accountID)
    self.isOrchestrator = try values.decode(Bool.self, forKey: .isOrchestrator)
    self.isRepairPaused = try values.decodeIfPresent(Bool.self, forKey: .isRepairPaused) ?? false
    self.prState = try values.decodeIfPresent(String.self, forKey: .prState) ?? ""
    self.autoArchiveReason = try values.decodeIfPresent(AutoArchiveReason.self, forKey: .autoArchiveReason)
    self.autoArchiveHold = try values.decodeIfPresent(AutoArchiveHold.self, forKey: .autoArchiveHold)
    self.parentSessionID = try values.decodeIfPresent(String.self, forKey: .parentSessionID) ?? ""
    self.parentTrackerID = try values.decodeIfPresent(String.self, forKey: .parentTrackerID) ?? ""
    self.parentArchivedMergedCount = try values.decodeIfPresent(Int.self, forKey: .parentArchivedMergedCount) ?? 0
    self.isStateMerged = try values.decodeIfPresent(Bool.self, forKey: .isStateMerged) ?? false
    self.humanTasks = try values.decodeIfPresent([HumanTask].self, forKey: .humanTasks) ?? []
    self.callerUserID = try values.decodeIfPresent(String.self, forKey: .callerUserID) ?? ""
    self.ownerUserID = try values.decodeIfPresent(String.self, forKey: .ownerUserID) ?? ""
    self.isPROpen = try values.decodeIfPresent(Bool.self, forKey: .isPROpen) ?? false
    self.prBaseBranch = try values.decodeIfPresent(String.self, forKey: .prBaseBranch) ?? ""
    self.repoDefaultBranch = try values.decodeIfPresent(String.self, forKey: .repoDefaultBranch) ?? ""
    self.stackedOn = try values.decodeIfPresent([StackedOnPR].self, forKey: .stackedOn) ?? []
    self.splitFromSessionID = try values.decodeIfPresent(String.self, forKey: .splitFromSessionID) ?? ""
    self.sameCode = try values.decodeIfPresent(SameCode.self, forKey: .sameCode)
    self.move = try values.decodeIfPresent(SessionMove.self, forKey: .move)
    self.isOpenedOutside = try values.decodeIfPresent(Bool.self, forKey: .isOpenedOutside) ?? false
    self.prBuilder = try values.decodeIfPresent(PRBuilder.self, forKey: .prBuilder)
  }
}

extension Session {
  /// The confidence a row shows: the attention's level, else the PR's.
  public var confidence: Confidence {
    attention.confidence != .unspecified ? attention.confidence : mergedConfidence
  }
}
