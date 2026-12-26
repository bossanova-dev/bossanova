import AppKit
import Testing

@testable import BossApp
@testable import BossUI

/// Each app icon draws the mark in its colours: its ground at the tile's edge, its mark in the
/// "b"'s stem.
@MainActor
@Suite struct AppIconTests {
  func color(_ image: NSImage, x: Double, y: Double) -> (Int, Int, Int) {
    let rep = NSBitmapImageRep(data: image.tiffRepresentation!)!
    let c = rep.colorAt(x: Int(x * Double(rep.pixelsWide)), y: Int(y * Double(rep.pixelsHigh)))!.usingColorSpace(.sRGB)!
    return (Int(c.redComponent * 255), Int(c.greenComponent * 255), Int(c.blueComponent * 255))
  }

  func near(_ a: (Int, Int, Int), _ hex: Int) -> Bool {
    let b = ((hex >> 16) & 0xFF, (hex >> 8) & 0xFF, hex & 0xFF)
    return abs(a.0 - b.0) < 24 && abs(a.1 - b.1) < 24 && abs(a.2 - b.2) < 24
  }

  @Test(arguments: [
    (AppIcon.classic, 0x1A9FFF, 0xFFFFFF), (.onBlack, 0x000000, 0x1A9FFF), (.onWhite, 0xFFFFFF, 0x1A9FFF),
    (.blackMark, 0x1A9FFF, 0x000000),
  ])
  func drawsItsGroundAndMark(icon: AppIcon, ground: Int, mark: Int) throws {
    let image = try #require(AppIcon.image(icon, side: 256))
    // Inside the tile, clear of the "b": near the tile's left edge, halfway down.
    #expect(near(color(image, x: 0.16, y: 0.5), ground), "\(icon) ground")
    // The "b"'s stem: a fifth of the way across the tile's mark area, halfway down.
    #expect(near(color(image, x: 0.36, y: 0.5), mark), "\(icon) mark")
  }
}
