import Foundation

/// A rotation account and the machine that holds it. Account ids are unique per machine only.
public struct AccountRow: Sendable, Equatable, Identifiable {
  public var account: AgentAccountInfo
  public var machineID: String
  public var machineName: String

  public init(account: AgentAccountInfo, machineID: String, machineName: String) {
    self.account = account
    self.machineID = machineID
    self.machineName = machineName
  }

  public var id: String { "\(machineID):\(account.id)" }
}

/// One row of the Agent accounts page, as the web's DisplayRow
/// (services/web/src/features/accounts/lib/syncedRows.ts): a machine's own account, or a synced
/// account folding every member machine's copy, drawn through a representative row that carries
/// the registry's label, status and priority and the freshest member usage.
public struct AccountDisplayRow: Sendable, Equatable, Identifiable {
  public var row: AccountRow
  public var synced: SyncedAgentAccount?
  public var members: [AccountRow]

  public var id: String { synced.map { "synced:\($0.id)" } ?? row.id }
  public var isSynced: Bool { synced != nil }

  public static func local(_ row: AccountRow) -> Self { AccountDisplayRow(row: row, synced: nil, members: [row]) }

  static func synced(_ account: SyncedAgentAccount, members: [AccountRow]) -> Self {
    let first = members.first
    let freshest = members.filter { $0.account.usage?.fetchedAt != nil }.max { a, b in
      a.account.usage!.fetchedAt! < b.account.usage!.fetchedAt!
    }
    var shown = first?.account ?? AgentAccountInfo(id: account.id, provider: account.provider, label: account.label)
    shown.label = account.label
    shown.provider = account.provider
    shown.status = account.desiredStatus
    shown.priority = account.priority
    shown.usage = freshest?.account.usage
    let row = AccountRow(account: shown, machineID: first?.machineID ?? "", machineName: first?.machineName ?? "")
    return AccountDisplayRow(row: row, synced: account, members: members)
  }

  /// The page's rows: each machine's accounts in order, a synced account where its first member
  /// is, then any synced account no online machine reported. `removed` holds the
  /// `machine:account` keys this page removed, which the registry lists until the daemon reports.
  public static func merge(_ rows: [AccountRow], registry: SyncedAccounts?, removed: Set<String> = []) -> [AccountDisplayRow] {
    let accounts = (registry?.accounts ?? []).compactMap { a -> SyncedAgentAccount? in
      var a = a
      let before = a.members.count
      a.members.removeAll { removed.contains($0.key) }
      return a.members.isEmpty && before > 0 ? nil : a
    }
    var owners: [String: SyncedAgentAccount] = [:]
    for a in accounts { for m in a.members { owners[m.key] = a } }
    let kept = rows.filter { !removed.contains($0.id) }
    var result: [AccountDisplayRow] = []
    var emitted = Set<String>()
    for row in kept {
      guard let owner = owners[row.id] else {
        result.append(.local(row))
        continue
      }
      if emitted.insert(owner.id).inserted {
        result.append(.synced(owner, members: kept.filter { owners[$0.id]?.id == owner.id }))
      }
    }
    for a in accounts where !emitted.contains(a.id) { result.append(.synced(a, members: [])) }
    return result
  }
}

/// A row's status: its words, and its dot's colour.
public struct AccountStatus: Sendable, Equatable {
  public var text: String
  public var intent: DisplayIntent

  public init(_ text: String, _ intent: DisplayIntent) {
    self.text = text
    self.intent = intent
  }

  public static let active = AccountStatus("Active", .success)
  public var isActive: Bool { self == .active }
}

/// How much the last credential check says: never ran, passed, could not conclude, or the provider
/// rejected the credential. Not concluding is never an accusation.
public enum AccountCheckSeverity: Sendable, Equatable { case none, ok, undetermined, invalid }

extension AgentAccountInfo {
  public var checkSeverity: AccountCheckSeverity {
    switch checkOutcome {
    case "": .none
    case "healthy": .ok
    case "auth_invalid": .invalid
    // "transient", "unavailable", "refresh_chain_unproven", and any outcome a newer daemon writes.
    default: .undetermined
    }
  }

  /// The credential's health over both its health field and its last check, each state in its own
  /// word: failed, unverified, reauth needed, unchecked or OK.
  public var healthStatus: AccountStatus {
    let severity = checkSeverity
    if health == "failed" || severity == .invalid { return AccountStatus("failed", .danger) }
    if severity == .undetermined { return AccountStatus("unverified", .warning) }
    if severity == .ok && checkFailureClass == "credential_superseded" { return AccountStatus("reauth needed", .warning) }
    if severity == .none { return AccountStatus("unchecked", .success) }
    return AccountStatus("OK", .success)
  }

  /// When the limit lifts, or nil when it is not limited: the daemon's cooldown, else the later of
  /// the spent windows' resets.
  public func rateLimitedUntil(now: Date) -> Date? {
    if let c = cooldownUntil, c > now { return c }
    guard let u = usableUsage else { return nil }
    let resets = [u.util5h >= 1 ? u.reset5h : nil, u.util7d >= 1 ? u.reset7d : nil].compactMap { $0 }.filter { $0 > now }
    return resets.max()
  }
}

