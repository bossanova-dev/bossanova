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
}
