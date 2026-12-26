import BossClient
import BossCore
import Dependencies
import Foundation
import Sharing
import Testing

@testable import BossApp
@testable import BossUI

/// Display options' grouping and sub-sessions, and folding parents from the keyboard.
@MainActor
@Suite struct SessionNestingModelTests {
  private func model() -> (AppModel, UserDefaults) {
    let defaults = UserDefaults(suiteName: "nesting-\(UUID().uuidString)")!
    return (AppModel(preferences: defaults), defaults)
  }

  private func world(_ preferences: AccountPreferences? = nil) -> FakeBackend {
    var world = FakeBackend.World()
    world.accountPreferences = preferences
    world.savedViews = [SavedView(id: "v", name: "Mine", filter: FacetFilter())]
    return FakeBackend(world)
  }

  /// A parent session over two sub-sessions, drawn under Idle.
  private var family: [ListItem] {
    var one = Session(id: "one", title: "one")
    one.parentSessionID = "top"
    var two = Session(id: "two", title: "two")
    two.parentSessionID = "top"
    let sessions = [Session(id: "top", title: "top"), one, two]
    return SessionGrouping.boardGroups(
      visible: sessions, unfiltered: sessions, grouping: .status, ordering: .quickest, layout: .list,
      families: SessionFamilies(sessions)
    ).flatMap(\.items)
  }

  @Test func aChoiceOnASavedViewIsSavedToTheViewAndLeavesThePersonsOwn() async throws {
    let fake = world()
    try await withDependencies { $0.backend = BackendRouter(fake) } operation: {
      let (m, _) = model()
      let view = fake.world.savedViews[0]
      m.open(view)
      m.choose(ViewDisplayOptions(grouping: .parent), saved: fake.world.savedViews)
      #expect(m.shownGrouping(fake.world.savedViews) == .parent)
      await m.displayWrites.drain()
      #expect(fake.world.savedViews[0].display == ViewDisplayOptions(grouping: .parent, subSessions: .nested))
      #expect(m.grouping == .status)
      m.view = .all
      #expect(m.shownGrouping(fake.world.savedViews) == .status)
    }
  }

  @Test func aChoiceOffASavedViewIsThePersonsAndReachesTheAccount() async throws {
    let fake = world(AccountPreferences(isSaved: true))
    await withDependencies { $0.backend = BackendRouter(fake) } operation: {
      let (m, defaults) = model()
      m.choose(ViewDisplayOptions(grouping: .machine), saved: [])
      m.choose(ViewDisplayOptions(subSessions: .flat), saved: [])
      await m.displayWrites.drain()
      #expect(fake.world.accountPreferences?.grouping == .machine)
      #expect(fake.world.accountPreferences?.subSessions == .flat)
      #expect(AppModel(preferences: defaults).subSessions == .flat)
    }
  }

  @Test func theAccountsChoiceShowsOnTheMacAndOneItCannotReadLeavesTheMacsOwn() {
    let (m, _) = model()
    m.adopt(AccountPreferences(isSaved: true, grouping: .parent, subSessions: .hidden))
    #expect(m.grouping == .parent)
    #expect(m.subSessions == .hidden)
    m.adopt(AccountPreferences(isSaved: true))
    #expect(m.grouping == .parent)
    #expect(m.subSessions == .hidden)
  }

  @Test("← folds and → unfolds the highlighted parent @sessions.AC306333")
  func leftFoldsAndRightUnfoldsTheHighlightedParent() {
    let (m, _) = model()
    let items = family
    m.highlightedSessionID = "one"
    #expect(!m.foldHighlighted(open: false, in: items), "a sub-session folds nothing")
    m.highlightedSessionID = "top"
    #expect(!m.foldHighlighted(open: true, in: items), "an open parent keeps → for opening it")
    #expect(m.foldHighlighted(open: false, in: items))
    #expect(SessionGrouping.rowIDs(items, isOpen: m.isFamilyOpen) == ["top"])
    #expect(m.foldHighlighted(open: true, in: items))
    #expect(SessionGrouping.rowIDs(items, isOpen: m.isFamilyOpen) == ["top", "one", "two"])
  }

  @Test func foldingASubSessionAwayLeavesTheHighlightOnItsParent() throws {
    let (m, _) = model()
    let items = family
    guard case .family(let item) = try #require(items.first) else {
      Issue.record("no parent row")
      return
    }
    m.highlightedSessionID = "two"
    m.setFamily(item, open: false)
    #expect(m.highlightedSessionID == "top")
  }

  @Test func theKeysGoOnFromTheParentOfASessionFoldedAway() {
    let (m, _) = model()
    m.highlightedSessionID = "hidden"
    m.moveSelection(.down, in: [["a", "parent", "b"]], standIns: ["hidden": "parent"])
    #expect(m.highlightedSessionID == "b")
  }
}
