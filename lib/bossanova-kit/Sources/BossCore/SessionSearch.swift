import Foundation

extension Session {
  /// What Find in view and ⌘K search, as the web's sessionFindText: title, repository, ticket, PR
  /// number (with or without its #), branch, the reason it is here and labels.
  var findFields: [String] {
    [title, repoDisplayName, trackerID ?? "", prNumber.map { "#\($0)" } ?? "", branchName, attention.sentence]
      + labels.map(\.name)
  }

  /// Whether the session holds `needle`, already trimmed and lowercased.
  public func matchesFind(_ needle: String) -> Bool {
    needle.isEmpty || findFields.contains { $0.lowercased().contains(needle) }
  }

  /// A search result's state, in the list's own words.
  public var searchState: String {
    if let note = snoozeNote(now: Date()) { return note }
    return need?.label ?? (countsAsWorking ? "Working" : "Idle")
  }
}

/// ⌘K's session search, as the web's sessionSearch.ts: Find in view's own match, over sessions the
/// app has already read, so nothing typed here reaches the server.
public enum SessionSearch {
  /// How many results the menu draws; the rest are counted.
  public static let limit = 20

  /// Sessions matching `query`: the one a PR number or ticket key names, then the latest updated.
  public static func results(_ query: String, in sessions: [Session]) -> (hits: [Session], more: Int) {
    let needle = query.trimmingCharacters(in: .whitespaces).lowercased()
    if needle.isEmpty { return ([], 0) }
    func isNamed(_ s: Session) -> Bool {
      if let pr = s.prNumber, needle == "#\(pr)" || needle == String(pr) { return true }
      return s.trackerID?.lowercased() == needle
    }
    let found = sessions.filter { $0.matchesFind(needle) }.sorted { a, b in
      let (x, y) = (isNamed(a), isNamed(b))
      if x != y { return x }
      return (a.updatedAt ?? .distantPast) > (b.updatedAt ?? .distantPast)
    }
    return (Array(found.prefix(limit)), max(0, found.count - limit))
  }
}

/// A sidebar row for a session the operator made an orchestrator, as the web's orchestrators.ts.
public struct OrchestratorRow: Sendable, Equatable, Identifiable {
  public var session: Session
  /// How many things it asks of the operator: a session carries one ask at most.
  public var askCount: Int
  public var isWorking: Bool

  public var id: String { session.id }

  /// Every orchestrator, by name. A snoozed ask is out of the counts, so it is off here too.
  public static func list(_ sessions: [Session]) -> [OrchestratorRow] {
    sessions.filter(\.isOrchestrator)
      .map { OrchestratorRow(session: $0, askCount: $0.need != nil && !$0.snoozedUntilChange ? 1 : 0, isWorking: $0.hasActiveChat) }
      .sorted { $0.session.displayTitle.localizedStandardCompare($1.session.displayTitle) == .orderedAscending }
  }
}

extension ChatList {
  /// The chat that runs an orchestrator session: its newest coordinator chat.
  public var coordinatorChat: Chat? { newestFirst.first { $0.role == .coordinator } }
}
