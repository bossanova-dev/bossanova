import Foundation

// Another agent goes on with a chat, by itself or because a person chose it. The words are the web's
// (features/chat/components/ContinueWith.tsx).

/// One agent taking a chat over from another, and what it was given to go on with.
public struct ChatHandover: Sendable, Equatable, Codable {
  public struct Fact: Sendable, Equatable, Codable {
    public var name: String
    public var text: String
    public init(name: String, text: String) { (self.name, self.text) = (name, text) }
  }

  public var from: String
  public var to: String
  /// Bossanova did it by itself, because the first agent was at its limit.
  public var isAutomatic: Bool
  public var facts: [Fact]

  public init(from: String, to: String, isAutomatic: Bool = false, facts: [Fact] = []) {
    (self.from, self.to, self.isAutomatic, self.facts) = (from, to, isAutomatic, facts)
  }

  public var title: String { "\(AgentChoice.agentLabel(to)) took over from \(AgentChoice.agentLabel(from))" }

  /// When it was, and why.
  public func how(at: Date?, now: Date) -> String {
    let time = at.map { " at \(TranscriptFolding.rowTime($0, now: now))" } ?? ""
    return isAutomatic ? "\(time), because \(AgentChoice.agentLabel(from)) was at its limit" : time
  }
}

/// An agent that can take a chat over now.
public struct ChatAgentOption: Sendable, Equatable, Identifiable {
  public var agentName: String
  /// How much of its week its best account has left, 0 to 1; nil when that is not known.
  public var weeklyLeft: Double?

  public var id: String { agentName }
  public var label: String { AgentChoice.agentLabel(agentName) }
  public var weekLeft: String { weeklyLeft.map { "\(Int(($0 * 100).rounded()))% left this week" } ?? "" }

  public init(agentName: String, weeklyLeft: Double? = nil) { (self.agentName, self.weeklyLeft) = (agentName, weeklyLeft) }
}

/// A chat's agent is at its usage limit.
public struct ChatAgentLimit: Sendable, Equatable {
  /// When it can go on; nil when that is not known.
  public var resetsAt: Date?
  /// How many accounts of the agent are used up; 0 when Bossanova manages none.
  public var usedUpAccounts: Int
  /// Somebody chose to wait: the chat goes on by itself.
  public var isWaiting: Bool

  public init(resetsAt: Date? = nil, usedUpAccounts: Int = 0, isWaiting: Bool = false) {
    (self.resetsAt, self.usedUpAccounts, self.isWaiting) = (resetsAt, usedUpAccounts, isWaiting)
  }
}

/// What a chat whose agent is at its limit offers over the reply box.
public struct ContinueOffer: Sendable, Equatable {
  public let title: String
  public let words: String
  /// The agent that can go on, the one with the most left.
  public let next: ChatAgentOption?
  /// Until when the chat could wait; empty when nobody knows.
  public let until: String
  /// Somebody chose to wait, so there is only this to say.
  public let waiting: String?

  public init?(_ transcript: Transcript, agent: String, now: Date) {
    guard let limit = transcript.agentLimit else { return nil }
    next = transcript.agentOptions.first
    until = limit.resetsAt.map { TranscriptFolding.rowTime($0, now: now) } ?? ""
    waiting = limit.isWaiting && !until.isEmpty ? "\(agent) is at its limit. It goes on by itself at \(until)." : nil
    title = "\(agent) is at its limit\(until.isEmpty ? "" : " until \(until)")"
    let usedUp =
      switch limit.usedUpAccounts {
      case ...1: ""
      case 2: "Both of your accounts are used up. "
      default: "All \(limit.usedUpAccounts) of your accounts are used up. "
      }
    words = (usedUp + (next.map { "\($0.label) can take over now, with everything \(agent) knew." } ?? ""))
      .trimmingCharacters(in: .whitespaces)
  }
}

extension Transcript {
  /// The agent the chat runs on. The conversation knows of a handover before the chat list does.
  public func agentName(orOf chat: Chat) -> String {
    messages.last { $0.handover != nil }?.handover?.to ?? chat.agentName
  }
}
