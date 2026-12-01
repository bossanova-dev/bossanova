import Foundation

/// An 8-bit sRGB colour.
public struct RGB: Sendable, Hashable, Codable, CustomStringConvertible {
  public var r: UInt8
  public var g: UInt8
  public var b: UInt8

  public init(_ r: UInt8, _ g: UInt8, _ b: UInt8) {
    self.r = r
    self.g = g
    self.b = b
  }

  public init?(hex: String) {
    var s = hex
    if s.hasPrefix("#") { s.removeFirst() }
    guard s.count == 6, let v = UInt32(s, radix: 16) else { return nil }
    self.init(UInt8((v >> 16) & 0xff), UInt8((v >> 8) & 0xff), UInt8(v & 0xff))
  }

  public var hex: String { String(format: "#%02X%02X%02X", r, g, b) }
  public var description: String { hex }

  /// Rec. 709 luma on gamma-encoded values; good enough for change detection.
  public var luma: Float { 0.2126 * Float(r) + 0.7152 * Float(g) + 0.0722 * Float(b) }

  public var packed: UInt32 { UInt32(r) << 16 | UInt32(g) << 8 | UInt32(b) }

  public init(packed: UInt32) {
    self.init(UInt8((packed >> 16) & 0xff), UInt8((packed >> 8) & 0xff), UInt8(packed & 0xff))
  }

  public var lab: Lab {
    func lin(_ c: UInt8) -> Double {
      let v = Double(c) / 255
      return v <= 0.04045 ? v / 12.92 : pow((v + 0.055) / 1.055, 2.4)
    }
    let rl = lin(r)
    let gl = lin(g)
    let bl = lin(b)
    // sRGB → XYZ (D65), then normalise by the D65 white point.
    let x = (0.4124564 * rl + 0.3575761 * gl + 0.1804375 * bl) / 0.95047
    let y = (0.2126729 * rl + 0.7151522 * gl + 0.0721750 * bl) / 1.0
    let z = (0.0193339 * rl + 0.1191920 * gl + 0.9503041 * bl) / 1.08883
    func f(_ t: Double) -> Double { t > 216.0 / 24389.0 ? cbrt(t) : (24389.0 / 27.0 * t + 16) / 116 }
    let fx = f(x)
    let fy = f(y)
    let fz = f(z)
    return Lab(l: 116 * fy - 16, a: 500 * (fx - fy), b: 200 * (fy - fz))
  }

  /// Euclidean distance in 8-bit RGB space.
  public func rgbDistance(_ o: RGB) -> Double {
    let dr = Double(r) - Double(o.r)
    let dg = Double(g) - Double(o.g)
    let db = Double(b) - Double(o.b)
    return (dr * dr + dg * dg + db * db).squareRoot()
  }
}

public struct Lab: Sendable, Equatable {
  public var l: Double
  public var a: Double
  public var b: Double
}

/// CIEDE2000 colour difference. Around 1 is the threshold of a visible difference.
public func deltaE2000(_ c1: RGB, _ c2: RGB) -> Double {
  let p = c1.lab
  let q = c2.lab
  let deg = Double.pi / 180
  let c1s = (p.a * p.a + p.b * p.b).squareRoot()
  let c2s = (q.a * q.a + q.b * q.b).squareRoot()
  let cBar = (c1s + c2s) / 2
  let g = 0.5 * (1 - (pow(cBar, 7) / (pow(cBar, 7) + pow(25, 7))).squareRoot())
  let a1 = (1 + g) * p.a
  let a2 = (1 + g) * q.a
  let cp1 = (a1 * a1 + p.b * p.b).squareRoot()
  let cp2 = (a2 * a2 + q.b * q.b).squareRoot()
  func hue(_ b: Double, _ a: Double) -> Double {
    if a == 0 && b == 0 { return 0 }
    let h = atan2(b, a) / deg
    return h < 0 ? h + 360 : h
  }
  let h1 = hue(p.b, a1)
  let h2 = hue(q.b, a2)
  let dL = q.l - p.l
  let dC = cp2 - cp1
  var dh = 0.0
  if cp1 * cp2 != 0 {
    dh = h2 - h1
    if dh > 180 { dh -= 360 } else if dh < -180 { dh += 360 }
  }
  let dH = 2 * (cp1 * cp2).squareRoot() * sin(dh / 2 * deg)
  let lBar = (p.l + q.l) / 2
  let cpBar = (cp1 + cp2) / 2
  var hBar = h1 + h2
  if cp1 * cp2 != 0 {
    if abs(h1 - h2) <= 180 {
      hBar = (h1 + h2) / 2
    } else if h1 + h2 < 360 {
      hBar = (h1 + h2 + 360) / 2
    } else {
      hBar = (h1 + h2 - 360) / 2
    }
  }
  let t =
    1 - 0.17 * cos((hBar - 30) * deg) + 0.24 * cos(2 * hBar * deg)
    + 0.32 * cos((3 * hBar + 6) * deg) - 0.20 * cos((4 * hBar - 63) * deg)
  let dTheta = 30 * exp(-pow((hBar - 275) / 25, 2))
  let rc = 2 * (pow(cpBar, 7) / (pow(cpBar, 7) + pow(25, 7))).squareRoot()
  let sl = 1 + 0.015 * pow(lBar - 50, 2) / (20 + pow(lBar - 50, 2)).squareRoot()
  let sc = 1 + 0.045 * cpBar
  let sh = 1 + 0.015 * cpBar * t
  let rt = -sin(2 * dTheta * deg) * rc
  let tl = dL / sl
  let tc = dC / sc
  let th = dH / sh
  return (tl * tl + tc * tc + th * th + rt * tc * th).squareRoot()
}

