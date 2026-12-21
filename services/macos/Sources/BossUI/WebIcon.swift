import AppKit
import BossCore
import SwiftUI

/// One SVG element of a web icon: its tag and attributes, as the web's iconParts.ts lists them.
struct WebIconPart: Sendable {
  let tag: String
  let attributes: [String: String]
}

/// One of the web's line icons, drawn as the web's `.ui-icon` CSS draws it: strokes 1.6 units wide
/// on a 24-unit box (or the part's own width), with round caps and joins, and no fill unless the
/// part asks for `currentColor`. Drawn into a template image, so it takes the current tint and
/// shows wherever AppKit wants an image: menus, segmented pickers, the menu bar.
@MainActor
enum WebIconImage {
  private static var cache: [String: NSImage] = [:]

  /// `filled` paints every part solid, as the web's `fill: currentColor` does to a whole icon.
  static func image(_ name: WebIconName, size: CGFloat, filled: Bool = false) -> NSImage {
    let key = "\(name.rawValue)@\(size)\(filled ? "-filled" : "")"
    if let cached = cache[key] { return cached }
    let box = WebIconGeometry.box(name)
    let parts = WebIconData.parts[name] ?? []
    let image = NSImage(size: NSSize(width: size, height: size), flipped: true) { _ in
      guard let cg = NSGraphicsContext.current?.cgContext else { return false }
      let scale = size / box
      cg.scaleBy(x: scale, y: scale)
      cg.setStrokeColor(Palette.templateInk)
      cg.setFillColor(Palette.templateInk)
      cg.setLineCap(.round)
      cg.setLineJoin(.round)
      for part in parts {
        guard let path = WebIconGeometry.path(part)?.cgPath else { continue }
        if filled || part.attributes["fill"] == "currentColor" {
          cg.addPath(path)
          cg.fillPath()
        }
        if part.attributes["stroke"] != "none" {
          cg.setLineWidth(CGFloat(Double(part.attributes["strokeWidth"] ?? "") ?? 1.6))
          cg.addPath(path)
          cg.strokePath()
        }
      }
      return true
    }
    image.isTemplate = true
    image.accessibilityDescription = nil
    cache[key] = image
    return image
  }
}

extension Image {
  /// One of the web's icons, sized in points (16 unless set), tinted like an SF Symbol.
  @MainActor
  public init(web name: WebIconName, size: CGFloat = 16, filled: Bool = false) {
    self.init(nsImage: WebIconImage.image(name, size: size, filled: filled))
  }
}

extension Label where Title == Text, Icon == Image {
  /// A label whose icon is one of the web's.
  @MainActor
  public init(_ title: String, web name: WebIconName, size: CGFloat = 16) {
    self.init { Text(title) } icon: { Image(web: name, size: size) }
  }
}

/// Turns a web icon's SVG elements into paths in its box's coordinates.
enum WebIconGeometry {
  static func box(_ name: WebIconName) -> CGFloat { WebIconData.small.contains(name) ? 16 : 24 }

  static func path(_ part: WebIconPart) -> Path? {
    let a = part.attributes
    func n(_ key: String) -> CGFloat { CGFloat(Double(a[key] ?? "") ?? 0) }
    switch part.tag {
    case "path":
      return a["d"].map(SVGPath.parse)
    case "circle":
      let r = n("r")
      return Path(ellipseIn: CGRect(x: n("cx") - r, y: n("cy") - r, width: r * 2, height: r * 2))
    case "rect":
      let rect = CGRect(x: n("x"), y: n("y"), width: n("width"), height: n("height"))
      let rx = a["rx"] == nil ? n("ry") : n("rx")
      return rx > 0 ? Path(roundedRect: rect, cornerRadius: rx) : Path(rect)
    case "line":
      var p = Path()
      p.move(to: CGPoint(x: n("x1"), y: n("y1")))
      p.addLine(to: CGPoint(x: n("x2"), y: n("y2")))
      return p
    case "polyline", "polygon":
      let values = SVGPath.numbers(in: a["points"] ?? "")
      guard values.count >= 4 else { return nil }
      var p = Path()
      p.move(to: CGPoint(x: values[0], y: values[1]))
      for i in stride(from: 2, to: values.count - 1, by: 2) { p.addLine(to: CGPoint(x: values[i], y: values[i + 1])) }
      if part.tag == "polygon" { p.closeSubpath() }
      return p
    default:
      return nil
    }
  }
}

