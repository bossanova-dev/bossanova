import AppKit
import BossClient
import BossCore
import Dependencies
import Sharing
import SwiftUI
import Testing

@testable import BossApp
@testable import BossUI

extension KeyboardFocusTests {
  /// v on the board puts the keyboard on the view tabs, as on the web: ← and → move between the
  /// views, Enter opens one, and Esc or ↓ hand the keyboard back to the board.
  @MainActor
  @Suite struct ViewTabKeysTests {
    static let left = String(UnicodeScalar(UInt16(NSLeftArrowFunctionKey))!)
    static let right = String(UnicodeScalar(UInt16(NSRightArrowFunctionKey))!)
    static let down = String(UnicodeScalar(UInt16(NSDownArrowFunctionKey))!)

    /// Presses a key on the board and lays out what it changed, as a key press builds views
    /// outside the test's dependencies.
    static func press(_ code: UInt16, _ characters: String, in window: NSWindow) async throws {
      ChatListKeysTests.key(code, characters, in: window)
      window.contentView?.layoutSubtreeIfNeeded()
      try await Task.sleep(for: .milliseconds(60))
    }

    @Test("v rings the current view, the arrows walk the views, Enter opens one, Esc and ↓ give the keyboard back @sessions.AC517702")
    func vRingsTheCurrentViewAndTheArrowsWalkTheViews() async throws {
      let fake = FakeBackend.preview()
      let mine = try await fake.createSavedView(
        name: "Mine", description: "", filter: FacetFilter(), display: ViewDisplayOptions())
      try await withDependencies {
        $0.backend = BackendRouter(fake)
        $0.date = .constant(FakeBackend.previewNow)
      } operation: {
        let sessions = SharedReader(.sessions)
        let saved = SharedReader(.savedViews)
        for _ in 0..<400 where sessions.wrappedValue.sessions.isEmpty || saved.wrappedValue.isEmpty {
          try await Task.sleep(for: .milliseconds(25))
        }
        let model = AppModel(preferences: UserDefaults(suiteName: "tabs-\(UUID().uuidString)")!)
        model.layout = .board
        let window = OffscreenWindow(width: 1100, height: 800)
        window.contentView = NSHostingView(rootView: SessionListView(model: model))
        window.orderFront(nil)
        defer {
          window.contentView = nil
          window.close()
        }
        // The board takes the keyboard on its first card, as Enter in Find in view hands it over.
        for _ in 0..<80 where model.highlightedSessionID == nil {
          model.focusList()
          try await Task.sleep(for: .milliseconds(25))
        }
        let card = try #require(model.highlightedSessionID)

        try await Self.press(9, "v", in: window)
        #expect(model.focusedViewTab == .view(.all), "v rings the view on screen")

        for _ in BuiltinView.allCases { try await Self.press(124, Self.right, in: window) }
        #expect(model.focusedViewTab == .saved(mine.id), "→ walks past the built-in views to the saved one")
        try await Self.press(124, Self.right, in: window)
        #expect(model.focusedViewTab == .saved(mine.id), "→ stops at the last view")
        #expect(model.highlightedSessionID == card, "the board's highlight stays put")

        _ = try await fake.createSavedView(name: "Next", description: "", filter: FacetFilter(), display: ViewDisplayOptions())
        try? await saved.load()
        let names = { model.viewTabs(saved.wrappedValue).map { item in saved.wrappedValue.first { .saved($0.id) == item }?.name ?? "" } }
        let move = { model.handleViewTabKey($0, isMoving: true, saved: saved.wrappedValue) }
        #expect(move(.rightArrow))
        #expect(names() == ["", "", "", "Next", "Mine"], "⌥→ moves the tab itself")
        #expect(model.focusedViewTab == .saved(mine.id), "and it keeps the ring")
        await model.displayWrites.drain()
        #expect(saved.wrappedValue.tabTargets.last == mine.target, "the order is saved")
        for _ in 0..<5 { #expect(move(.leftArrow)) }
        #expect(names() == ["Mine", "", "", "", "Next"], "⌥← moves it past the built-in views, to the row's start")
        await model.displayWrites.drain()
        #expect(saved.wrappedValue.tabTargets.first == mine.target)
        for _ in 0..<3 { #expect(move(.rightArrow)) }

        try await Self.press(36, "\r", in: window)
        #expect(model.savedViewID == mine.id, "Enter opens the ringed view")
        #expect(model.focusedViewTab == nil, "and hands the keyboard back")

        try await Self.press(9, "v", in: window)
        #expect(model.focusedViewTab == .saved(mine.id), "v rings the view now open")
        try await Self.press(123, Self.left, in: window)
        #expect(model.focusedViewTab == .view(BuiltinView.allCases.last!))
        try await Self.press(53, "\u{1b}", in: window)
        #expect(model.focusedViewTab == nil, "Esc hands the keyboard back")
        #expect(model.savedViewID == mine.id, "without opening the ringed view")

        try await Self.press(9, "v", in: window)
        try await Self.press(125, Self.down, in: window)
        #expect(model.focusedViewTab == nil, "↓ hands the keyboard back")
        withExtendedLifetime((sessions, saved)) {}
      }
    }
  }
}
