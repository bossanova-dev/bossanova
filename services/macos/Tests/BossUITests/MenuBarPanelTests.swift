import BossClient
import BossCore
import Foundation
import Testing

@testable import BossUI

@MainActor
@Suite struct MenuBarPanelTests {
  let sessions = FakeBackend.World.preview.sessions

  func model() -> AppModel {
    AppModel(preferences: UserDefaults(suiteName: "menu-bar-\(UUID().uuidString)")!)
  }

  @Test func thePanelGroupsByStatusWithNeedsYouFirstWhateverTheWindowGroupsBy() {
    let m = model()
    m.grouping = .repository
    let groups = MenuBarContent.groups(sessions, model: m)
    #expect(groups.first?.id == SessionGroup.needs.rawValue)
    #expect(groups.map(\.id) == SessionGroup.allCases.map(\.rawValue).filter { id in groups.contains { $0.id == id } })
    for g in groups { #expect(g.sessions.allSatisfy { $0.group.rawValue == g.id }) }
  }

  @Test func thePanelListsEverySessionTheListShowsInTheListsOrdering() {
    let m = model()
    m.ordering = .updatedOldest
    m.showIdle = false
    let groups = MenuBarContent.groups(sessions, model: m)
    let shown = groups.flatMap(\.sessions)
    let expected = sessions.filter { !$0.snoozedUntilChange && $0.group != .idle }
    #expect(Set(shown.map(\.id)) == Set(expected.map(\.id)))
    for g in groups {
      let times = g.sessions.map { $0.updatedAt ?? .distantPast }
      #expect(times == times.sorted())
    }
    m.showIdle = true
    #expect(MenuBarContent.groups(sessions, model: m).contains { $0.id == SessionGroup.idle.rawValue } == sessions.contains { $0.group == .idle && !$0.snoozedUntilChange })
  }

  /// The rows as the panel shows them: its groups' sessions in order, no band among them.
  func rows(_ m: AppModel) -> [Session] { MenuBarContent.groups(sessions, model: m).flatMap(\.sessions) }

  @Test func theListsKeysMoveAHighlightThroughTheRowsAndAcrossGroups() throws {
    let m = model()
    let panel = MenuBarPanel(model: m)
    let rows = rows(m)
    let groups = MenuBarContent.groups(sessions, model: m)
    #expect(panel.handle(.down, rows: rows))
    #expect(panel.highlightedID == rows[0].id, "nothing highlighted starts at the first row")
    #expect(panel.handle(.character("j"), rows: rows))
    #expect(panel.highlightedID == rows[1].id)
    #expect(panel.handle(.character("k"), rows: rows))
    #expect(panel.handle(.up, rows: rows))
    #expect(panel.highlightedID == rows[0].id, "held at the top")
    // From a group's last row the next is the following group's first: a band is never a stop.
    let first = try #require(groups.first)
    panel.highlightedID = first.sessions.last?.id
    #expect(panel.handle(.down, rows: rows))
    #expect(panel.highlightedID == groups[1].sessions.first?.id)
    #expect(m.selectedSessionID == nil, "moving opens nothing")
  }

  @Test func returnOpensTheHighlightedRowInTheMainWindowAndEscapeClosesThePanel() {
    let m = model()
    let panel = MenuBarPanel(model: m)
    var shown = 0
    var closed = 0
    panel.showMain = { shown += 1 }
    panel.close = { closed += 1 }
    let rows = rows(m)
    #expect(!panel.handle(.open, rows: rows), "nothing highlighted, nothing opens")
    panel.handle(.down, rows: rows)
    panel.handle(.down, rows: rows)
    #expect(panel.handle(.open, rows: rows))
    #expect(m.selectedSessionID == rows[1].id)
    #expect(shown == 1 && closed == 0)
    #expect(panel.handle(.close, rows: rows))
    #expect(closed == 1)
    #expect(!panel.handle(.character("m"), rows: rows), "the list has no session actions, as on the web")
  }

  @Test func aRowsContextMenuActsOnThatRowsSessionInTheMainWindow() throws {
    let m = model()
    let panel = MenuBarPanel(model: m)
    var shown = 0
    panel.showMain = { shown += 1 }
    let s = try #require(sessions.first { $0.id == "s-merge" })
    let items = panel.menu(for: s).sections.flatMap { $0 }
    func choose(_ title: String) throws {
      try #require(items.first { $0.title == title }).run()
    }
    try choose(DetailTab.chats.title)
    #expect(m.selectedSessionID == s.id && m.detailTab == .chats)
    try choose("Labels…")
    #expect(m.labelSession?.id == s.id)
    try choose("Send back…")
    #expect(m.sendBackSession?.id == s.id)
    try choose("History")
    #expect(m.historySession?.id == s.id)
    #expect(shown == 4, "each choice shows in the main window")
  }
}
