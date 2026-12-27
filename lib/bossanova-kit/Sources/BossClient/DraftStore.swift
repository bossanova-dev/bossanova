import Foundation

/// What was typed and not sent, by where it was typed, kept on disk so it outlives the app.
public struct DraftStore: Sendable {
  struct Kept: Codable {
    let text: String
    let editedAt: Date
  }

  /// One left alone for longer than this is dropped: the work it was about has moved on.
  static let keptFor: TimeInterval = 30 * 24 * 3600

  public let url: URL

  public init(url: URL = SessionSnapshot.url.deletingLastPathComponent().appendingPathComponent("drafts.json")) { self.url = url }

  /// Throws when there is a file that cannot be read now, as while the phone is locked, so that
  /// nothing is saved over it. A file that cannot be decoded holds no drafts.
  func load(now: Date = Date()) throws -> [String: Kept] {
    let data: Data
    do { data = try Data(contentsOf: url) } catch CocoaError.fileReadNoSuchFile { return [:] }
    let all = (try? JSONDecoder().decode([String: Kept].self, from: data)) ?? [:]
    return all.filter { now.timeIntervalSince($0.value.editedAt) < Self.keptFor }
  }

  public func read(now: Date = Date()) throws -> [String: String] { try load(now: now).mapValues(\.text) }

  /// Saves the drafts, dating only those whose words changed.
  public func save(_ drafts: [String: String], now: Date = Date()) {
    guard !drafts.isEmpty else { return clear() }
    guard let before = try? load(now: now) else { return }
    let kept = drafts.reduce(into: [String: Kept]()) { all, draft in
      let old = before[draft.key]
      all[draft.key] = old?.text == draft.value ? old : Kept(text: draft.value, editedAt: now)
    }
    guard let data = try? JSONEncoder().encode(kept) else { return }
    try? FileManager.default.createDirectory(at: url.deletingLastPathComponent(), withIntermediateDirectories: true)
    // The words are the person's own, so the phone keeps them unreadable while it is locked.
    #if os(iOS)
    try? data.write(to: url, options: [.atomic, .completeFileProtection])
    #else
    try? data.write(to: url, options: .atomic)
    #endif
  }

  /// Leaves nothing on disk, for a person who signs out.
  public func clear() { try? FileManager.default.removeItem(at: url) }
}
