import AppKit
import BossClient
import BossCore
import SwiftUI
import Testing

@testable import BossApp
@testable import BossUI

extension KeyboardFocusTests {
  /// A reply shows the moment it is sent, before any read brings the person's turn back; the
  /// ChatOutbox tests cover it giving way to that turn.
  @MainActor
  @Suite struct ChatOutboxViewTests {
    @Test func aSentReplyShowsBeforeTheTranscriptHasIt() async throws {
      try await SessionPageHost.open("s-question", width: 1100, { s, m in ChatsView(session: s, model: m) }) { page in
        let words = "show me straight away \(UUID().uuidString.prefix(6))"
        let editor = try #require(SessionPageHost.editor(in: page.window))
        editor.insertText(words, replacementRange: NSRange(location: 0, length: editor.string.utf16.count))
        ChatListKeysTests.key(36, "\r", in: page.window)

        var shown: [OutboxEntry] = []
        for _ in 0..<20 where shown.isEmpty {
          try await Task.sleep(for: .milliseconds(10))
          shown = page.model.outbox.values.flatMap { $0 }
        }
        #expect(shown.map(\.text) == [words], "the reply shows before any read brings it back")
      }
    }
  }
}
