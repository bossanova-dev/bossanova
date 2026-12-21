import AppKit
import SwiftUI
import Testing

@testable import BossUI

/// The spinner turns on its own layer, and stands still when off.
@MainActor
@Suite struct SpinningIconTests {
  static func icon(on: Bool) throws -> (NSWindow, SpinningIcon.Icon) {
    let window = NSWindow(
      contentRect: CGRect(x: -20000, y: -20000, width: 80, height: 80), styleMask: [.titled], backing: .buffered, defer: false)
    window.isReleasedWhenClosed = false
    window.contentView = NSHostingView(rootView: SpinningIcon(name: .spin, size: Scale.iconLg, color: Palette.secondary, isOn: on))
    window.orderFront(nil)
    window.contentView?.layoutSubtreeIfNeeded()
    func icons(_ v: NSView) -> [SpinningIcon.Icon] { ((v as? SpinningIcon.Icon).map { [$0] } ?? []) + v.subviews.flatMap(icons) }
    let root = try #require(window.contentView)
    return (window, try #require(icons(root).first, "the icon is in the window"))
  }

  @Test func aSpinnerTurnsOnItsLayer() throws {
    let (window, icon) = try Self.icon(on: true)
    defer { window.close() }
    let turn = try #require(icon.layer?.animation(forKey: SpinningIcon.Icon.turnKey) as? CABasicAnimation, "the layer turns")
    #expect(turn.repeatCount == .infinity)
    #expect(icon.layer?.anchorPoint == CGPoint(x: 0.5, y: 0.5), "it turns about its centre")
    #expect(icon.frame.size == CGSize(width: Scale.iconLg, height: Scale.iconLg), "it takes the icon's size: \(icon.frame.size)")
  }

  @Test func aStillSpinnerHasNoAnimation() throws {
    let (window, icon) = try Self.icon(on: false)
    defer { window.close() }
    #expect(icon.layer?.animation(forKey: SpinningIcon.Icon.turnKey) == nil)
  }
}
