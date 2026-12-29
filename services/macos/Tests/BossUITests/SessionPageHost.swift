import AppKit
import BossClient
import BossCore
import Dependencies
import Sharing
import SwiftUI
import Testing

@testable import BossApp
@testable import BossUI

/// A session's page, or part of it, in an off-screen window against a fake backend, with the
/// keyboard in its reply box, where opening a chat puts it.
@MainActor
struct SessionPageHost {
  let window: NSWindow
  let model: AppModel
  let fake: FakeBackend
  let session: Session
  /// The page's layout passes, which stop once it is still.
  let layouts: LayoutCount

  /// Hosts `page` for `sessionID` and runs `body` once its reply box holds the keyboard.
  ///
  /// SwiftUI builds views that appear later, such as the transcript once the chats arrive, outside
  /// this task, where the backend dependency is the empty test one. The page's keys are read here
  /// first, so those views find them already open on this fake.
  static func open(
    _ sessionID: String, width: CGFloat = 1400, height: CGFloat = 900, world: FakeBackend.World = .preview,
    _ page: @escaping (Session, AppModel) -> some View,
    _ body: (SessionPageHost) async throws -> Void
  ) async throws {
    let fake = FakeBackend(world)
    try await withDependencies {
      $0.backend = BackendRouter(fake)
      $0.date = .constant(FakeBackend.previewNow)
    } operation: {
      let session = try #require(fake.world.sessions.first { $0.id == sessionID })
      let model = AppModel(preferences: UserDefaults(suiteName: "page-\(UUID().uuidString)")!)
      model.selectedSessionID = session.id
      let sessions = SharedReader(.sessions)
      let shown = SharedReader(.session(session.id))
      let chats = SharedReader(.chats(session.id))
      let transcripts = (fake.world.chats[session.id] ?? []).map { SharedReader(.transcript(session.id, $0.id)) }
      // A read left open by an earlier test still answers from that test's backend until it
      // closes; the page waits until every read gives what this fake holds.
      var expected: [Bool] = []
      for chat in fake.world.chats[session.id] ?? [] {
        expected.append(try await fake.transcript(sessionID: session.id, chatID: chat.id).exists)
      }
      for _ in 0..<400
      where chats.wrappedValue.chats.isEmpty || shown.wrappedValue == nil || transcripts.map(\.wrappedValue.exists) != expected
        || !sessions.wrappedValue.sessions.contains(where: { $0.id == session.id })
      {
        try await Task.sleep(for: .milliseconds(25))
      }
      let window = OffscreenWindow(width: width, height: height)
      let host = LayoutCountingHost(
        rootView: page(session, model).defaultAppStorage(UserDefaults(suiteName: "page-\(UUID().uuidString)")!))
      window.contentView = host
      window.orderFront(nil)
      defer {
        // Drops the page's views now, and with them their reads of this fake, so the next test
        // opens its own.
        window.contentView = nil
        window.close()
      }
      var reply: NSTextField?
      for _ in 0..<400 where reply == nil {
        try await Task.sleep(for: .milliseconds(25))
        reply = window.contentView.flatMap { editableFields(in: $0).first }
      }
      window.makeFirstResponder(try #require(reply, "the reply box appears"))
      try #require(editor(in: window) != nil, "the reply box holds the keyboard")
      try await body(SessionPageHost(window: window, model: model, fake: fake, session: session, layouts: host.count))
      withExtendedLifetime((sessions, shown, chats, transcripts)) {}
    }
  }

  /// Presses the button VoiceOver reads as `label`; false when none appears. SwiftUI builds the
  /// elements only while an assistive app is on, and they answer without declaring the protocol.
  func pressButton(_ label: String) async throws -> Bool {
    try await assisted {
      for _ in 0..<200 {
        if let button = window.contentView.flatMap({ Self.element(label, in: $0) }) {
          return button.perform(#selector(NSView.accessibilityPerformPress)) != nil
        }
        try await Task.sleep(for: .milliseconds(25))
      }
      return false
    }
  }

  /// Waits for what VoiceOver reads as `label` to go, as a view is drawn a moment after its model
  /// changes; false when it stays.
  func goes(_ label: String) async throws -> Bool {
    try await assisted {
      for _ in 0..<200 {
        if window.contentView.flatMap({ Self.element(label, in: $0) }) == nil { return true }
        try await Task.sleep(for: .milliseconds(25))
      }
      return false
    }
  }

  private func assisted(_ body: () async throws -> Bool) async throws -> Bool {
    let enhanced = NSAccessibility.Attribute(rawValue: "AXEnhancedUserInterface")
    NSApplication.shared.accessibilitySetValue(true, forAttribute: enhanced)
    defer { NSApplication.shared.accessibilitySetValue(false, forAttribute: enhanced) }
    return try await body()
  }

  private static func element(_ label: String, in node: NSObject) -> NSObject? {
    func ask(_ selector: Selector) -> Any? { node.responds(to: selector) ? node.perform(selector)?.takeUnretainedValue() : nil }
    if ask(#selector(NSView.accessibilityLabel)) as? String == label { return node }
    let children = ask(#selector(NSView.accessibilityChildren)) as? [NSObject] ?? []
    return children.lazy.compactMap { element(label, in: $0) }.first
  }

  static func editableFields(in view: NSView) -> [NSTextField] {
    ((view as? NSTextField).map { $0.isEditable ? [$0] : [] } ?? []) + view.subviews.flatMap(editableFields)
  }

  /// The field editor holding the keyboard, if a field has it.
  static func editor(in window: NSWindow) -> NSTextView? {
    (window.firstResponder as? NSTextView).flatMap { $0.isFieldEditor ? $0 : nil }
  }
}

