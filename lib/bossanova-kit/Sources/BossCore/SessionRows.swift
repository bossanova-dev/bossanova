import Foundation

// A port of the web's rows (services/web/src/features/sessions/lib/boardRows.ts and the drawn rows
// of sessionBoard.ts): which sessions of a group stand alone, which sit under a parent's row, and
// which name their parent instead. A sub-session that needs the person is always a row: in Needs
// you where the page is grouped by status, else in its group, whatever is folded or hidden.

/// A session's row, with the parent it names when drawn away from it.
public struct ListRow: Sendable, Equatable {
  public var session: Session
  public var crumb: SessionFamily?

  public init(_ session: Session, crumb: SessionFamily? = nil) {
    self.session = session
    self.crumb = crumb
  }
}

/// A parent's row and the sub-sessions under it.
public struct FamilyItem: Sendable, Equatable {
  public var family: SessionFamily
  /// The parent session's own row, where it is drawn here; else the parent's name stands for it.
  public var header: Session?
  /// The sub-sessions drawn under it while it is open.
  public var rows: [ListRow]
  public var canFold: Bool
  /// Sub-sessions drawn in Needs you instead of here.
  public var pulled: Int
  /// Stands for the parent's name where no session row does; one per group it is drawn in.
  public var nameID: String

  /// What the keys highlight for the parent's row.
  public var rowID: String { header?.id ?? nameID }

  /// The sub-sessions drawn: folded, only those that need the person.
  public func shownRows(isOpen: Bool) -> [ListRow] {
    !canFold || isOpen ? rows : rows.filter { $0.session.needsPerson }
  }

  /// Why an open parent draws fewer rows than its rollup counts; empty when it draws them all.
  public var note: String {
    [
      pulled > 0 ? "\(pulled) in Needs you" : "",
      family.archived > 0 ? "\(family.archived) merged and archived" : "",
    ].filter { !$0.isEmpty }.joined(separator: " · ")
  }

  /// The line under the parent: its ticket, unless that is its name or `ticketShown` already by
  /// the parent's own row, then the rollup.
  public func rollupLine(ticketShown: Bool) -> String {
    let isNamed = family.ticket.isEmpty || family.ticket == family.name
      || (ticketShown && header?.trackerID == family.ticket)
    return [isNamed ? "" : family.ticket, family.rollup.text].filter { !$0.isEmpty }.joined(separator: " · ")
  }
}

public enum ListItem: Sendable, Equatable, Identifiable {
  case session(ListRow)
  case family(FamilyItem)

  public var id: String {
    switch self {
    case .session(let row): row.session.id
    case .family(let item): "family:\(item.family.key)"
    }
  }
}

/// One line of a group as drawn, top to bottom.
public enum ListLine: Sendable, Equatable, Identifiable {
  /// A session's row, indented under its parent's when it is a sub-session of it.
  case row(ListRow, isIndented: Bool)
  /// A parent's row with its rollup.
  case parent(FamilyItem)
  /// Under an open parent: why it draws fewer rows than it counts.
  case note(String, parentID: String)

  /// The session the line draws a row for.
  public var session: Session? {
    switch self {
    case .row(let row, _): row.session
    case .parent(let item): item.header
    case .note: nil
    }
  }

  /// A session's line keeps the session's id wherever it moves, so the highlight stays on it.
  public var id: String {
    switch self {
    case .row(let row, _): row.session.id
    case .parent(let item): item.rowID
    case .note(_, let parentID): "note:\(parentID)"
    }
  }
}

/// One group's rows, and every session it counts, drawn, folded or hidden.
struct GroupRows {
  var items: [ListItem] = []
  var sessions: [Session] = []

  /// A parent row with no session of its own still stands for one.
  var count: Int {
    let bare = items.count {
      if case .family(let item) = $0 { item.header == nil && !item.family.children.isEmpty } else { false }
    }
    return sessions.isEmpty ? bare : sessions.count
  }
}

struct RowArrangement {
  var families: SessionFamilies
  var mode: SubSessions
  var keyOf: (Session) -> String
  /// Grouped by status: a parent is one row, and Needs you takes what asks.
  var byStatus: Bool
  /// The board by status: a sub-session is in its own status's column, not its parent's.
  var byColumn: Bool
  /// Grouped by parent: the group's band is the parent, so no row nests.
  var byParent: Bool
  var compare: (Session, Session) -> Double

  /// The rows of every group that has any, by group key. `sessions` is in the order the backend
  /// returned, which breaks ties.
  func rows(_ sessions: [Session]) -> [String: GroupRows] {
    byParent ? byParentRows(sessions) : nestedRows(sessions)
  }

  private struct Placed {
    var item: ListItem
    /// In the display ordering.
    var sessions: [Session]
    /// Where the read put its first session.
    var at: Int
  }

