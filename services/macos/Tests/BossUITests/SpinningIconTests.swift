import AppKit
import SwiftUI
import Testing

@testable import BossApp
@testable import BossUI

/// The spinner turns in place, and stands still when off.
@MainActor
@Suite struct SpinningIconTests {
  static func icon(on: Bool) throws -> (NSWindow, SpinningIcon.Icon) {
    let window = OffscreenWindow(width: 80, height: 80)
    window.contentView = NSHostingView(rootView: SpinningIcon(name: .spin, size: Scale.iconLg, color: Palette.secondary, isOn: on))
    window.orderFront(nil)
    window.contentView?.layoutSubtreeIfNeeded()
    func icons(_ v: NSView) -> [SpinningIcon.Icon] { ((v as? SpinningIcon.Icon).map { [$0] } ?? []) + v.subviews.flatMap(icons) }
    let root = try #require(window.contentView)
    return (window, try #require(icons(root).first, "the icon is in the window"))
  }

  @Test func aSpinnerTurnsAboutItsCentreWhereverItMoves() throws {
    let (window, icon) = try Self.icon(on: true)
    defer { window.close() }
    #expect(icon.frame.size == CGSize(width: Scale.iconLg, height: Scale.iconLg), "it takes the icon's size: \(icon.frame.size)")
    // Reduce Motion on the Mac running this stops the SwiftUI side asking for it.
    icon.turns = true
    icon.setFrameOrigin(CGPoint(x: 7, y: 9))
    icon.displayIfNeeded()
    let turn = try #require(icon.glyph.animation(forKey: SpinningIcon.Icon.turnKey) as? CABasicAnimation, "the icon turns")
    #expect(turn.repeatCount == .infinity)
    #expect(icon.glyph.anchorPoint == CGPoint(x: 0.5, y: 0.5))
    #expect(icon.glyph.position == CGPoint(x: icon.bounds.midX, y: icon.bounds.midY))
    #expect(icon.glyph.contents != nil, "it is drawn")
  }

  @Test func aStillSpinnerHasNoAnimation() throws {
    let (window, icon) = try Self.icon(on: false)
    defer { window.close() }
    #expect(icon.glyph.animation(forKey: SpinningIcon.Icon.turnKey) == nil)
  }
}
