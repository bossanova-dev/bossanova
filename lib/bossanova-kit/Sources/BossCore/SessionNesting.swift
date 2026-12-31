import Foundation

// A port of the web's parents and sub-sessions (services/web/src/features/sessions/lib/
// sessionNesting.ts). Each daemon names a sub-session's parent among its own sessions
// (parentSessionID) or as a ticket (parentTrackerID), so only a client sees every sub-session of
// a ticket whose work spans machines, and the rollup is counted here. The one number it cannot
// see, the merged sub-sessions a daemon has archived, the daemon sends
// (parentArchivedMergedCount). Nesting is one level deep.

/// How sub-sessions are drawn: under their parent, as rows of their own, or only counted. One that
/// needs the person is drawn whichever is chosen.
public enum SubSessions: String, Sendable, CaseIterable, Codable {
  case flat, hidden, nested

  public var label: String {
    switch self {
    case .flat: "Flat"
    case .hidden: "Hidden"
    case .nested: "Nested"
    }
  }
}

public struct SessionRollup: Sendable, Equatable {
  /// Every sub-session, the archived merged ones included.
  public var total: Int
  public var merged: Int
  public var needs: Int
  public var working: Int

  public init(total: Int = 0, merged: Int = 0, needs: Int = 0, working: Int = 0) {
    self.total = total
    self.merged = merged
    self.needs = needs
    self.working = working
  }

  /// "4 of 6 merged · 1 needs you · 1 working", leaving out what is zero.
  public var text: String {
    [
      total > 0 ? "\(merged) of \(total) merged" : "",
      needs > 0 ? "\(needs) \(needs == 1 ? "needs" : "need") you" : "",
      working > 0 ? "\(working) working" : "",
    ].filter { !$0.isEmpty }.joined(separator: " · ")
  }
}

/// A parent, a session or a ticket, and the sub-sessions under it.
public struct SessionFamily: Sendable, Equatable, Identifiable {
  public var key: String
  /// The parent session's title, else the parent ticket.
  public var name: String
  /// The parent ticket, empty when the parent is not a ticket.
  public var ticket: String
  /// The parent session, when the list holds one.
  public var parent: Session?
  /// Every sub-session the list holds, whatever the filters hide.
  public var children: [Session]
  /// Merged sub-sessions that are archived, so not in the list.
  public var archived: Int
  public var rollup: SessionRollup

  public var id: String { key }
}

extension Session {
  /// Merged, by its state or by the status its daemon words.
  public var isMerged: Bool { isStateMerged || displayLabel == "✓ merged" }

  /// Asks something of the person; a snoozed session does not.
  public var needsPerson: Bool { !snoozedUntilChange && need != nil }

  /// The name a parent's row and a sub-session's "in …" use.
  public var familyName: String {
    if !title.isEmpty { return displayTitle }
    return branchName.isEmpty ? id : branchName
  }
}

public struct SessionFamilies: Sendable, Equatable {
  /// Ticket parents first, then session parents, each in the order the list holds them.
  public private(set) var all: [SessionFamily] = []
  /// By sub-session id, the family it belongs to.
  public private(set) var parentOf: [String: SessionFamily] = [:]
  /// By parent session id, the family it heads.
  public private(set) var headedBy: [String: SessionFamily] = [:]

  public init() {}

  private struct Gathered {
    var ticket = ""
    var parent: Session?
    var children: [Session] = []
  }

  /// Groups `sessions`, everything the person can see, into families. A parent session the list
  /// does not hold (archived, deleted or not visible) leaves its sub-session top-level.
  public init(_ sessions: [Session]) {
    let byID = Dictionary(sessions.map { ($0.id, $0) }, uniquingKeysWith: { _, last in last })
    func isChild(_ s: Session) -> Bool { !s.parentTrackerID.isEmpty || byID[s.parentSessionID] != nil }
    var keys: [String] = []
    var gathered: [String: Gathered] = [:]
    for s in sessions where !s.parentTrackerID.isEmpty {
      let key = Self.ticketKey(s)
      if gathered[key] == nil {
        keys.append(key)
        gathered[key] = Gathered(ticket: s.parentTrackerID)
      }
      gathered[key]?.children.append(s)
    }
    // By parent session id, the family it heads.
    var headed: [String: String] = [:]
    for key in keys {
      // The oldest session a sub-session names as its parent. One that is itself a sub-session
      // heads nothing.
      let named = (gathered[key]?.children ?? []).compactMap { byID[$0.parentSessionID] }.filter { !isChild($0) }
      guard let parent = named.enumerated().min(by: { x, y in
        let (a, b) = (Self.created(x.element), Self.created(y.element))
        return a != b ? a < b : x.offset < y.offset
      })?.element else { continue }
      gathered[key]?.parent = parent
      headed[parent.id] = key
    }
    func own(_ parent: Session) -> String {
      if let key = headed[parent.id] { return key }
      let key = "session:\(parent.id)"
      headed[parent.id] = key
      keys.append(key)
      gathered[key] = Gathered(parent: parent)
      return key
    }
    for s in sessions where s.parentTrackerID.isEmpty {
      guard let parent = byID[s.parentSessionID], !isChild(parent) else { continue }
      let key = own(parent)
      gathered[key]?.children.append(s)
    }
    // A parent whose sub-sessions are all merged and archived still has a rollup.
    for s in sessions where !isChild(s) && s.parentArchivedMergedCount > 0 {
      _ = own(s)
    }
    all = keys.compactMap { key in gathered[key].map { Self.family(key, $0) } }
    for family in all {
      for child in family.children { parentOf[child.id] = family }
      if let parent = family.parent { headedBy[parent.id] = family }
    }
  }

  /// A tracker's keys are per organization, and a GitHub issue number is per repository.
  private static func ticketKey(_ s: Session) -> String {
    let ticket = s.parentTrackerID
    let repo = ticket.hasPrefix("GH-") ? Repository.key(originURL: s.repoOriginURL) : ""
    return ["ticket", s.organizationID, repo, ticket].joined(separator: ":")
  }

  private static func created(_ s: Session) -> Double { s.createdAt?.timeIntervalSince1970.rounded(.down) ?? 0 }

  /// Each daemon counts its own archived sessions, and the rows of one family on that daemon
  /// carry that count or part of it, so the largest stands for it.
  private static func archived(_ members: [Session]) -> Int {
    var byDaemon: [String: Int] = [:]
    for s in members { byDaemon[s.daemonID] = max(byDaemon[s.daemonID] ?? 0, s.parentArchivedMergedCount) }
    return byDaemon.values.reduce(0, +)
  }

  private static func family(_ key: String, _ g: Gathered) -> SessionFamily {
    let archived = archived((g.parent.map { [$0] } ?? []) + g.children)
    let open = g.children.filter { !$0.isMerged }
    let rollup = SessionRollup(
      total: g.children.count + archived, merged: g.children.count - open.count + archived,
      needs: open.count(where: \.needsPerson), working: open.count { $0.countsAsWorking && !$0.needsPerson })
    return SessionFamily(
      key: key, name: g.parent?.familyName ?? g.ticket, ticket: g.ticket, parent: g.parent,
      children: g.children, archived: archived, rollup: rollup)
  }
}