/// A parser for SVG path data: every command, absolute and relative, with arcs drawn as cubic
/// curves the way SVG's implementation notes describe.
enum SVGPath {
  static func parse(_ d: String) -> Path {
    var scanner = Scanner(d)
    var path = Path()
    var current = CGPoint.zero
    var start = CGPoint.zero
    var lastControl: CGPoint?
    var lastQuad: CGPoint?
    var command: Character = "M"
    while true {
      if let letter = scanner.command() {
        command = letter
      } else if scanner.hasNumber {
        // Numbers without a letter repeat the last command; a moveto's further pairs are linetos.
        if command == "M" { command = "L" } else if command == "m" { command = "l" }
      } else {
        break
      }
      let relative = command.isLowercase
      func point(_ x: CGFloat, _ y: CGFloat) -> CGPoint {
        relative ? CGPoint(x: current.x + x, y: current.y + y) : CGPoint(x: x, y: y)
      }
      var control: CGPoint?
      var quad: CGPoint?
      switch command.uppercased().first! {
      case "M":
        guard let (x, y) = scanner.pair() else { return path }
        current = point(x, y)
        start = current
        path.move(to: current)
      case "L":
        guard let (x, y) = scanner.pair() else { return path }
        current = point(x, y)
        path.addLine(to: current)
      case "H":
        guard let x = scanner.number() else { return path }
        current = CGPoint(x: relative ? current.x + x : x, y: current.y)
        path.addLine(to: current)
      case "V":
        guard let y = scanner.number() else { return path }
        current = CGPoint(x: current.x, y: relative ? current.y + y : y)
        path.addLine(to: current)
      case "C":
        guard let (x1, y1) = scanner.pair(), let (x2, y2) = scanner.pair(), let (x, y) = scanner.pair() else { return path }
        let c1 = point(x1, y1), c2 = point(x2, y2)
        current = point(x, y)
        path.addCurve(to: current, control1: c1, control2: c2)
        control = c2
      case "S":
        guard let (x2, y2) = scanner.pair(), let (x, y) = scanner.pair() else { return path }
        let c1 = lastControl.map { CGPoint(x: 2 * current.x - $0.x, y: 2 * current.y - $0.y) } ?? current
        let c2 = point(x2, y2)
        current = point(x, y)
        path.addCurve(to: current, control1: c1, control2: c2)
        control = c2
      case "Q":
        guard let (x1, y1) = scanner.pair(), let (x, y) = scanner.pair() else { return path }
        let c = point(x1, y1)
        current = point(x, y)
        path.addQuadCurve(to: current, control: c)
        quad = c
      case "T":
        guard let (x, y) = scanner.pair() else { return path }
        let c = lastQuad.map { CGPoint(x: 2 * current.x - $0.x, y: 2 * current.y - $0.y) } ?? current
        current = point(x, y)
        path.addQuadCurve(to: current, control: c)
        quad = c
      case "A":
        guard let rx = scanner.number(), let ry = scanner.number(), let rotation = scanner.number(),
          let large = scanner.flag(), let sweep = scanner.flag(), let (x, y) = scanner.pair()
        else { return path }
        let end = point(x, y)
        arc(&path, from: current, to: end, rx: rx, ry: ry, rotation: rotation, large: large, sweep: sweep)
        current = end
      case "Z":
        path.closeSubpath()
        current = start
      default:
        return path
      }
      lastControl = control
      lastQuad = quad
    }
    return path
  }

