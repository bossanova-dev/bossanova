import BossCore
import Foundation
import UIKit
import WatchConnectivity

/// The iPhone's end of the link to the watch.
@MainActor
final class WatchRadio: NSObject, WatchBridge.Watch {
  private var bridge: WatchBridge?
  private let session: WCSession? = WCSession.isSupported() ? .default : nil

  func start(_ bridge: WatchBridge) {
    self.bridge = bridge
    session?.delegate = self
    session?.activate()
  }

  var hasApp: Bool {
    guard let session, session.activationState == .activated else { return false }
    return session.isPaired && session.isWatchAppInstalled
  }

  func show(_ state: WatchState, isUrgent: Bool) {
    guard let session else { return }
    let message = WatchWire.pack(state, as: WatchWire.state)
    try? session.updateApplicationContext(message)
    // Wakes the watch app to redraw its watch face, which Apple allows some fifty times a day.
    if isUrgent, session.isComplicationEnabled, session.remainingComplicationUserInfoTransfers > 0 {
      session.transferCurrentComplicationUserInfo(message)
    }
  }
}

extension WatchRadio: WCSessionDelegate {
  nonisolated func session(_ session: WCSession, activationDidCompleteWith state: WCSessionActivationState, error: (any Error)?) {
    Task { @MainActor in if hasApp { bridge?.watchChanged() } }
  }

  nonisolated func sessionDidBecomeInactive(_ session: WCSession) {}

  /// The person moved to another watch.
  nonisolated func sessionDidDeactivate(_ session: WCSession) { session.activate() }

  nonisolated func sessionWatchStateDidChange(_ session: WCSession) {
    Task { @MainActor in if hasApp { bridge?.watchChanged() } }
  }

  nonisolated func session(_ session: WCSession, didReceiveMessage message: [String: Any], replyHandler: @escaping ([String: Any]) -> Void) {
    guard let request = WatchWire.open(WatchRequest.self, WatchWire.request, in: message) else { return replyHandler([:]) }
    nonisolated(unsafe) let reply = replyHandler
    Task { @MainActor in
      let answer = await awake { await self.bridge?.handle(request) }
      reply(answer.map { WatchWire.pack($0, as: WatchWire.reply) } ?? [:])
    }
  }

  nonisolated func session(_ session: WCSession, didReceiveUserInfo info: [String: Any]) {
    guard let request = WatchWire.open(WatchRequest.self, WatchWire.request, in: info) else { return }
    Task { @MainActor in await awake { await self.bridge?.handleLate(request) } }
  }

  /// Keeps iOS from suspending the app until `work` is done.
  private func awake<T>(_ work: () async -> T) async -> T {
    let id = UIApplication.shared.beginBackgroundTask()
    defer { UIApplication.shared.endBackgroundTask(id) }
    return await work()
  }
}
