import AppKit
import BossClient
import BossCore
import SwiftUI
import Testing

@testable import BossApp
@testable import BossUI

extension KeyboardFocusTests {
  /// The web's single keys on an open session work when no view holds the keyboard, as after
  /// leaving a field, rather than the window beeping at them, and never while a field holds it.
  @MainActor
  @Suite struct SessionKeysTests {
    func open(_ sessionID: String, _ body: (SessionPageHost) async throws -> Void) async throws {
      try await SessionPageHost.open(sessionID, { _, m in RootView(model: m, showsFirstRun: false) }, body)
    }

    /// Presses ? and reports whether the shortcuts opened.
    func question(in page: SessionPageHost) async throws -> Bool {
      ChatListKeysTests.key(44, "?", modifiers: .shift, in: page.window)
      for _ in 0..<40 where !page.model.isShortcutsShown { try await Task.sleep(for: .milliseconds(25)) }
      return page.model.isShortcutsShown
    }

    @Test func keysTypedInTheReplyBoxStayInIt() async throws {
      try await open("s-question") { page in
        let ran = try await question(in: page)
        #expect(!ran, "? is typed, not run")
        #expect(SessionPageHost.editor(in: page.window)?.string == "?")
      }
    }

    /// An `e` meant for the chat used to rename the session, and the rest was its new name.
    @Test func typingWithNothingHoldingTheKeyboardGoesToTheReplyBox() async throws {
      try await open("s-question") { page in
        for (code, character) in [(UInt16(14), "e"), (7, "x")] {
          page.window.makeFirstResponder(nil)
          ChatListKeysTests.key(code, character, in: page.window)
        }

        #expect(SessionPageHost.editor(in: page.window)?.string == "ex", "each goes after the words already there")
        #expect(page.model.renamingSessionID == nil)
      }
    }

    @Test func anActionKeyWorksWithNothingHoldingTheKeyboard() async throws {
      try await open("s-question") { page in
        page.model.detailTab = .proof
        for _ in 0..<80 where SessionPageHost.editor(in: page.window) != nil { try await Task.sleep(for: .milliseconds(25)) }
        page.window.makeFirstResponder(nil)
        let opened = try await question(in: page)

        #expect(opened, "? opens the shortcuts")
      }
    }

    @Test func escapeWithNothingHoldingTheKeyboardGoesBackToTheList() async throws {
      try await open("s-question") { page in
        page.window.makeFirstResponder(nil)
        ChatListKeysTests.key(53, "\u{1b}", in: page.window)
        for _ in 0..<40 where page.model.selectedSessionID != nil { try await Task.sleep(for: .milliseconds(25)) }

        #expect(page.model.selectedSessionID == nil)
      }
    }

    /// Esc from the reply box, then Esc again, as the operator leaves a chat for the sessions; the
    /// arrows then walk the sessions without a click first.
    @Test(arguments: [SessionsLayout.board, .list])
    func theArrowsMoveThroughTheSessionsAfterEscapingAChat(layout: SessionsLayout) async throws {
      try await open("s-question") { page in
        page.model.layout = layout
        for _ in 0..<4 where page.model.selectedSessionID != nil {
          ChatListKeysTests.key(53, "\u{1b}", in: page.window)
          for _ in 0..<12 where page.model.selectedSessionID != nil { try await Task.sleep(for: .milliseconds(25)) }
        }
        // Builds the sessions here, inside the fake's dependencies, so they read its sessions.
        page.window.contentView?.layoutSubtreeIfNeeded()
        try #require(page.model.selectedSessionID == nil, "Esc leads back to the sessions")
        let before = page.model.highlightedSessionID

        for _ in 0..<40 where page.model.highlightedSessionID == before {
          ChatListKeysTests.key(125, "\u{F701}", in: page.window)
          try await Task.sleep(for: .milliseconds(25))
        }

        #expect(page.model.highlightedSessionID != before, "↓ moves the highlight")
      }
    }
  }
}
