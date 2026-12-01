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
}
