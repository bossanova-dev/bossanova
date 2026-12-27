import BossCore
import Foundation

/// The last state the iPhone sent, where the watch app and its widgets both find it.
struct WatchMemory {
  private var url: URL? {
    FileManager.default.containerURL(forSecurityApplicationGroupIdentifier: "group.dev.bossanova.ios")?.appendingPathComponent("watch-state.json")
  }

  func load() -> WatchState? {
    #if DEBUG
      if let demo = WatchDemo.state { return demo }
    #endif
    return url.flatMap { try? Data(contentsOf: $0) }.flatMap { try? JSONDecoder().decode(WatchState.self, from: $0) }
  }

  func save(_ state: WatchState) {
    guard let url, let data = try? JSONEncoder().encode(state) else { return }
    // Widgets draw while the watch is locked on the wrist, so it is open after the first unlock.
    try? data.write(to: url, options: [.atomic, .completeFileProtectionUntilFirstUserAuthentication])
  }
}
