import AppKit
import Carbon.HIToolbox
import SwiftUI
import Testing

@testable import BossUI

@Suite struct SubmenuHoverTests {
  let t0 = ContinuousClock.now

  func at(_ ms: Int) -> ContinuousClock.Instant { t0 + .milliseconds(ms) }

  @Test func aPointerSweepingPastTheRowNeverOpensItsSubmenu() {
    var hover = SubmenuHover()
    hover.pointer(on: "labels", at: at(0))
    hover.advance(to: at(120))
    hover.pointer(on: nil, at: at(120))
    hover.advance(to: at(2000))
    #expect(hover.open == nil)
  }

  @Test func aPointerThatRestsOnTheRowOpensItsSubmenuOnceTheDelayIsUp() {
    var hover = SubmenuHover()
    hover.pointer(on: "labels", at: at(0))
    hover.advance(to: at(249))
    #expect(hover.open == nil)
    hover.advance(to: at(250))
    #expect(hover.open == "labels")
  }

  @Test func aClickOpensTheSubmenuAtOnceAndAPendingHoverCannotUndoIt() {
    var hover = SubmenuHover()
    hover.pointer(on: nil, at: at(0))
    hover.choose("labels")
    #expect(hover.open == "labels")
    hover.advance(to: at(5000))
    #expect(hover.open == "labels")
  }

  @Test func crossingAnotherRowIntoTheSubmenuKeepsItOpen() {
    var hover = SubmenuHover()
    hover.choose("labels")
    hover.pointer(on: nil, at: at(0))
    hover.pointerInSubmenu()
    hover.advance(to: at(1000))
    #expect(hover.open == "labels")
  }

  @Test func restingOnAnotherRowClosesTheSubmenuAfterTheWebsSwitchDelay() {
    var hover = SubmenuHover()
    hover.choose("labels")
    hover.pointer(on: nil, at: at(0))
    hover.advance(to: at(149))
    #expect(hover.open == "labels")
    hover.advance(to: at(150))
    #expect(hover.open == nil)
  }

  @Test func comingBackToTheRowCancelsTheClose() {
    var hover = SubmenuHover()
    hover.choose("labels")
    hover.pointer(on: nil, at: at(0))
    hover.pointer(on: "labels", at: at(100))
    hover.advance(to: at(1000))
    #expect(hover.open == "labels")
  }
}

@Suite struct MenuPanelPlacementTests {
  let size = CGSize(width: 200, height: 300)
  let screen = CGRect(x: 0, y: 0, width: 1440, height: 900)
  let window = CGRect(x: 100, y: 100, width: 1000, height: 700)

  @Test func belowTrailingHangsUnderTheButtonWithTheirRightEdgesInLine() {
    let button = CGRect(x: 1000, y: 760, width: 28, height: 28)
    let frame = MenuPanelPlacement.below(.trailing).frame(size: size, anchor: button, menu: window, screen: screen)
    #expect(frame.maxX == button.maxX)
    #expect(frame.maxY == button.minY - MenuPanelPlacement.gap)
    #expect(frame.size == size)
  }

  @Test func belowLeadingLinesUpTheLeftEdges() {
    let button = CGRect(x: 300, y: 760, width: 80, height: 28)
    let frame = MenuPanelPlacement.below(.leading).frame(size: size, anchor: button, menu: window, screen: screen)
    #expect(frame.minX == button.minX)
  }

  @Test func aButtonNearTheScreensFootOpensItsMenuAbove() {
    let button = CGRect(x: 300, y: 60, width: 80, height: 28)
    let frame = MenuPanelPlacement.below(.leading).frame(size: size, anchor: button, menu: window, screen: screen)
    #expect(frame.minY == button.maxY + MenuPanelPlacement.gap)
  }

  @Test func theMenuStaysInsideTheScreen() {
    let button = CGRect(x: 1430, y: 760, width: 28, height: 28)
    let frame = MenuPanelPlacement.below(.leading).frame(size: size, anchor: button, menu: window, screen: screen)
    #expect(frame.maxX <= screen.maxX - MenuPanelPlacement.margin)
  }

  @Test func aSubmenuOpensBesideTheMenuLevelWithItsRow() {
    let menu = CGRect(x: 400, y: 300, width: 288, height: 500)
    let row = CGRect(x: 406, y: 600, width: 276, height: 32)
    let frame = MenuPanelPlacement.beside.frame(size: size, anchor: row, menu: menu, screen: screen)
    #expect(frame.minX == menu.maxX - MenuPanelPlacement.overlap)
    #expect(frame.maxY == row.maxY)
  }

  @Test func aSubmenuWithNoRoomOnTheRightOpensOnTheLeft() {
    let menu = CGRect(x: 1140, y: 300, width: 288, height: 500)
    let row = CGRect(x: 1146, y: 600, width: 276, height: 32)
    let frame = MenuPanelPlacement.beside.frame(size: size, anchor: row, menu: menu, screen: screen)
    #expect(frame.maxX == menu.minX + MenuPanelPlacement.overlap)
  }
}

