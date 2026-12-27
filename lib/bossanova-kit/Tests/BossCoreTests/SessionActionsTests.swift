import Foundation
import Testing

@testable import BossCore

@Suite struct SessionActionsTests {
  @Test func pinsKeepTheCatalogueOrderAndIgnoreUnknownIds() {
    var pins = SessionAction.toggle([], .history, on: true)
    pins = SessionAction.toggle(pins, .proof, on: true)
    #expect(pins == ["proof", "history"])
    #expect(SessionAction.toggle(pins, .proof, on: false) == ["history"])
    #expect(SessionAction.toggle(["newchat", "proof"], .chat, on: true) == ["proof", "chat", "newchat"], "a pin only the web knows stays")
    // A pin the web added after this build is dropped from what the header shows, not an error.
    #expect(SessionAction.pinned(["from-the-future", "archive", "chat"]) == [.chat, .archive])
  }

  @Test func eachKeyRunsTheOneActionThatShowsIt() {
    let keys = SessionAction.allCases.map(\.key).filter { !$0.isEmpty }
    #expect(Set(keys).count == keys.count, "no two actions share a key")
    for action in SessionAction.allCases where !action.key.isEmpty { #expect(SessionAction(key: action.key) == action) }
    #expect(SessionAction(key: "n") == nil, "a key no action shows runs none")
  }

  @Test func repairPauseFollowsResumeAndRelabelsWithoutAKeyboardShortcut() throws {
    let actions = SessionAction.allCases
    let resume = try #require(actions.firstIndex(of: .resume))
    #expect(actions[resume + 1] == .pauserepair)
    var s = Session(id: "s", title: "s")
    #expect(SessionAction.pauserepair.label(for: s) == "Pause automatic repair")
    #expect(SessionAction.pauserepair.icon(for: s) == "pause")
    #expect(SessionAction.pauserepair.kind == .act)
    s.isRepairPaused = true
    #expect(SessionAction.pauserepair.label(for: s) == "Resume automatic repair")
    #expect(SessionAction.pauserepair.icon(for: s) == "play")
    #expect(SessionAction.pinned(["pauserepair", "resume"]) == [.resume, .pauserepair])
    #expect(SessionAction(key: "") == nil)
  }

  @Test func theOrchestratorActionSaysWhichWayItToggles() {
    var s = Session(id: "s", title: "s")
    #expect(SessionAction.orchestrator.label(for: s) == "Make orchestrator")
    s.isOrchestrator = true
    #expect(SessionAction.orchestrator.label(for: s) == "Remove orchestrator")
  }
}
