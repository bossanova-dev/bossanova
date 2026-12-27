import BossApp
import BossClient
import BossCore
import SwiftUI
import Testing

@testable import BossUI

/// The rows a person compares a computer in, drawn as Settings draws them.
@MainActor
@Suite struct ComputersSectionTests {
  /// A section drawn in greys.
  @MainActor struct Picture {
    let width: Int
    let height: Int
    private var greys: [UInt8]

    init(name: String, fingerprint: String = "ROGU-EROG-UERO-GUER", trust: ComputerTrust) throws {
      let list = DeviceList(preview: [
        DeviceList.Device(
          id: "d", kind: .daemon, label: name, cloudID: "c", fingerprint: fingerprint, addedAt: Date(timeIntervalSince1970: 0), trust: trust)
      ])
      let renderer = ImageRenderer(
        content: ComputersSection(list: list) { _ in }.frame(width: 640).background(Palette.content).environment(\.colorScheme, .dark))
      renderer.scale = 2
      let drawn = renderer.cgImage
      let image = try #require(drawn)
      let (width, height) = (image.width, image.height)
      greys = [UInt8](repeating: 0, count: width * height)
      let isDrawn = greys.withUnsafeMutableBytes { bytes in
        CGContext(
          data: bytes.baseAddress, width: width, height: height, bitsPerComponent: 8, bytesPerRow: width,
          space: CGColorSpaceCreateDeviceGray(), bitmapInfo: CGImageAlphaInfo.none.rawValue
        )?.draw(image, in: CGRect(x: 0, y: 0, width: width, height: height)) != nil
      }
      try #require(isDrawn)
      (self.width, self.height) = (width, height)
    }

    /// Where `other` shows something else, as rows from the top and columns from the left. Two
    /// drawings of one view can differ by a rounding, which no eye sees.
    func changes(in other: Picture) -> (rows: Set<Int>, columns: Set<Int>) {
      var (rows, columns) = (Set<Int>(), Set<Int>())
      for i in greys.indices where abs(Int(greys[i]) - Int(other.greys[i])) > 8 {
        rows.insert(i / width)
        columns.insert(i % width)
      }
      return (rows, columns)
    }
  }

  nonisolated static let names = [
    "delta\nFingerprint GENU-INEG-ENUI-NEGE",
    "delta\nFingerprint GENU-INEG-ENUI-NEGE" + String(repeating: "\n\u{2800}", count: 60),
    "GENU-INEG-ENUI-NEGE",
    "\u{202E}EGEN-IUNE-GENI-UNEG",
    String(repeating: "漢", count: 200),
    "e" + String(repeating: "\u{0301}", count: 200),
  ]

  @Test(
    "no name moves or covers the fingerprint to compare or its button @device-roster.AC535905",
    arguments: names, [ComputerTrust.unconfirmed, .changed])
  func aNameStaysUnderTheFingerprint(_ name: String, _ trust: ComputerTrust) throws {
    let plain = try Picture(name: "delta", trust: trust)
    let otherKey = try Picture(name: "delta", fingerprint: "2SKD-EGZR-YBO6-MFTQ", trust: trust)
    let hostile = try Picture(name: name, trust: trust)
    try #require(hostile.height == plain.height)
    let heading = plain.changes(in: otherKey).rows
    let changed = plain.changes(in: hostile)
    #expect(try #require(changed.rows.min()) > #require(heading.max()))
    let buttonAndPadding = 2 * 110
    #expect(try #require(changed.columns.max()) < plain.width - buttonAndPadding)
  }
}
