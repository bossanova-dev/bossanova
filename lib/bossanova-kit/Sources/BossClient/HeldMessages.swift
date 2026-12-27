import BossCore
import Foundation

extension HeldMessage.Reason {
  /// Why a failed send can wait, or nil for a failure that waiting does not cure, or that may have
  /// delivered the message: sending that again could say it twice.
  public init?(_ error: any Error) {
    let words = error.localizedDescription
    if words.contains("(delivery state: blocked by modal)") {
      self = .prompt
    } else if (error as? BackendError)?.neverLeft == true {
      self = .phoneOffline
    } else if UndeliveredReason.isMachineNotConnected(words) {
      self = .machineOffline
    } else {
      return nil
    }
  }
}

/// The messages waiting to go, kept on disk so they go when the app is next opened.
public struct HeldMessageStore: Sendable {
  public let url: URL

  public init(url: URL = SessionSnapshot.url.deletingLastPathComponent().appendingPathComponent("held-messages.json")) { self.url = url }

  private var unreadable: URL { url.appendingPathExtension("unreadable") }

  /// Leaves nothing on disk, for a person who signs out.
  public func clear() {
    for file in [url, unreadable] { try? FileManager.default.removeItem(at: file) }
  }

  /// Throws when there is a file that cannot be read now, as while the phone is locked. Its messages
  /// are still there, so nothing may be saved over it.
  public func load(now: Date = Date()) throws -> [HeldMessage] {
    let data: Data
    do { data = try Data(contentsOf: url) } catch CocoaError.fileReadNoSuchFile { return [] }
    guard let all = try? JSONDecoder().decode([HeldMessage].self, from: data) else {
      // The next save writes here, and these are words nobody has sent. Only the newest are kept.
      try? FileManager.default.removeItem(at: unreadable)
      try FileManager.default.moveItem(at: url, to: unreadable)
      return []
    }
    return all.filter { now.timeIntervalSince($0.heldAt) < HeldMessage.keptFor }
  }

  /// The words are the person's own, so the phone keeps them unreadable while it is locked.
  public func save(_ held: [HeldMessage]) {
    guard !held.isEmpty, let data = try? JSONEncoder().encode(held) else {
      try? FileManager.default.removeItem(at: url)
      return
    }
    try? FileManager.default.createDirectory(at: url.deletingLastPathComponent(), withIntermediateDirectories: true)
    #if os(iOS)
    try? data.write(to: url, options: [.atomic, .completeFileProtection])
    #else
    try? data.write(to: url, options: .atomic)
    #endif
  }
}
