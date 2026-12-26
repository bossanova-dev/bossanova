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
  /// The filter menu that `f` opens over the board or the list, driven by the keyboard alone, as
  /// Linear's filter menu is.
  @MainActor
  @Suite struct FilterMenuKeysTests {
    @MainActor struct Page {
      let window: NSWindow
      let model: AppModel
      let sessions: [Session]

      var panel: MenuPanelWindow? { window.childWindows?.compactMap { $0 as? MenuPanelWindow }.first }

      func press(_ code: UInt16, _ characters: String) async throws {
        let target = panel ?? window
        ChatListKeysTests.key(code, characters, in: target)
        // Views the key opened are built here, inside the test's dependencies.
        target.contentView?.layoutSubtreeIfNeeded()
        try await Task.sleep(for: .milliseconds(60))
        panel?.contentView?.layoutSubtreeIfNeeded()
      }

      func down() async throws { try await press(125, String(UnicodeScalar(NSDownArrowFunctionKey)!)) }
      func up() async throws { try await press(126, String(UnicodeScalar(NSUpArrowFunctionKey)!)) }
      func right() async throws { try await press(124, String(UnicodeScalar(NSRightArrowFunctionKey)!)) }
      func left() async throws { try await press(123, String(UnicodeScalar(NSLeftArrowFunctionKey)!)) }
      func enter() async throws { try await press(36, "\r") }
      func space() async throws { try await press(49, " ") }
      func escape() async throws { try await press(53, "\u{1b}") }
      func type(_ text: String) async throws {
        for c in text { try await press(0, String(c)) }
      }

      func until(_ condition: () -> Bool) async throws {
        for _ in 0..<80 where !condition() { try await Task.sleep(for: .milliseconds(25)) }
      }

      /// The facets the menu lists, in its order.
      var facets: [SessionFacet] {
        SessionFacet.menuOrder.filter { !$0.options(in: sessions).isEmpty }
      }

      /// The keyboard is in the menu: its search field's editor holds it.
      var keyboardInMenu: Bool { panel.map { SessionPageHost.editor(in: $0) != nil } ?? false }
    }

    func open(_ layout: SessionsLayout, _ body: (Page) async throws -> Void) async throws {
      let fake = FakeBackend.preview()
      try await withDependencies {
        $0.backend = BackendRouter(fake)
        $0.date = .constant(FakeBackend.previewNow)
      } operation: {
        let model = AppModel(preferences: UserDefaults(suiteName: "filter-keys-\(UUID().uuidString)")!)
        model.layout = layout
        let list = SharedReader(.sessions)
        for _ in 0..<400 where list.wrappedValue.sessions.isEmpty { try await Task.sleep(for: .milliseconds(25)) }
        let window = OffscreenWindow(width: 1400, height: 900)
        window.contentView = NSHostingView(
          rootView: SessionListView(model: model).defaultAppStorage(UserDefaults(suiteName: "filter-keys-\(UUID().uuidString)")!))
        window.orderFront(nil)
        defer {
          window.contentView = nil
          window.close()
        }
        window.contentView?.layoutSubtreeIfNeeded()
        try await Task.sleep(for: .milliseconds(200))
        let page = Page(window: window, model: model, sessions: SessionGrouping.listed(list.wrappedValue.sessions))
        model.isFilterMenuShown = false
        try await page.type("f")
        try await page.until { page.panel != nil && page.keyboardInMenu }
        try #require(page.panel != nil, "f opens the filter menu")
        try await body(page)
        withExtendedLifetime(list) {}
      }
    }

    @Test(arguments: [SessionsLayout.board, .list])
    func theKeysWalkTheFacetsAndTheirValuesAndHandTheKeyboardBack(_ layout: SessionsLayout) async throws {
      try await open(layout) { page in
        #expect(page.keyboardInMenu, "f puts the keyboard in the menu's search field")
        let at = try #require(page.facets.lastIndex { $0.options(in: page.sessions).count > 1 })
        try #require(at > 0)
        let facet = page.facets[at]
        let values = facet.options(in: page.sessions)

        for _ in 0...at { try await page.down() }
        try await page.right()
        try await page.down()
        try await page.down()
        try await page.space()
        #expect(page.model.filter.selection[facet] == [values[1]], "Space ticks the highlighted value")
        try await page.up()
        try await page.enter()
        #expect(page.model.filter.selection[facet] == [values[0], values[1]], "Return ticks it too, the menu staying open")
        #expect(page.panel != nil)

        try await page.left()
        try await page.enter()
        try await page.down()
        try await page.enter()
        #expect(page.model.filter.selection[facet] == [values[1]], "← went back to the facet, which Return opened again")

        try await page.escape()
        #expect(page.panel != nil, "Escape on the values goes back to the facets")
        try await page.down()
        try await page.enter()
        #expect(page.model.filter.selection[facet] == [values[1]], "↓ moved off the facet, so Return opened another")
        try await page.escape()
        try await page.escape()
        try await page.until { page.panel == nil }
        #expect(page.panel == nil, "Escape on the facets closes the menu")
        #expect(!page.model.isFilterMenuShown)

        let before = page.model.highlightedSessionID
        try await page.down()
        try await page.until { page.model.highlightedSessionID != before }
        #expect(page.model.highlightedSessionID != before, "the board or list has the keyboard again")
      }
    }

    @Test func theListsBareKeysAreLettersInTheMenusField() async throws {
      try await open(.board) { page in
        let keys = "jkncfv?"
        try await page.type(keys)
        let field = page.panel.flatMap { SessionPageHost.editor(in: $0) }?.string
        #expect(field == keys, "every key the list knows is typed")
        #expect(page.model.focusedViewTab == nil)
        #expect(!page.model.isNewSessionShown)
        #expect(!page.model.isShortcutsShown)
      }
    }

    @Test func typingOffersTheValuesItMatchesAsLinearsQuickFiltersDo() async throws {
      try await open(.board) { page in
        let facet = SessionFacet.needs
        let value = try #require(facet.options(in: page.sessions).last)
        let label = facet.valueLabel(value, names: [:])
        try await page.type(label)
        let field = page.panel.flatMap { SessionPageHost.editor(in: $0) }?.string
        try #require(field == label, "typed into the menu's field")
        let facetRows = page.facets.filter { $0.label.localizedCaseInsensitiveContains(label) }.count
        let offered = page.facets.flatMap { f in
          f.options(in: page.sessions).filter { f.valueLabel($0, names: [:]).localizedCaseInsensitiveContains(label) }.map { [f.rawValue, $0] }
        }
        let at = facetRows + (try #require(offered.firstIndex(of: [facet.rawValue, value])))

        for _ in 0...at { try await page.down() }
        try await page.space()
        #expect(page.model.filter.selection == [facet: [value]], "Space ticks the offered value")
        #expect(page.panel != nil, "and the menu stays open")
        try await page.escape()
        try await page.until { page.panel == nil }
        #expect(page.panel == nil)
      }
    }
  }
}
