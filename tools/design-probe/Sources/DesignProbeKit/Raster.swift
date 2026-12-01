import CoreGraphics
import Foundation

/// An 8-bit RGBA image in sRGB, top-left origin. Captures are converted to this before any
/// measurement, so every sample reads the same colour space.
public struct Raster: Sendable, Equatable {
  public let width: Int
  public let height: Int
  /// Row-major RGBA bytes, non-premultiplied.
  public var pixels: [UInt8]

  public init(width: Int, height: Int, pixels: [UInt8]) {
    precondition(pixels.count == width * height * 4, "pixel buffer size mismatch")
    self.width = width
    self.height = height
    self.pixels = pixels
  }

  public init(width: Int, height: Int, fill: RGB) {
    self.width = width
    self.height = height
    var buf = [UInt8](repeating: 255, count: width * height * 4)
    for i in stride(from: 0, to: buf.count, by: 4) {
      buf[i] = fill.r
      buf[i + 1] = fill.g
      buf[i + 2] = fill.b
    }
    pixels = buf
  }

  /// Draws `image` into an sRGB bitmap. CoreGraphics colour-matches from the image's own
  /// colour space (a capture's display profile) into sRGB.
  public init?(cgImage image: CGImage) {
    let w = image.width
    let h = image.height
    guard let space = CGColorSpace(name: CGColorSpace.sRGB) else { return nil }
    var buf = [UInt8](repeating: 0, count: w * h * 4)
    let ok = buf.withUnsafeMutableBytes { raw -> Bool in
      guard
        let ctx = CGContext(
          data: raw.baseAddress, width: w, height: h, bitsPerComponent: 8, bytesPerRow: w * 4,
          space: space, bitmapInfo: CGImageAlphaInfo.premultipliedLast.rawValue)
      else { return false }
      ctx.interpolationQuality = .none
      ctx.draw(image, in: CGRect(x: 0, y: 0, width: w, height: h))
      return true
    }
    guard ok else { return nil }
    // Captured windows are opaque; un-premultiply defensively for any translucent edge.
    for i in stride(from: 0, to: buf.count, by: 4) {
      let a = buf[i + 3]
      if a != 0 && a != 255 {
        for c in 0..<3 { buf[i + c] = UInt8(min(255, Int(buf[i + c]) * 255 / Int(a))) }
      }
    }
    self.init(width: w, height: h, pixels: buf)
  }

  @inline(__always) public func rgb(_ x: Int, _ y: Int) -> RGB {
    let i = (y * width + x) * 4
    return RGB(pixels[i], pixels[i + 1], pixels[i + 2])
  }

  @inline(__always) public mutating func set(_ x: Int, _ y: Int, _ c: RGB) {
    let i = (y * width + x) * 4
    pixels[i] = c.r
    pixels[i + 1] = c.g
    pixels[i + 2] = c.b
    pixels[i + 3] = 255
  }

  public func crop(_ r: PixelRect) -> Raster {
    let c = r.clamped(width: width, height: height)
    var out = [UInt8](repeating: 0, count: max(0, c.width * c.height * 4))
    for y in 0..<c.height {
      let src = ((c.y + y) * width + c.x) * 4
      let dst = y * c.width * 4
      out.replaceSubrange(dst..<(dst + c.width * 4), with: pixels[src..<(src + c.width * 4)])
    }
    return Raster(width: c.width, height: c.height, pixels: out)
  }

  public func cgImage() -> CGImage? {
    guard let space = CGColorSpace(name: CGColorSpace.sRGB) else { return nil }
    let data = Data(pixels) as CFData
    guard let provider = CGDataProvider(data: data) else { return nil }
    return CGImage(
      width: width, height: height, bitsPerComponent: 8, bitsPerPixel: 32,
      bytesPerRow: width * 4, space: space,
      bitmapInfo: CGBitmapInfo(rawValue: CGImageAlphaInfo.last.rawValue), provider: provider,
      decode: nil, shouldInterpolate: false, intent: .defaultIntent)
  }

  /// Luma, downsampled by an integer factor with box filtering. Motion analysis compares these
  /// small frames rather than full captures.
  public func lumaThumbnail(factor: Int) -> LumaFrame {
    let f = max(1, factor)
    let w = width / f
    let h = height / f
    var out = [Float](repeating: 0, count: w * h)
    let norm = Float(f * f)
    for ty in 0..<h {
      for tx in 0..<w {
        var sum: Float = 0
        for dy in 0..<f {
          for dx in 0..<f {
            sum += rgb(tx * f + dx, ty * f + dy).luma
          }
        }
        out[ty * w + tx] = sum / norm
      }
    }
    return LumaFrame(width: w, height: h, values: out)
  }
}

/// A rectangle in capture pixels.
public struct PixelRect: Sendable, Equatable, Hashable, Codable {
  public var x: Int
  public var y: Int
  public var width: Int
  public var height: Int

  public init(x: Int, y: Int, width: Int, height: Int) {
    self.x = x
    self.y = y
    self.width = width
    self.height = height
  }

  public func clamped(width w: Int, height h: Int) -> PixelRect {
    let x0 = min(max(0, x), w)
    let y0 = min(max(0, y), h)
    let x1 = min(max(0, x + width), w)
    let y1 = min(max(0, y + height), h)
    return PixelRect(x: x0, y: y0, width: max(0, x1 - x0), height: max(0, y1 - y0))
  }

  public func insetBy(_ d: Int) -> PixelRect {
    PixelRect(x: x + d, y: y + d, width: width - 2 * d, height: height - 2 * d)
  }

  public var isEmpty: Bool { width <= 0 || height <= 0 }
}

/// A greyscale frame used for motion analysis.
public struct LumaFrame: Sendable, Equatable {
  public let width: Int
  public let height: Int
  public let values: [Float]

  public init(width: Int, height: Int, values: [Float]) {
    self.width = width
    self.height = height
    self.values = values
  }

  /// Mean absolute difference, 0…255.
  public func distance(to other: LumaFrame) -> Double {
    precondition(width == other.width && height == other.height, "frame size mismatch")
    guard !values.isEmpty else { return 0 }
    var sum: Double = 0
    for i in 0..<values.count { sum += Double(abs(values[i] - other.values[i])) }
    return sum / Double(values.count)
  }

  /// Mean of each row (a vertical profile) or each column (a horizontal profile).
  public func profile(alongY: Bool) -> [Double] {
    if alongY {
      return (0..<height).map { y in
        var s: Double = 0
        for x in 0..<width { s += Double(values[y * width + x]) }
        return s / Double(max(1, width))
      }
    }
    return (0..<width).map { x in
      var s: Double = 0
      for y in 0..<height { s += Double(values[y * width + x]) }
      return s / Double(max(1, height))
    }
  }
}

extension LumaFrame {
  /// The part of the frame inside `r`, clamped to the frame.
  public func crop(_ r: PixelRect) -> LumaFrame {
    let c = r.clamped(width: width, height: height)
    var out = [Float]()
    out.reserveCapacity(c.width * c.height)
    for y in c.y..<(c.y + c.height) {
      out.append(contentsOf: values[(y * width + c.x)..<(y * width + c.x + c.width)])
    }
    return LumaFrame(width: c.width, height: c.height, values: out)
  }
}

/// Snaps a measured frame interval to the nearest display rate, so a recording's jitter never
/// reaches the spec.
public func standardFrameInterval(measured: Double) -> Double {
  let rates: [Double] = [60, 120]
  let fps = 1 / max(measured, 1e-6)
  let best = rates.min { abs($0 - fps) < abs($1 - fps) } ?? 60
  return 1 / best
}