  private struct Block {
    var header: Session?
    var kids: [Session] = []
    var pulled = 0
    var at: Int
  }

  /// Blocks by family key, in the order the read first named each.
  private struct Blocks {
    var keys: [String] = []
    var byKey: [String: Block] = [:]

    mutating func update(_ key: String, at: Int, _ change: (inout Block) -> Void) {
      if byKey[key] == nil {
        keys.append(key)
        byKey[key] = Block(at: at)
      }
      change(&byKey[key]!)
    }
  }

  /// Collects rows by group key, then orders each group.
  private struct Collected {
    var groups: [String: [Placed]] = [:]
    var compare: (Session, Session) -> Double

    mutating func add(_ key: String, _ item: ListItem, _ sessions: [Session], at: Int) {
      groups[key, default: []].append(Placed(item: item, sessions: stable(sessions), at: at))
    }

    mutating func session(_ key: String, _ row: ListRow, at: Int) {
      add(key, .session(row), [row.session], at: at)
    }

    func stable(_ sessions: [Session]) -> [Session] {
      sessions.enumerated().sorted { x, y in
        let c = compare(x.element, y.element)
        return c != 0 ? c < 0 : x.offset < y.offset
      }.map(\.element)
    }

    func sorted() -> [String: GroupRows] {
      groups.mapValues { placed in
        let ordered = placed.enumerated().sorted { x, y in
          let (a, b) = (x.element, y.element)
          // A parent row with no session of its own to sort by goes last.
          switch (a.sessions.first, b.sessions.first) {
          case (let first?, let second?):
            let c = compare(first, second)
            if c != 0 { return c < 0 }
          case (nil, _?): return false
          case (_?, nil): return true
          case (nil, nil): break
          }
          return a.at != b.at ? a.at < b.at : x.offset < y.offset
        }.map(\.element)
        return GroupRows(items: ordered.map(\.item), sessions: ordered.flatMap(\.sessions))
      }
    }
  }

  /// One group per parent: every session a row, the parent's own first.
  private func byParentRows(_ sessions: [Session]) -> [String: GroupRows] {
    var rows = Collected { a, b in
      let (x, y) = (families.headedBy[a.id] != nil, families.headedBy[b.id] != nil)
      return x == y ? compare(a, b) : (x ? -1 : 1)
    }
    for (at, s) in sessions.enumerated() { rows.session(keyOf(s), ListRow(s), at: at) }
    return rows.sorted()
  }

  private func nestedRows(_ sessions: [Session]) -> [String: GroupRows] {
    var rows = Collected(compare: compare)
    var blocks = Blocks()
    // Parents drawn in Needs you, in the order the read named them.
    var asking: [(key: String, session: Session, at: Int)] = []
    let nests = mode != .flat
    for (at, s) in sessions.enumerated() {
      let parent = families.parentOf[s.id]
      let headed = families.headedBy[s.id]
      let row = ListRow(s, crumb: parent)
      if let parent, nests, byStatus, s.needsPerson {
        rows.session(SessionGroup.needs.rawValue, row, at: at)
        blocks.update(parent.key, at: at) { $0.pulled += 1 }
      } else if let parent, nests {
        blocks.update(parent.key, at: at) { $0.kids.append(s) }
      } else if let headed, nests {
        if byStatus, !byColumn, s.group == .needs {
          asking.removeAll { $0.key == headed.key }
          asking.append((headed.key, s, at))
        } else {
          blocks.update(headed.key, at: at) { $0.header = s }
        }
      } else {
        rows.session(keyOf(s), row, at: at)
      }
    }
    let byKey = Dictionary(families.all.map { ($0.key, $0) }, uniquingKeysWith: { a, _ in a })
    // A parent that asks something is a row in Needs you. With nothing left to nest that row
    // carries the rollup; else its sub-sessions keep a parent row of their own further down.
    for (key, session, at) in asking {
      if let block = blocks.byKey[key], !block.kids.isEmpty {
        rows.session(SessionGroup.needs.rawValue, ListRow(session), at: at)
        continue
      }
      let pulled = blocks.byKey[key]?.pulled ?? 0
      blocks.byKey[key] = nil
      if let family = byKey[key] {
        add(family, Block(header: session, pulled: pulled, at: at), to: SessionGroup.needs.rawValue, &rows)
      }
    }
    for key in blocks.keys {
      guard let block = blocks.byKey[key], let family = byKey[key] else { continue }
      if byColumn {
        addToColumns(family, block, &rows)
      } else if byStatus {
        add(family, block, to: statusGroup(family, block).rawValue, &rows)
      } else {
        spread(family, block, &rows)
      }
    }
    return rows.sorted()
  }

