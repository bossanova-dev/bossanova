import AppKit
import BossCore
import SwiftUI
import Testing

@testable import BossApp
@testable import BossUI

extension KeyboardFocusTests {
  /// Japanese, Chinese and Korean are typed through an input method, whose Return picks the words
  /// it is composing. Until then they are marked text in the field's editor.
  @MainActor
  @Suite struct InputMethodKeysTests {
    @Observable final class Page {
      var words = "it is "
      var placeholder = "Write an answer"
      var sent: [String] = []
      var picked: [String] = []
    }

    struct AnswerHost: View {
      @Bindable var page: Page
      @FocusState var isFocused: Bool

      var body: some View {
        OwnAnswer(prompt: page.placeholder, words: $page.words, isFocused: $isFocused, takesFocus: true) { page.sent.append($0) }.frame(width: 500)
      }
    }

    struct PickHost: View {
      let page: Page
      @State var query = ""

      var body: some View {
        PickPanel(
          placeholder: "Find", isWide: false, selected: nil,
          groups: { _ in [PickGroup(label: nil, rows: [PickRow(value: "first", label: "First"), PickRow(value: "second", label: "Second")])] },
          query: $query
        ) { page.picked.append($0) }
      }
    }

    func open(_ view: some View, _ body: (NSWindow, NSTextView) async throws -> Void) async throws {
      let window = OffscreenWindow(width: 560, height: 400)
      window.contentView = NSHostingView(rootView: view)
      window.orderFront(nil)
      defer {
        window.contentView = nil
        window.close()
      }
      for _ in 0..<100 where !(window.firstResponder is NSTextView) { try await Task.sleep(for: .milliseconds(25)) }
      try await body(window, try #require(window.firstResponder as? NSTextView))
    }

    static let end = NSRange(location: NSNotFound, length: 0)

    @Test("An answer redrawn while an input method composes keeps the words, and only a later Return sends @chat.AC570901")
    func aRedrawKeepsTheComposition() async throws {
      let page = Page()
      try await open(AnswerHost(page: page)) { window, editor in
        editor.setMarkedText("小倉", selectedRange: NSRange(location: 2, length: 0), replacementRange: Self.end)
        page.placeholder = "Or write your own answer"
        try await Task.sleep(for: .milliseconds(150))
        window.layoutIfNeeded()

        #expect(editor.hasMarkedText(), "the input method is still composing")
        #expect(editor.string == "it is 小倉")

        editor.insertText("小倉", replacementRange: Self.end)
        #expect(page.sent.isEmpty)
        ChatListKeysTests.key(36, "\r", in: window)
        #expect(page.sent == ["it is 小倉"])
      }
    }

    @Test("Return and the arrows are the input method's while it composes in a menu's search @chat.AC570902")
    func aMenuLeavesTheInputMethodItsKeys() async throws {
      let page = Page()
      try await open(PickHost(page: page)) { window, editor in
        editor.setMarkedText("か", selectedRange: NSRange(location: 1, length: 0), replacementRange: Self.end)
        try #require(editor.hasMarkedText())
        ChatListKeysTests.key(36, "\r", in: window)
        try await Task.sleep(for: .milliseconds(100))
        #expect(page.picked.isEmpty)
      }
    }

    @Test("Return picks from a menu once nothing is being composed @chat.AC570902")
    func aMenuPicksOnReturn() async throws {
      let page = Page()
      try await open(PickHost(page: page)) { window, _ in
        ChatListKeysTests.key(36, "\r", in: window)
        for _ in 0..<40 where page.picked.isEmpty { try await Task.sleep(for: .milliseconds(25)) }
        #expect(page.picked == ["first"])
      }
    }
  }
}
