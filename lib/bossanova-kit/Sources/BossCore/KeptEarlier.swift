/// The messages a chat shows while its reader is away from its end. A read has only the newest, so
/// each new message takes the oldest away, and everything the reader is looking at would move.
@MainActor public final class KeptEarlier {
  /// So a chat left open scrolled up for hours stays light.
  static let most = 1000

  private var chatID = ""
  private var read: [ChatMessage] = []
  /// What the last asking answered.
  public private(set) var shown: [ChatMessage] = []

  public init() {}

  /// The messages to show for `read`, the chat's last one. Asked as the page is drawn, so that no
  /// drawing has them gone.
  public func messages(_ read: [ChatMessage], in chatID: String, isAway: Bool) -> [ChatMessage] {
    if chatID != self.chatID || !isAway {
      shown = read
    } else if read != self.read {
      shown = Self.keep(shown, over: read)
    }
    (self.chatID, self.read) = (chatID, read)
    return shown
  }

  /// `read` under the messages of `shown` from before it.
  public static func keep(_ shown: [ChatMessage], over read: [ChatMessage]) -> [ChatMessage] {
    guard let first = read.first else { return read }
    let second = read.dropFirst().first
    let at = shown.indices.first { i in
      guard isSame(shown[i], first) else { return false }
      guard let second, i + 1 < shown.count else { return true }
      return isSame(shown[i + 1], second)
    }
    guard let at, at > 0 else { return read }
    return (shown[..<at].suffix(most) + read).enumerated().map { place, message in
      var message = message
      message.id = place
      return message
    }
  }

  /// Not by their ids, which are their places in a read.
  private static func isSame(_ a: ChatMessage, _ b: ChatMessage) -> Bool {
    a.timestamp == b.timestamp && a.role == b.role && a.kind == b.kind && a.text == b.text && a.stepObject == b.stepObject
  }
}