  /// Adds an elliptical arc as cubic curves (SVG implementation notes, F.6.5 and F.6.6).
  static func arc(
    _ path: inout Path, from p0: CGPoint, to p1: CGPoint, rx rxIn: CGFloat, ry ryIn: CGFloat,
    rotation: CGFloat, large: Bool, sweep: Bool
  ) {
    var rx = abs(rxIn), ry = abs(ryIn)
    guard rx > 0, ry > 0, p0 != p1 else {
      path.addLine(to: p1)
      return
    }
    let phi = rotation * .pi / 180
    let cosPhi = cos(phi), sinPhi = sin(phi)
    let dx = (p0.x - p1.x) / 2, dy = (p0.y - p1.y) / 2
    let x1 = cosPhi * dx + sinPhi * dy
    let y1 = -sinPhi * dx + cosPhi * dy
    let lambda = (x1 * x1) / (rx * rx) + (y1 * y1) / (ry * ry)
    if lambda > 1 {
      rx *= sqrt(lambda)
      ry *= sqrt(lambda)
    }
    let num = rx * rx * ry * ry - rx * rx * y1 * y1 - ry * ry * x1 * x1
    let den = rx * rx * y1 * y1 + ry * ry * x1 * x1
    var coef = sqrt(max(0, num / den))
    if large == sweep { coef = -coef }
    let cx1 = coef * rx * y1 / ry
    let cy1 = -coef * ry * x1 / rx
    let cx = cosPhi * cx1 - sinPhi * cy1 + (p0.x + p1.x) / 2
    let cy = sinPhi * cx1 + cosPhi * cy1 + (p0.y + p1.y) / 2
    func angle(_ ux: CGFloat, _ uy: CGFloat, _ vx: CGFloat, _ vy: CGFloat) -> CGFloat {
      atan2(ux * vy - uy * vx, ux * vx + uy * vy)
    }
    let theta1 = angle(1, 0, (x1 - cx1) / rx, (y1 - cy1) / ry)
    var delta = angle((x1 - cx1) / rx, (y1 - cy1) / ry, (-x1 - cx1) / rx, (-y1 - cy1) / ry)
    if !sweep && delta > 0 { delta -= 2 * .pi } else if sweep && delta < 0 { delta += 2 * .pi }
    let segments = max(1, Int(ceil(abs(delta) / (.pi / 2))))
    let step = delta / CGFloat(segments)
    let k = 4 / 3 * tan(step / 4)
    func onEllipse(_ t: CGFloat) -> CGPoint {
      CGPoint(x: cx + rx * cos(t) * cosPhi - ry * sin(t) * sinPhi, y: cy + rx * cos(t) * sinPhi + ry * sin(t) * cosPhi)
    }
    func derivative(_ t: CGFloat) -> CGPoint {
      CGPoint(x: -rx * sin(t) * cosPhi - ry * cos(t) * sinPhi, y: -rx * sin(t) * sinPhi + ry * cos(t) * cosPhi)
    }
    var t = theta1
    for i in 0..<segments {
      let t2 = t + step
      let a = onEllipse(t), b = i == segments - 1 ? p1 : onEllipse(t2)
      let da = derivative(t), db = derivative(t2)
      path.addCurve(
        to: b, control1: CGPoint(x: a.x + k * da.x, y: a.y + k * da.y),
        control2: CGPoint(x: b.x - k * db.x, y: b.y - k * db.y))
      t = t2
    }
  }

  /// The numbers in a points list, as polyline and polygon write them.
  static func numbers(in s: String) -> [CGFloat] {
    var scanner = Scanner(s)
    var out: [CGFloat] = []
    while let v = scanner.number() { out.append(v) }
    return out
  }

  /// Reads SVG path tokens: command letters, numbers in every SVG spelling, and arc flags.
  struct Scanner {
    let chars: [Character]
    var i = 0

    init(_ s: String) { chars = Array(s) }

    mutating func skipSeparators() {
      while i < chars.count, chars[i] == " " || chars[i] == "," || chars[i] == "\n" || chars[i] == "\t" { i += 1 }
    }

    var hasNumber: Bool {
      var copy = self
      copy.skipSeparators()
      guard copy.i < copy.chars.count else { return false }
      let c = copy.chars[copy.i]
      return c.isNumber || c == "-" || c == "+" || c == "."
    }

    mutating func command() -> Character? {
      skipSeparators()
      guard i < chars.count, chars[i].isLetter, chars[i] != "e", chars[i] != "E" else { return nil }
      defer { i += 1 }
      return chars[i]
    }

    mutating func number() -> CGFloat? {
      skipSeparators()
      var j = i
      if j < chars.count, chars[j] == "-" || chars[j] == "+" { j += 1 }
      var sawDot = false, sawDigit = false
      while j < chars.count {
        let c = chars[j]
        if c.isNumber {
          sawDigit = true
        } else if c == ".", !sawDot {
          sawDot = true
        } else if (c == "e" || c == "E"), sawDigit {
          j += 1
          if j < chars.count, chars[j] == "-" || chars[j] == "+" { j += 1 }
          while j < chars.count, chars[j].isNumber { j += 1 }
          break
        } else {
          break
        }
        j += 1
      }
      guard sawDigit, let v = Double(String(chars[i..<j])) else { return nil }
      i = j
      return CGFloat(v)
    }

    mutating func pair() -> (CGFloat, CGFloat)? {
      guard let x = number(), let y = number() else { return nil }
      return (x, y)
    }

    /// An arc flag: a single 0 or 1, which SVG lets run into the next number.
    mutating func flag() -> Bool? {
      skipSeparators()
      guard i < chars.count, chars[i] == "0" || chars[i] == "1" else { return nil }
      defer { i += 1 }
      return chars[i] == "1"
    }
  }
}

/// The web's confidence icon (ConfidenceIcon.tsx), element for element on its 16-unit box: three
/// bars filled to the level, dashes for none, and the urgent square for a blocked park. High and
/// medium bars use the tertiary text colour, low and none a lighter one, urgent the web's orange.
public struct ConfidenceIcon: View {
  let glyph: ConfidenceGlyph
  var size: CGFloat = 16

