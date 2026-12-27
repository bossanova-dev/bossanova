import AppKit
import SwiftUI

/// Copies, and shows a tick where the click was for two seconds, as the web's copy buttons do.
@MainActor @Observable
final class CopyTick {
  static let shown: Duration = .seconds(2)
  private(set) var isCopied = false
  @ObservationIgnored private var clearing: Task<Void, Never>?

  func copy(_ words: String) {
    NSPasteboard.general.clearContents()
    NSPasteboard.general.setString(words, forType: .string)
    AccessibilityNotification.Announcement("Copied").post()
    isCopied = true
    clearing?.cancel()
    clearing = Task { [weak self] in
      do { try await Task.sleep(for: Self.shown) } catch { return }
      self?.isCopied = false
    }
  }
}

/// A reply's or a code block's Copy, whose icon turns to a tick.
struct CopyAction: View {
  let words: String
  var label = "Copy"
  @State private var tick = CopyTick()

  var body: some View {
    ReplyAction(icon: tick.isCopied ? .check : .copy, label: tick.isCopied ? "Copied" : label, ink: tick.isCopied ? Token.green : nil) {
      tick.copy(words)
    }
  }
}

/// `.chat-prose pre`: code on its fill, scrolling sideways, with Copy in its corner under the pointer.
struct CodeBlock: View {
  let code: String
  @State private var isHovered = false

  var body: some View {
    ScrollView(.horizontal) {
      Text(verbatim: code)
        .font(Typography.chatMono)
        .textSelection(.enabled)
        .padding(10)
    }
    .frame(maxWidth: .infinity, alignment: .leading)
    .background(RoundedRectangle(cornerRadius: Scale.rControl).fill(Token.codeBg))
    .overlay(alignment: .topTrailing) {
      CopyAction(words: code, label: "Copy code")
        .background(Capsule().fill(Token.codeBg))
        .padding(Scale.sp4)
        // Always there for VoiceOver and the keyboard.
        .opacity(isHovered ? 1 : 0)
    }
    .onHover { isHovered = $0 }
  }
}
