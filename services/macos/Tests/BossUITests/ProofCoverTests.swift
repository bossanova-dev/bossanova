import AppKit
import SwiftUI
import Testing

@testable import BossApp
@testable import BossUI

/// The review page's loading cover pulses without laying its window out again. Each test says whether
/// Reduce Motion is on, so the setting of the Mac it runs on changes nothing.
@MainActor
@Suite struct ProofCoverTests {
  static func host<V: View>(_ view: V) -> (NSWindow, LayoutCount) {
    let window = OffscreenWindow(width: 900, height: 700)
    let host = LayoutCountingHost(rootView: view)
    window.contentView = host
    window.orderFront(nil)
    host.layoutSubtreeIfNeeded()
    return (window, host.count)
  }

  static func veils(in view: NSView) -> [PulsingVeil.Veil] {
    ((view as? PulsingVeil.Veil).map { [$0] } ?? []) + view.subviews.flatMap(veils)
  }

  @Test func theLoadingCoverLeavesItsWindowStill() async throws {
    let (window, layouts) = Self.host(ProofCover().environment(\._accessibilityReduceMotion, false))
    defer { window.close() }
    try await Task.sleep(for: .milliseconds(300))
    let passes = try await layouts.passes(over: .seconds(1))
    #expect(passes < LayoutCount.stillBound, "the window is still under the pulsing cover: \(passes) layouts in 1s")
    let root = try #require(window.contentView)
    let veil = try #require(Self.veils(in: root).first, "the cover pulses through a veil")
    let pulse = try #require(veil.layer?.animation(forKey: PulsingVeil.Veil.pulseKey) as? CABasicAnimation, "the veil pulses")
    #expect(pulse.repeatCount == .infinity)
    #expect(pulse.toValue as? Double == 0.5, "at its strongest the veil halves the skeleton")
  }

  @Test func theLoadingCoverIsStillWithReduceMotion() throws {
    let (window, _) = Self.host(ProofCover().environment(\._accessibilityReduceMotion, true))
    defer { window.close() }
    let root = try #require(window.contentView)
    let veil = try #require(Self.veils(in: root).first)
    #expect(veil.layer?.animation(forKey: PulsingVeil.Veil.pulseKey) == nil)
  }

  @Test func aStillVeilHasNoAnimation() throws {
    let (window, _) = Self.host(PulsingVeil(color: Palette.content, isOn: false))
    defer { window.close() }
    let root = try #require(window.contentView)
    let veil = try #require(Self.veils(in: root).first)
    #expect(veil.layer?.animation(forKey: PulsingVeil.Veil.pulseKey) == nil)
    #expect(veil.layer?.opacity == 0, "a still veil leaves the skeleton at full strength")
  }
}
