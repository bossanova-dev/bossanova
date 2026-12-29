import AppKit
import BossClient
import BossCore
import Foundation
import SwiftUI
import Testing

@testable import BossApp
@testable import BossUI

extension KeyboardFocusTests {
  /// A chat the agent is working in leaves its window still while it is open and read. Its
  /// spinners turned through a SwiftUI animation that laid the window's whole view graph out
  /// thousands of times a second; with a long transcript open the main thread never rested, and
  /// scrolling hung the app.
  @MainActor
  @Suite struct LiveChatScrollTests {
    typealias Words = LongChatScrollTests.Words

    /// A markdown reply of the agent's as its long ones read: a bold lead, bold headings over
    /// bullets with inline code, and a link.
    static func markdown(_ words: inout Words, total: Int) -> String {
      var out: [String] = ["I've found the cause in the source, but haven't confirmed all of it here. **\(words.line(90))**", ""]
      var size = out.reduce(0) { $0 + $1.count + 1 }
      var section = 0
      while size < total {
        section += 1
        let lines =
          ["**\(words.line(30))**"] + (0..<3).map { _ in "- `\(words.line(18))` \(words.line(140))" }
          + (section == 2 ? ["", "\(words.line(80)) https://proof.example.test/repo/13343/4bd4b08df8538bf27f82d1bf31fce1b805716ff0/index.html, \(words.line(40))."] : [])
          + [""]
        out += lines
        size += lines.reduce(0) { $0 + $1.count + 1 }
      }
      return out.joined(separator: "\n")
    }

    /// The chat that hung the app: a skill prompt of 32,000 characters over 372 lines with code
    /// fences and tables, two replies of about 900 characters, markdown replies of 2,000 and
    /// 4,500, one-line turns between, and the agent's steps folded into its turns.
    static func liveMessages() -> [ChatMessage] {
      var words = Words(seed: 11)
      var messages: [ChatMessage] = []
      func add(_ role: ChatMessage.Role, _ text: String) {
        messages.append(ChatMessage(id: messages.count, role: role, text: text, kind: "text"))
      }
      func step(_ verb: String, _ object: String) {
        messages.append(ChatMessage(id: messages.count, role: .tool, text: "", stepVerb: verb, stepObject: object, kind: "step", stepResult: "12 lines"))
      }
      add(.user, "<command-message>verify</command-message>\n<command-name>/verify</command-name>\n<command-args>13343 --claim fc5b401d</command-args>")
      var prompt: [String] = ["Base directory for this skill: /Users/someone/.claude/skills/verify", "", "# verify: judge a PR head, then post, merge or park", ""]
      while prompt.count < 372 {
        if prompt.count % 60 == 10 { prompt += ["```bash", "if [ -f \"$PIN/.pin.json\" ]; then echo \"\(words.line(60))\"; fi", "```"] }
        if prompt.count % 90 == 40 { prompt += ["| Verdict | Action |", "| --- | --- |", "| `pass` | \(words.line(50)) |", "| `human` | \(words.line(50)) |"] }
        prompt.append(words.line(prompt.count % 7 == 0 ? 30 : 95))
      }
      add(.user, prompt.joined(separator: "\n"))
      add(.assistant, words.line(55))
      step("Ran", "node toolbox/skill-pin.mjs create")
      step("Read", "lib/attention/attention.go")
      add(.assistant, words.line(183))
      add(.assistant, words.line(68))
      add(.user, "<task-notification>\n<task-id>a9397dc85692b521d</task-id>\n" + (0..<8).map { _ in words.line(100) }.joined(separator: "\n") + "\n</task-notification>")
      add(.assistant, words.line(165))
      add(.user, "<system-reminder>\n\(words.line(60))\n</system-reminder>")
      add(.user, "<task-notification>\n<task-id>a243e5e263c914cb2</task-id>\n" + (0..<8).map { _ in words.line(100) }.joined(separator: "\n") + "\n</task-notification>")
      add(.assistant, words.line(116))
      add(.assistant, words.line(46))
      add(.assistant, markdown(&words, total: 1_980))
      add(.user, words.line(50))
      add(.assistant, words.line(95))
      step("Ran", "boss show d0407439eaf567e8 --json")
      add(.assistant, words.line(129))
      step("Searched", "computeKind")
      step("Read", "services/boss/api/cli/session/pr_signoffs.go")
      add(.assistant, words.line(77))
      step("Read", "lib/reviewqueue/reviewqueue.go")
      add(.assistant, markdown(&words, total: 4_550))
      return messages
    }

    /// In the wide layout, the chat list beside the transcript, and the narrow one, the list
    /// folded into a menu above it.
    @Test(arguments: [(width: 1840.0, height: 1200.0), (width: 1180.0, height: 760.0)])
    func aWorkingChatLeavesItsWindowStillWhileItIsRead(window: (width: Double, height: Double)) async throws {
      var world = FakeBackend.World.preview
      world.transcripts["c-w1"] = Transcript(messages: Self.liveMessages())
      try await SessionPageHost.open(
        "s-working", width: window.width, height: window.height, world: world,
        { s, m in SessionDetailView(model: m, sessionID: s.id) }
      ) { page in
        try await Task.sleep(for: .seconds(1.5))
        let root = try #require(page.window.contentView)
        let scroller = try #require(LongChatScrollTests.transcriptScroller(in: root), "the transcript scrolls")
        let still = try await page.layouts.passes(over: .seconds(1))
        #expect(still < LayoutCount.stillBound, "the page is still while the chat sits open at its newest turn: \(still) layouts in 1s")
        // Up from the newest turn in steps; each step's layout is done within 200ms, and the page
        // is still through the 200ms after that.
        var offset = scroller.contentView.bounds.origin.y
        #expect(offset > 0, "the conversation is longer than its window")
        var worst = 0
        var steps = 0
        while offset > 0, steps < 60 {
          scroller.contentView.scroll(to: NSPoint(x: 0, y: max(0, offset - 240)))
          scroller.reflectScrolledClipView(scroller.contentView)
          try await Task.sleep(for: .milliseconds(200))
          worst = max(worst, try await page.layouts.passes(over: .milliseconds(200)))
          offset = scroller.contentView.bounds.origin.y
          steps += 1
        }
        #expect(offset == 0, "reading up reaches the first turn: at \(Int(offset)) after \(steps) steps")
        #expect(worst < LayoutCount.stillBound, "a step's layout settles: after the worst of \(steps) steps the page laid out \(worst) times in 200ms")
      }
    }
  }
}
