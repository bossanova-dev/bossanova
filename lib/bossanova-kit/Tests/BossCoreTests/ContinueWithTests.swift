import Foundation
import Testing

@testable import BossCore

/// Another agent goes on with a chat: what the chat offers at a limit, and what it shows afterwards.
@Suite struct ContinueWithTests {
  let now = Date(timeIntervalSince1970: 1_785_000_000)

  func limited(_ limit: ChatAgentLimit, _ options: [ChatAgentOption] = [.init(agentName: "codex", weeklyLeft: 0.6)]) -> Transcript {
    var t = Transcript()
    (t.agentLimit, t.agentOptions) = (limit, options)
    return t
  }

  @Test("A chat at its limit offers the agent with most left @chat.AC563701") func aChatAtItsLimitOffersTheAgentWithMostLeft() throws {
    let resets = now.addingTimeInterval(3600)
    let offer = try #require(ContinueOffer(limited(.init(resetsAt: resets, usedUpAccounts: 2)), agent: "Claude", now: now))
    #expect(offer.next?.agentName == "codex")
    #expect(offer.title == "Claude is at its limit until \(offer.until)" && !offer.until.isEmpty)
    #expect(offer.words == "Both of your accounts are used up. Codex can take over now, with everything Claude knew.")
    #expect(offer.waiting == nil)
  }

  @Test func aChatThatWaitsSaysUntilWhen() throws {
    let offer = try #require(
      ContinueOffer(limited(.init(resetsAt: now.addingTimeInterval(3600), isWaiting: true)), agent: "Claude", now: now))
    #expect(offer.waiting == "Claude is at its limit. It goes on by itself at \(offer.until).")
    #expect(ContinueOffer(Transcript(), agent: "Claude", now: now) == nil)
  }

  @Test func aHandoverIsACardAndNamesTheAgentFromThenOn() {
    let handover = ChatHandover(from: "claude", to: "codex", facts: [.init(name: "Tests", text: "Last run passed: make test")])
    let t = Transcript(messages: [ChatMessage(id: 0, role: .event, text: "", kind: "event", eventSource: "bossanova", handover: handover)])
    #expect(TranscriptFolding.blocks(t.messages, role: .person).contains { if case .handover(_, handover, _) = $0 { true } else { false } })
    #expect(handover.title == "Codex took over from Claude")
    #expect(t.agentName(orOf: Chat(id: "c", sessionID: "s", title: "", agentName: "claude")) == "codex")
  }
}