  public init(glyph: ConfidenceGlyph, size: CGFloat = 16) {
    self.glyph = glyph
    self.size = size
  }

  static let bars: [(x: CGFloat, y: CGFloat, height: CGFloat)] = [(1.5, 8, 6), (6.5, 5, 9), (11.5, 2, 12)]
  static let urgent =
    "M3 1C1.91067 1 1 1.91067 1 3V13C1 14.0893 1.91067 15 3 15H13C14.0893 15 15 14.0893 15 13V3C15 1.91067 14.0893 1 13 1H3ZM7 4L9 4L8.75391 8.99836H7.25L7 4ZM9 11C9 11.5523 8.55228 12 8 12C7.44772 12 7 11.5523 7 11C7 10.4477 7.44772 10 8 10C8.55228 10 9 10.4477 9 11Z"

  var color: Color {
    switch glyph {
    case .high, .medium: Palette.secondary
    case .low, .none: Token.confidenceBarLow
    case .urgent: Token.confidenceUrgent
    }
  }

  public var body: some View {
    Canvas { context, canvas in
      let scale = min(canvas.width, canvas.height) / 16
      let t = CGAffineTransform(scaleX: scale, y: scale)
      let shading = GraphicsContext.Shading.color(color)
      switch glyph {
      case .urgent:
        context.fill(SVGPath.parse(Self.urgent).applying(t), with: shading, style: FillStyle(eoFill: true))
      case .none:
        for b in Self.bars {
          context.fill(Path(roundedRect: CGRect(x: b.x, y: 7.25, width: 3, height: 1.5), cornerRadius: 0.5).applying(t), with: shading)
        }
      case .high, .medium, .low:
        let filled = glyph == .high ? 3 : glyph == .medium ? 2 : 1
        for (i, b) in Self.bars.enumerated() {
          var c = context
          if i >= filled { c.opacity = 0.4 }
          c.fill(Path(roundedRect: CGRect(x: b.x, y: b.y, width: 3, height: b.height), cornerRadius: 1).applying(t), with: shading)
        }
      }
    }
    .frame(width: size, height: size)
  }
}

/// One of the web's icons turning a full circle every second, as the web spins its `spin` icon,
/// and still when off or under Reduce Motion. The turn is a Core Animation on the icon's own
/// layer, so no view updates for it: a SwiftUI animation repeating forever had the window's whole
/// view graph update every frame, and with a long conversation open each frame cost more than a
/// frame, which read as a hang.
struct SpinningIcon: NSViewRepresentable {
  let name: WebIconName
  var size: CGFloat = 16
  let color: Color
  var isOn = true

  func makeNSView(context: Context) -> Icon { Icon() }

  func updateNSView(_ icon: Icon, context: Context) {
    icon.image = WebIconImage.image(name, size: size)
    icon.contentTintColor = Token.appKit(color)
    icon.turns = isOn && !context.environment.accessibilityReduceMotion
  }

  func sizeThatFits(_ proposal: ProposedViewSize, nsView: Icon, context: Context) -> CGSize? {
    CGSize(width: size, height: size)
  }

  final class Icon: NSImageView {
    static let turnKey = "turn"
    var turns = false {
      didSet { if turns != oldValue { updateTurn() } }
    }

    init() {
      super.init(frame: .zero)
      wantsLayer = true
      imageScaling = .scaleNone
      setAccessibilityElement(false)
    }

    @available(*, unavailable) required init?(coder: NSCoder) { fatalError("not decoded") }

    /// Clicks fall through to what the icon sits on, as the folded turn's button.
    override func hitTest(_ point: NSPoint) -> NSView? { nil }

    override func layout() {
      super.layout()
      // The layer turns about its centre; AppKit's layers turn about their origin until told.
      layer?.anchorPoint = CGPoint(x: 0.5, y: 0.5)
      layer?.position = CGPoint(x: frame.midX, y: frame.midY)
    }

    /// A layer leaving its window drops its animations, so a return starts the turn again.
    override func viewDidMoveToWindow() {
      super.viewDidMoveToWindow()
      updateTurn()
    }

    func updateTurn() {
      guard let layer else { return }
      guard turns, window != nil else {
        layer.removeAnimation(forKey: Self.turnKey)
        return
      }
      guard layer.animation(forKey: Self.turnKey) == nil else { return }
      let turn = CABasicAnimation(keyPath: "transform.rotation.z")
      turn.fromValue = 0
      // Clockwise, as the web's.
      turn.toValue = -2 * Double.pi
      turn.duration = 1
      turn.repeatCount = .infinity
      layer.add(turn, forKey: Self.turnKey)
    }
  }
}
