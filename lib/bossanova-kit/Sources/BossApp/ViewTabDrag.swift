import BossCore
import Foundation
import Observation
import SwiftUI

/// A saved view's tab dragged along the row of tabs, on the Mac by the pointer and on the iPhone by
/// a finger that held it. The tabs it passes slide out of its way, and near the row's edge the row
/// scrolls under it.
@MainActor @Observable public final class ViewTabDrag {
  /// The tab being dragged, or nil.
  public private(set) var dragged: String?
  /// How far the dragged tab is from its place.
  public private(set) var dx = 0.0
  private var shifts: [String: Double] = [:]

  /// Each tab's place in the row's content.
  @ObservationIgnored public var frames: [String: CGRect] = [:]
  /// The row on screen, in the space the pointer is read in.
  @ObservationIgnored public var row = CGRect.zero
  /// How far the row is scrolled, and how far it can be.
  @ObservationIgnored public var offset = 0.0 { didSet { if offset != oldValue { follow() } } }
  @ObservationIgnored public var maxOffset = 0.0
  /// Scrolls the row to an offset.
  @ObservationIgnored public var scroll: (Double) -> Void = { _ in }

  /// The tab a finger holds, and which hold it is: the system can be done with one after the next.
  @ObservationIgnored public var held: (id: String, lift: UUID)?

  @ObservationIgnored private var order: TabOrder?
  @ObservationIgnored private var start = (x: 0.0, offset: 0.0)
  @ObservationIgnored private var x = 0.0
  @ObservationIgnored private var scrolling: Task<Void, Never>?

  /// The coordinate space of the row's content, which the tabs' places are read in.
  public static let content = "viewTabs"
  static let edge = 36.0
  static let edgeStep = 8.0

  public init() {}

  /// How far a tab is drawn from its place.
  public func shift(_ id: String) -> Double { id == dragged ? dx : shifts[id] ?? 0 }

  /// The tabs the dragged one has passed: it changes with each step.
  public var passed: Set<String> { Set(shifts.keys) }

  /// The pointer is at `x` with the tab `id` of `ids` under it.
  public func move(_ id: String, of ids: [String], to x: Double, from startX: Double? = nil) {
    self.x = x
    if dragged != id {
      let slots = ids.compactMap { id in frames[id].map { TabSlot(id: id, left: $0.minX, width: $0.width) } }
      order = TabOrder(slots: slots, dragged: id)
      guard order != nil else { return }
      dragged = id
      start = (startX ?? x, offset)
    }
    follow()
    if scrolling == nil { scrolling = Task { [weak self] in await self?.scrollAtEdges() } }
  }

  /// Lets the tab go. The ids in their new order, or nil when it is back where it was.
  public func end() -> [String]? {
    defer {
      scrolling?.cancel()
      scrolling = nil
      order = nil
      dragged = nil
      dx = 0
      shifts = [:]
    }
    guard let order else { return nil }
    let ids = order.ids(at: dx)
    return ids == order.slots.map(\.id) ? nil : ids
  }

  private func follow() {
    guard let order else { return }
    dx = order.within(x - start.x + offset - start.offset)
    let next = order.shifts(at: dx)
    if next != shifts { withAnimation(.snappy(duration: 0.2)) { shifts = next } }
  }

  private func scrollAtEdges() async {
    while !Task.isCancelled, dragged != nil {
      let step = x < row.minX + Self.edge ? -Self.edgeStep : x > row.maxX - Self.edge ? Self.edgeStep : 0
      let next = min(max(offset + step, 0), maxOffset)
      if next != offset { scroll(next) }
      try? await Task.sleep(for: .milliseconds(16))
    }
  }
}

extension View {
  /// Draws a tab where `drag` has it, and tells `drag` its place in the row.
  public func slides(_ id: String, in drag: ViewTabDrag) -> some View {
    onGeometryChange(for: CGRect.self) { $0.frame(in: .named(ViewTabDrag.content)) } action: { drag.frames[id] = $0 }
      .offset(x: drag.shift(id))
      .zIndex(drag.dragged == id ? 1 : 0)
  }

  /// The row of tabs, which scrolls while a tab is held at its edge.
  public func scrollsUnder(_ drag: ViewTabDrag) -> some View { modifier(ScrollsUnder(drag: drag)) }
}

private struct ScrollsUnder: ViewModifier {
  let drag: ViewTabDrag
  @State private var position = ScrollPosition()

  func body(content: Content) -> some View {
    content
      .scrollPosition($position)
      .onScrollGeometryChange(for: [Double].self) { [$0.contentOffset.x, $0.contentSize.width - $0.containerSize.width] } action: { _, now in
        drag.maxOffset = max(now[1], 0)
        drag.offset = now[0]
      }
      .onGeometryChange(for: CGRect.self) { $0.frame(in: .global) } action: { drag.row = $0 }
      .onAppear { drag.scroll = { position.scrollTo(x: $0) } }
  }
}
