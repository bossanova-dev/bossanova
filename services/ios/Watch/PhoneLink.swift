import BossCore
import Foundation
import WatchConnectivity

/// The watch's end of the link to the iPhone, which is asleep in a pocket more often than not. A
/// message wakes the app there.
@MainActor
final class PhoneLink: NSObject {
  static let shared = PhoneLink()

  enum Trouble: Error {
    /// The iPhone never got it.
    case outOfReach
    /// It may have.
    case noAnswer
  }

  var received: ((WatchState) -> Void)?
  /// The link opened, or the iPhone came back in reach.
  var opened: (() -> Void)?

  private var session: WCSession { .default }
  private var startedAt = Date()

  func start() {
    startedAt = Date()
    session.delegate = self
    session.activate()
  }

  var isInReach: Bool {
    #if DEBUG
      if WatchDemo.screen != nil { return true }
    #endif
    return session.activationState == .activated && session.isReachable
  }

  /// Sends `request` and waits for what came of it.
  func ask(_ request: WatchRequest, wait: Duration = .seconds(20)) async throws(Trouble) -> WatchReply {
    #if DEBUG
      if WatchDemo.screen != nil { return await WatchDemo.reply(to: request) }
    #endif
    // Just after launch the link is still opening.
    while !isInReach, startedAt.timeIntervalSinceNow > -2 { try? await Task.sleep(for: .milliseconds(100)) }
    guard isInReach else { throw .outOfReach }
    let answer = await withCheckedContinuation { (done: CheckedContinuation<Result<WatchReply, Trouble>, Never>) in
      let once = Once(done)
      session.sendMessage(
        WatchWire.pack(request, as: WatchWire.request),
        replyHandler: { @Sendable message in
          once.give(WatchWire.open(WatchReply.self, WatchWire.reply, in: message).map(Result.success) ?? .failure(.noAnswer))
        },
        errorHandler: { @Sendable error in
          let isUnsent = [.notReachable, .deviceNotPaired, .companionAppNotInstalled, .sessionNotActivated].contains((error as? WCError)?.code)
          once.give(.failure(isUnsent ? .outOfReach : .noAnswer))
        })
      Task {
        try? await Task.sleep(for: wait)
        once.give(.failure(.noAnswer))
      }
    }
    return try answer.get()
  }

  /// Leaves `request` for the iPhone to find once it is back in reach.
  func leave(_ request: WatchRequest) { session.transferUserInfo(WatchWire.pack(request, as: WatchWire.request)) }
}

/// Whichever comes first of an answer, an error and the time limit.
private final class Once: @unchecked Sendable {
  private var done: CheckedContinuation<Result<WatchReply, PhoneLink.Trouble>, Never>?
  private let lock = NSLock()

  init(_ done: CheckedContinuation<Result<WatchReply, PhoneLink.Trouble>, Never>) { self.done = done }

  func give(_ result: Result<WatchReply, PhoneLink.Trouble>) {
    lock.withLock {
      done?.resume(returning: result)
      done = nil
    }
  }
}

extension PhoneLink: WCSessionDelegate {
  nonisolated func session(_ session: WCSession, activationDidCompleteWith state: WCSessionActivationState, error: (any Error)?) {
    let waiting = WatchWire.open(WatchState.self, WatchWire.state, in: session.receivedApplicationContext)
    Task { @MainActor in
      if let waiting { received?(waiting) }
      opened?()
    }
  }

  nonisolated func sessionReachabilityDidChange(_ session: WCSession) { Task { @MainActor in if isInReach { opened?() } } }

  nonisolated func session(_ session: WCSession, didReceiveApplicationContext context: [String: Any]) { take(context) }

  nonisolated func session(_ session: WCSession, didReceiveUserInfo info: [String: Any]) { take(info) }

  private nonisolated func take(_ message: [String: Any]) {
    guard let state = WatchWire.open(WatchState.self, WatchWire.state, in: message) else { return }
    Task { @MainActor in received?(state) }
  }
}
