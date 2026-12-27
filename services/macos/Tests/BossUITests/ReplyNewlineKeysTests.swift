import AppKit
import BossClient
import BossCore
import SwiftUI
import Testing

@testable import BossApp
@testable import BossUI

extension KeyboardFocusTests {
  /// The reply box's lines as on the web ("Enter sends the reply, Shift+Enter starts a line"):
  /// Return sends; Shift-Return and Option-Return start a line at the cursor and send nothing.
  @MainActor
  @Suite struct ReplyNewlineKeysTests {
    /// Types `first`, presses Return with `modifiers`, types `second`, and gives the box's text and
    /// the sends the fake backend heard.
    func typed(_ modifiers: NSEvent.ModifierFlags) async throws -> (text: String, sends: [String]) {
      var result: (text: String, sends: [String]) = ("", [])
      try await SessionPageHost.open("s-question", width: 1100, { s, m in ChatsView(session: s, model: m) }) { page in
        let window = page.window
        @MainActor func type(_ words: String) throws {
          let editor = try #require(SessionPageHost.editor(in: window))
          editor.insertText(words, replacementRange: editor.selectedRange())
        }
        try type("a")
        ChatListKeysTests.key(36, "\r", modifiers: modifiers, in: window)
        // A view built after the press sits outside the test's dependency scope.
        window.contentView?.layoutSubtreeIfNeeded()
        try await Task.sleep(for: .milliseconds(150))
        try type("b")
        try await Task.sleep(for: .milliseconds(150))
        result = (try #require(SessionPageHost.editor(in: window)).string, page.fake.calls.filter { $0.hasPrefix("send ") })
      }
      return result
    }

    @Test func shiftReturnStartsALineAndSendsNothing() async throws {
      let (text, sends) = try await typed(.shift)
      #expect(text == "a\nb")
      #expect(sends.isEmpty)
    }

    @Test func optionReturnStartsALineAndSendsNothing() async throws {
      let (text, sends) = try await typed(.option)
      #expect(text == "a\nb")
      #expect(sends.isEmpty)
    }

    @Test func returnSends() async throws {
      let (_, sends) = try await typed([])
      #expect(sends.count == 1)
      #expect(sends.first?.hasSuffix(" a") == true)
    }

    /// The answer wearing the digit goes to the question, as though it had been clicked.
    @Test func aDigitAndReturnPickThatAnswer() async throws {
      try await SessionPageHost.open("s-question", width: 1100, { s, m in ChatsView(session: s, model: m) }) { page in
        let editor = try #require(SessionPageHost.editor(in: page.window))
        editor.insertText("2", replacementRange: editor.selectedRange())
        ChatListKeysTests.key(36, "\r", in: page.window)
        for _ in 0..<40 where !page.fake.calls.contains(where: { $0.hasPrefix("answer") }) { try await Task.sleep(for: .milliseconds(25)) }

        let answers = page.fake.calls.filter { $0.hasPrefix("answer") }
        #expect(answers.count == 1)
        #expect(!page.fake.calls.contains { $0.hasPrefix("send ") }, "the digit is not sent as words")
      }
    }
  }
}