  /// A family on the board by status: the parent in its own column over the sub-sessions that share
  /// it, the others in theirs, naming it. A parent that is only a ticket has no column, so its name
  /// heads its sub-sessions in each.
  private func addToColumns(_ family: SessionFamily, _ block: Block, _ rows: inout Collected) {
    guard family.parent != nil else { return spread(family, block, &rows) }
    let home = block.header.map(keyOf)
    for kid in block.kids where keyOf(kid) != home {
      rows.session(keyOf(kid), ListRow(kid, crumb: family), at: block.at)
    }
    guard let home else { return }
    var part = block
    part.kids = block.kids.filter { keyOf($0) == home }
    // The rest are in several columns, so no note says where; the rollup counts them.
    part.pulled = 0
    add(family, part, to: home, &rows)
  }

  /// A parent's one group under Status: with the orchestrators, else by what runs in it.
  private func statusGroup(_ family: SessionFamily, _ block: Block) -> SessionGroup {
    if block.header?.isOrchestrator == true { return .orchestrator }
    let members = (block.header.map { [$0] } ?? []) + block.kids
    let isWorking = members.contains(where: \.countsAsWorking) || (members.isEmpty && family.rollup.working > 0)
    return isWorking ? .working : .idle
  }

  private func add(_ family: SessionFamily, _ block: Block, to key: String, _ rows: inout Collected) {
    let drawn = rows.stable(mode == .hidden ? block.kids.filter(\.needsPerson) : block.kids)
    let item = FamilyItem(
      family: family, header: block.header,
      rows: drawn.map { ListRow($0, crumb: $0.needsPerson ? family : nil) },
      canFold: mode == .nested && !drawn.isEmpty, pulled: block.pulled, nameID: "parent:\(key):\(family.key)")
    rows.add(key, .family(item), (block.header.map { [$0] } ?? []) + block.kids, at: block.at)
  }

  /// A parent row that spans groups is drawn once in each, with that group's sub-sessions.
  private func spread(_ family: SessionFamily, _ block: Block, _ rows: inout Collected) {
    var keys: [String] = []
    for s in (block.header.map { [$0] } ?? []) + block.kids where !keys.contains(keyOf(s)) { keys.append(keyOf(s)) }
    for key in keys {
      var part = block
      part.header = block.header.flatMap { keyOf($0) == key ? $0 : nil }
      part.kids = block.kids.filter { keyOf($0) == key }
      add(family, part, to: key, &rows)
    }
  }
}

extension SessionGrouping {
  /// The rows a group draws, given what is folded. A folded group draws nothing, except that a
  /// folded parent group still shows what needs the person.
  public static func drawnItems(_ group: ListGroup, isFolded: Bool, subSessions: SubSessions) -> [ListItem] {
    guard let family = group.family else { return isFolded ? [] : group.items }
    return group.items.filter { item in
      guard case .session(let row) = item else { return !isFolded }
      if row.session.needsPerson { return true }
      return !isFolded && (subSessions != .hidden || family.parent?.id == row.session.id)
    }
  }

  /// A group's lines, top to bottom: a folded parent draws only its sub-sessions that need the
  /// person.
  public static func lines(_ items: [ListItem], isOpen: (String) -> Bool) -> [ListLine] {
    items.flatMap { item -> [ListLine] in
      switch item {
      case .session(let row): return [.row(row, isIndented: false)]
      case .family(let family):
        let open = isOpen(family.family.key)
        let rows = family.shownRows(isOpen: open).map { ListLine.row($0, isIndented: true) }
        let note = open ? family.note : ""
        return [.parent(family)] + rows + (note.isEmpty ? [] : [.note(note, parentID: family.rowID)])
      }
    }
  }

  /// The rows the keys walk. With `includesParentNames`, a parent with no session of its own is a
  /// stop too where it folds, so the keys can open it.
  public static func rowIDs(
    _ items: [ListItem], isOpen: (String) -> Bool, includesParentNames: Bool = false
  ) -> [String] {
    lines(items, isOpen: isOpen).compactMap { line in
      switch line {
      case .row(let row, _): row.session.id
      case .parent(let item): item.header?.id ?? (includesParentNames && item.canFold ? item.nameID : nil)
      case .note: nil
      }
    }
  }

  /// For each sub-session a folded parent hides, the parent's row, where the keys go on from when
  /// the highlighted session is folded away.
  public static func standIns(
    _ items: [ListItem], isOpen: (String) -> Bool, includesParentNames: Bool = false
  ) -> [String: String] {
    var out: [String: String] = [:]
    for case .family(let item) in items where item.canFold && !isOpen(item.family.key) {
      guard item.header != nil || includesParentNames else { continue }
      for row in item.rows where !row.session.needsPerson { out[row.session.id] = item.rowID }
    }
    return out
  }
}
