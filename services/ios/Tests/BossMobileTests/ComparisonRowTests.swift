import BossApp
import BossClient
import BossCore
import SwiftUI
import Testing

@testable import BossMobile

/// The rows a person opens to compare a computer, drawn as the Devices page draws them.
@MainActor
@Suite struct ComparisonRowTests {
  /// The words of a row, without its button, in greys.
  @MainActor struct Picture {
    static let width = 230
    let height: Int
    private var greys: [UInt8]

    init(name: String, fingerprint: String = "ROGU-EROG-UERO-GUER", trust: ComputerTrust) throws {
      let device = DeviceList.Device(
        id: "d", kind: .daemon, label: name, cloudID: "c", fingerprint: fingerprint, addedAt: Date(timeIntervalSince1970: 0), trust: trust)
      let row = DevicesPage(model: AppModel()).comparisonRow(device)
      let renderer = ImageRenderer(content: row.frame(width: 370).background(.white).environment(\.colorScheme, .light))
      let drawn = renderer.cgImage
      let image = try #require(drawn)
      let height = image.height
      greys = [UInt8](repeating: 0, count: Self.width * height)
      let isDrawn = greys.withUnsafeMutableBytes { bytes in
        CGContext(
          data: bytes.baseAddress, width: Self.width, height: height, bitsPerComponent: 8, bytesPerRow: Self.width,
          space: CGColorSpaceCreateDeviceGray(), bitmapInfo: CGImageAlphaInfo.none.rawValue
        )?.draw(image, in: CGRect(x: 0, y: 0, width: image.width, height: height)) != nil
      }
      try #require(isDrawn)
      self.height = height
    }

    /// The rows, from the top, where `other` shows something else. Two drawings of one view can
    /// differ by a rounding, which no eye sees.
    func changes(in other: Picture) -> [Int] {
      zip(greys, other.greys).enumerated().filter { abs(Int($1.0) - Int($1.1)) > 8 }.map { $0.offset / Self.width }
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
    "no name moves or covers the fingerprint that heads a row to compare @device-roster.AC535905",
    arguments: names, [ComputerTrust.unconfirmed, .changed])
  func aNameStaysUnderTheFingerprint(_ name: String, _ trust: ComputerTrust) throws {
    let plain = try Picture(name: "delta", trust: trust)
    let heading = try plain.changes(in: Picture(name: "delta", fingerprint: "2SKD-EGZR-YBO6-MFTQ", trust: trust))
    let hostile = try Picture(name: name, trust: trust)
    #expect(try #require(plain.changes(in: hostile).min()) > #require(heading.max()))
    let threeMoreLines = 54
    #expect(hostile.height <= plain.height + threeMoreLines)
  }
}
