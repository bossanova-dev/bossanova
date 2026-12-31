import AppKit
import SwiftUI
import Testing

@testable import BossApp
@testable import BossUI

extension KeyboardFocusTests {
  @MainActor
  @Suite struct LongPasteTests {
    struct Host: View {
      let sent: (String) -> Void
      @State var words = ""
      @FocusState var isFocused: Bool

      var body: some View {
        OwnAnswer(prompt: "Write an answer", words: $words, isFocused: $isFocused, takesFocus: true, send: sent).frame(width: 700)
      }
    }

    static let log = (1...823).map { "\($0)  module.pages[\"site\"]: Refreshing state… [id=b/fc-core]" }.joined(separator: "\n")

    @Test("A long log can be pasted as an answer and sent whole @chat.AC569701") func aLongPasteIsAnAnswer() async throws {
      var sent: [String] = []
      let window = OffscreenWindow(width: 760, height: 500)
      let host = NSHostingView(rootView: Host { sent.append($0) })
      window.contentView = host
      window.orderFront(nil)
      defer {
        // A closed window whose field still has the keyboard would take other tests' keys.
        window.contentView = nil
        window.close()
      }
      for _ in 0..<100 where !(window.firstResponder is NSTextView) { try await Task.sleep(for: .milliseconds(25)) }
      let editor = try #require(window.firstResponder as? NSTextView)

      editor.insertText(Self.log, replacementRange: editor.selectedRange())
      window.layoutIfNeeded()
      #expect(host.fittingSize.height < 200, "the box stops growing and scrolls")
      let clip = try #require(editor.superview as? NSClipView)
      let field = try #require(sequence(first: clip as NSView, next: \.superview).first { $0 is GrowingField.Field })
      let end = clip.bounds.minY
      let notch = try #require(CGEvent(scrollWheelEvent2Source: nil, units: .line, wheelCount: 1, wheel1: 1, wheel2: 0, wheel3: 0))
      field.scrollWheel(with: try #require(NSEvent(cgEvent: notch)))
      #expect(end - clip.bounds.minY > 10, "a mouse wheel moves a line and more a notch")
      editor.doCommand(by: #selector(NSResponder.insertNewline(_:)))
      #expect(sent == [Self.log])
    }

    @Test("Only the words that can show are measured @chat.AC569701") func measuresWhatShows() {
      let field = GrowingField.Field()
      field.font = .systemFont(ofSize: 14)
      field.lines = 1...8
      let whole = String(repeating: Self.log, count: 200)
      let took = ContinuousClock().measure { for _ in 0..<20 { _ = field.height(of: whole, in: 600) } }
      #expect(field.height(of: whole, in: 600) == field.height(of: "a\n\n\n\n\n\n\nb", in: 600))
      #expect(field.height(of: "", in: 600) * 2 == field.height(of: "a\n", in: 600))
      #expect(took < .seconds(2))
    }
  }
}
