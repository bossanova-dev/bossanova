import BossCore
import Foundation
import Observation

/// One part of a file sent with a message, and how large the whole file is.
public struct ChatFilePart: Sendable, Equatable {
  public let data: Data
  public let total: Int

  public init(data: Data, total: Int) {
    self.data = data
    self.total = total
  }
}

/// Files sent from another device, brought here from the chat's computer to be shown. They can be
/// brought again, so only the newest stay.
@MainActor
@Observable
public final class ReceivedFiles {
  /// Where a file stands that this device does not have.
  public enum Arrival: Sendable, Equatable {
    /// Not asked for, or too large to bring without being asked; its size where that is known.
    case offered(bytes: Int?)
    case coming
    case failed
    /// The computer no longer has it.
    case gone
    /// The computer's Bossanova cannot send it.
    case unsupported
  }

  struct Name: Hashable {
    let chatID: String
    let file: String
  }

  struct Kept: Equatable {
    let url: URL
    let size: CGSize?
    let bytes: Int
  }

  /// How large a picture may be to come without being asked for, as on a phone's own data.
  static let maxUnasked = 8 << 20
  static let maxBytes = 200 << 20
  static let maxAtOnce = 3

  /// Where they are kept; nil brings none.
  @ObservationIgnored var directory: URL?
  private var arrivals: [Name: Arrival] = [:] { didSet { moves += 1 } }
  /// Changes each time a file comes or is given up, which changes the room it takes.
  private(set) var moves = 0
  /// Changes when files here do, for a view that reads `kept`.
  private var changes = 0
  @ObservationIgnored private var found: [Name: Kept] = [:]
  @ObservationIgnored private var waiting: [(name: Name, bring: @MainActor () async -> Void)] = []
  @ObservationIgnored private var running: [Name: Task<Void, Never>] = [:]

  init() {}

  func arrival(_ file: String, in chatID: String) -> Arrival { arrivals[Name(chatID: chatID, file: file)] ?? .offered(bytes: nil) }

  func kept(_ file: String, in chatID: String) -> Kept? {
    _ = changes
    let name = Name(chatID: chatID, file: file)
    if let kept = found[name] { return kept }
    guard let url = place(name), let facts = try? url.resourceValues(forKeys: [.fileSizeKey]), let bytes = facts.fileSize else { return nil }
    let kept = Kept(url: url, size: SentFiles.pictureSize(url), bytes: bytes)
    found[name] = kept
    return kept
  }

  /// Starts to bring a file, unless it is here or on its way. One that failed, or is large, comes
  /// only when the person asks for it.
  func bring(_ file: String, in chatID: String, sessionID: String, from backend: any BossBackend, isAsked: Bool) {
    let name = Name(chatID: chatID, file: file)
    guard let place = place(name), kept(file, in: chatID) == nil else { return }
    switch arrivals[name] {
    case .coming, .gone, .unsupported: return
    case .failed, .offered: guard isAsked else { return }
    case nil: break
    }
    arrivals[name] = .coming
    let read = { try await backend.readChatFile(sessionID: sessionID, chatID: chatID, name: file, offset: $0) }
    waiting.append((name, { await self.bring(name, to: place, upTo: isAsked ? nil : Self.maxUnasked, read: read) }))
    startNext()
  }

  private func startNext() {
    while running.count < Self.maxAtOnce, !waiting.isEmpty {
      let next = waiting.removeFirst()
      running[next.name] = Task {
        await next.bring()
        guard !Task.isCancelled else { return }
        running[next.name] = nil
        startNext()
      }
    }
  }

  private func bring(_ name: Name, to place: URL, upTo limit: Int?, read: (Int) async throws -> ChatFilePart) async {
    var data = Data()
    do {
      while true {
        let part = try await read(data.count)
        try Task.checkCancellation()
        if let limit, part.total > limit { return arrivals[name] = .offered(bytes: part.total) }
        data += part.data
        if data.count >= part.total { break }
        // An empty part would be asked for without end.
        if part.data.isEmpty { return arrivals[name] = .failed }
      }
      let folder = place.deletingLastPathComponent()
      try SentFiles.makePrivate(folder)
      try SentFiles.write(data, to: place)
      arrivals[name] = nil
      changes += 1
      prune(keeping: place)
    } catch {
      guard !Task.isCancelled else { return }
      arrivals[name] =
        switch (error as? BackendError)?.kind {
        case .notFound: .gone
        case .unsupported: .unsupported
        default: .failed
        }
    }
  }

  /// For a person who signs out; the folder goes with the sent files'.
  func clear() {
    running.values.forEach { $0.cancel() }
    (waiting, running, arrivals, found) = ([], [:], [:], [:])
    changes += 1
  }

  /// Waits for everything asked for so far.
  func settled() async {
    while let task = running.values.first { await task.value }
  }

  private func place(_ name: Name) -> URL? {
    // Both name a place on disk, so neither may lead out of the folder.
    guard let directory, [name.chatID, name.file].allSatisfy({ !$0.isEmpty && !$0.contains("/") && !$0.hasPrefix(".") }) else { return nil }
    return directory.appending(path: name.chatID, directoryHint: .isDirectory).appending(path: name.file, directoryHint: .notDirectory)
  }

  /// Removes the oldest while there is too much.
  private func prune(keeping newest: URL) {
    guard let directory else { return }
    let keys: Set<URLResourceKey> = [.fileSizeKey, .contentModificationDateKey, .isRegularFileKey]
    let all = FileManager.default.enumerator(at: directory, includingPropertiesForKeys: Array(keys))?.compactMap { $0 as? URL } ?? []
    let files = all.compactMap { url -> (url: URL, bytes: Int, at: Date)? in
      guard let facts = try? url.resourceValues(forKeys: keys), facts.isRegularFile == true, url.lastPathComponent != newest.lastPathComponent else { return nil }
      return (url, facts.fileSize ?? 0, facts.contentModificationDate ?? .distantPast)
    }
    var room = Self.maxBytes - ((try? newest.resourceValues(forKeys: [.fileSizeKey]))?.fileSize ?? 0)
    for file in files.sorted(by: { $0.at > $1.at }) {
      room -= file.bytes
      guard room < 0 else { continue }
      try? FileManager.default.removeItem(at: file.url)
      found[Name(chatID: file.url.deletingLastPathComponent().lastPathComponent, file: file.url.lastPathComponent)] = nil
      changes += 1
    }
  }
}
