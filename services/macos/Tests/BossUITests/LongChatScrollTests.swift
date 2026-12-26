import AppKit
import BossClient
import BossCore
import SwiftUI
import Testing

@testable import BossApp
@testable import BossUI

extension KeyboardFocusTests {
  /// A chat holding a few huge messages keeps a sane length as it is read up from its newest turn.
  /// The transcript measures the rows it has not drawn by estimate, and rows tens of thousands of
  /// characters long among one-line replies threw the estimate out: the page grew to several
  /// times its true length, its position jumped, and every step drew rows that cost a second.
  @MainActor
  @Suite struct LongChatScrollTests {
    /// Words from a fixed sequence, so every run draws the same text.
    struct Words {
      var seed: UInt64 = 7
      static let vocabulary = (
        "the chat opens with a long reply and the table wraps its cells while a plan names each step to check then run"
          + " the build for every module and compare what it printed with what the ticket asked for before it merges"
      ).split(separator: " ").map(String.init)

      mutating func line(_ length: Int) -> String {
        var out = ""
        while out.count < length {
          seed = seed &* 6_364_136_223_846_793_005 &+ 1_442_695_040_888_963_407
          out += (out.isEmpty ? "" : " ") + Self.vocabulary[Int(seed >> 33) % Self.vocabulary.count]
        }
        return String(out.prefix(length))
      }

      /// About `total` characters in lines of `lineLength`, the first `longest` long when given, and
      /// a three-column table of `rows` rows after the sixth line when `rows` is not zero.
      mutating func text(total: Int, lineLength: Int, longest: Int = 0, rows: Int = 0) -> String {
        var lines: [String] = []
        var size = longest
        if longest > 0 { lines.append(line(longest)) }
        while size < total {
          let l = line(lineLength)
          lines.append(l)
          size += l.count + 1
          if rows > 0, lines.count == 6 {
            lines += ["", "| Check | Result | Note |", "| --- | --- | --- |"]
            lines += (0..<rows).map { _ in "| \(line(14)) | \(line(10)) | \(line(46)) |" }
            lines.append("")
          }
        }
        return lines.joined(separator: "\n")
      }
    }

    /// A chat of the shape that hung the app: 66 messages, six of the person's from 10 to 39
    /// thousand characters (one with a line of over three thousand) and four of the agent's with
    /// a table, among one-line replies.
    static func hugeMessages() -> Transcript {
      var words = Words()
      var messages: [ChatMessage] = []
      func add(_ role: ChatMessage.Role, _ text: String) {
        messages.append(ChatMessage(id: messages.count, role: role, text: text, kind: "text"))
      }
      for at in 0..<66 {
        switch at {
        case 4: add(.user, words.text(total: 36_000, lineLength: 70, rows: 6))
        case 18: add(.user, words.text(total: 13_000, lineLength: 70, rows: 6))
        case 20: add(.user, words.text(total: 38_900, lineLength: 300, longest: 3_363))
        case 21: add(.user, words.text(total: 10_600, lineLength: 110))
        case 52: add(.user, words.text(total: 21_600, lineLength: 180, longest: 1_253))
        case 53: add(.user, words.text(total: 36_400, lineLength: 70, rows: 6))
        case 40, 50, 54, 61: add(.assistant, words.text(total: 3_800, lineLength: 120, rows: 8))
        case 43, 56, 65: add(.assistant, words.text(total: 3_000, lineLength: 120))
        case 11, 24, 41, 44, 51, 55, 57, 62: add(.user, words.line(100))
        default: add(.assistant, words.line(130))
        }
      }
      return Transcript(messages: messages)
    }

    /// The scroll view with the longest page: the transcript, not the chat list or the details.
    static func transcriptScroller(in view: NSView) -> NSScrollView? {
      func scrollers(_ v: NSView) -> [NSScrollView] { ((v as? NSScrollView).map { [$0] } ?? []) + v.subviews.flatMap(scrollers) }
      return scrollers(view).max { ($0.documentView?.frame.height ?? 0) < ($1.documentView?.frame.height ?? 0) }
    }

    @Test func aChatOfHugeMessagesKeepsItsLengthWhileItIsReadUp() async throws {
      var world = FakeBackend.World.preview
      world.transcripts["c-w1"] = Self.hugeMessages()
      // Idle, so nothing but the transcript moves.
      world.chats["s-working"]?[0].status = .idle
      try await SessionPageHost.open(
        "s-working", width: 1840, height: 1200, world: world, { s, m in SessionDetailView(model: m, sessionID: s.id) }
      ) { page in
        try await Task.sleep(for: .seconds(1.5))
        let root = try #require(page.window.contentView)
        let scroller = try #require(Self.transcriptScroller(in: root), "the transcript scrolls")
        let document = try #require(scroller.documentView)
        var longest = document.frame.height
        var offset = scroller.contentView.bounds.origin.y
        var steps = 0
        let deadline = Date().addingTimeInterval(30)
        // A step a frame, up from the newest turn, as a trackpad reads.
        while offset > 0, steps < 2_000, Date() < deadline {
          scroller.contentView.scroll(to: NSPoint(x: 0, y: max(0, offset - 240)))
          scroller.reflectScrolledClipView(scroller.contentView)
          try await Task.sleep(for: .milliseconds(16))
          offset = scroller.contentView.bounds.origin.y
          longest = max(longest, document.frame.height)
          steps += 1
        }
        #expect(offset == 0, "reading up reaches the first turn: at \(Int(offset)) after \(steps) steps")
        // The folded chat is about 30,000 points long; unfolded it is about 90,000.
        #expect(longest < 150_000, "the page never grows past its own length: \(Int(longest)) points")
      }
    }

    /// A huge message of the person's takes a bubble's room, not a page's, until they open it.
    @Test func aHugeMessageFoldsToABubble() throws {
      var words = Words()
      let huge = UserBubble(text: words.text(total: 36_000, lineLength: 70)).frame(width: 800)
      let view = NSHostingView(rootView: huge)
      #expect(view.fittingSize.height < 700, "36,000 characters fit a folded bubble: \(view.fittingSize.height) points")
    }
  }
}
