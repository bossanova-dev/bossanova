import AppKit
import CoreText
import DesignProbeKit
import Foundation
import ImageIO
import UniformTypeIdentifiers

/// Annotated pages for a person to check the measurements by eye. Written to the scratch
/// directory only: they contain captures of the measured app and its user's data.
@MainActor
final class ContactSheet {
  let dir: URL
  private var pages: [(title: String, file: String)] = []
  private var swatches: [(appearance: String, role: String, hex: String)] = []
  private var fonts: [(appearance: String, role: String, font: FontSpec)] = []

  init(dir: URL) {
    self.dir = dir
    try? FileManager.default.removeItem(at: dir)
    try? FileManager.default.createDirectory(at: dir, withIntermediateDirectories: true)
  }

  static let palette: [CGColor] = [
    (0.94, 0.27, 0.27), (0.13, 0.59, 0.95), (0.20, 0.73, 0.35), (0.96, 0.62, 0.04),
    (0.61, 0.35, 0.95), (0.93, 0.29, 0.60), (0.08, 0.72, 0.72), (0.55, 0.55, 0.55),
  ].map { CGColor(srgbRed: $0.0, green: $0.1, blue: $0.2, alpha: 1) }

  private func context(_ w: Int, _ h: Int) -> CGContext? {
    CGContext(
      data: nil, width: w, height: h, bitsPerComponent: 8, bytesPerRow: 0,
      space: CGColorSpace(name: CGColorSpace.sRGB)!, bitmapInfo: CGImageAlphaInfo.premultipliedLast.rawValue)
  }

  /// Draws text with its top-left at (x, y) in a top-left coordinate space of height `h`.
  private func text(_ ctx: CGContext, _ s: String, x: Double, y: Double, h: Int, size: Double = 22,
                    color: CGColor = CGColor(gray: 0.1, alpha: 1), background: CGColor? = nil)
  {
    let font = NSFont.monospacedSystemFont(ofSize: size, weight: .medium)
    let attrs: [NSAttributedString.Key: Any] = [.font: font, .foregroundColor: NSColor(cgColor: color)!]
    let line = CTLineCreateWithAttributedString(NSAttributedString(string: s, attributes: attrs))
    let bounds = CTLineGetImageBounds(line, ctx)
    let baseline = Double(h) - y - size
    if let background {
      ctx.setFillColor(background)
      ctx.fill(CGRect(x: x - 4, y: baseline - size * 0.3, width: bounds.width + 8, height: size * 1.35))
    }
    ctx.textPosition = CGPoint(x: x, y: baseline)
    CTLineDraw(line, ctx)
  }

  private func save(_ ctx: CGContext, title: String) {
    guard let img = ctx.makeImage() else { return }
    let name = String(format: "%03d.png", pages.count)
    let url = dir.appendingPathComponent(name)
    if let d = CGImageDestinationCreateWithURL(url as CFURL, UTType.png.identifier as CFString, 1, nil) {
      CGImageDestinationAddImage(d, img, nil)
      CGImageDestinationFinalize(d)
    }
    pages.append((title, name))
  }

  private func draw(_ ctx: CGContext, _ r: Raster, x: Double, y: Double, h: Int, scale: Double = 1) {
    guard let img = r.cgImage() else { return }
    let w = Double(r.width) * scale
    let hh = Double(r.height) * scale
    ctx.draw(img, in: CGRect(x: x, y: Double(h) - y - hh, width: w, height: hh))
  }

