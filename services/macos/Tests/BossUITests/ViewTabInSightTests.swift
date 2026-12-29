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

    @Test("the current view's tab is scrolled to the middle of the row, or as near as its ends allow @web-dashboard.AC562101")
    func theCurrentTabIsScrolledIntoSight() async throws {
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
        model.open(views[5])
        #expect(try await offset { x, end in x > end * 0.2 && x < end * 0.8 }, "a view in the middle is brought to the middle")
        model.show(.view(.all))
        #expect(try await offset { x, _ in x < 1 }, "the first tab leaves the row at its start")
        withExtendedLifetime((sessions, saved)) {}
      }
    }
  }
}
