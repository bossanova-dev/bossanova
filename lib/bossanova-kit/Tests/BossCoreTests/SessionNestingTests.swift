import Foundation
import Testing

@testable import BossCore

// The web's sessionNesting.test.ts cases: who belongs to whom, what a parent's row counts, and how
// each grouping and sub-sessions mode draws them.

private func session(
  _ id: String, parent: String = "", ticket: String = "", kind: AttentionKind = .unspecified, running: Bool = false,
  merged: Bool = false, daemon: String = "mac-1", organization: String = "org",
  origin: String = "https://github.com/acme/web", archived: Int = 0, snoozed: Bool = false
) -> Session {
  var s = Session(
    id: id, title: "Title \(id)", repoOriginURL: origin, organizationID: organization, daemonID: daemon,
    hasActiveChat: running, attention: Attention(kind: kind), snoozedUntilChange: snoozed)
  s.parentSessionID = parent
  s.parentTrackerID = ticket
  s.parentArchivedMergedCount = archived
  s.isStateMerged = merged
  return s
}

// An epic whose work spans two machines, its own session on the first.
private let epic: Session = {
  var s = session("epic")
  s.trackerID = "ABC-1"
  return s
}()
private let done = session("done", parent: "epic", ticket: "ABC-1", merged: true)
private let asking = session("asking", parent: "epic", ticket: "ABC-1", kind: .question)
private let busy = session("busy", ticket: "ABC-1", running: true, daemon: "mac-2")
private let quiet = session("quiet", parent: "epic", ticket: "ABC-1")
private let lone = session("lone", running: true)
private let all = [epic, done, asking, busy, quiet, lone]

private func groups(
  _ sessions: [Session] = all, visible: [Session]? = nil, grouping: ListGrouping = .status,
  mode: SubSessions = .nested, layout: SessionsLayout = .list, machines: [Machine] = []
) -> [ListGroup] {
  SessionGrouping.boardGroups(
    visible: visible ?? sessions, unfiltered: sessions, grouping: grouping, ordering: .quickest, layout: layout,
    machines: machines, families: SessionFamilies(sessions), subSessions: mode)
}

/// Each group's id, then what it draws: a session id, or a parent over its rows.
private func drawing(_ found: [ListGroup]) -> [String: [String]] {
  Dictionary(uniqueKeysWithValues: found.map { group in
    (group.id, group.items.map { item in
      switch item {
      case .session(let row):
        return row.crumb.map { "\(row.session.id) in \($0.name)" } ?? row.session.id
      case .family(let item):
        let rows = item.rows.map(\.session.id).joined(separator: " ")
        return "\(item.family.name)\(item.header != nil ? " (session)" : ""): \(rows)"
      }
    })
  })
}

private func familyItem(_ group: ListGroup?) -> FamilyItem? {
  for case .family(let item) in group?.items ?? [] { return item }
  return nil
}

@Suite struct SessionNestingTests {
  @Test func gathersATicketAcrossMachinesUnderTheSessionOneOfThemNames() throws {
    let families = SessionFamilies(all)
    #expect(families.all.count == 1)
    let family = try #require(families.all.first)
    #expect(family.parent == epic)
    #expect(family.name == "Title epic")
    #expect(family.ticket == "ABC-1")
    #expect(family.children.map(\.id) == ["done", "asking", "busy", "quiet"])
    #expect(family.rollup.text == "1 of 4 merged · 1 needs you · 1 working")
  }