  func addView(title: String, capture cap: Probe.ViewCapture) {
    let panel = 760
    let w = cap.image.width + panel
    let h = max(cap.image.height, 400)
    guard let ctx = context(w, h) else { return }
    ctx.setFillColor(CGColor(gray: 1, alpha: 1))
    ctx.fill(CGRect(x: 0, y: 0, width: w, height: h))
    draw(ctx, cap.image, x: 0, y: 0, h: h)
    var legendY = 20.0
    for (n, kind) in cap.elements.keys.sorted().enumerated() {
      let color = Self.palette[n % Self.palette.count]
      ctx.setStrokeColor(color)
      ctx.setLineWidth(2)
      for el in cap.elements[kind] ?? [] {
        let p = el.frame.pixels(scale: cap.scale)
        ctx.stroke(CGRect(x: Double(p.x) + 1, y: Double(h - p.y - p.height) + 1, width: Double(p.width) - 2, height: Double(p.height) - 2))
      }
      if let first = cap.elements[kind]?.first {
        let p = first.frame.pixels(scale: cap.scale)
        text(ctx, kind, x: Double(p.x) + 6, y: Double(p.y) + 4, h: h, size: 16, color: CGColor(gray: 1, alpha: 1), background: color)
      }
      let s = ElementStats.of(cap.elements[kind] ?? [])
      text(ctx, kind, x: Double(cap.image.width) + 24, y: legendY, h: h, size: 22, color: color)
      legendY += 30
      for line in [
        "w \(s.widths.map(fmt).joined(separator: " "))",
        "h \(s.heights.map(fmt).joined(separator: " "))",
        "x \(s.xs.map(fmt).joined(separator: " "))",
        "gap \(s.gaps.map(fmt).joined(separator: " "))",
      ] {
        text(ctx, "  " + String(line.prefix(52)), x: Double(cap.image.width) + 24, y: legendY, h: h, size: 18)
        legendY += 24
      }
      legendY += 8
    }
    text(ctx, title, x: Double(cap.image.width) + 24, y: Double(h) - 40, h: h, size: 22)
    save(ctx, title: title)
  }

  func addSurface(title: String, image: Raster) {
    let w = max(image.width + 80, 800)
    let h = image.height + 120
    guard let ctx = context(w, h) else { return }
    ctx.setFillColor(CGColor(gray: 0.5, alpha: 1))
    ctx.fill(CGRect(x: 0, y: 0, width: w, height: h))
    draw(ctx, image, x: 40, y: 80, h: h)
    text(ctx, title, x: 40, y: 24, h: h, size: 24, color: CGColor(gray: 1, alpha: 1))
    save(ctx, title: title)
  }

  func addSwatch(appearance: String, role: String, hex: String) {
    swatches.append((appearance, role, hex))
  }

  func addFont(appearance: String, role: String, font: FontSpec) {
    fonts.append((appearance, role, font))
  }

  /// The capture above its best rendering, so a person can see the match.
  func addFontSample(appearance: String, role: String, crop: Raster, match: FontMatch, text t: String) {
    let render = FontRenderer.render(t, match.candidate, scale: Double(crop.height) > 0 ? 2 : 2, smoothing: false)
    let w = max(crop.width, render.width) + 40
    let h = crop.height + render.height + 100
    guard let ctx = context(w, h) else { return }
    ctx.setFillColor(CGColor(gray: 1, alpha: 1))
    ctx.fill(CGRect(x: 0, y: 0, width: w, height: h))
    draw(ctx, crop, x: 20, y: 50, h: h)
    var px = [UInt8](repeating: 255, count: render.width * render.height * 4)
    for i in 0..<render.values.count {
      let v = UInt8(255 - min(255, Int(render.values[i] * 255)))
      px[i * 4] = v
      px[i * 4 + 1] = v
      px[i * 4 + 2] = v
    }
    draw(ctx, Raster(width: render.width, height: render.height, pixels: px), x: 20, y: Double(60 + crop.height), h: h)
    let c = match.candidate
    let label = "\(appearance) · \(role): \(c.design) \(fmt(c.size))pt \(c.weight) tracking \(fmt(c.tracking)) · diff \(String(format: "%.3f", match.score))"
    text(ctx, label, x: 20, y: 12, h: h, size: 18)
    save(ctx, title: "font \(appearance) \(role)")
  }

