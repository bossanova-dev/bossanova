import AppKit
import BossClient
import BossCore
import Dependencies
import SwiftUI
import Testing

@testable import BossUI

extension KeyboardFocusTests {
  /// The chat list folds into a menu when the transcript would be too narrow; the reply box is the
  /// same one either side of that width, so an unsent reply and its uploads carry across.
  @MainActor
  @Suite struct ChatLayoutTests {
    static func editableFields(in view: NSView) -> [NSTextField] {
      ((view as? NSTextField).map { $0.isEditable ? [$0] : [] } ?? []) + view.subviews.flatMap(editableFields)
    }

    @Test func theReplyBoxOutlivesTheChatListFolding() async throws {
      let world = FakeBackend.World.preview
      let session = try #require(world.sessions.first { $0.id == "s-working" })
      try await withDependencies {
        $0.backend = BackendRouter(FakeBackend(world))
        $0.date = .constant(FakeBackend.designNow)
      } operation: {
        let model = AppModel(preferences: UserDefaults(suiteName: "chat-layout-\(UUID().uuidString)")!)
        let window = NSWindow(
          contentRect: CGRect(x: -20000, y: -20000, width: 1000, height: 700), styleMask: [.titled], backing: .buffered,
          defer: false)
        window.isReleasedWhenClosed = false
        window.contentView = NSHostingView(
          rootView: ChatsView(session: session, model: model)
            .defaultAppStorage(UserDefaults(suiteName: "chat-layout-\(UUID().uuidString)")!))
        window.orderFront(nil)
        defer { window.close() }

        var reply: NSTextField?
        for _ in 0..<120 where reply == nil {
          try await Task.sleep(for: .milliseconds(25))
          reply = window.contentView.flatMap { Self.editableFields(in: $0).first }
        }
        let wide = try #require(reply, "the chat's reply box appears")

        window.setContentSize(CGSize(width: 420, height: 700))
        try await Task.sleep(for: .milliseconds(300))
        window.contentView?.layoutSubtreeIfNeeded()

        let narrow = window.contentView.map { Self.editableFields(in: $0) } ?? []
        #expect(narrow.count == 1)
        #expect(narrow.first === wide, "the reply box is the same view, not a new one")
      }
    }
  }
}
