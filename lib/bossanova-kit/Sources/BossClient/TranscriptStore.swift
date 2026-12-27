import BossCore
import Dependencies
import Foundation

/// The end of each chat opened lately, kept on disk so the chat shows at once the next time.
public struct TranscriptStore: Sendable {
  /// How many of a chat's newest messages are kept: more than a screen or two of them.
  static let messages = 80
  static let chats = 40

  let directory: URL

  public init(directory: URL = URL.cachesDirectory.appending(path: "chats")) { self.directory = directory }

  private func file(_ chatID: String) -> URL {
    directory.appending(path: chatID.filter { $0.isASCII && ($0.isLetter || $0.isNumber || $0 == "-") } + ".json")
  }

  /// The chat as it was last read, still awaiting an answer: what shows until a read has one.
  public func read(_ chatID: String) -> Transcript? {
    guard let data = try? Data(contentsOf: file(chatID)), var saved = try? JSONDecoder().decode(Transcript.self, from: data) else { return nil }
    saved.isAwaitingAnswer = true
    return saved
  }

  public func save(_ transcript: Transcript, chatID: String) {
    guard transcript.exists, !transcript.messages.isEmpty, !transcript.isAwaitingAnswer else { return }
    var kept = transcript
    // A question is only ever offered from a live read: it may have been answered since.
    kept.messages = transcript.messages.suffix(Self.messages).filter { $0.question == nil }
    guard let data = try? JSONEncoder().encode(kept) else { return }
    let files = FileManager.default
    try? files.createDirectory(at: directory, withIntermediateDirectories: true)
    let isNew = !files.fileExists(atPath: file(chatID).path)
    // Private words, so the phone keeps them unreadable while it is locked.
    #if os(iOS)
    try? data.write(to: file(chatID), options: [.atomic, .completeFileProtection])
    #else
    try? data.write(to: file(chatID), options: .atomic)
    #endif
    if isNew { dropOldest() }
  }

  private func dropOldest() {
    let key = URLResourceKey.contentModificationDateKey
    let all = (try? FileManager.default.contentsOfDirectory(at: directory, includingPropertiesForKeys: [key])) ?? []
    guard all.count > Self.chats else { return }
    let dated = all.map { (url: $0, at: (try? $0.resourceValues(forKeys: [key]).contentModificationDate) ?? .distantPast) }
    for old in dated.sorted(by: { $0.at > $1.at }).dropFirst(Self.chats) { try? FileManager.default.removeItem(at: old.url) }
  }

  /// Leaves nothing on disk, for a person who signs out.
  public func clear() { try? FileManager.default.removeItem(at: directory) }
}

extension DependencyValues {
  /// Where chats are kept between launches; nil keeps none.
  public var transcriptStore: TranscriptStore? {
    get { self[TranscriptStoreKey.self] }
    set { self[TranscriptStoreKey.self] = newValue }
  }
}

private enum TranscriptStoreKey: DependencyKey {
  static let liveValue: TranscriptStore? = nil
  static let testValue: TranscriptStore? = nil
}
