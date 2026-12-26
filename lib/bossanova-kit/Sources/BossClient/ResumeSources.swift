import Foundation
import Network
import Synchronization

#if canImport(AppKit)
import AppKit
#elseif canImport(UIKit)
import UIKit
#endif

/// A network path as far as it matters here: whether it can be used, and which one it is.
struct NetworkPath: Equatable, Sendable {
  var isSatisfied: Bool
  /// The preferred interface's name, such as `en0`.
  var interface: String?
  var gateways: [String]
}

/// Picks out the path reports that strand a connection. The first report is where things stand,
/// not a change; an unusable path cannot be read over; and the same path again changes nothing.
struct NetworkPathChanges: Sendable {
  private var last: NetworkPath?

  mutating func replaces(with next: NetworkPath) -> Bool {
    defer { last = next }
    guard let last else { return false }
    return next.isSatisfied && next != last
  }
}

extension ResumeSignal {
  /// The signal fed by this device: network path changes, and waking (Mac) or returning to the
  /// foreground (iPhone). It watches for the app's life.
  static func live() -> ResumeSignal {
    let signal = ResumeSignal()
    let changes = Mutex(NetworkPathChanges())
    let monitor = NWPathMonitor()
    monitor.pathUpdateHandler = { path in
      let next = NetworkPath(
        isSatisfied: path.status == .satisfied, interface: path.availableInterfaces.first?.name,
        gateways: path.gateways.map { "\($0)" }.sorted())
      if changes.withLock({ $0.replaces(with: next) }) { signal.send(.network) }
    }
    monitor.start(queue: DispatchQueue(label: "dev.bossanova.network-path"))
    signal.keep(monitor)
    #if canImport(AppKit)
    signal.observeDevice(in: NSWorkspace.shared.notificationCenter)
    #else
    signal.observeDevice(in: .default)
    #endif
    return signal
  }

  /// Sends `.device` on each wake or return to the foreground that `center` announces.
  func observeDevice(in center: NotificationCenter) {
    #if canImport(AppKit)
    let name = NSWorkspace.didWakeNotification
    #else
    let name = UIApplication.willEnterForegroundNotification
    #endif
    // The center keeps the observer until it is removed, which this never is.
    _ = center.addObserver(forName: name, object: nil, queue: nil) { [weak self] _ in self?.send(.device) }
  }
}
