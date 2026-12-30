import Foundation

/// An agent subscription a machine rotates through: its metadata, its last credential check and
/// its usage. Never its credential.
public struct AgentAccountInfo: Sendable, Equatable, Codable, Identifiable {
  public var id: String
  public var provider: String
  public var label: String
  /// "active" or "disabled".
  public var status: String
  /// "ok" or "failed".
  public var health: String
  /// The plan, free-form; empty when none was recorded.
  public var tier: String
  /// Lower is preferred.
  public var priority: Int
  public var allowedModels: [String]
  public var cooldownUntil: Date?
  public var lastUsedAt: Date?
  /// The last live credential test's failure, empty when it passed or never ran.
  public var lastTestError: String
  /// The last credential check's outcome ("" never, "healthy", "auth_invalid", …) and its class.
  public var checkOutcome: String
  public var checkFailureClass: String
  /// The usage snapshot, nil when the account was never probed.
  public var usage: AccountUsage?
  /// The account's id in the registry the person's computers share; empty for one of its own.
  public var syncedID = ""
  /// What its weekly limit would lose, and the tickets it could build instead.
  public var planLeft: PlanLeft?

  public init(
    id: String, provider: String, label: String, status: String = "active", health: String = "ok", tier: String = "",
    priority: Int = 0, allowedModels: [String] = [], cooldownUntil: Date? = nil, lastUsedAt: Date? = nil,
    lastTestError: String = "", checkOutcome: String = "", checkFailureClass: String = "", usage: AccountUsage? = nil
  ) {
    self.id = id
    self.provider = provider
    self.label = label
    self.status = status
    self.health = health
    self.tier = tier
    self.priority = priority
    self.allowedModels = allowedModels
    self.cooldownUntil = cooldownUntil
    self.lastUsedAt = lastUsedAt
    self.lastTestError = lastTestError
    self.checkOutcome = checkOutcome
    self.checkFailureClass = checkFailureClass
    self.usage = usage
  }
}

/// An account's cached rate-limit reading: the share of each window used, 0…1, and when it resets.
public struct AccountUsage: Sendable, Equatable, Codable {
  public struct ModelWindow: Sendable, Equatable, Codable {
    public var name: String
    public var util: Double
    public var resetsAt: Date?

    public init(name: String, util: Double, resetsAt: Date? = nil) {
      self.name = name
      self.util = util
      self.resetsAt = resetsAt
    }
  }

  public var util5h: Double
  public var util7d: Double
  public var reset5h: Date?
  public var reset7d: Date?
  public var status: String
  /// When it was probed; nil for a snapshot nothing filled in.
  public var fetchedAt: Date?
  public var modelWindows: [ModelWindow]

  public init(
    util5h: Double = 0, util7d: Double = 0, reset5h: Date? = nil, reset7d: Date? = nil, status: String = "",
    fetchedAt: Date? = nil, modelWindows: [ModelWindow] = []
  ) {
    self.util5h = util5h
    self.util7d = util7d
    self.reset5h = reset5h
    self.reset7d = reset7d
    self.status = status
    self.fetchedAt = fetchedAt
    self.modelWindows = modelWindows
  }
}

/// An account in the registry the caller's daemons share: the status, priority and sync scope
/// every member daemon follows, and which local account each member daemon holds it as.
public struct SyncedAgentAccount: Sendable, Equatable, Codable, Identifiable {
  public struct Member: Sendable, Equatable, Codable {
    public var machineID: String
    public var localAccountID: String
    public var isSelected: Bool

    public init(machineID: String, localAccountID: String, isSelected: Bool = true) {
      self.machineID = machineID
      self.localAccountID = localAccountID
      self.isSelected = isSelected
    }

    public var key: String { "\(machineID):\(localAccountID)" }
  }

  public static let allDaemons = "all_daemons"
  public static let selectedDaemons = "selected_daemons"

  public var id: String
  public var provider: String
  public var label: String
  public var desiredStatus: String
  public var priority: Int
  public var syncScope: String
  public var version: Int64
  public var isQuarantined: Bool
  public var members: [Member]

  public init(
    id: String, provider: String, label: String, desiredStatus: String = "active", priority: Int = 0,
    syncScope: String = SyncedAgentAccount.allDaemons, version: Int64 = 1, isQuarantined: Bool = false, members: [Member] = []
  ) {
    self.id = id
    self.provider = provider
    self.label = label
    self.desiredStatus = desiredStatus
    self.priority = priority
    self.syncScope = syncScope
    self.version = version
    self.isQuarantined = isQuarantined
    self.members = members
  }

  /// Whether the account syncs to a member's daemon: every member, or only the selected ones.
  public func isInScope(_ member: Member) -> Bool { syncScope != Self.selectedDaemons || member.isSelected }
}

/// The registry: the synced accounts, and pairs it thinks are one account seen twice.
public struct SyncedAccounts: Sendable, Equatable, Codable {
  public struct Suggestion: Sendable, Equatable, Codable {
    public var firstID: String
    public var secondID: String

    public init(firstID: String, secondID: String) {
      self.firstID = firstID
      self.secondID = secondID
    }
  }

  public var accounts: [SyncedAgentAccount]
  public var suggestions: [Suggestion]

  public init(accounts: [SyncedAgentAccount] = [], suggestions: [Suggestion] = []) {
    self.accounts = accounts
    self.suggestions = suggestions
  }
}

/// A live credential test's answer: the account as it now stands, whether the provider was asked,
/// and the daemon's words for what happened.
public struct AccountTestResult: Sendable, Equatable {
  public var account: AgentAccountInfo?
  public var liveSmokeRan: Bool
  public var detail: String

  public init(account: AgentAccountInfo?, liveSmokeRan: Bool, detail: String) {
    self.account = account
    self.liveSmokeRan = liveSmokeRan
    self.detail = detail
  }
}

/// A change to one daemon's copy of an account; nil fields stay as they are, and an empty
/// `allowedModels` keeps the stored set.
public struct AgentAccountEdit: Sendable, Equatable {
  public var label: String?
  public var priority: Int?
  public var status: String?
  public var allowedModels: [String]

  public init(label: String? = nil, priority: Int? = nil, status: String? = nil, allowedModels: [String] = []) {
    self.label = label
    self.priority = priority
    self.status = status
    self.allowedModels = allowedModels
  }

  public var isEmpty: Bool { label == nil && priority == nil && status == nil && allowedModels.isEmpty }
}

/// A change to a synced account's shared settings, which every member daemon follows.
public struct SyncedAccountEdit: Sendable, Equatable {
  public var status: String
  public var priority: Int
  public var scope: String
  /// The daemons a `selected_daemons` scope syncs to.
  public var selected: [String]

  public init(status: String, priority: Int, scope: String, selected: [String]) {
    self.status = status
    self.priority = priority
    self.scope = scope
    self.selected = selected
  }

  /// Whether it changes anything on `account`: a save that changes nothing is not sent.
  public func changes(_ account: SyncedAgentAccount) -> Bool {
    let previous = Set(account.members.filter(\.isSelected).map(\.machineID))
    return status != account.desiredStatus || priority != account.priority || scope != account.syncScope
      || previous != Set(selected)
  }
}