public enum ColorStats {
  /// The most frequent exact colour in a region; ties break on the lower packed value so the
  /// result never depends on iteration order.
  public static func mode(_ image: Raster, in rect: PixelRect) -> RGB? {
    let r = rect.clamped(width: image.width, height: image.height)
    guard !r.isEmpty else { return nil }
    var counts: [UInt32: Int] = [:]
    for y in r.y..<(r.y + r.height) {
      for x in r.x..<(r.x + r.width) { counts[image.rgb(x, y).packed, default: 0] += 1 }
    }
    let best = counts.max { a, b in a.value != b.value ? a.value < b.value : a.key > b.key }
    return best.map { RGB(packed: $0.key) }
  }

  /// The colour of glyph stems: the median of the pixels furthest from the background. Text is
  /// antialiased, so only the most extreme pixels carry the full ink colour.
  public static func ink(_ image: Raster, in rect: PixelRect, background: RGB, fraction: Double = 0.05)
    -> RGB?
  {
    let r = rect.clamped(width: image.width, height: image.height)
    guard !r.isEmpty else { return nil }
    var samples: [(Double, RGB)] = []
    for y in r.y..<(r.y + r.height) {
      for x in r.x..<(r.x + r.width) {
        let c = image.rgb(x, y)
        let d = c.rgbDistance(background)
        if d > 24 { samples.append((d, c)) }
      }
    }
    guard !samples.isEmpty else { return nil }
    samples.sort { $0.0 != $1.0 ? $0.0 > $1.0 : $0.1.packed < $1.1.packed }
    let n = max(1, Int(Double(samples.count) * fraction))
    let top = samples.prefix(n).map(\.1)
    func median(_ xs: [UInt8]) -> UInt8 { xs.sorted()[xs.count / 2] }
    return RGB(median(top.map(\.r)), median(top.map(\.g)), median(top.map(\.b)))
  }

  /// Horizontal lines in a region: rows whose colour stays uniform across most of the width and
  /// differs from the surrounding background. Returns each run of such rows.
  public static func horizontalRules(_ image: Raster, in rect: PixelRect, background: RGB)
    -> [(y: Int, thickness: Int, color: RGB)]
  {
    let r = rect.clamped(width: image.width, height: image.height)
    guard !r.isEmpty else { return [] }
    var lineRows: [(Int, RGB)] = []
    for y in r.y..<(r.y + r.height) {
      guard let m = mode(image, in: PixelRect(x: r.x, y: y, width: r.width, height: 1)) else {
        continue
      }
      guard m.rgbDistance(background) > 3 else { continue }
      var same = 0
      for x in r.x..<(r.x + r.width) where image.rgb(x, y) == m { same += 1 }
      if Double(same) >= 0.8 * Double(r.width) { lineRows.append((y, m)) }
    }
    var out: [(y: Int, thickness: Int, color: RGB)] = []
    for (y, c) in lineRows {
      if let last = out.last, last.y + last.thickness == y {
        out[out.count - 1].thickness += 1
      } else {
        out.append((y: y, thickness: 1, color: c))
      }
    }
    return out
  }
}

extension Raster {
  /// The radius of the top-left corner, in pixels, read from transparency. A rounded corner's arc
  /// crosses the diagonal at r(1 − 1/√2) from the corner, so the transparent run along the
  /// diagonal gives the radius. Nil for a square or opaque corner.
  public func cornerRadius() -> Double? {
    var run = 0
    while run < min(width, height) / 2, pixels[(run * width + run) * 4 + 3] < 128 { run += 1 }
    guard run > 0 else { return nil }
    return Double(run) / (1 - 1 / 2.0.squareRoot())
  }
}
