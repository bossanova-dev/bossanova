
import Foundation

/// A reply the daemon keeps because the agent's terminal could not take it yet.
public struct HeldReply: Sendable, Equatable, Identifiable {
  public enum State: Sendable, Equatable {
    case waiting, delivering, failed, unconfirmed
  }

  public struct Attachment: Sendable, Equatable {
    public var uploadID: String
    public var name: String

    public init(uploadID: String, name: String) {
      self.uploadID = uploadID
      self.name = name
    }
  }

  public var id: String
  public var state: State
  /// Its words, files and reason came sealed and this device could not open them.
  public var isSealed: Bool
  public var text: String
  public var attachments: [Attachment]
  /// The daemon's sentence: what the reply waits for, or why it was not sent.
  public var reason: String
  /// When the daemon accepted it; a turn saying the same words earlier than this is not this reply.
  public var createdAt: Date?

  public init(
    id: String, state: State = .waiting, text: String, attachments: [Attachment] = [], reason: String = "",
    createdAt: Date? = nil, isSealed: Bool = false
  ) {
    self.id = id
    self.state = state
    self.text = text
    self.attachments = attachments
    self.reason = reason
    self.createdAt = createdAt
    self.isSealed = isSealed
  }

  /// This reading, with the words and files of an `earlier` one where this one could not be opened,
  /// as after a key rotates.
  func keepingWords(of earlier: HeldReply) -> HeldReply {
    guard text.isEmpty, attachments.isEmpty else { return self }
    var kept = self
    (kept.text, kept.attachments) = (earlier.text, earlier.attachments)
    return kept
  }
}
