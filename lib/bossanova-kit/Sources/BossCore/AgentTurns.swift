import Foundation

/// Who sent a user turn that no person wrote: another agent's chat, or a script.
public struct ChatSender: Sendable, Equatable, Codable {
  public var chatID: String
  public var name: String
  public var isScript: Bool

  public init(chatID: String = "", name: String = "", isScript: Bool = false) {
    (self.chatID, self.name, self.isScript) = (chatID, name, isScript)
  }

  /// As its row says it.
  public var label: String { name.isEmpty ? (isScript ? "A script" : "Another agent") : name }
}

/// A stretch of a chat in which only agents wrote, folded into one entry by the chat's computer.
public struct AgentTurns: Sendable, Equatable, Codable {
  /// Names the stretch to the computer, which reads what is inside. It stays while the stretch grows.
  public var id: String
  public var messageCount: Int
  public var senderCount: Int
  public var endedAt: String
  /// What the chat's agent said last in it, one line.
  public var lastText: String
  /// Changes with all that is in it: a reply can grow in place.
  public var contentBytes: Int64

  public init(id: String, messageCount: Int, senderCount: Int, endedAt: String = "", lastText: String = "", contentBytes: Int64 = 0) {
    self.id = id
    self.messageCount = messageCount
    self.senderCount = senderCount
    self.endedAt = endedAt
    self.lastText = lastText
    self.contentBytes = contentBytes
  }

  /// "212 messages from 14 other agents".
  public static func label(messages: Int, senders: Int) -> String {
    "\(messages == 1 ? "1 message" : "\(messages) messages") from \(senders == 1 ? "another agent" : "\(senders) other agents")"
  }
}

/// A message another agent or a script sent.
public struct AgentMessage: Sendable, Equatable {
  public let from: String
  public let text: String
  public let at: Date?

  init(_ m: ChatMessage) { (from, text, at) = (m.sender?.label ?? "", m.text, TranscriptFolding.time(m.timestamp)) }

  /// This many in a row read as one line with their number.
  public static let many = 3

  /// "3 messages from 2 other agents".
  public static func label(_ messages: [AgentMessage]) -> String {
    AgentTurns.label(messages: messages.count, senders: Set(messages.map(\.from)).count)
  }
}

extension ChatMessage {
  /// The person's own, and not what another agent sent as one.
  public var isPersons: Bool { role == .user && sender == nil }

  /// When it was written, or the last of a stretch between agents.
  public var writtenAt: Date? {
    TranscriptFolding.time(agentTurns?.endedAt ?? "") ?? TranscriptFolding.time(timestamp)
  }
}

extension TranscriptFolding {
  /// "09:05–13:40", or with the days it ran over.
  public static func timeRange(_ from: Date?, _ to: Date?, now: Date, calendar: Calendar = .current) -> String {
    guard let from, let to else { return "" }
    let (start, end) = (rowTime(from, now: now, calendar: calendar), rowTime(to, now: now, calendar: calendar))
    if start == end { return end }
    return calendar.isDate(from, inSameDayAs: to) ? "\(start)–\(end.split(separator: " ").last ?? "")" : "\(start)–\(end)"
  }
}

/// The step from what is on screen to another of the person's own messages.
public enum OwnMessageStep: Equatable, Sendable {
  case message(TranscriptBlock.ID)
  /// After their last one comes the end of the chat.
  case end

  /// The one before what is on screen, or the next. `own` are all of theirs in the chat, and `places`
  /// says how far over or under the top of the page each is; one not drawn yet is over all that is.
  /// From the end of the chat the one before is their last, which can be on screen. `last` is where
  /// the step before this one went, which a page too short to scroll does not show at its top.
  public static func from(
    last: TranscriptBlock.ID?, own: [TranscriptBlock.ID], places: [TranscriptBlock.ID: Double], isAtEnd: Bool, isNext: Bool
  ) -> OwnMessageStep? {
    guard !own.isEmpty else { return nil }
    let to: Int
    if let last, let at = own.firstIndex(of: last) {
      to = isNext ? at + 1 : max(0, at - 1)
    } else if isNext {
      to = own.firstIndex { places[$0].map { $0 > 1 } ?? false } ?? own.count
    } else if isAtEnd {
      to = own.count - 1
    } else {
      to = own.lastIndex { places[$0].map { $0 < -1 } ?? true } ?? 0
    }
    return to < own.count ? .message(own[to]) : .end
  }
}
