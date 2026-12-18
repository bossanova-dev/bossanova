import Foundation

/// A reply sent from here that the transcript has not shown yet, as the web's `chatOutbox.ts`. The
/// agent records a reply only when it takes it up, which can be after it finishes its turn, so the
/// reply shows from the moment it is sent rather than when the transcript has it.
public struct OutboxEntry: Sendable, Equatable, Identifiable {
  public let id: UUID
  public let text: String
  /// Files went with it; the daemon types their paths ahead of the words.
  public let hasFiles: Bool
  /// How many of the person's turns already said these words when it was sent, so the same words
  /// sent twice each wait for their own turn.
  public var seen: Int

  public init(text: String, hasFiles: Bool, messages: [ChatMessage]) {
    id = UUID()
    self.text = text
    self.hasFiles = hasFiles
    seen = ChatOutbox.turnsSaying(messages, text, hasFiles: hasFiles)
  }
}

public enum ChatOutbox {
  /// How many of the person's turns read `text`; with files, how many end with it.
  public static func turnsSaying(_ messages: [ChatMessage], _ text: String, hasFiles: Bool) -> Int {
    let want = text.trimmingCharacters(in: .whitespacesAndNewlines)
    return messages.count { m in
      guard m.role == .user else { return false }
      let said = m.text.trimmingCharacters(in: .whitespacesAndNewlines)
      return hasFiles ? said.hasSuffix(want) : said == want
    }
  }

  /// The replies the transcript still has to show. Replies go in order, so those with the same
  /// words take new turns oldest first, and the turns a leaving reply takes count as seen by those
  /// that stay, so reconciling again changes nothing.
  public static func reconcile(_ outbox: [OutboxEntry], with messages: [ChatMessage]) -> [OutboxEntry] {
    var taken: [String: Int] = [:]
    var leaving: Set<UUID> = []
    for entry in outbox {
      let words = key(entry)
      let before = taken[words, default: 0]
      if turnsSaying(messages, entry.text, hasFiles: entry.hasFiles) > entry.seen + before {
        leaving.insert(entry.id)
        taken[words] = before + 1
      }
    }
    if leaving.isEmpty { return outbox }
    return outbox.filter { !leaving.contains($0.id) }.map { entry in
      var kept = entry
      kept.seen += taken[key(entry), default: 0]
      return kept
    }
  }

  static func key(_ entry: OutboxEntry) -> String { "\(entry.hasFiles)\u{0}\(entry.text)" }
}
