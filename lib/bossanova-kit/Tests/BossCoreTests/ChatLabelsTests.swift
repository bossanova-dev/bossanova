import Foundation
import Testing

@testable import BossCore

/// Twin table: services/web/src/features/chat/lib/chatLabel.test.ts and
/// lib/bossalib/kit/chatlabel/chatlabel_test.go (TestLabels).
@Suite struct ChatLabelsTests {
  struct Case: Sendable, CustomTestStringConvertible {
    let name: String
    let role: ChatRole
    let titles: [String]
    let want: [String]
    var testDescription: String { name }
  }

  static let cases: [Case] = [
    Case(name: "build", role: .build, titles: ["build", "build"], want: ["build", "build 2"]),
    Case(name: "verify", role: .verify, titles: ["verify", "verify 2"], want: ["verify", "verify 2"]),
    Case(name: "rename counts", role: .verify, titles: ["my notes", "verify 2"], want: ["my notes", "verify 2"]),
    Case(
      name: "repair reasons", role: .repair,
      titles: ["repair: conflict", "repair: checks", "repair 8: review", "repair: P2 waits +2"],
      want: ["repair: conflict", "repair 2: checks", "repair 3: review", "repair 4: P2 waits +2"]),
    Case(name: "legacy repair", role: .repair, titles: ["Repair: long session"], want: ["repair"]),
    Case(
      name: "legacy build", role: .build, titles: ["Run \"long session\"", "long session", "long session (resumed 2)"],
      want: ["build", "build 2", "build 3"]),
    Case(name: "default agent", role: .build, titles: ["", "New chat", " BUILD 9 "], want: ["build", "build 2", "build 3"]),
    Case(name: "operator", role: .person, titles: ["notes", ""], want: ["notes", "New chat"]),
    Case(name: "unknown", role: .unspecified, titles: ["notes", ""], want: ["notes", "New chat"]),
  ]

  @Test(arguments: cases) func labels(_ c: Case) {
    let chats = c.titles.enumerated().map { i, t in Chat(id: String(i), sessionID: "s", title: t, role: c.role) }
    let labels = ChatLabels.labels(chats, sessionTitle: "long session")
    #expect(chats.map { labels[$0.id] } == c.want)
  }

  @Test func chatsListNewestFirstAndCountInTheOrderTheyStarted() {
    let at = { (s: Double) in Date(timeIntervalSince1970: s) }
    let list = ChatList(chats: [
      Chat(id: "b", sessionID: "s", title: "verify", createdAt: at(200), role: .verify),
      Chat(id: "c", sessionID: "s", title: "repair: conflict", createdAt: at(300), role: .repair),
      Chat(id: "a", sessionID: "s", title: "verify", createdAt: at(100), role: .verify),
    ])
    #expect(list.newestFirst.map(\.id) == ["c", "b", "a"])
    #expect(list.labels(sessionTitle: "") == ["a": "verify", "b": "verify 2", "c": "repair: conflict"])
  }
}