@MainActor
@Suite struct MenuKeyboardTests {
  @Test func theArrowsMoveThroughTheEnabledRowsAndWrap() {
    let keys = MenuKeyboard()
    let (a, b, c) = (UUID(), UUID(), UUID())
    keys.rows = [MenuRowSlot(id: a, isEnabled: true), MenuRowSlot(id: b, isEnabled: false), MenuRowSlot(id: c, isEnabled: true)]
    #expect(keys.move(1))
    #expect(keys.highlighted == a)
    #expect(keys.move(1))
    #expect(keys.highlighted == c, "the disabled row is skipped")
    #expect(keys.move(1))
    #expect(keys.highlighted == a)
    #expect(keys.move(-1))
    #expect(keys.highlighted == c)
  }
}

/// One view with a menu panel, in an off-screen window.
@MainActor
@Observable
final class MenuPanelHost {
  var isShown = true
  let window: NSWindow

  struct Page: View {
    @Bindable var host: MenuPanelHost

    var body: some View {
      VStack {
        HStack {
          Spacer()
          Color.red.frame(width: 28, height: 28)
            .menuPanel(isPresented: $host.isShown, placement: .below(.trailing)) { Color.blue.frame(width: 200, height: 120) }
        }
        Spacer()
      }
      .frame(width: 600, height: 400)
    }
  }

  init() {
    window = NSWindow(
      contentRect: CGRect(x: -20000, y: -20000, width: 600, height: 400), styleMask: [.titled], backing: .buffered, defer: false)
    window.isReleasedWhenClosed = false
    window.contentView = NSHostingView(rootView: Page(host: self))
    window.orderFront(nil)
  }

  var panel: MenuPanelWindow? { window.childWindows?.compactMap { $0 as? MenuPanelWindow }.first }

  var presenter: MenuPanelPresenter? {
    func anchor(in view: NSView) -> MenuPanelPresenter.Anchor? {
      (view as? MenuPanelPresenter.Anchor) ?? view.subviews.lazy.compactMap(anchor).first
    }
    return window.contentView.flatMap(anchor)?.presenter
  }

  func until(_ condition: () -> Bool) async throws {
    for _ in 0..<200 where !condition() { try await Task.sleep(for: .milliseconds(10)) }
  }

  func close() {
    window.contentView = nil
    window.close()
  }
}

@MainActor
@Suite(.serialized) struct MenuPanelPresentationTests {
  @Test func theMenuHangsUnderItsButtonWithoutAnArrow() async throws {
    let host = MenuPanelHost()
    defer { host.close() }
    try await host.until { host.panel?.frame.width == 200 }
    let panel = try #require(host.panel)
    let anchor = try #require(host.presenter?.anchor)
    let button = host.window.convertToScreen(anchor.convert(anchor.bounds, to: nil))
    #expect(panel.frame.size == CGSize(width: 200, height: 120), "the panel is its content's size: no arrow or border around it")
    #expect(panel.frame.maxX == button.maxX)
    #expect(panel.frame.maxY == button.minY - MenuPanelPlacement.gap)
  }

  @Test func escapeClosesTheMenu() async throws {
    let host = MenuPanelHost()
    defer { host.close() }
    try await host.until { host.panel != nil }
    let panel = try #require(host.panel)
    let escape = try #require(
      NSEvent.keyEvent(
        with: .keyDown, location: .zero, modifierFlags: [], timestamp: 0, windowNumber: panel.windowNumber, context: nil,
        characters: "\u{1b}", charactersIgnoringModifiers: "\u{1b}", isARepeat: false, keyCode: UInt16(kVK_Escape)))
    panel.sendEvent(escape)
    try await host.until { host.panel == nil }
    #expect(!host.isShown)
    #expect(host.panel == nil)
  }

  @Test func aClickInsideKeepsItAndAClickOutsideClosesIt() async throws {
    let host = MenuPanelHost()
    defer { host.close() }
    try await host.until { host.panel != nil }
    let panel = try #require(host.panel)
    let presenter = try #require(host.presenter)
    #expect(presenter.pointerDown(in: panel, at: CGPoint(x: panel.frame.midX, y: panel.frame.midY)))
    #expect(host.isShown)
    let elsewhere = CGPoint(x: host.window.frame.minX + 20, y: host.window.frame.minY + 20)
    #expect(presenter.pointerDown(in: host.window, at: elsewhere), "the click still reaches the window")
    try await host.until { host.panel == nil }
    #expect(!host.isShown)
  }

  @Test func aClickOnTheButtonClosesTheMenuWithoutReachingTheButton() async throws {
    let host = MenuPanelHost()
    defer { host.close() }
    try await host.until { host.panel != nil }
    let presenter = try #require(host.presenter)
    let anchor = try #require(presenter.anchor)
    let button = host.window.convertToScreen(anchor.convert(anchor.bounds, to: nil))
    #expect(!presenter.pointerDown(in: host.window, at: CGPoint(x: button.midX, y: button.midY)))
    try await host.until { host.panel == nil }
    #expect(!host.isShown)
  }
}
