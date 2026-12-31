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
    case .answer: "Question"
    case .unblock: "Fix"
    case .merge: "Merge"
    case .review: "Review"
    }
  }

  /// What a notification says under the session's title.
  public var notice: String {
    switch self {
    case .answer: "Has a question for you"
    case .unblock: "Needs a fix"
    case .merge: "Ready to merge"
    case .review: "Needs your review"
    }
  }
}

/// The list's groups, in display order.
public enum SessionGroup: String, Sendable, CaseIterable, Codable, Identifiable {
  case orchestrator, needs, working, idle

  public var id: String { rawValue }

  public var label: String {
    switch self {
    case .orchestrator: "Orchestrator"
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

  /// Orchestrator when designated one, whatever it needs; Needs you when something is asked of
  /// the operator; Working while a chat runs or a repair is about to; else Idle.
  public var group: SessionGroup {
    if isOrchestrator { return .orchestrator }
    if need != nil { return .needs }
    return countsAsWorking ? .working : .idle
  }

  /// A repair starts on it by itself (attention.FixingSoonLabel).
  public var isFixingSoon: Bool { attention.kind == .inProgress && attention.progressLabel == "fixing soon" }

  /// Its work goes on without the person: a chat runs, or a repair is about to start one.
  public var countsAsWorking: Bool { hasActiveChat || isFixingSoon }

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

  /// Negative when `a` sorts first, positive when `b` does, zero for a tie. Orchestrators lead
  /// every ordering.
  static func compare(_ a: Session, _ b: Session, _ o: SessionOrdering) -> Double {
    if a.isOrchestrator != b.isOrchestrator { return a.isOrchestrator ? -1 : 1 }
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

  /// The sidebar badge: sessions that need the operator and are not snoozed, an orchestrator's
  /// question included.
  public static func needsYouCount(_ sessions: [Session]) -> Int {
    listed(sessions).count { $0.need != nil }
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

/// How the list groups sessions, as the web's Grouping option offers it: Status, the default,
/// first, then the rest by name.
public enum ListGrouping: String, Sendable, CaseIterable, Codable {
  case status, machine, needs, ungrouped = "none", parent, repository

  public var label: String {
    switch self {
    case .status: "Status"
    case .machine: "Computer"
    case .needs: "Needs"
    case .ungrouped: "None"
    case .parent: "Parent"
    case .repository: "Repository"
    }
  }
}

/// One group of the list, or one column of the board, whatever the grouping.
public struct ListGroup: Sendable, Equatable, Identifiable {
  public var id: String
  public var label: String
  /// The sessions the group counts, those on its rows, folded or hidden, in the display ordering.
  public var sessions: [Session]
  /// The group's count without the filters and Find; the idle toggle still applies.
  public var total: Int
  /// The group's rows, in the display ordering.
  public var items: [ListItem]
  /// Grouped by parent: the parent the group is, whose rollup its band shows.
  public var family: SessionFamily?
  /// The list draws no band: the group is everything.
  public var isBare: Bool
  /// How many it holds, a parent row with no session of its own standing for one.
  public var count: Int

  public init(
    id: String, label: String, sessions: [Session], total: Int? = nil, items: [ListItem]? = nil,
    family: SessionFamily? = nil, isBare: Bool = false, count: Int? = nil
  ) {
    self.id = id
    self.label = label
    self.sessions = sessions
    self.items = items ?? sessions.map { .session(ListRow($0)) }
    self.family = family
    self.isBare = isBare
    self.count = count ?? sessions.count
    self.total = total ?? self.count
  }
}

/// The board's columns while filtered (the web's BoardColumns): those drawn, and those the
/// filters emptied, which fold into Hidden columns.
public struct BoardColumns: Sendable, Equatable {
  public var shown: [ListGroup]
  public var hidden: [ListGroup]
}

extension SessionGrouping {
  /// The list's groups for `grouping`, in the web's order, each sorted, empty groups dropped.
  /// Repository groups follow `repositories`' order, then any other repository a session has.
  public static func listGroups(
    _ sessions: [Session], grouping: ListGrouping, ordering: SessionOrdering = .quickest, showIdle: Bool = true,
    repositories: [Repository] = []
  ) -> [ListGroup] {
    let shown = unfiltered(sessions, showIdle: showIdle)
    return boardGroups(
      visible: shown, unfiltered: shown, grouping: grouping, ordering: ordering, layout: .list, repositories: repositories)
  }

  /// The sessions the page would show with no filter or Find: not snoozed, and past the idle
  /// toggle.
  public static func unfiltered(_ sessions: [Session], showIdle: Bool) -> [Session] {
    listed(sessions).filter { showIdle || $0.group != .idle }
  }

  /// The groups to draw (the web's `boardGroups`): `visible` split by `grouping`, each in
  /// `ordering`, counted against `unfiltered`. The list drops a group with nothing on screen; the
  /// board keeps a column the filters emptied, so it can fold it into Hidden columns. `families`
  /// is of every session the person can see, so a rollup does not change with the filter.
  public static func boardGroups(
    visible: [Session], unfiltered: [Session], grouping: ListGrouping, ordering: SessionOrdering,
    layout: SessionsLayout, repositories: [Repository] = [], machines: [Machine] = [],
    families: SessionFamilies = SessionFamilies(), subSessions: SubSessions = .nested
  ) -> [ListGroup] {
    let key = groupKey(grouping, families: families)
    let arrangement = RowArrangement(
      families: families, mode: subSessions, keyOf: key, byStatus: grouping == .status,
      byColumn: layout == .board && grouping == .status && subSessions == .nested, byParent: grouping == .parent, compare: { compare($0, $1, ordering) })
    let shown = arrangement.rows(visible)
    let all = arrangement.rows(unfiltered)
    return shapes(grouping, repositories: repositories, machines: machines, families: families, sessions: unfiltered)
      .compactMap { shape in
        let rows = shown[shape.id] ?? GroupRows()
        let total = all[shape.id]?.count ?? 0
        guard !rows.items.isEmpty || (layout == .board && total > 0) else { return nil }
        return ListGroup(
          id: shape.id, label: shape.label, sessions: rows.sessions, total: total, items: rows.items,
          family: shape.family, isBare: shape.isBare, count: rows.count)
      }
  }

  private static let noParent = "none"
  private static let everything = "all"

  static func groupKey(_ grouping: ListGrouping, families: SessionFamilies) -> (Session) -> String {
    switch grouping {
    case .status: { $0.group.rawValue }
    case .needs: { $0.need?.rawValue ?? "none" }
    case .repository: { Repository.key(originURL: $0.repoOriginURL) }
    case .machine: { $0.daemonID }
    case .parent: { (families.parentOf[$0.id] ?? families.headedBy[$0.id])?.key ?? noParent }
    case .ungrouped: { _ in everything }
    }
  }

  struct GroupShape {
    var id: String
    var label: String
    var family: SessionFamily?
    var isBare = false
  }

  /// Every group `grouping` can show, in board order. Repositories and machines come in the order
  /// of their lists, then any other a session names.
  static func shapes(
    _ grouping: ListGrouping, repositories: [Repository], machines: [Machine], families: SessionFamilies,
    sessions: [Session]
  ) -> [GroupShape] {
    switch grouping {
    case .status:
      return SessionGroup.allCases.map { GroupShape(id: $0.rawValue, label: $0.label) }
    case .needs:
      return SessionNeed.allCases.map { GroupShape(id: $0.rawValue, label: $0.label) }
        + [GroupShape(id: "none", label: "Nothing needed")]
    case .repository:
      var seen = Set<String>()
      var list: [GroupShape] = []
      for r in repositories where seen.insert(r.id).inserted { list.append(GroupShape(id: r.id, label: r.displayName)) }
      for s in sessions {
        let k = Repository.key(originURL: s.repoOriginURL)
        if seen.insert(k).inserted {
          list.append(GroupShape(id: k, label: s.repoDisplayName.isEmpty ? k : s.repoDisplayName))
        }
      }
      return list
    case .machine:
      var seen = Set<String>()
      var list: [GroupShape] = []
      // A hostname two machines share names each by its id too, as the web's daemon filter does.
      let names = machines.map { $0.hostname.isEmpty ? $0.id : $0.hostname }
      for (m, name) in zip(machines, names) where seen.insert(m.id).inserted {
        list.append(GroupShape(id: m.id, label: names.count { $0 == name } > 1 ? "\(name) (\(m.id))" : name))
      }
      for s in sessions where seen.insert(s.daemonID).inserted {
        list.append(GroupShape(id: s.daemonID, label: s.daemonID))
      }
      return list
    case .parent:
      let named = families.all.enumerated().sorted { x, y in
        let order = x.element.name.localizedCompare(y.element.name)
        return order == .orderedSame ? x.offset < y.offset : order == .orderedAscending
      }.map { GroupShape(id: $0.element.key, label: $0.element.name, family: $0.element) }
      return named + [GroupShape(id: noParent, label: "No parent")]
    case .ungrouped:
      return [GroupShape(id: everything, label: "All sessions", isBare: true)]
    }
  }

  /// A column's or group's count: "3", or "3 of 5" while filtered and short of its total.
  public static func groupCount(_ group: ListGroup, filtered: Bool) -> String {
    let shown = group.count
    return filtered && shown != group.total ? "\(shown) of \(group.total)" : "\(shown)"
  }

  /// While filtered, a column with nothing on screen moves to Hidden columns unless the operator
  /// showed it again.
  public static func boardColumns(_ groups: [ListGroup], filtered: Bool, shownAgain: Set<String>) -> BoardColumns {
    guard filtered else { return BoardColumns(shown: groups, hidden: []) }
    let kept = { (g: ListGroup) in !g.items.isEmpty || shownAgain.contains(g.id) }
    return BoardColumns(shown: groups.filter(kept), hidden: groups.filter { !kept($0) })
  }

  /// How many sessions the view, its filter and Find leave off the page that Clear filters
  /// brings back: neither snoozed ones nor idle ones Display options hides.
  public static func hiddenCount(_ sessions: [Session], visible: [Session], showIdle: Bool) -> Int {
    unfiltered(sessions, showIdle: showIdle).count - unfiltered(visible, showIdle: showIdle).count
  }
}