  @Test func addsTheArchivedMergedSubSessionsOfEachMachineOnce() throws {
    let family = try #require(SessionFamilies([
      session("epic", archived: 3),
      session("one", parent: "epic", archived: 2),
      session("two", parent: "epic", archived: 2),
      session("far", parent: "epic", daemon: "mac-2", archived: 1),
    ]).all.first)
    #expect(family.rollup == SessionRollup(total: 7, merged: 4, needs: 0, working: 0))
  }

  @Test func keepsARollupOnAParentWhoseSubSessionsAreAllArchived() {
    #expect(SessionFamilies([session("o", archived: 2)]).all.first?.rollup.text == "2 of 2 merged")
  }

  @Test func leavesASubSessionOfAParentTheListDoesNotHoldTopLevel() {
    #expect(SessionFamilies([session("a", parent: "archived")]).all.isEmpty)
  }

  @Test func namesATicketWithNoSessionByItsKey() {
    let family = SessionFamilies([session("a", ticket: "ABC-9")]).all.first
    #expect(family?.name == "ABC-9")
    #expect(family?.parent == nil)
  }

  @Test func keepsOneKeyApartBetweenOrganizationsAndOneIssueNumberBetweenRepositories() {
    let found = SessionFamilies([
      session("a", ticket: "ABC-1"),
      session("b", ticket: "ABC-1", organization: "other"),
      session("c", ticket: "GH-1"),
      session("d", ticket: "GH-1", origin: "https://github.com/acme/api"),
    ])
    #expect(found.all.count == 4)
  }

  @Test func nestsOneLevelOnly() {
    let found = SessionFamilies([
      session("top"), session("middle", parent: "top"), session("leaf", parent: "middle"),
    ])
    #expect(found.all.map(\.name) == ["Title top"])
    #expect(found.parentOf["leaf"] == nil)
  }

  @Test func doesNotCountASnoozedSubSessionAsNeedingAnyone() {
    let family = SessionFamilies([session("a", ticket: "ABC-1", kind: .question, snoozed: true)]).all.first
    #expect(family?.rollup.needs == 0)
  }

  @Test func countsTheMergedStatusAsMerged() {
    var shown = session("a", ticket: "ABC-1")
    shown.displayLabel = "✓ merged"
    #expect(SessionFamilies([shown]).all.first?.rollup.merged == 1)
  }
}

@Suite struct SessionRowsTests {
  @Test("A parent is drawn once over its sub-sessions, with their rollup @sessions.AC306330")
  func drawsAParentOnceWithWhatNeedsThePersonInNeedsYou() throws {
    let found = groups()
    #expect(drawing(found) == ["needs": ["asking in Title epic"], "working": ["Title epic (session): done busy quiet", "lone"]])
    let working = try #require(found.first { $0.id == "working" })
    #expect(working.count == 5)
    let item = try #require(familyItem(working))
    #expect(item.canFold)
    #expect(item.pulled == 1)
    #expect(item.note == "1 in Needs you")
  }

