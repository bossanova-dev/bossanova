import AppKit
import BossCore
import SwiftUI
import Testing

@testable import BossUI

extension KeyboardFocusTests {
  /// A quote's reply field as on the web: Return sends the replies; Escape in an empty reply drops
  /// the quote.
  @MainActor
  @Suite struct QuoteReplyKeysTests {
    struct Host: View {
      let replies: ProofReplies
      let send: () -> Void
      @FocusState var focused: String?

      var body: some View {
        if let quote = replies.draft.quotes.first {
          QuoteCard(number: 1, quote: quote, isActive: true, replies: replies, focused: $focused, send: send)
            .task { focused = quote.id }
        }
      }
    }

    /// The reply field's editor once the card's field has the keyboard.
    func editor(_ replies: ProofReplies, send: @escaping () -> Void) async throws -> (NSWindow, NSTextView?) {
      // Off-screen, so a test run never draws over the person's work; Swift owns the window.
      let window = NSWindow(
        contentRect: CGRect(x: -20000, y: -20000, width: 400, height: 200), styleMask: [.titled], backing: .buffered,
        defer: false)
      window.isReleasedWhenClosed = false
      window.contentView = NSHostingView(rootView: Host(replies: replies, send: send))
      window.orderFront(nil)
      var editor: NSTextView?
      for _ in 0..<60 where editor == nil {
        try await Task.sleep(for: .milliseconds(16))
        editor = (window.firstResponder as? NSTextView).flatMap { $0.isFieldEditor ? $0 : nil }
      }
      return (window, editor)
    }

    func draft(reply: String) -> ProofReplies {
      let replies = ProofReplies()
      replies.draft.highlight(ProofQuote(id: "q1", text: "the lock is held", anchor: "Riskiest path"))
      replies.draft.setReply("q1", reply)
      return replies
    }

    @Test func returnSendsTheReplies() async throws {
      var sent = 0
      let (window, editor) = try await editor(draft(reply: "why?")) { sent += 1 }
      defer { window.close() }
      try #require(editor != nil)

      editor?.doCommand(by: #selector(NSResponder.insertNewline(_:)))
      try await Task.sleep(for: .milliseconds(50))

      #expect(sent == 1)
    }

    @Test func shiftReturnStartsALineAndSendsNothing() async throws {
      var sent = 0
      let replies = draft(reply: "")
      let (window, editor) = try await editor(replies) { sent += 1 }
      defer { window.close() }
      let field = try #require(editor)

      field.insertText("a", replacementRange: field.selectedRange())
      ChatListKeysTests.key(36, "\r", modifiers: .shift, in: window)
      try await Task.sleep(for: .milliseconds(50))
      field.insertText("b", replacementRange: field.selectedRange())
      try await Task.sleep(for: .milliseconds(50))

      #expect(replies.draft.quotes.first?.reply == "a\nb")
      #expect(sent == 0)
    }

    @Test func escapeInAnEmptyReplyDropsTheQuote() async throws {
      let replies = draft(reply: "")
      let (window, editor) = try await editor(replies) {}
      defer { window.close() }
      try #require(editor != nil)

      editor?.doCommand(by: #selector(NSResponder.cancelOperation(_:)))
      try await Task.sleep(for: .milliseconds(50))

      #expect(replies.draft.quotes.isEmpty)
    }
  }
}