  func addMotion(id: String, frames: [Recorder.Frame], analysis m: MotionAnalysis, actionTime: Double) {
    let moving = frames.filter { $0.time >= actionTime - 0.05 }
    let picks = stride(from: 0, to: moving.count, by: max(1, moving.count / 8)).prefix(8).map { moving[$0] }
    guard let first = picks.first else { return }
    let tw = first.thumb.width
    let th = first.thumb.height
    let plotH = 360
    let w = max(tw * min(4, picks.count) + 100, 900)
    let rows = (picks.count + 3) / 4
    let h = rows * (th + 40) + plotH + 120
    guard let ctx = context(w, h) else { return }
    ctx.setFillColor(CGColor(gray: 1, alpha: 1))
    ctx.fill(CGRect(x: 0, y: 0, width: w, height: h))
    text(ctx, "motion · \(id) · \(Int((m.duration * 1000).rounded())) ms", x: 20, y: 16, h: h, size: 22)
    for (i, f) in picks.enumerated() {
      let x = 20 + Double(i % 4) * Double(tw + 20)
      let y = 60 + Double(i / 4) * Double(th + 40)
      draw(ctx, f.thumb, x: x, y: y, h: h)
      text(ctx, "+\(Int(((f.time - actionTime) * 1000).rounded())) ms", x: x, y: y + Double(th) + 4, h: h, size: 16)
    }
    // Progress against normalised time, with the fitted curve.
    let ox = 60.0
    let oy = Double(h) - 40
    let pw = Double(w) - 120
    let ph = Double(plotH) - 40
    ctx.setStrokeColor(CGColor(gray: 0.7, alpha: 1))
    ctx.stroke(CGRect(x: ox, y: 40, width: pw, height: ph))
    let fit = Bezier.fit(m.samples)
    ctx.setStrokeColor(Self.palette[1])
    ctx.setLineWidth(3)
    ctx.move(to: CGPoint(x: ox, y: 40))
    for i in 1...100 {
      let t = Double(i) / 100
      ctx.addLine(to: CGPoint(x: ox + t * pw, y: 40 + fit.value(at: t) * ph))
    }
    ctx.strokePath()
    ctx.setFillColor(Self.palette[0])
    for s in m.samples {
      ctx.fillEllipse(in: CGRect(x: ox + s.t * pw - 5, y: 40 + s.p * ph - 5, width: 10, height: 10))
    }
    _ = oy
    save(ctx, title: "motion \(id)")
  }

  private func fmt(_ v: Double) -> String {
    v == v.rounded() ? String(Int(v)) : String(v)
  }

  /// A page of colour swatches and matched fonts, then an index page linking every page.
  func write(report: [String]) throws {
    if !swatches.isEmpty || !fonts.isEmpty {
      let h = 120 + (swatches.count + fonts.count) * 56
      let w = 1100
      if let ctx = context(w, h) {
        ctx.setFillColor(CGColor(gray: 1, alpha: 1))
        ctx.fill(CGRect(x: 0, y: 0, width: w, height: h))
        var y = 30.0
        for s in swatches {
          if let c = RGB(hex: s.hex) {
            ctx.setFillColor(CGColor(srgbRed: Double(c.r) / 255, green: Double(c.g) / 255, blue: Double(c.b) / 255, alpha: 1))
            ctx.fill(CGRect(x: 30, y: Double(h) - y - 44, width: 120, height: 44))
            ctx.setStrokeColor(CGColor(gray: 0.6, alpha: 1))
            ctx.stroke(CGRect(x: 30, y: Double(h) - y - 44, width: 120, height: 44))
          }
          text(ctx, "\(s.appearance) · \(s.role)  \(s.hex)", x: 170, y: y + 8, h: h)
          y += 56
        }
        for f in fonts {
          text(ctx, "\(f.appearance) · \(f.role): \(f.font.design) \(fmt(f.font.size))pt \(f.font.weight) tracking \(fmt(f.font.tracking))", x: 30, y: y + 8, h: h)
          y += 56
        }
        save(ctx, title: "colours and fonts")
      }
    }
    var html = "<!doctype html><meta charset=utf-8><title>design-probe contact sheet</title>"
    html += "<style>body{font:14px -apple-system;margin:24px;background:#eee}img{max-width:100%;border:1px solid #ccc;background:#fff}h2{margin-top:40px}</style>"
    if !report.isEmpty {
      html += "<h2>Notes</h2><ul>" + report.map { "<li>\(escape($0))</li>" }.joined() + "</ul>"
    }
    for p in pages { html += "<h2>\(escape(p.title))</h2><img src=\"\(p.file)\">" }
    try html.write(to: dir.appendingPathComponent("index.html"), atomically: true, encoding: .utf8)
  }

  private func escape(_ s: String) -> String {
    s.replacingOccurrences(of: "&", with: "&amp;").replacingOccurrences(of: "<", with: "&lt;")
  }
}
