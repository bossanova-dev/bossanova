import BossCore
import BossProto
import Connect

/// Lets another agent go on with a chat.
public protocol ContinueBackend: Sendable {
  /// `agentName` goes on with the chat with all its agent knew, or the same agent once its limit
  /// ends. `force` stops one that is working.
  func continueChat(sessionID: String, chatID: String, with agentName: String, force: Bool) async throws
}

extension ContinueBackend {
  public func continueChat(sessionID: String, chatID: String, with agentName: String, force: Bool) async throws {
    throw BackendError.unsupported("Continuing with another agent")
  }
}

extension CloudBackend {
  public func continueChat(sessionID: String, chatID: String, with agentName: String, force: Bool) async throws {
    var req = Bossanova_V1_ProxySwitchSessionAgentAccountRequest()
    (req.sessionID, req.agentSessionID, req.continueWithAgent, req.force) = (sessionID, chatID, agentName, force)
    let headers = try await signed(ViewerCommand.switchAccount(req), for: .session(sessionID))
    _ = try call(await client.proxySwitchSessionAgentAccount(request: req, headers: headers))
  }
}

extension FakeBackend {
  public func continueChat(sessionID: String, chatID: String, with agentName: String, force: Bool) async throws {
    record("continue \(chatID) \(agentName)\(force ? " stopping" : "")")
    try mutate { w in
      guard var t = w.transcripts[chatID] else { return }
      let from = t.agentName(orOf: w.chats[sessionID]?.first { $0.id == chatID } ?? Chat(id: chatID, sessionID: sessionID, title: ""))
      if from == agentName {
        t.agentLimit?.isWaiting = true
      } else {
        t.agentLimit = nil
        t.messages.append(
          ChatMessage(
            id: t.messages.count, role: .event, text: "", kind: "event", eventSource: "bossanova",
            handover: ChatHandover(from: from, to: agentName, facts: [.init(name: "Changes", text: "8 files, 2 not committed yet")])))
      }
      w.transcripts[chatID] = t
    }
  }
}

extension ChatHandover {
  public init(_ p: Bossanova_V1_ChatHandover) {
    self.init(
      from: p.fromAgentName, to: p.toAgentName, isAutomatic: p.isAutomatic, facts: p.facts.map { Fact(name: $0.name, text: $0.text) })
  }
}

extension ChatAgentOption {
  public init(_ p: Bossanova_V1_ChatAgentOption) { self.init(agentName: p.agentName, weeklyLeft: p.hasWeeklyLeft ? p.weeklyLeft : nil) }
}

extension ChatAgentLimit {
  public init(_ p: Bossanova_V1_ChatAgentLimit) {
    self.init(resetsAt: p.hasResetsAt ? p.resetsAt.dateValue : nil, usedUpAccounts: Int(p.usedUpAccountCount), isWaiting: p.isWaiting)
  }
}
