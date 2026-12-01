import Foundation

// A port of the web's session grouping and ordering
// (services/web/src/features/sessions/lib/sessionFacets.ts and sessionBoard.ts). Both sides check
// the same fixture, Tests/BossCoreTests/Fixtures/session-groups.json, so a change to one rule
// fails the other side's tests until it is ported. Attention itself is computed on the server.

/// What the operator is asked to do.
public enum SessionNeed: String, Sendable, CaseIterable, Codable {
  case answer, unblock, merge, review

  public var label: String {
    switch self {
    case .answer: "Answer"
    case .unblock: "Unblock"
    case .merge: "Merge"
    case .review: "Review"
    }
  }
}

/// The list's three groups, in display order.
public enum SessionGroup: String, Sendable, CaseIterable, Codable, Identifiable {
  case needs, working, idle

  public var id: String { rawValue }

  public var label: String {
    switch self {
    case .needs: "Needs you"
    case .working: "Working"
    case .idle: "Idle"
    }
  }
}

public enum SessionOrdering: String, Sendable, CaseIterable, Codable {
  case quickest, smallest, confident, createdNewest, createdOldest, updated, updatedOldest

  public var label: String {
    switch self {
    case .quickest: "Quickest call first"
    case .smallest: "Smallest first"
    case .confident: "Confident first"
    case .createdNewest: "Created, newest first"
    case .createdOldest: "Created, oldest first"
    case .updated: "Updated, newest first"
    case .updatedOldest: "Updated, oldest first"
    }
  }
}

extension Session {
  public var need: SessionNeed? {
    switch attention.kind {
    case .question: .answer
    case .fix: .unblock
    case .merge: .merge
    case .review: .review
    default: nil
    }
  }

  /// Needs you when something is asked of the operator; Working while a chat runs; else Idle.
  public var group: SessionGroup {
    if need != nil { return .needs }
    return hasActiveChat ? .working : .idle
  }

  /// Size bucket by changed lines: under 300, up to 1,000, over 1,000.
  public var sizeBucket: String? {
    guard prNumber != nil else { return nil }
    let n = prAddedLines + prDeletedLines
    return n < 300 ? "s" : n <= 1000 ? "m" : "l"
  }
}

public enum SessionGrouping {
  static let needOrder: [SessionNeed] = [.answer, .unblock, .merge, .review]

  static func needRank(_ s: Session) -> Int {
    s.need.flatMap { needOrder.firstIndex(of: $0) } ?? needOrder.count
  }

  static func changedLines(_ s: Session) -> Double {
    s.prNumber == nil ? .infinity : Double(s.prAddedLines + s.prDeletedLines)
  }

  static func confidenceRank(_ s: Session) -> Int {
    [Confidence.high, .moderate, .low].firstIndex(of: s.confidence) ?? 3
  }

  static func time(_ d: Date?) -> Double { d?.timeIntervalSince1970 ?? 0 }

  /// Negative when `a` sorts first, positive when `b` does, zero for a tie.
  static func compare(_ a: Session, _ b: Session, _ o: SessionOrdering) -> Double {
    let byUpdated = time(b.updatedAt) - time(a.updatedAt)
    let byCreated = time(b.createdAt) - time(a.createdAt)
    switch o {
    case .quickest: return Double(needRank(a) - needRank(b))
    case .smallest:
      let (x, y) = (changedLines(a), changedLines(b))
      return x == y ? 0 : (x < y ? -1 : 1)
    case .confident:
      let r = confidenceRank(a) - confidenceRank(b)
      return r != 0 ? Double(r) : byUpdated
    case .createdNewest: return byCreated
    case .createdOldest: return -byCreated
    case .updated: return byUpdated
    case .updatedOldest: return -byUpdated
    }
  }

  /// A stable sort: ties keep the order the backend returned.
  public static func sorted(_ sessions: [Session], by o: SessionOrdering) -> [Session] {
    sessions.enumerated().sorted { x, y in
      let c = compare(x.element, y.element, o)
      return c != 0 ? c < 0 : x.offset < y.offset
    }.map(\.element)
  }

  /// Sessions that belong on a list: snoozed ones are left out until they change.
  public static func listed(_ sessions: [Session]) -> [Session] {
    sessions.filter { !$0.snoozedUntilChange }
  }

  /// The list's groups in display order, each sorted, empty groups dropped.
  public static func groups(
    _ sessions: [Session], ordering: SessionOrdering = .quickest, showIdle: Bool = true
  ) -> [(group: SessionGroup, sessions: [Session])] {
    let listed = listed(sessions)
    return SessionGroup.allCases.compactMap { g in
      if g == .idle && !showIdle { return nil }
      let members = sorted(listed.filter { $0.group == g }, by: ordering)
      return members.isEmpty ? nil : (g, members)
    }
  }

  /// The sidebar badge: sessions that need the operator and are not snoozed.
  public static func needsYouCount(_ sessions: [Session]) -> Int {
    listed(sessions).filter { $0.group == .needs }.count
  }
}

/// What the menu bar's mark shows at a glance: a problem to unblock (a conflict, failing checks, a
/// failed repair), else a question waiting on an answer, else nothing.
public enum MenuBarSignal: Sendable, Equatable {
  case problem, question, quiet

  public init(_ sessions: [Session]) {
    let needs = Set(SessionGrouping.listed(sessions).compactMap(\.need))
    self = needs.contains(.unblock) ? .problem : needs.contains(.answer) ? .question : .quiet
  }
}

/// How the list groups sessions, as the web's Grouping option offers.
public enum ListGrouping: String, Sendable, CaseIterable, Codable {
  case status, needs, repository

  public var label: String {
    switch self {
    case .status: "Status"
    case .needs: "Needs"
    case .repository: "Repository"
    }
  }
}

/// One group of the list, whatever the grouping.
public struct ListGroup: Sendable, Equatable, Identifiable {
  public var id: String
  public var label: String
  public var sessions: [Session]
}

extension SessionGrouping {
  /// The list's groups for `grouping`, in the web's order, each sorted, empty groups dropped.
  /// Repository groups follow `repositories`' order, then any other repository a session has.
  public static func listGroups(
    _ sessions: [Session], grouping: ListGrouping, ordering: SessionOrdering = .quickest, showIdle: Bool = true,
    repositories: [Repository] = []
  ) -> [ListGroup] {
    let listed = listed(sessions).filter { showIdle || $0.group != .idle }
    let shapes: [(String, String)]
    let key: (Session) -> String
    switch grouping {
    case .status:
      shapes = SessionGroup.allCases.map { ($0.rawValue, $0.label) }
      key = { $0.group.rawValue }
    case .needs:
      shapes = SessionNeed.allCases.map { ($0.rawValue, $0.label) } + [("none", "Nothing needed")]
      key = { $0.need?.rawValue ?? "none" }
    case .repository:
      var seen = Set<String>()
      var list: [(String, String)] = []
      for r in repositories where seen.insert(r.id).inserted { list.append((r.id, r.displayName)) }
      for s in listed {
        let k = Repository.key(originURL: s.repoOriginURL)
        if seen.insert(k).inserted { list.append((k, s.repoDisplayName.isEmpty ? k : s.repoDisplayName)) }
      }
      shapes = list
      key = { Repository.key(originURL: $0.repoOriginURL) }
    }
    return shapes.compactMap { id, label in
      let members = sorted(listed.filter { key($0) == id }, by: ordering)
      return members.isEmpty ? nil : ListGroup(id: id, label: label, sessions: members)
    }
  }
}
