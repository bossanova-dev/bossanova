import AppKit

/// A real window, laid out and drawn as the app's, that no screen shows, so a test run never draws
/// over the person's work. Swift owns it, so closing it does not free it.
final class OffscreenWindow: NSWindow {
  convenience init(width: CGFloat, height: CGFloat, styleMask: NSWindow.StyleMask = [.titled]) {
    self.init(
      contentRect: CGRect(x: 0, y: 0, width: width, height: height), styleMask: styleMask, backing: .buffered, defer: false)
    isReleasedWhenClosed = false
    // A titled window's init pulls it onto a screen whatever origin it is given; once made, the
    // override below lets it stay off every screen.
    setFrameOrigin(Self.origin)
  }

  override func constrainFrameRect(_ frameRect: NSRect, to screen: NSScreen?) -> NSRect { frameRect }

  /// Attaching a sheet moves its window onto a screen; the window, and so the sheet, stays off.
  override func setFrame(_ frameRect: NSRect, display flag: Bool) {
    super.setFrame(Self.offScreen(frameRect), display: flag)
  }

  override func setFrame(_ frameRect: NSRect, display displayFlag: Bool, animate animateFlag: Bool) {
    super.setFrame(Self.offScreen(frameRect), display: displayFlag, animate: animateFlag)
  }

  override func setFrameOrigin(_ point: NSPoint) { super.setFrameOrigin(Self.origin) }

  private static let origin = CGPoint(x: -20000, y: -20000)

  private static func offScreen(_ frame: NSRect) -> NSRect { NSRect(origin: origin, size: frame.size) }
}
