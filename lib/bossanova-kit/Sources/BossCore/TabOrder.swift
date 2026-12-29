// Where the view tabs go while one of them is dragged along the row, as the web's
// services/web/src/shared/ui/views/tabOrder.ts.

/// A tab's place in the row before any tab moved.
public struct TabSlot: Sendable, Equatable {
  public let id: String
  public let left: Double
  public let width: Double
  var right: Double { left + width }

  public init(id: String, left: Double, width: Double) {
    self.id = id
    self.left = left
    self.width = width
  }
}

/// The views' tabs with one of them, `dragged`, moved `dx` from its place.
public struct TabOrder: Sendable, Equatable {
  public let slots: [TabSlot]
  public let dragged: String
  private let from: Int

  /// nil when `dragged` is not one of the tabs.
  public init?(slots: [TabSlot], dragged: String) {
    guard let from = slots.firstIndex(where: { $0.id == dragged }) else { return nil }
    self.slots = slots
    self.dragged = dragged
    self.from = from
  }

  /// `dx` kept between the first tab's place and the last's.
  public func within(_ dx: Double) -> Double {
    let tab = slots[from]
    let end = slots.map(\.right).max() ?? tab.right
    return min(max(dx, slots[0].left - tab.left), end - tab.right)
  }

  /// Whether the dragged tab has passed the middle of the one at `i`: -1 left, 1 right, 0 not.
  private func passed(_ i: Int, _ dx: Double) -> Int {
    let (tab, other) = (slots[from], slots[i])
    let middle = other.left + other.width / 2
    if i > from { return tab.right + dx > middle ? 1 : 0 }
    return i < from && tab.left + dx < middle ? -1 : 0
  }

  /// The ids in the order they have once the tab is dragged by `dx`.
  public func ids(at dx: Double) -> [String] {
    let dx = within(dx)
    var ids = slots.map(\.id)
    let to = slots.indices.reduce(from) { $0 + passed($1, dx) }
    ids.insert(ids.remove(at: from), at: to)
    return ids
  }

  /// How far each tab the dragged one has passed is drawn from its place: it closes up by the room
  /// the dragged one left, its width and the gap beside it.
  public func shifts(at dx: Double) -> [String: Double] {
    let (dx, tab) = (within(dx), slots[from])
    let gap =
      from + 1 < slots.count
      ? slots[from + 1].left - tab.right : from > 0 ? tab.left - slots[from - 1].right : 0
    return Dictionary(
      uniqueKeysWithValues: slots.indices.compactMap { i in
        let side = passed(i, dx)
        return side == 0 ? nil : (slots[i].id, -Double(side) * (tab.width + gap))
      })
  }
}

extension Sequence<SavedView> {
  /// Saved views as their tabs show them: those the person placed, in their order, then the rest by
  /// name.
  public var inTabOrder: [SavedView] {
    filter { $0.place != nil }.sorted { $0.place! < $1.place! } + filter { $0.place == nil }.sortedByName(\.name)
  }
}

/// The person's saved views, with the order they put every tab in.
public struct SavedViews: Sendable, Equatable, RandomAccessCollection, ExpressibleByArrayLiteral {
  public var views: [SavedView]
  /// The tabs in the person's own order, built-in views included, as favorite targets. Empty until
  /// they moved a built-in view.
  public var tabs: [String]

  public init(_ views: [SavedView], tabs: [String] = []) {
    self.views = views
    self.tabs = tabs
  }

  public init(arrayLiteral elements: SavedView...) { self.init(elements) }

  public var startIndex: Int { views.startIndex }
  public var endIndex: Int { views.endIndex }
  public subscript(position: Int) -> SavedView { views[position] }

  /// Every tab's target in the order they show: those `tabs` names, then the rest, the built-in views
  /// before the saved ones.
  public var tabTargets: [String] {
    let all = BuiltinView.allCases.map(\.target) + inTabOrder.map(\.target)
    let placed = tabs.filter(all.contains)
    return placed + all.filter { !placed.contains($0) }
  }
}
