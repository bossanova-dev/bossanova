import BossCore
import Foundation

/// The last session list, kept on disk so a cold launch shows it at once and updates in place
/// when the backend answers.
public enum SessionSnapshot {
  public static var url: URL {
    let dir = FileManager.default.urls(for: .applicationSupportDirectory, in: .userDomainMask)[0]
      .appendingPathComponent("Bossanova", isDirectory: true)
    return dir.appendingPathComponent("sessions-snapshot.json")
  }

  public static func load(from url: URL = url) -> SessionList? {
    guard let data = try? Data(contentsOf: url) else { return nil }
    return try? JSONDecoder().decode(SessionList.self, from: data)
  }

  public static func save(_ list: SessionList, to url: URL = url) {
    try? FileManager.default.createDirectory(at: url.deletingLastPathComponent(), withIntermediateDirectories: true)
    guard let data = try? JSONEncoder().encode(list) else { return }
    try? data.write(to: url, options: .atomic)
  }

  /// Forgets the snapshot, as signing out or switching account must.
  public static func clear(at url: URL = url) {
    try? FileManager.default.removeItem(at: url)
  }
}
