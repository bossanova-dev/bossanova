import AppKit
import SwiftUI

/// A hosting view that counts its layout passes. A window whose view graph keeps updating lays
/// itself out thousands of times a second; a still one, not at all. Tests share the main thread,
/// so its CPU time cannot tell one window from another, and this count can.
final class LayoutCountingHost<Content: View>: NSHostingView<Content> {
  let count = LayoutCount()

  override func layout() {
    count.passes += 1
    super.layout()
  }
}

@MainActor final class LayoutCount {
  /// More passes than this in a still moment is a window updating every frame; a stray few are
  /// AppKit's own, as another test's window takes the key.
  static let stillBound = 10

  var passes = 0

  /// The passes made over `interval`.
  func passes(over interval: Duration) async throws -> Int {
    let before = passes
    try await Task.sleep(for: interval)
    return passes - before
  }
}