extension SyncedAgentAccount {
  /// The worst health among the member copies in scope; quarantine outranks them all.
  public func health(_ rows: [AccountRow]) -> AccountStatus {
    if isQuarantined { return AccountStatus("quarantined", .danger) }
    let scoped = Set(members.filter(isInScope).map(\.key))
    let statuses = rows.filter { scoped.contains($0.id) }.map(\.account.healthStatus)
    return statuses.first { $0.intent == .danger } ?? statuses.first { $0.intent == .warning } ?? statuses.first
      ?? AccountStatus("unavailable", .warning)
  }
}

extension AccountDisplayRow {
  static let allDaemonsScope = "All your daemons"
  static let providerNames = ["claude": "Claude", "codex": "Codex"]

  public var name: String { row.account.label.isEmpty ? row.account.id : row.account.label }

  /// `name · plan`; an account with no recorded plan names its provider.
  public var title: String {
    let a = row.account
    let plan = a.tier.isEmpty ? (Self.providerNames[a.provider] ?? a.provider) : a.tier
    return plan.isEmpty ? name : "\(name) · \(plan)"
  }

  /// Where it applies: its one machine, every daemon, or the chosen ones, offline ones marked.
  public func scope(_ machines: [Machine]) -> String {
    guard let synced else { return "Only on \(row.machineName.isEmpty ? row.machineID : row.machineName)" }
    if synced.syncScope != SyncedAgentAccount.selectedDaemons { return Self.allDaemonsScope }
    var names: [String] = []
    for m in synced.members where synced.isInScope(m) {
      let machine = machines.first { $0.id == m.machineID }
      let host = machine?.hostname.isEmpty == false ? machine!.hostname : m.machineID
      let name = machine?.isOnline == true ? host : "\(host) (offline)"
      if !names.contains(name) { names.append(name) }
    }
    return names.isEmpty ? "No daemons" : names.joined(separator: ", ")
  }

  /// How many live sessions use the row's account, across every member.
  public func inUse(_ counts: [String: Int]) -> Int { members.reduce(0) { $0 + (counts[$1.account.id] ?? 0) } }

  /// Where it applies, its priority, and the sessions using it. Anything but Active leads the line
  /// instead, since the dot is only a colour. To keep it to one line the priority gives way, and the
  /// scope stays only where it names a machine, which tells two machines' accounts of one name apart.
  public func description(_ machines: [Machine], inUse: Int, status: AccountStatus) -> String {
    let scope = scope(machines)
    var parts =
      status.isActive
      ? [scope, "priority \(row.account.priority)"]
      : [status.text] + (scope == Self.allDaemonsScope ? [] : [scope])
    if inUse > 0 { parts.append("in use by \(inUse) \(inUse == 1 ? "session" : "sessions")") }
    return parts.joined(separator: " · ")
  }

  /// The row's one status: disabled first, then a credential problem, then a limit, which
  /// lifts on its own, then a check that could not conclude.
  public func status(now: Date, calendar: Calendar = .current) -> AccountStatus {
    let a = row.account
    if a.status == "disabled" { return AccountStatus("Disabled", .muted) }
    let health = synced?.health(members) ?? a.healthStatus
    if health.intent == .danger { return AccountStatus(Self.sentence(health.text), .danger) }
    if let until = a.rateLimitedUntil(now: now) {
      return AccountStatus("Rate limited until \(Self.resetClock(until, now: now, calendar: calendar))", .warning)
    }
    if health.intent == .warning { return AccountStatus(Self.sentence(health.text), .warning) }
    return .active
  }

  /// The member a synced account is edited through: the first one in its sync scope.
  public var editable: AccountRow? {
    guard let synced else { return row }
    let inScope = Set(synced.members.filter(synced.isInScope).map(\.key))
    return members.first { inScope.contains($0.id) }
  }

  /// The time a limit lifts: `14:20` today, `Fri 14:20` on a later day.
  public static func resetClock(_ date: Date, now: Date, calendar: Calendar = .current) -> String {
    let c = calendar.dateComponents([.hour, .minute], from: date)
    let time = String(format: "%02d:%02d", c.hour ?? 0, c.minute ?? 0)
    if calendar.isDate(date, inSameDayAs: now) { return time }
    let f = DateFormatter()
    f.calendar = calendar
    f.timeZone = calendar.timeZone
    f.locale = calendar.locale ?? .current
    f.setLocalizedDateFormatFromTemplate("EEE")
    return "\(f.string(from: date)) \(time)"
  }

  static func sentence(_ word: String) -> String { word.prefix(1).uppercased() + word.dropFirst() }
}

/// The two groups the page draws: the synced accounts, then each machine's own.
public struct AccountGroups: Sendable, Equatable {
  public var synced: [AccountDisplayRow]
  public var local: [AccountDisplayRow]

  public init(_ rows: [AccountDisplayRow]) {
    synced = rows.filter(\.isSynced)
    local = rows.filter { !$0.isSynced }
  }

  /// The Synced group's last line: still loading, there are none, or nothing is registered at all.
  public static func note(isLoaded: Bool, total: Int, synced: Int, readFailed: Bool, onlineDaemons: Int) -> String {
    if !isLoaded { return "Loading accounts" }
    if synced > 0 { return "" }
    if total > 0 { return "No synced accounts" }
    if readFailed { return "" }
    return onlineDaemons == 0 ? "No accounts are registered. Start bossd on your machine to add one." : "No accounts are registered"
  }
}

extension Collection<Session> {
  /// How many live sessions each account id is bound to.
  public var accountUseCounts: [String: Int] {
    reduce(into: [:]) { counts, s in
      if !s.accountID.isEmpty, s.archivedAt == nil { counts[s.accountID, default: 0] += 1 }
    }
  }
}
