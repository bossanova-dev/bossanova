import BossCore
import Foundation

extension FakeBackend.World {
  /// Codex took the chat over from Claude Code, and is at its own limit now: another agent can go on,
  /// or it waits (`isWaiting`: somebody chose that already).
  public mutating func limitChat(_ chatID: String, now: Date, isWaiting: Bool = false) {
    var t = Transcript(messages: [
      ChatMessage(id: 0, role: .user, text: "Retry a failed webhook with a growing delay.", timestamp: "2026-07-24T09:20:00Z"),
      ChatMessage(id: 1, role: .assistant, text: "I store each attempt, so a restart keeps the delays. Next come the tests.", timestamp: "2026-07-24T09:24:00Z"),
      ChatMessage(
        id: 2, role: .event, text: "", timestamp: "2026-07-24T09:31:00Z", kind: "event", eventSource: "bossanova",
        handover: ChatHandover(
          from: "claude", to: "codex", isAutomatic: true,
          facts: [
            .init(name: "Ticket", text: "ACM-207 and its plan"), .init(name: "Conversation", text: "All 24 messages"),
            .init(name: "Changes", text: "8 files, 2 not committed yet"), .init(name: "Tests", text: "Last run passed: pnpm test webhooks"),
          ])),
      ChatMessage(id: 3, role: .assistant, text: "The delays are stored and tested. I still have to write the changelog.", timestamp: "2026-07-24T09:58:00Z"),
    ])
    t.agentOptions = [ChatAgentOption(agentName: "claude", weeklyLeft: 0.62), ChatAgentOption(agentName: "opencode")]
    t.agentLimit = ChatAgentLimit(resetsAt: now.addingTimeInterval(3 * 3600), usedUpAccounts: 2, isWaiting: isWaiting)
    transcripts[chatID] = t
    for (id, list) in chats {
      guard let at = list.firstIndex(where: { $0.id == chatID }) else { continue }
      chats[id]?[at].status = .idle
      chats[id]?[at].agentName = "codex"
    }
  }
}
