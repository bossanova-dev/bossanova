import AppKit
import BossClient
import BossCore
import SwiftUI
import Testing

@testable import BossApp
@testable import BossUI

extension KeyboardFocusTests {
  /// Escape in the reply box hands the keyboard to the chat list, as on the web, so ↑ and ↓ move
  /// between the chats at once.
  @MainActor
  @Suite struct ChatListKeysTests {
    static func key(_ code: UInt16, _ characters: String, modifiers: NSEvent.ModifierFlags = [], in window: NSWindow) {
      for type in [NSEvent.EventType.keyDown, .keyUp] {
        let event = NSEvent.keyEvent(
          with: type, location: .zero, modifierFlags: modifiers, timestamp: ProcessInfo.processInfo.systemUptime,
          windowNumber: window.windowNumber, context: nil, characters: characters, charactersIgnoringModifiers: characters,
          isARepeat: false, keyCode: code)!
        window.sendEvent(event)
      }
    }

    @Test func escapeInTheReplyBoxLetsTheArrowsMoveBetweenChats() async throws {
      try await SessionPageHost.open("s-question", width: 1100, { s, m in ChatsView(session: s, model: m) }) { page in
        let (window, model) = (page.window, page.model)
        try #require((page.fake.world.chats[page.session.id] ?? []).count > 1)
        let start = model.selectedChatID

        Self.key(53, "\u{1b}", in: window)
        try await Task.sleep(for: .milliseconds(100))
        Self.key(125, String(UnicodeScalar(NSDownArrowFunctionKey)!), in: window)
        for _ in 0..<40 where model.selectedChatID == start { try await Task.sleep(for: .milliseconds(25)) }
        let afterDown = model.selectedChatID
        Self.key(126, String(UnicodeScalar(NSUpArrowFunctionKey)!), in: window)
        for _ in 0..<40 where model.selectedChatID == afterDown { try await Task.sleep(for: .milliseconds(25)) }

        #expect(afterDown != start, "↓ moves to another chat")
        #expect(model.selectedChatID != afterDown, "↑ moves back")
        #expect(!(window.firstResponder is NSTextView), "the keyboard stays on the list")
      }
    }
  }
}
