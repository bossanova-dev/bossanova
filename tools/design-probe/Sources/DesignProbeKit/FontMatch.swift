import AppKit
import CoreText
import Foundation

/// Glyph coverage, 0 (background) to 1 (full ink).
public struct InkMask: Sendable, Equatable {
  public let width: Int
  public let height: Int
  public var values: [Float]

  public init(width: Int, height: Int, values: [Float]) {
    self.width = width
    self.height = height
    self.values = values
  }

  /// Coverage of each pixel: its position on the line from the background colour to the ink
  /// colour. Works for dark-on-light and light-on-dark text alike.
  public static func from(_ image: Raster, background: RGB, ink: RGB) -> InkMask {
    let bx = Float(background.r)
    let by = Float(background.g)
    let bz = Float(background.b)
    let vx = Float(ink.r) - bx
    let vy = Float(ink.g) - by
    let vz = Float(ink.b) - bz
    let len2 = max(1, vx * vx + vy * vy + vz * vz)
    var out = [Float](repeating: 0, count: image.width * image.height)
    for y in 0..<image.height {
      for x in 0..<image.width {
        let c = image.rgb(x, y)
        let t = ((Float(c.r) - bx) * vx + (Float(c.g) - by) * vy + (Float(c.b) - bz) * vz) / len2
        out[y * image.width + x] = min(1, max(0, t))
      }
    }
    return InkMask(width: image.width, height: image.height, values: out)
  }

  /// The smallest rectangle holding every pixel above `threshold`.
  public func bounds(threshold: Float = 0.2) -> PixelRect? {
    var minX = width
    var minY = height
    var maxX = -1
    var maxY = -1
    for y in 0..<height {
      for x in 0..<width where values[y * width + x] > threshold {
        minX = min(minX, x)
        maxX = max(maxX, x)
        minY = min(minY, y)
        maxY = max(maxY, y)
      }
    }
    guard maxX >= minX, maxY >= minY else { return nil }
    return PixelRect(x: minX, y: minY, width: maxX - minX + 1, height: maxY - minY + 1)
  }

  @inline(__always) func at(_ x: Int, _ y: Int) -> Float {
    x >= 0 && y >= 0 && x < width && y < height ? values[y * width + x] : 0
  }

  /// Normalised L1 difference after aligning the two masks' ink bounds, searching ±`slack` pixels.
  /// 0 is a perfect match and 1 shares no ink at all.
  public func difference(to other: InkMask, slack: Int = 1) -> Double {
    guard let a = bounds(), let b = other.bounds() else { return 1 }
    let w = max(a.width, b.width) + 2 * slack
    let h = max(a.height, b.height) + 2 * slack
    var best = 1.0
    for dy in -slack...slack {
      for dx in -slack...slack {
        var diff: Double = 0
        var sum: Double = 0
        for y in -slack..<(h - slack) {
          for x in -slack..<(w - slack) {
            let p = Double(at(a.x + x, a.y + y))
            let q = Double(other.at(b.x + x + dx, b.y + y + dy))
            diff += abs(p - q)
            sum += p + q
          }
        }
        if sum > 0 { best = min(best, diff / sum) }
      }
    }
    return best
  }
}

/// A system-font setting to try against a capture.
public struct FontCandidate: Sendable, Hashable {
  public var design: String
  public var size: Double
  public var weight: String
  public var tracking: Double

  public init(design: String, size: Double, weight: String, tracking: Double = 0) {
    self.design = design
    self.size = size
    self.weight = weight
    self.tracking = tracking
  }

  public var spec: FontSpec {
    FontSpec(design: design, size: size, weight: weight, tracking: Spec.round2(tracking))
  }

  public static let weights: [(String, NSFont.Weight)] = [
    ("light", .light), ("regular", .regular), ("medium", .medium), ("semibold", .semibold),
    ("bold", .bold), ("heavy", .heavy),
  ]

  func font() -> CTFont {
    let w = Self.weights.first { $0.0 == weight }?.1 ?? .regular
    var f = NSFont.systemFont(ofSize: size, weight: w)
    if design == "rounded", let d = f.fontDescriptor.withDesign(.rounded),
      let r = NSFont(descriptor: d, size: size)
    {
      f = r
    }
    return f as CTFont
  }
}

