import BossProto
import Foundation
import IOKit
import IOKit.pwr_mgt

/// Tells this Mac's bossd that the Mac is about to sleep, and holds the sleep until bossd has
/// sent its working sessions to the computer chosen for that. It says too when the Mac woke.
@MainActor
public final class SleepReporter {
  /// macOS sleeps anyway after 30 seconds. bossd stops waiting before that.
  static let limit: Duration = .seconds(28)

  private let report: @Sendable (_ isGoingToSleep: Bool) async -> Void
  private let limit: Duration
  private var root: io_connect_t = 0
  private var notifier: io_object_t = 0

  public convenience init(endpoint: DaemonEndpoint = .resolve()) {
    self.init { isGoingToSleep in
      var request = Bossanova_V1_ReportSleepRequest()
      request.isGoingToSleep = isGoingToSleep
      _ = await endpoint.client().reportSleep(request: request, headers: [:])
    }
  }

  init(limit: Duration = SleepReporter.limit, report: @escaping @Sendable (_ isGoingToSleep: Bool) async -> Void) {
    self.limit = limit
    self.report = report
  }

  /// Listens for the app's life.
  public func start() {
    guard root == 0 else { return }
    var port: IONotificationPortRef?
    root = IORegisterForSystemPower(
      Unmanaged.passRetained(self).toOpaque(), &port,
      { refcon, _, message, argument in
        guard let refcon else { return }
        let reporter = Unmanaged<SleepReporter>.fromOpaque(refcon).takeUnretainedValue()
        let id = Int(bitPattern: argument)
        MainActor.assumeIsolated { reporter.hear(message, id: id) }
      }, &notifier)
    guard root != 0, let port else { return }
    CFRunLoopAddSource(CFRunLoopGetMain(), IONotificationPortGetRunLoopSource(port).takeUnretainedValue(), .commonModes)
    // An app that quit during a sleep never said that the Mac woke.
    Task { [report] in await report(false) }
  }

  /// `iokit_common_msg` is a macro Swift doesn't import: these are its values in IOMessage.h.
  enum Message {
    static let canSleep: UInt32 = 0xe000_0270
    static let willSleep: UInt32 = 0xe000_0280
    static let hasWoken: UInt32 = 0xe000_0300
  }

  private func hear(_ message: UInt32, id: Int) {
    switch message {
    case Message.canSleep:
      IOAllowPowerChange(root, id)
    case Message.willSleep:
      Task {
        await saySleep()
        IOAllowPowerChange(root, id)
      }
    case Message.hasWoken:
      Task { [report] in await report(false) }
    default:
      break
    }
  }

  /// Returns once bossd has answered, or when there is no more time to wait for it.
  func saySleep() async {
    await withCheckedContinuation { (done: CheckedContinuation<Void, Never>) in
      let first = Once { done.resume() }
      Task { [report] in
        await report(true)
        first.run()
      }
      Task { [limit] in
        try? await Task.sleep(for: limit)
        first.run()
      }
    }
  }
}

/// Runs its action the first time it is asked to.
@MainActor
private final class Once {
  private var action: (() -> Void)?
  init(_ action: @escaping () -> Void) { self.action = action }
  func run() {
    action?()
    action = nil
  }
}
