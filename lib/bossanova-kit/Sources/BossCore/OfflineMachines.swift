import Foundation

/// The caller's registered machines that are not connected, how sure that is, and what to say about
/// them, in the web's words (`offlineMachines.ts`).
public struct OfflineMachines: Sendable, Equatable {
  public enum Facts: Sendable, Equatable {
    /// The reads have not answered.
    case pending
    /// The connected machines cannot be read, or are not yet settled.
    case unknown
    case known
  }

  public var facts: Facts
  /// Most recently connected first.
  public var machines: [Machine]
  public var isAnyConnected: Bool
  /// The session list this was told from had sessions.
  public var hasListedSessions: Bool

  public init(
    facts: Facts = .pending, machines: [Machine] = [], isAnyConnected: Bool = false, hasListedSessions: Bool = false
  ) {
    self.facts = facts
    self.machines = machines.sorted { ($0.lastConnectedAt ?? .distantPast) > ($1.lastConnectedAt ?? .distantPast) }
    self.isAnyConnected = isAnyConnected
    self.hasListedSessions = hasListedSessions
  }

  /// This beside the sessions on screen, which can be newer than what it was told from: a machine
  /// with a listed session is connected, and sessions that have just gone leave nothing settled.
  public func beside(_ sessions: [Session]) -> OfflineMachines {
    var told = self
    told.machines.removeAll { machine in sessions.contains { $0.daemonID == machine.id } }
    if sessions.isEmpty, hasListedSessions, told.machines.isEmpty { told.facts = .unknown }
    return told
  }

  /// What to draw in place of a list with no session.
  public enum Empty: Sendable, Equatable {
    case offline, loading
    /// Nothing is settled, so only that there is nothing to list.
    case noSessions
    /// The account's machines are known not to be offline, so this may be a new account.
    case firstRun
  }

  public var empty: Empty {
    if !machines.isEmpty { return .offline }
    return switch facts {
    case .pending: .loading
    case .unknown: .noSessions
    case .known: .firstRun
    }
  }

  /// A machine last connected longer ago than this is not mentioned beside listed sessions.
  static let recentFor: TimeInterval = 24 * 3600

  public var title: String {
    machines.count == 1 ? "\(Self.name(machines[0])) is offline" : "\(machines.count) computers are offline"
  }

  /// When each machine last connected, then that its sessions come back. That promise is left out
  /// while a filter narrows the list, which may hide them when they do.
  public func detail(isFiltered: Bool, now: Date) -> String {
    let isOne = machines.count == 1
    var sentences = machines.compactMap { machine -> String? in
      let seen = machine.lastConnectedAt.map { "last connected \(RelativeTime.ago($0, now: now))" }
      guard isOne else { return "\(Self.name(machine)), \(seen ?? "no connection recorded")." }
      return seen.map { "\($0.prefix(1).uppercased())\($0.dropFirst())." }
    }
    if !isFiltered {
      sentences.append(isOne ? "Its sessions appear here when it reconnects." : "Their sessions appear here when they reconnect.")
    }
    return sentences.joined(separator: " ")
  }

  /// The one quiet line above listed sessions, about the machines that last connected within the
  /// past day; nil when there is none. The reconnect notice wins: behind it, who is offline may be
  /// old news.
  public func line(isFiltered: Bool, isNoticeShown: Bool, now: Date) -> String? {
    guard !isNoticeShown else { return nil }
    var recent = self
    recent.machines.removeAll { now.timeIntervalSince($0.lastConnectedAt ?? .distantPast) >= Self.recentFor }
    guard !recent.machines.isEmpty else { return nil }
    return "\(recent.title). \(recent.detail(isFiltered: isFiltered, now: now))"
  }

  private static func name(_ machine: Machine) -> String {
    machine.hostname.isEmpty ? machine.id : machine.hostname
  }
}

/// Since when each registered machine has been missing from the connected list. A deploy drops a
/// machine's stream, and it is off the list for the second or few it takes to reconnect.
public struct AbsenceHistory: Sendable {
  /// A little under the machines poll's interval, so that the next poll settles it.
  public static let confirmsAfter: TimeInterval = 8

  private var since: [String: Date] = [:]

  public init() {}

  /// Which of `missing`, from the answer at `answeredAt`, an answer at least `confirmsAfter`
  /// earlier lacked too.
  public mutating func confirmed(_ missing: [String], answeredAt: Date) -> Set<String> {
    since = Dictionary(missing.map { ($0, since[$0] ?? answeredAt) }, uniquingKeysWith: { a, _ in a })
    return Set(since.filter { answeredAt.timeIntervalSince($0.value) >= Self.confirmsAfter }.keys)
  }
}
