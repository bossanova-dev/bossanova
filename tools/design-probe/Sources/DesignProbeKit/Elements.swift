import Foundation

/// A rectangle in points, window-relative, top-left origin.
public struct Rect: Sendable, Equatable, Hashable, Codable {
  public var x: Double
  public var y: Double
  public var width: Double
  public var height: Double

  public init(x: Double, y: Double, width: Double, height: Double) {
    self.x = x
    self.y = y
    self.width = width
    self.height = height
  }

  public var maxX: Double { x + width }
  public var maxY: Double { y + height }
  public var midX: Double { x + width / 2 }
  public var midY: Double { y + height / 2 }

  public func contains(x px: Double, y py: Double) -> Bool {
    px >= x && px < maxX && py >= y && py < maxY
  }

  public func offsetBy(dx: Double, dy: Double) -> Rect {
    Rect(x: x + dx, y: y + dy, width: width, height: height)
  }

  public func pixels(scale: Double) -> PixelRect {
    PixelRect(
      x: Int((x * scale).rounded()), y: Int((y * scale).rounded()),
      width: Int((width * scale).rounded()), height: Int((height * scale).rounded()))
  }
}

/// One accessibility element, reduced to what measurement needs.
public struct AXNode: Sendable, Equatable, Codable {
  public var role: String
  public var subrole: String?
  public var identifier: String?
  public var title: String?
  public var label: String?
  /// Window-relative frame in points; nil when the element reports no frame.
  public var frame: Rect?
  public var children: [AXNode]

  public init(
    role: String, subrole: String? = nil, identifier: String? = nil, title: String? = nil,
    label: String? = nil, frame: Rect? = nil, children: [AXNode] = []
  ) {
    self.role = role
    self.subrole = subrole
    self.identifier = identifier
    self.title = title
    self.label = label
    self.frame = frame
    self.children = children
  }
}

/// A rule that names a kind of element. The first rule that matches a node wins.
public struct KindRule: Sendable, Equatable, Codable {
  public var kind: String
  public var role: String?
  public var subrole: String?
  public var identifier: String?
  /// The node's title or label starts with this.
  public var titlePrefix: String?
  /// Some ancestor has this role.
  public var ancestorRole: String?
  /// Window-relative bounds, in points, that the node's frame must fall within.
  public var minX: Double?
  public var maxX: Double?
  public var minY: Double?
  public var minWidth: Double?
  public var maxWidth: Double?
  public var minHeight: Double?
  public var maxHeight: Double?

  public init(kind: String, role: String? = nil) {
    self.kind = kind
    self.role = role
  }

  func matches(_ n: AXNode, ancestors: [String]) -> Bool {
    guard let f = n.frame, f.width > 0, f.height > 0 else { return false }
    if let role, n.role != role { return false }
    if let subrole, n.subrole != subrole { return false }
    if let identifier, n.identifier != identifier { return false }
    if let titlePrefix {
      let text = n.title ?? n.label ?? ""
      if !text.hasPrefix(titlePrefix) { return false }
    }
    if let ancestorRole, !ancestors.contains(ancestorRole) { return false }
    if let minX, f.x < minX { return false }
    if let maxX, f.maxX > maxX { return false }
    if let minY, f.y < minY { return false }
    if let minWidth, f.width < minWidth { return false }
    if let maxWidth, f.width > maxWidth { return false }
    if let minHeight, f.height < minHeight { return false }
    if let maxHeight, f.height > maxHeight { return false }
    return true
  }
}

public struct ClassifiedElement: Sendable, Equatable {
  public var kind: String
  public var frame: Rect
  public var label: String?
}

public enum Classifier {
  /// Assigns each node with a frame to the first matching rule, in document order. Elements of a
  /// kind come back sorted top-to-bottom, then left-to-right, so an index names the same element
  /// on every run.
  public static func classify(_ root: AXNode, rules: [KindRule]) -> [String: [ClassifiedElement]] {
    var out: [String: [ClassifiedElement]] = [:]
    func walk(_ n: AXNode, _ ancestors: [String]) {
      if let rule = rules.first(where: { $0.matches(n, ancestors: ancestors) }), let f = n.frame {
        out[rule.kind, default: []].append(
          ClassifiedElement(kind: rule.kind, frame: f, label: n.title ?? n.label))
      }
      for c in n.children { walk(c, ancestors + [n.role]) }
    }
    walk(root, [])
    for k in out.keys {
      out[k]!.sort { a, b in
        a.frame.y != b.frame.y ? a.frame.y < b.frame.y : a.frame.x < b.frame.x
      }
    }
    return out
  }
}

/// Geometry for one kind of element. Every list holds distinct values in ascending order. Counts
/// depend on the user's data, so the spec leaves them out.
public struct ElementStats: Sendable, Equatable, Codable {
  public var widths: [Double]
  public var heights: [Double]
  /// Left edges, window-relative.
  public var xs: [Double]
  /// Vertical gaps between consecutive elements that share a left edge.
  public var gaps: [Double]

  public init(widths: [Double], heights: [Double], xs: [Double], gaps: [Double]) {
    self.widths = widths
    self.heights = heights
    self.xs = xs
    self.gaps = gaps
  }

  public static func of(_ elements: [ClassifiedElement]) -> ElementStats {
    func distinct(_ xs: [Double]) -> [Double] { Array(Set(xs.map(Spec.round))).sorted() }
    var gaps: [Double] = []
    let byX = Dictionary(grouping: elements) { Spec.round($0.frame.x) }
    for (_, column) in byX {
      let sorted = column.sorted { $0.frame.y < $1.frame.y }
      for (a, b) in zip(sorted, sorted.dropFirst()) {
        let g = b.frame.y - a.frame.maxY
        if g >= 0 { gaps.append(g) }
      }
    }
    return ElementStats(
      widths: distinct(elements.map(\.frame.width)),
      heights: distinct(elements.map(\.frame.height)),
      xs: distinct(elements.map(\.frame.x)),
      gaps: distinct(gaps))
  }
}
