import AppKit
import SwiftUI

/// Hears the keys no view in the window took, at the end of its responder chain, where AppKit
/// would otherwise beep. SwiftUI hands a key only to the view holding its focus, and leaving a
/// field (Escape, a saved rename) leaves that focus on nothing, so a page's own `onKeyPress` never
/// hears its keys. A field still takes its own keys first, as the chain asks.
struct UnclaimedKeys: NSViewRepresentable {
  /// Whether the key did anything; one that did not beeps as before.
  let handle: (NSEvent) -> Bool
  /// Escape, which reaches the end of the chain as a cancel command rather than as a key.
  let cancel: () -> Void

  func makeNSView(context: Context) -> Anchor { Anchor(catcher: Catcher(handle: handle, cancel: cancel)) }

  func updateNSView(_ anchor: Anchor, context: Context) {
    anchor.catcher.handle = handle
    anchor.catcher.cancel = cancel
  }

  /// Joins the catcher to the end of its window's chain while it is in the window.
  final class Anchor: NSView {
    let catcher: Catcher

    init(catcher: Catcher) {
      self.catcher = catcher
      super.init(frame: .zero)
    }

    @available(*, unavailable) required init?(coder: NSCoder) { fatalError("not decoded") }

    override func viewWillMove(toWindow newWindow: NSWindow?) {
      guard let window else { return }
      var responder: NSResponder = window
      while let next = responder.nextResponder {
        if next === catcher {
          responder.nextResponder = catcher.nextResponder
          return
        }
        responder = next
      }
    }

    override func viewDidMoveToWindow() {
      guard let window else { return }
      var last: NSResponder = window
      while let next = last.nextResponder, next !== catcher { last = next }
      guard last.nextResponder == nil else { return }
      catcher.nextResponder = nil
      last.nextResponder = catcher
    }
  }

  final class Catcher: NSResponder {
    var handle: (NSEvent) -> Bool
    var cancel: () -> Void

    init(handle: @escaping (NSEvent) -> Bool, cancel: @escaping () -> Void) {
      self.handle = handle
      self.cancel = cancel
      super.init()
    }

    @available(*, unavailable) required init?(coder: NSCoder) { fatalError("not decoded") }

    override func keyDown(with event: NSEvent) {
      if !handle(event) { super.keyDown(with: event) }
    }

    override func doCommand(by selector: Selector) {
      if selector == #selector(NSResponder.cancelOperation(_:)) || selector == Selector(("cancel:")) {
        cancel()
      } else {
        super.doCommand(by: selector)
      }
    }
  }
}
