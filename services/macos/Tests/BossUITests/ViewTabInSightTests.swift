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
  @MainActor
  @Suite struct ViewTabInSightTests {
    /// The row of tabs: the one short scroll view whose content is wider than it.
    static func row(in view: NSView) -> NSScrollView? {
      if let scroll = view as? NSScrollView, scroll.frame.height < 60, let content = scroll.documentView,
        content.frame.width > scroll.contentSize.width + 1 {
        return scroll
      }
      return view.subviews.lazy.compactMap { row(in: $0) }.first
    }

    @Test("the page opens with the current view's tab in sight @web-dashboard.AC562101")
    func thePageOpensAtTheCurrentTab() async throws {
      let fake = FakeBackend.preview()
      var views: [SavedView] = []
      for n in 1...12 {
        views.append(try await fake.createSavedView(name: "Saved view \(n)", description: "", filter: FacetFilter(), display: ViewDisplayOptions()))
      }
      try await withDependencies {
        $0.backend = BackendRouter(fake)
        $0.date = .constant(FakeBackend.previewNow)
      } operation: {
        let sessions = SharedReader(.sessions)
        let saved = SharedReader(.savedViews)
        for _ in 0..<400 where sessions.wrappedValue.sessions.isEmpty || saved.wrappedValue.count < views.count {
          try await Task.sleep(for: .milliseconds(25))
        }
        let model = AppModel(preferences: UserDefaults(suiteName: "sight-\(UUID().uuidString)")!)
        model.open(views[11])
        let window = OffscreenWindow(width: 800, height: 600)
        window.contentView = NSHostingView(rootView: SessionListView(model: model))
        window.orderFront(nil)
        defer {
          window.contentView = nil
          window.close()
        }
        @MainActor func offset(_ isThere: @MainActor (CGFloat, CGFloat) -> Bool) async throws -> Bool {
          for _ in 0..<80 {
            window.contentView?.layoutSubtreeIfNeeded()
            if let row = window.contentView.flatMap({ Self.row(in: $0) }), let content = row.documentView,
              isThere(row.contentView.bounds.minX, content.frame.width - row.contentSize.width) { return true }
            try await Task.sleep(for: .milliseconds(25))
          }
          return false
        }
        #expect(try await offset { x, end in x > end - 60 }, "the row opens at the last view's tab")
        withExtendedLifetime((sessions, saved)) {}
      }
    }

    @Observable final class Tabs {
      var ids = (0..<15).map { "tab-\($0)" }
      var current = "tab-14"
    }

    /// The row alone. The page draws a change outside this test's dependency scope, without its views.
    struct TabRow: View {
      let tabs: Tabs
      @State var drag = ViewTabDrag()

      var body: some View {
        ScrollView(.horizontal) {
          HStack(spacing: 0) { ForEach(tabs.ids, id: \.self) { Text($0).frame(width: 100, height: 28).slides($0, in: drag) } }
            .coordinateSpace(.named(ViewTabDrag.content))
        }
        .scrollsUnder(drag, current: tabs.current)
        // Nothing moves step by step while the display is off.
        .transaction { $0.animation = nil }
      }
    }

    @Test("the current view's tab is scrolled to the middle of the row, or as near as its ends allow @web-dashboard.AC562101")
    func theCurrentTabIsScrolledIntoSight() async throws {
      let tabs = Tabs()
      let window = OffscreenWindow(width: 700, height: 40)
      window.contentView = NSHostingView(rootView: TabRow(tabs: tabs))
      window.orderFront(nil)
      defer {
        window.contentView = nil
        window.close()
      }
      /// The row at `x`, with its content no wider than `width`, or else where it is after two seconds.
      @MainActor func rest(at x: CGFloat, width: CGFloat = 1500) async throws -> CGFloat? {
        var row: NSScrollView?
        for _ in 0..<80 {
          row = window.contentView.flatMap { Self.scroll(in: $0) }
          if let row, let content = row.documentView, content.frame.width <= width, abs(row.contentView.bounds.minX - x) < 1 { return x }
          try await Task.sleep(for: .milliseconds(25))
        }
        return row?.contentView.bounds.minX
      }
      #expect(try await rest(at: 800) == 800, "the row opens at the last tab")
      tabs.current = "tab-5"
      #expect(try await rest(at: 200) == 200, "a tab in the middle is brought to the middle")
      tabs.current = "tab-0"
      #expect(try await rest(at: 0) == 0, "the first tab leaves the row at its start")
      tabs.current = "tab-7"
      #expect(try await rest(at: 400) == 400)
      let all = tabs.ids
      tabs.ids = Array(all.prefix(3))
      #expect(try await rest(at: 0, width: 700) == 0, "a few tabs, which all show")
      tabs.current = "tab-0"
      try await Task.sleep(for: .milliseconds(100))
      tabs.ids = all
      try await Task.sleep(for: .milliseconds(100))
      #expect(try await rest(at: 0) == 0, "all the tabs are back, with the one chosen meanwhile in sight")
    }

    static func scroll(in view: NSView) -> NSScrollView? { view as? NSScrollView ?? view.subviews.lazy.compactMap { scroll(in: $0) }.first }
  }
}
