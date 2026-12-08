import AppKit
import BossClient
import BossCore
import Dependencies
import Sharing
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

    /// Enter in the box hands the keyboard to the list at the first session Find left, so ↑ stays
    /// there and ↓ goes on to the next result, as on the web.
    @Test func enterInTheBoxHandsTheKeyboardToTheFirstResult() async throws {
      let fake = FakeBackend.preview()
      try await withDependencies {
        $0.backend = BackendRouter(fake)
        $0.date = .constant(FakeBackend.previewNow)
      } operation: {
        let sessions = SharedReader(.sessions)
        for _ in 0..<400 where sessions.wrappedValue.sessions.isEmpty { try await Task.sleep(for: .milliseconds(25)) }
        // A repository with two sessions or more, so Find leaves a next result for ↓.
        let byRepo = Dictionary(grouping: fake.world.sessions) { $0.repoDisplayName }
        let repo = try #require(byRepo.first { $0.value.count > 1 }?.key)
        let model = AppModel(preferences: UserDefaults(suiteName: "find-\(UUID().uuidString)")!)
        model.layout = .list
        let window = NSWindow(
          contentRect: CGRect(x: -20000, y: -20000, width: 1100, height: 800), styleMask: [.titled], backing: .buffered,
          defer: false)
        window.isReleasedWhenClosed = false
        window.contentView = NSHostingView(rootView: SessionListView(model: model))
        window.orderFront(nil)
        defer {
          window.contentView = nil
          window.close()
        }
        model.search = repo
        model.find()
        for _ in 0..<80 where SessionPageHost.editor(in: window)?.string != repo { try await Task.sleep(for: .milliseconds(25)) }
        try #require(SessionPageHost.editor(in: window)?.string == repo, "the box holds the keyboard")

        ChatListKeysTests.key(36, "\r", in: window)
        for _ in 0..<80 where model.highlightedSessionID == nil { try await Task.sleep(for: .milliseconds(25)) }
        let first = try #require(model.highlightedSessionID)
        let found = Set(model.visible(sessions.wrappedValue.sessions, repositories: fake.world.repositories).map(\.id))
        #expect(found.contains(first))
        #expect(SessionPageHost.editor(in: window) == nil, "the box gave up the keyboard")

        ChatListKeysTests.key(126, String(UnicodeScalar(UInt16(NSUpArrowFunctionKey))!), in: window)
        try await Task.sleep(for: .milliseconds(100))
        #expect(model.highlightedSessionID == first, "↑ stays on the first result")
        ChatListKeysTests.key(125, String(UnicodeScalar(UInt16(NSDownArrowFunctionKey))!), in: window)
        for _ in 0..<40 where model.highlightedSessionID == first { try await Task.sleep(for: .milliseconds(25)) }
        let next = try #require(model.highlightedSessionID)
        #expect(next != first, "↓ goes on to the next result")
        #expect(found.contains(next))
        withExtendedLifetime(sessions) {}
      }
    }
  }
}
