import Foundation

/// A message that could not go yet. It waits in its chat with the reason, and goes by itself once
/// the reason has cleared. The iPhone keeps it; a reply the machine's daemon keeps is a `HeldReply`.
public struct HeldMessage: Codable, Sendable, Equatable, Identifiable {
  public enum Reason: String, Codable, Sendable {
    /// The agent's terminal shows a prompt that would swallow the words.
    case prompt
    case machineOffline, phoneOffline
  }

  /// The message as the chat shows it once sent, counted against the turns there were when it was held.
  public let entry: OutboxEntry
  public let sessionID: String
  public let chatID: String
  public let uploadIDs: [String]
  /// The app put the words together, so they cannot go back in the reply box as they were typed.
  public let isComposed: Bool
  public let heldAt: Date
  public var reason: Reason

  public var id: UUID { entry.id }
  public var text: String { entry.text }

  /// One older than this is dropped: the work it was about has moved on.
  public static let keptFor: TimeInterval = 7 * 24 * 3600

  public init(
    entry: OutboxEntry, sessionID: String, chatID: String, uploadIDs: [String] = [], isComposed: Bool = false, heldAt: Date, reason: Reason
  ) {
    self.entry = entry
    self.sessionID = sessionID
    self.chatID = chatID
    self.uploadIDs = uploadIDs
    self.isComposed = isComposed
    self.heldAt = heldAt
    self.reason = reason
  }

  public func waitingFor(agent: String, machine: String) -> String {
    switch reason {
    case .prompt: "Not sent yet: \(agent) is waiting on a prompt"
    case .machineOffline: "Not sent yet: \(machine.isEmpty ? "the computer" : machine) is offline"
    case .phoneOffline: "Not sent yet: this iPhone is offline"
    }
  }

  /// The prompt is in the agent's terminal and nowhere in the chat, so only the terminal can clear it.
  public func needsTerminal(asking question: ChatQuestion?) -> Bool { reason == .prompt && question == nil }

  /// Under a session's row while it has messages that have not gone.
  public static func waitingLine(_ count: Int) -> String { "\(count) \(count == 1 ? "message" : "messages") waiting to send" }

  /// Whether to try again. The list has a session only while its machine is connected, and says when
  /// it still asks in this chat.
  public func canTry(_ session: Session?) -> Bool {
    guard let session else { return false }
    return !(reason == .prompt && session.ask?.kind == .question && session.attention.targetChatID == chatID)
  }
}
