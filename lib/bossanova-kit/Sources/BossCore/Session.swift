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
  public var statusDetail: String

  public init(
    kind: AttentionKind = .unspecified, sentence: String = "", since: Date? = nil,
    progressLabel: String = "", targetChatID: String = "", proofURL: String = "",
    isUnverified: Bool = false, shouldShowDisplayLabel: Bool = false,
    confidence: Confidence = .unspecified, loweredBy: [String] = [], asks: [String] = [],
    statusPhrase: String = "", statusDetail: String = ""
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
  public var archivePending: Bool
  public var isMerging: Bool
  /// Set when the caller snoozed the session until it changes; snoozed sessions stay off lists.
  public var snoozedUntilChange: Bool
  public var createdAt: Date?
  public var updatedAt: Date?
  /// When the session went to the Trash; nil while it is live.
  public var archivedAt: Date?
  /// The rotation account the session is bound to on its machine; empty when none is.
  public var accountID: String = ""
  /// Designated the operator's orchestrator: it leads every list in its own Orchestrator group.
  public var isOrchestrator: Bool = false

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
    serviceLinks: [ServiceLink] = [], hasServeCommand: Bool = false, isServeRunning: Bool = false,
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
    self.archivePending = archivePending
    self.isMerging = isMerging
    self.snoozedUntilChange = snoozedUntilChange
    self.createdAt = createdAt
    self.updatedAt = updatedAt
    self.archivedAt = archivedAt
  }
}

extension Session {
  /// The confidence a row shows: the attention's level, else the PR's.
  public var confidence: Confidence {
    attention.confidence != .unspecified ? attention.confidence : mergedConfidence
  }
}
