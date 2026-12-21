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
    setFrameOrigin(CGPoint(x: -20000, y: -20000))
  }

  override func constrainFrameRect(_ frameRect: NSRect, to screen: NSScreen?) -> NSRect { frameRect }
}
