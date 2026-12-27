import Foundation

// What the Agent accounts page's actions say and send, as the web's
// (services/web/src/features/accounts/components/AccountSuggestions.tsx,
// lib/useAccountMutations.ts and lib/accountEditRequest.ts).

/// A pair the registry thinks is one account seen twice, offered as Link or Keep separate.
public struct AccountSuggestion: Sendable, Equatable, Identifiable {
  public var first: SyncedAgentAccount
  public var second: SyncedAgentAccount

  public var id: String { "\(first.id):\(second.id)" }

  /// The account whose settings a link keeps by default: the one on more daemons, else the
  /// lower id.
  public var preferred: SyncedAgentAccount {
    first.members.count > second.members.count || (first.members.count == second.members.count && first.id < second.id)
      ? first : second
  }

  /// Whether linking needs asking which settings to keep: their status, priority or scope differ.
  public var settingsDiffer: Bool {
    first.desiredStatus != second.desiredStatus || first.priority != second.priority || first.syncScope != second.syncScope
  }

  /// `label on host, host`.
  public static func name(_ account: SyncedAgentAccount, _ machines: [Machine]) -> String {
    let hosts = account.members.map { m in machines.first { $0.id == m.machineID }?.hostname.nonEmpty ?? m.machineID }
    return "\(account.label.isEmpty ? account.id : account.label) on \(hosts.joined(separator: ", "))"
  }

  /// One account's settings, under its name in the keep-settings choice.
  public static func settings(_ account: SyncedAgentAccount) -> String {
    let scope = account.syncScope == SyncedAgentAccount.allDaemons ? "All computers" : "Selected computers"
    return "Status: \(account.desiredStatus) · Priority: \(account.priority) · Sync scope: \(scope)"
  }
}

extension SyncedAccounts {
  /// The suggestions whose two accounts the registry still lists.
  public var shownSuggestions: [AccountSuggestion] {
    suggestions.compactMap { s in
      guard let first = accounts.first(where: { $0.id == s.firstID }), let second = accounts.first(where: { $0.id == s.secondID })
      else { return nil }
      return AccountSuggestion(first: first, second: second)
    }
  }
}

extension AccountDisplayRow {
  /// The local copies Remove deletes: every member of a synced row.
  public var removeTargets: [AccountRow] { members }

  /// The member machines Remove cannot reach, which keep their copies.
  public func offlineMembers(_ machines: [Machine]) -> [String] {
    guard let synced else { return [] }
    let targets = Set(removeTargets.map(\.id))
    return synced.members.filter { !targets.contains($0.key) }.map { m in
      machines.first { $0.id == m.machineID }?.hostname.nonEmpty ?? m.machineID
    }
  }

  /// The remove confirmation's words: what goes, from where, and who keeps a copy.
  public func removeMessage(_ machines: [Machine]) -> String {
    let a = row.account
    let targets = removeTargets.map { $0.machineName.nonEmpty ?? $0.machineID }
    var text = "Remove \(name) (\(a.provider)) from \(Self.joinNames(targets))? "
    text += targets.count > 1 ? "The credential is deleted from each computer’s keyring." : "The credential is deleted from the computer keyring."
    let offline = offlineMembers(machines)
    if !offline.isEmpty {
      text += " \(Self.joinNames(offline)) \(offline.count > 1 ? "are" : "is") offline and "
      text += offline.count > 1 ? "keep their copies." : "keeps its copy."
    }
    return text
  }

  /// A synced account's Test asks which member's copy: one choice per member, offline ones with
  /// no copy to test.
  public func testChoices(_ machines: [Machine]) -> [(label: String, row: AccountRow?)] {
    (synced?.members ?? []).map { m in
      let local = members.first { $0.id == m.key }
      let host = machines.first { $0.id == m.machineID }?.hostname.nonEmpty ?? m.machineID
      return ("Test on \(host)\(local == nil ? " (offline)" : "")", local)
    }
  }

  /// "A", "A and B", "A, B and C".
  public static func joinNames(_ names: [String]) -> String {
    guard names.count > 1 else { return names.joined() }
    return "\(names.dropLast().joined(separator: ", ")) and \(names.last!)"
  }
}

/// The banner a finished Test raises. A test that reached no verdict is a warning, never a pass
/// or a failure.
public struct AccountNotice: Sendable, Equatable {
  public var text: String
  public var intent: DisplayIntent

  public init(_ text: String, _ intent: DisplayIntent) {
    self.text = text
    self.intent = intent
  }
}

extension AccountTestResult {
  /// The daemon's sentinels for a check that could not run, or ran on a credential replaced
  /// under it.
  static let noVerdict = [
    "provider verification unavailable", "provider verification inconclusive: credential changed during verification",
  ]

  public var notice: AccountNotice {
    let unavailable = !liveSmokeRan && Self.noVerdict.contains(detail)
    let undetermined = account?.checkSeverity == .undetermined
    let failed = !(unavailable || undetermined) && !(account?.lastTestError ?? "").isEmpty
    if !failed && (unavailable || undetermined) {
      return AccountNotice("Not verified: \(detail.nonEmpty ?? "account not tested")", .warning)
    }
    return AccountNotice(detail.nonEmpty ?? "Account tested", failed ? .danger : .success)
  }
}

extension AgentAccountEdit {
  /// One daemon's changes from the edit form: only what differs. A synced account's priority and
  /// status belong to the registry, so they are left out here.
  public static func local(
    _ account: AgentAccountInfo, isSynced: Bool, label: String, priority: String, status: String, allowedModels: String
  ) -> AgentAccountEdit {
    var edit = AgentAccountEdit()
    let label = label.trimmingCharacters(in: .whitespaces)
    if label != account.label { edit.label = label }
    if !isSynced, parsePriority(priority) != account.priority { edit.priority = parsePriority(priority) }
    if !isSynced, status != account.status { edit.status = status }
    let models = parseModels(allowedModels)
    if !models.isEmpty, models != account.allowedModels { edit.allowedModels = models }
    return edit
  }

  /// A priority field's number; blank or not a number is 0.
  public static func parsePriority(_ raw: String) -> Int {
    let digits = raw.trimmingCharacters(in: .whitespaces).prefix { $0.isNumber || $0 == "-" || $0 == "+" }
    return Int(digits) ?? 0
  }

  /// Model ids separated by spaces or commas.
  public static func parseModels(_ raw: String) -> [String] {
    raw.split { $0.isWhitespace || $0 == "," }.map(String.init)
  }
}

extension String {
  /// The string, or nil when it is empty.
  var nonEmpty: String? { isEmpty ? nil : self }
}
