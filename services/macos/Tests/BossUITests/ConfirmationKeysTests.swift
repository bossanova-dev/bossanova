import AppKit
import BossClient
import BossCore
import Dependencies
import SwiftUI
import Testing

@testable import BossApp
@testable import BossUI

/// The keys of the alert the window asks with, pressed on the alert AppKit really builds.
@MainActor
@Suite(.serialized) struct ConfirmationKeysTests {
  private static func button(_ title: String, in view: NSView?) -> NSButton? {
    guard let view else { return nil }
    if let button = view as? NSButton, button.title == title { return button }
    return view.subviews.lazy.compactMap { Self.button(title, in: $0) }.first
  }

  @Test(arguments: [("\u{1b}", UInt16(53)), ("\r", UInt16(36))])
  func escapeAndReturnKeepTheSessionSessionsAC309006(key: String, code: UInt16) async throws {
    var world = FakeBackend.World()
    let live = Session(id: "live", title: "Live work")
    world.sessions = [live]
    world.archiveRefusals = ["live": "Archiving would permanently delete files that are not in git."]
    let fake = FakeBackend(world)
    try await withDependencies { $0.backend = BackendRouter(fake) } operation: {
      let model = AppModel(preferences: UserDefaults(suiteName: "keys-\(UUID().uuidString)")!)
      let window = OffscreenWindow(width: 900, height: 600)
      window.contentView = NSHostingView(rootView: RootView(model: model, showsFirstRun: false))
      window.orderFront(nil)
      defer {
        window.contentView = nil
        window.close()
      }
      model.askArchive(live)
      await model.confirm?.action()

      var sheet: NSWindow?
      for _ in 0..<400 where sheet == nil {
        try await Task.sleep(for: .milliseconds(25))
        // The button is given Return a moment after the alert shows.
        sheet = window.attachedSheet.flatMap { Self.button("Keep session", in: $0.contentView)?.keyEquivalent == "\r" ? $0 : nil }
      }
      let alert = try #require(sheet, "the second alert appears")
      let press = try #require(
        NSEvent.keyEvent(
          with: .keyDown, location: .zero, modifierFlags: [], timestamp: ProcessInfo.processInfo.systemUptime,
          windowNumber: alert.windowNumber, context: nil, characters: key, charactersIgnoringModifiers: key,
          isARepeat: false, keyCode: code))
      // The alert's own keys first, then the application, which runs the window's monitor. Not the
      // application for both: it gives a key to the key window, which another test may hold.
      if !alert.performKeyEquivalent(with: press) { NSApplication.shared.sendEvent(press) }
      for _ in 0..<400 where window.attachedSheet != nil {
        try await Task.sleep(for: .milliseconds(25))
      }

      #expect(window.attachedSheet == nil)
      #expect(model.confirm == nil)
      #expect(fake.calls == ["archive live"])
    }
  }
}
