import Foundation
import Testing

@testable import BossCore

@Suite struct SessionActionsTests {
  @Test func pinsKeepTheCatalogueOrderAndIgnoreUnknownIds() {
    var pins = SessionAction.toggle([], .history, on: true)
    pins = SessionAction.toggle(pins, .proof, on: true)
    #expect(pins == ["proof", "history"])
    #expect(SessionAction.toggle(pins, .proof, on: false) == ["history"])
    // A pin the web added after this build is dropped from what the header shows, not an error.
    #expect(SessionAction.pinned(["from-the-future", "archive", "chat"]) == [.chat, .archive])
  }

  @Test func eachKeyRunsTheOneActionThatShowsIt() {
    #expect(Set(SessionAction.allCases.map(\.key)).count == SessionAction.allCases.count, "no two actions share a key")
    for action in SessionAction.allCases { #expect(SessionAction(key: action.key) == action) }
    #expect(SessionAction(key: "n") == nil, "a key no action shows runs none")
  }

  @Test func theOrchestratorActionSaysWhichWayItToggles() {
    var s = Session(id: "s", title: "s")
    #expect(SessionAction.orchestrator.label(for: s) == "Make orchestrator")
    s.isOrchestrator = true
    #expect(SessionAction.orchestrator.label(for: s) == "Remove orchestrator")
  }
}