public enum FontRenderer {
  /// Renders `text` black on white at `scale` pixels per point and returns its coverage.
  public static func render(_ text: String, _ c: FontCandidate, scale: Double, smoothing: Bool)
    -> InkMask
  {
    let font = c.font()
    let attrs: [CFString: Any] = [
      kCTFontAttributeName: font,
      kCTKernAttributeName: c.tracking,
      kCTForegroundColorAttributeName: CGColor(gray: 0, alpha: 1),
    ]
    let str = CFAttributedStringCreate(nil, text as CFString, attrs as CFDictionary)!
    let line = CTLineCreateWithAttributedString(str)
    var ascent: CGFloat = 0
    var descent: CGFloat = 0
    var leading: CGFloat = 0
    let width = CTLineGetTypographicBounds(line, &ascent, &descent, &leading)
    let pad = 4.0
    let w = Int(((width + 2 * pad) * scale).rounded(.up))
    let h = Int(((ascent + descent + 2 * pad) * scale).rounded(.up))
    var buf = [UInt8](repeating: 255, count: w * h)
    buf.withUnsafeMutableBytes { raw in
      guard
        let ctx = CGContext(
          data: raw.baseAddress, width: w, height: h, bitsPerComponent: 8, bytesPerRow: w,
          space: CGColorSpaceCreateDeviceGray(), bitmapInfo: CGImageAlphaInfo.none.rawValue)
      else { return }
      ctx.setAllowsFontSmoothing(smoothing)
      ctx.setShouldSmoothFonts(smoothing)
      ctx.setShouldAntialias(true)
      ctx.scaleBy(x: scale, y: scale)
      ctx.textPosition = CGPoint(x: pad, y: pad + descent)
      CTLineDraw(line, ctx)
    }
    // CoreGraphics' origin is bottom-left; flip rows so the mask is top-left like captures.
    var out = [Float](repeating: 0, count: w * h)
    for y in 0..<h {
      for x in 0..<w { out[y * w + x] = 1 - Float(buf[(h - 1 - y) * w + x]) / 255 }
    }
    return InkMask(width: w, height: h, values: out)
  }
}

public struct FontMatch: Sendable, Equatable {
  public var candidate: FontCandidate
  public var score: Double
}

public enum FontMatcher {
  public static let designs = ["default", "rounded"]
  public static let sizes: [Double] = stride(from: 9.0, through: 32.0, by: 0.5).map { $0 }
  public static let trackings: [Double] = stride(from: -0.6, through: 0.6, by: 0.1).map {
    ($0 * 10).rounded() / 10
  }

  /// Finds the system-font setting whose rendering of `text` best matches `target`.
  ///
  /// The search narrows in two passes: size, weight and design with the system's own tracking,
  /// keeping candidates whose ink width is within 12% of the target; then extra tracking and font
  /// smoothing for the best few. Every loop runs in a fixed order, so equal inputs give equal
  /// results.
  public static func match(text: String, target: InkMask, scale: Double) -> FontMatch? {
    guard let tb = target.bounds(), tb.width > 4 else { return nil }
    var first: [FontMatch] = []
    for design in designs {
      for (weight, _) in FontCandidate.weights {
        for size in sizes {
          let c = FontCandidate(design: design, size: size, weight: weight)
          let m = FontRenderer.render(text, c, scale: scale, smoothing: false)
          guard let mb = m.bounds() else { continue }
          let ratio = Double(mb.width) / Double(tb.width)
          guard abs(ratio - 1) <= 0.12 else { continue }
          first.append(FontMatch(candidate: c, score: target.difference(to: m)))
        }
      }
    }
    first.sort(by: better)
    var best: FontMatch?
    for seed in first.prefix(5) {
      for tracking in trackings {
        for smoothing in [false, true] {
          var c = seed.candidate
          c.tracking = tracking
          let m = FontRenderer.render(text, c, scale: scale, smoothing: smoothing)
          let fm = FontMatch(candidate: c, score: target.difference(to: m))
          if best == nil || better(fm, best!) { best = fm }
        }
      }
    }
    return best
  }

  /// Lower score wins; ties prefer no extra tracking, then the smaller size, then the name order.
  static func better(_ a: FontMatch, _ b: FontMatch) -> Bool {
    if abs(a.score - b.score) > 1e-9 { return a.score < b.score }
    if abs(a.candidate.tracking) != abs(b.candidate.tracking) {
      return abs(a.candidate.tracking) < abs(b.candidate.tracking)
    }
    if a.candidate.size != b.candidate.size { return a.candidate.size < b.candidate.size }
    if a.candidate.weight != b.candidate.weight { return a.candidate.weight < b.candidate.weight }
    return a.candidate.design < b.candidate.design
  }

  /// One answer per text role from several observations: the most common winning setting, with
  /// ties broken by the lower summed score.
  public static func vote(_ matches: [FontMatch]) -> FontCandidate? {
    var tally: [FontCandidate: (count: Int, score: Double)] = [:]
    for m in matches {
      let t = tally[m.candidate] ?? (0, 0)
      tally[m.candidate] = (t.count + 1, t.score + m.score)
    }
    return tally.min { a, b in
      if a.value.count != b.value.count { return a.value.count > b.value.count }
      if abs(a.value.score - b.value.score) > 1e-9 { return a.value.score < b.value.score }
      return better(
        FontMatch(candidate: a.key, score: 0), FontMatch(candidate: b.key, score: 0))
    }?.key
  }
}
