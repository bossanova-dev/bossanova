import AppKit
import BossClient
import BossCore
import Dependencies
import Sharing
import SwiftUI
import Testing

@testable import BossApp
@testable import BossUI

extension KeyboardFocusTests {
  /// Catch up is worked from the keyboard, so a key does what its button says and nothing else.
  @MainActor
  @Suite struct CatchUpKeysTests {
    /// SwiftUI draws the next card outside the test's task, where a new read would find the empty
    /// test backend, so the panel is given the list this test opened.
    struct Host: View {
      let model: AppModel
      let sessions: SharedReader<SessionList>
      let keys: CardKeys

      var body: some View {
        if let pass = model.catchUp { CatchUpPanel(pass: pass, model: model, list: sessions, keys: keys) }
      }
    }

    @MainActor
    struct Page {
      let model: AppModel
      let fake: FakeBackend
      let window: NSWindow
      let keys: CardKeys

      func press(_ character: String, _ code: UInt16 = 0) {
        let event = NSEvent.keyEvent(
          with: .keyDown, location: .zero, modifierFlags: [], timestamp: 0, windowNumber: window.windowNumber, context: nil,
          characters: character, charactersIgnoringModifiers: character, isARepeat: false, keyCode: code)!
        _ = window.contentView.flatMap(Self.ear)?.hears(event)
      }

      static func ear(in view: NSView) -> TakesKeys.Ear? {
        view as? TakesKeys.Ear ?? view.subviews.lazy.compactMap(ear).first
      }

      func until(_ done: () -> Bool) async throws -> Bool {
        for _ in 0..<160 where !done() { try await Task.sleep(for: .milliseconds(25)) }
        return done()
      }
    }

    func begin(_ ids: [String], _ body: (Page) async throws -> Void) async throws {
      var world = FakeBackend.World.preview
      for i in world.sessions.indices {
        world.sessions[i].attention.actions = ["s-merge": [.merge], "s-question": [.answer]][world.sessions[i].id] ?? []
      }
      let fake = FakeBackend(world)
      try await withDependencies {
        $0.backend = BackendRouter(fake)
        $0.date = .constant(FakeBackend.previewNow)
      } operation: {
        let model = AppModel(preferences: UserDefaults(suiteName: "catch-\(UUID().uuidString)")!)
        model.mergedShown = .milliseconds(100)
        let sessions = SharedReader(.sessions)
        let transcript = SharedReader(.transcript("s-question", "c-q1"))
        let chats = SharedReader(.chats("s-question"))
        for _ in 0..<160 where sessions.wrappedValue.sessions != world.sessions || !transcript.wrappedValue.exists || chats.wrappedValue.chats.isEmpty {
          try await Task.sleep(for: .milliseconds(25))
        }
        let window = OffscreenWindow(width: 1100, height: 800)
        let keys = CardKeys()
        model.beginCatchUp(ids)
        window.contentView = NSHostingView(rootView: Host(model: model, sessions: sessions, keys: keys))
        window.orderFront(nil)
        defer {
          window.contentView = nil
          window.close()
        }
        window.contentView?.layoutSubtreeIfNeeded()
        let page = Page(model: model, fake: fake, window: window, keys: keys)
        let isUp = try await page.until { window.contentView.flatMap(Page.ear) != nil && !keys.actions.isEmpty }
        try #require(isUp)
        try await body(page)
        withExtendedLifetime((sessions, transcript, chats)) {}
      }
    }

    @Test func aMergeAsksInTheCardAndEscapeKeepsIt() async throws {
      try await begin(["s-merge", "s-fix"]) { page in
        func merged() -> Bool { page.fake.calls.contains { $0.hasPrefix("merge") } }
        page.press("m")
        try await Task.sleep(for: .milliseconds(100))
        page.press("\u{1b}", 53)
        try await Task.sleep(for: .milliseconds(100))
        #expect(!merged() && page.model.catchUp?.currentID == "s-merge", "Esc answers the card, not the pass")

        page.press("m")
        try await Task.sleep(for: .milliseconds(100))
        page.press("\r", 36)
        let isNext = try await page.until { page.model.catchUp?.currentID == "s-fix" }
        #expect(isNext && merged())
        #expect(page.model.catchUp?.outcomes["s-merge"] == .merged)
      }
    }

    @Test func aNumberAnswersAndSkippingLeadsToTheEnd() async throws {
      try await begin(["s-question", "s-fix"]) { page in
        page.press("1")
        let isNext = try await page.until { page.model.catchUp?.currentID == "s-fix" }
        #expect(isNext && page.model.catchUp?.outcomes["s-question"] == .answered)

        try await Task.sleep(for: .milliseconds(400))
        page.press("j")
        #expect(page.model.catchUp?.isDone == true)
        try await Task.sleep(for: .milliseconds(100))
        page.press("k", 40)
        #expect(page.model.catchUp?.currentID == "s-fix")
        page.press("\u{1b}", 53)
        #expect(page.model.catchUp == nil)
      }
    }
  }
}