  @Test func drawsEverySessionAsARowWhenFlatEachNamingItsParent() {
    #expect(drawing(groups(mode: .flat)) == [
      "needs": ["asking in Title epic"],
      "working": ["busy in Title epic", "lone"],
      "idle": ["epic", "done in Title epic", "quiet in Title epic"],
    ])
  }

  @Test func onlyCountsHiddenSubSessionsAndStillShowsWhatNeedsThePerson() {
    let found = groups(mode: .hidden)
    #expect(drawing(found) == ["needs": ["asking in Title epic"], "working": ["Title epic (session): ", "lone"]])
    #expect(familyItem(found.first { $0.id == "working" })?.canFold == false)
  }

  @Test(
    "A sub-session that needs the person shows with its parent folded or hidden @sessions.AC306331",
    arguments: [SubSessions.nested, .hidden])
  func keepsWhatNeedsThePersonUnderAFoldedParentOutsideStatus(mode: SubSessions) throws {
    let group = try #require(groups(grouping: .ungrouped, mode: mode).first)
    let items = SessionGrouping.drawnItems(group, isFolded: false, subSessions: mode)
    let drawn = SessionGrouping.rowIDs(items, isOpen: { _ in false })
    #expect(drawn.contains("asking"))
    #expect(!drawn.contains("quiet"))
  }

  @Test func drawsATicketWhoseSubSessionsAllAskAsARowOfItsOwn() {
    let only = [session("a", ticket: "ABC-9", kind: .question)]
    #expect(drawing(groups(only)) == ["needs": ["a in ABC-9"], "idle": ["ABC-9: "]])
  }

  @Test func putsTheRollupOnTheParentInNeedsYouWhenItHasNothingElseToNest() {
    let sessions = [session("o", kind: .question), session("a", parent: "o", kind: .question)]
    #expect(drawing(groups(sessions)) == ["needs": ["Title o (session): ", "a in Title o"]])
  }

  @Test func theBoardPutsASubSessionInItsOwnColumnNestedOnlyWhereItsParentIs() {
    #expect(drawing(groups(layout: .board)) == [
      "needs": ["asking in Title epic"], "working": ["busy in Title epic", "lone"],
      "idle": ["Title epic (session): done quiet"],
    ])
  }

  @Test func theBoardCountsOnlyOrchestratorsUnderOrchestrator() {
    var boss = session("boss", kind: .question)
    boss.isOrchestrator = true
    let found = groups([boss, session("child", parent: "boss", running: true)], layout: .board)
    #expect(drawing(found) == ["orchestrator": ["Title boss (session): "], "working": ["child in Title boss"]])
    #expect(found.map(\.count) == [1, 1])
  }

  @Test func theBoardHeadsEachColumnOfATicketWithNoSessionByItsKey() {
    let sessions = [
      session("a", ticket: "ABC-9", kind: .question), session("b", ticket: "ABC-9", running: true),
      session("c", ticket: "ABC-9"),
    ]
    #expect(drawing(groups(sessions, layout: .board)) == [
      "needs": ["a in ABC-9"], "working": ["ABC-9: b"], "idle": ["ABC-9: c"],
    ])
  }

  @Test func splitsAParentAcrossMachineGroupsEachWithItsOwnSubSessions() {
    let found = groups(
      grouping: .machine,
      machines: [Machine(id: "mac-2", hostname: "studio", isOnline: true), Machine(id: "mac-1", hostname: "studio", isOnline: true)])
    #expect(found.map(\.label) == ["studio (mac-2)", "studio (mac-1)"])
    #expect(drawing(found) == ["mac-1": ["Title epic (session): asking done quiet", "lone"], "mac-2": ["Title epic: busy"]])
    // The same parent drawn twice is two rows to the keys.
    let ids = found.flatMap { SessionGrouping.rowIDs($0.items, isOpen: { _ in true }, includesParentNames: true) }
    #expect(Set(ids).count == ids.count)
  }

  @Test func groupsByParentTheParentFirstAndItsRollupOnTheGroup() throws {
    let found = groups(grouping: .parent)
    #expect(found.map(\.label) == ["Title epic", "No parent"])
    let group = try #require(found.first)
    #expect(drawing(found)[group.id] == ["epic", "asking", "done", "busy", "quiet"])
    #expect(group.family?.rollup.text == "1 of 4 merged · 1 needs you · 1 working")
    func ids(_ isFolded: Bool, _ mode: SubSessions) -> [String] {
      SessionGrouping.rowIDs(
        SessionGrouping.drawnItems(group, isFolded: isFolded, subSessions: mode), isOpen: { _ in true })
    }
    #expect(ids(true, .nested) == ["asking"])
    #expect(ids(false, .hidden) == ["epic", "asking"])
  }

  @Test func keepsOneUngroupedListWhatNeedsThePersonFirst() {
    let found = groups(grouping: .ungrouped)
    #expect(found.count == 1)
    #expect(found.first?.isBare == true)
    #expect(found.first?.count == 6)
  }

  @Test func namesTheParentOfASubSessionTheFiltersLeaveAlone() {
    #expect(drawing(groups(visible: [quiet])) == ["idle": ["Title epic: quiet"]])
  }

  @Test func aParentRowWithNoSessionOfItsOwnCountsAsOne() {
    let only = [session("a", ticket: "ABC-9", kind: .question)]
    #expect(groups(only).first { $0.id == "idle" }?.count == 1)
  }

  @Test func foldedParentsDrawOnlyWhatNeedsThePersonAndTheKeysCanOpenANamedOne() throws {
    let sessions = [session("a", ticket: "ABC-9"), session("b", ticket: "ABC-9")]
    let group = try #require(groups(sessions).first)
    let item = try #require(familyItem(group))
    #expect(SessionGrouping.rowIDs(group.items, isOpen: { _ in true }, includesParentNames: true) == [item.rowID, "a", "b"])
    #expect(SessionGrouping.rowIDs(group.items, isOpen: { _ in false }, includesParentNames: true) == [item.rowID])
    // The board has no key that folds, so its arrows pass the name by.
    #expect(SessionGrouping.rowIDs(group.items, isOpen: { _ in true }) == ["a", "b"])
    #expect(
      SessionGrouping.standIns(group.items, isOpen: { _ in false }, includesParentNames: true)
        == ["a": item.rowID, "b": item.rowID])
    #expect(SessionGrouping.standIns(group.items, isOpen: { _ in true }, includesParentNames: true).isEmpty)
  }

  @Test func theRollupLineLeavesOutATicketTheParentAlreadyShows() throws {
    let item = try #require(familyItem(groups().first { $0.id == "working" }))
    #expect(item.rollupLine(ticketShown: true) == item.family.rollup.text)
    #expect(item.rollupLine(ticketShown: false) == "ABC-1 · \(item.family.rollup.text)")
  }
}
