import Foundation
import Testing

@testable import BossCore

@Suite struct AgentStepTests {
  let now = Date(timeIntervalSince1970: 1_800_000_000)

  @Test func theLastStepIsTheNewestToolCallEvenBehindWhatTheAgentSaid() throws {
    let at = ISO8601DateFormatter().string(from: now.addingTimeInterval(-20))
    let t = Transcript(messages: [
      ChatMessage(id: 0, role: .tool, text: "", stepVerb: "Read", stepObject: "a.go"),
      ChatMessage(id: 1, role: .tool, text: "", timestamp: at, stepVerb: "Ran", stepObject: "make test"),
      ChatMessage(id: 2, role: .assistant, text: "The tests pass."),
    ])
    let step = try #require(t.lastStep)
    #expect(step.text == "Ran make test")
    #expect(step.age(now: now) == "20s")
    #expect(step.age(now: now.addingTimeInterval(40 * 60)) == "40m")
  }

  @Test func aSessionsStepComesFromTheWorkingChatHeardFromLast() {
    func chat(_ id: String, _ status: ChatStatus, _ ago: Double) -> Chat {
      Chat(id: id, sessionID: "s", title: id, status: status, lastOutputAt: now.addingTimeInterval(-ago))
    }
    let list = ChatList(chats: [chat("old", .working, 90), chat("new", .working, 10), chat("idle", .idle, 1)])
    #expect(list.newestWorking?.id == "new")
  }
}
