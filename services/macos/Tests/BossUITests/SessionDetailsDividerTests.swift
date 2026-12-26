import AppKit
import BossClient
import BossCore
import SwiftUI
import Testing

@testable import BossApp
@testable import BossUI

extension KeyboardFocusTests {
  /// The open session's page draws the same line between the chat and its details panel as between
  /// the chat list and the chat, from the top of the view to the bottom, in either appearance, and
  /// no line where the panel is hidden.
  @MainActor
  @Suite struct SessionDetailsDividerTests {
    static let width = 1400.0

    /// The window's pixels, one point to `scale` pixels.
    struct Pixels {
      let rep: NSBitmapImageRep
      let scale: Double

      func color(x: Double, y: Double) -> [Int] {
        let c = rep.colorAt(x: Int((x * scale).rounded(.down)), y: Int((y * scale).rounded(.down)))!
          .usingColorSpace(.sRGB)!
        return [c.redComponent, c.greenComponent, c.blueComponent].map { Int(($0 * 255).rounded()) }
      }

      /// The colour at `x` down the page, from just under the header to short of the reply box.
      func column(x: Double) -> [[Int]] {
        stride(from: 120.0, to: 520.0, by: 40).map { color(x: x, y: $0) }
      }
    }

    func pixels(of window: NSWindow, _ appearance: NSAppearance.Name) throws -> Pixels {
      window.appearance = NSAppearance(named: appearance)
      let view = try #require(window.contentView)
      view.layoutSubtreeIfNeeded()
      let rep = try #require(view.bitmapImageRepForCachingDisplay(in: view.bounds))
      view.cacheDisplay(in: view.bounds, to: rep)
      return Pixels(rep: rep, scale: Double(rep.pixelsWide) / Double(view.bounds.width))
    }

    func open(_ body: (SessionPageHost) async throws -> Void) async throws {
      try await SessionPageHost.open(
        "s-working", width: CGFloat(Self.width),
        { s, m in SessionDetailView(model: m, sessionID: s.id) }, body)
    }

    @Test func theDetailsPanelIsSetOffByTheChatListsLineInLightAndDark() async throws {
      try await open { page in
        let leftLine = ColumnRange.chatList.initial + 0.5
        let rightLine = Self.width - ColumnRange.details.initial - 0.5
        // The panel's own ground, inside its padding, clear of any text.
        let ground = Self.width - ColumnRange.details.initial + 6
        try await Task.sleep(for: .milliseconds(300))
        for appearance in [NSAppearance.Name.aqua, .darkAqua] {
          let shot = try pixels(of: page.window, appearance)
          let left = shot.column(x: leftLine)
          #expect(
            Set(left).count == 1,
            "\(appearance.rawValue): the chat list's line is one colour all the way down")
          #expect(
            shot.column(x: rightLine) == left,
            "\(appearance.rawValue): the details panel's line is the chat list's")
          #expect(
            shot.column(x: ground) != left,
            "\(appearance.rawValue): the line is not the panel's ground")
        }
      }
    }

    @Test func noLineIsLeftWhereTheDetailsPanelIsHidden() async throws {
      try await open { page in
        let line = Self.width - ColumnRange.details.initial - 0.5
        let shot = try pixels(of: page.window, .aqua)
        let drawn = shot.column(x: line)
        page.model.isInspectorShown = false
        try await Task.sleep(for: .milliseconds(300))
        let hidden = try pixels(of: page.window, .aqua)
        #expect(hidden.column(x: line) != drawn, "nothing draws the line once the panel is hidden")
      }
    }
  }
}
