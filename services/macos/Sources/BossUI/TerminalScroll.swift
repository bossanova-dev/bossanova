import AppKit
import BossCore
import SwiftTerm

/// Sends scrolls over a terminal to the chat in it. SwiftTerm scrolls only what it drew itself,
/// which is one screen, and its `scrollWheel` can't be overridden, so they are taken before it.
@MainActor
final class TerminalScroll {
  private weak var view: TerminalView?
  private let send: (Data) -> Void
  private var wheel = TerminalWheel()
  private var monitor: Any?

  init(_ view: TerminalView, send: @escaping (Data) -> Void) {
    self.view = view
    self.send = send
  }

  func start() {
    guard monitor == nil else { return }
    monitor = NSEvent.addLocalMonitorForEvents(matching: .scrollWheel) { [weak self] event in
      MainActor.assumeIsolated { self?.take(event) ?? false } ? nil : event
    }
  }

  func stop() {
    monitor.map(NSEvent.removeMonitor)
    monitor = nil
  }

  /// Whether the scroll was over the terminal, and so is the chat's.
  func take(_ event: NSEvent) -> Bool {
    guard let view, let window = view.window, event.window === window, window.attachedSheet == nil,
      view.visibleRect.contains(view.convert(event.locationInWindow, from: nil))
    else { return false }
    if event.phase == .began { wheel.begin() }
    let y = event.scrollingDeltaY
    scroll(event.hasPreciseScrollingDeltas ? y : Self.points(ofNotch: y))
    return true
  }

  /// A mouse wheel counts lines, a trackpad points. A slow notch can count as a tenth of a line, and
  /// each notch has to show.
  static func points(ofNotch lines: Double) -> Double {
    lines == 0 ? 0 : max(1, abs(lines)) * (lines < 0 ? -1 : 1) * TerminalWheel.step
  }

  func scroll(_ points: Double) {
    guard let terminal = view?.getTerminal(), let clicks = wheel.scroll(points, cols: terminal.cols, rows: terminal.rows) else { return }
    send(clicks)
  }
}
