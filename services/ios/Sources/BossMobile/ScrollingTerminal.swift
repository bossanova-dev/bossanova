import BossCore
import SwiftTerm
import UIKit

/// A terminal whose drags scroll the chat in it. SwiftTerm scrolls only what it drew itself, which
/// is one screen, and sends a drag as a pressed mouse button, which selects text.
final class ScrollingTerminal: TerminalView {
  private var wheel = TerminalWheel()
  private var send: ((Data) -> Void)?
  private var fling: Task<Void, Never>?
  private var travelled = 0.0

  func sendsScrolls(_ send: @escaping (Data) -> Void) {
    self.send = send
    panGestureRecognizer.isEnabled = false
    let drag = UIPanGestureRecognizer(target: self, action: #selector(dragged))
    drag.maximumNumberOfTouches = 1
    addGestureRecognizer(drag)
  }

  override func mouseModeChanged(source: Terminal) {}

  override func touchesBegan(_ touches: Set<UITouch>, with event: UIEvent?) {
    settle()
    super.touchesBegan(touches, with: event)
  }

  @objc private func dragged(_ drag: UIPanGestureRecognizer) {
    switch drag.state {
    case .began:
      settle()
      wheel.begin()
      travelled = 0
    case .changed:
      let y = drag.translation(in: self).y
      scroll(y - travelled)
      travelled = y
    case .ended: glide(from: drag.velocity(in: self).y)
    default: break
    }
  }

  func scroll(_ points: Double) {
    let terminal = getTerminal()
    if let clicks = wheel.scroll(points, cols: terminal.cols, rows: terminal.rows) { send?(clicks) }
  }

  /// Scrolls on after a flick, slowing down as a list does.
  private func glide(from velocity: Double) {
    fling = Task { [weak self] in
      var speed = velocity
      while abs(speed) > 60, !Task.isCancelled {
        self?.scroll(speed / 60)
        speed *= 0.95
        try? await Task.sleep(for: .milliseconds(16))
      }
    }
  }

  func settle() {
    fling?.cancel()
    fling = nil
  }
}
