/// A move the keys make through the drawn sessions: ↑ and k, ↓ and j, ← and →.
public enum GridMove: Sendable, CaseIterable {
  case up, down, left, right
}

public enum BoardNavigation {
  /// Where `move` takes the selection through `columns`, the drawn columns' sessions top to
  /// bottom; the list is one column. Up and down stay in the column, held at its ends. Left and
  /// right go to the nearest column that way with a session in it, at the same row or its last,
  /// and stay put past the last one. A selection not drawn starts at the first session. Nil only
  /// when nothing is drawn.
  public static func step<ID: Equatable>(_ columns: [[ID]], from selected: ID?, _ move: GridMove) -> ID? {
    guard let first = columns.lazy.flatMap({ $0 }).first else { return nil }
    guard let selected, let c = columns.firstIndex(where: { $0.contains(selected) }),
      let r = columns[c].firstIndex(of: selected)
    else { return first }
    let column = columns[c]
    switch move {
    case .up: return column[max(r - 1, 0)]
    case .down: return column[min(r + 1, column.count - 1)]
    case .left, .right:
      let ahead = move == .left ? Array(columns[..<c].reversed()) : Array(columns[(c + 1)...])
      guard let next = ahead.first(where: { !$0.isEmpty }) else { return selected }
      return next[min(r, next.count - 1)]
    }
  }
}
