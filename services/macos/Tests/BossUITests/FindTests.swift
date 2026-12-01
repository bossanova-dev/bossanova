import AppKit
import BossCore
import SwiftUI
import Testing

@testable import BossUI

extension KeyboardFocusTests {
  /// ⌘F as on the web: the find box takes the keyboard with what is already typed there selected,
  /// so the next keystroke replaces it.
  @MainActor
  @Suite struct FindTests {
    @Test func findPutsTheKeyboardInTheBoxWithItsTextSelected() async throws {
      let model = AppModel(preferences: UserDefaults(suiteName: "find-\(UUID().uuidString)")!)
      model.search = "abc"
      let window = NSWindow(contentRect: CGRect(x: -20000, y: -20000, width: 900, height: 120), styleMask: [.titled], backing: .buffered, defer: false)
      // Off-screen, so a test run never draws over the person's work; Swift owns the window, so
      // closing it must not free it too.
      window.isReleasedWhenClosed = false
      window.contentView = NSHostingView(rootView: SessionsHeader(model: model, sessions: [], names: [:], crumb: nil))
      window.orderFront(nil)
      defer { window.close() }
      try await Task.sleep(for: .milliseconds(100))
      window.makeFirstResponder(nil)

      model.find()

      var editor: NSTextView?
      for _ in 0..<60 where editor?.selectedRange != NSRange(location: 0, length: 3) {
        try await Task.sleep(for: .milliseconds(16))
        editor = (window.firstResponder as? NSTextView).flatMap { $0.isFieldEditor ? $0 : nil }
      }
      #expect(editor?.string == "abc")
      #expect(editor?.selectedRange == NSRange(location: 0, length: 3))
    }
  }
}
