import CoreGraphics
import Foundation
import Testing

@testable import BossClient
@testable import BossMobile

@Suite struct SentPicturesTests {
  static func file(_ name: String, url: URL?, size: CGSize?) -> ShownFile {
    ShownFile(id: name, name: name, fileExtension: "", isPicture: size != nil, url: url, size: size)
  }

  @Test("only pictures on this phone open in the viewer @chat.AC544503") @MainActor func onlyPicturesOnThisPhoneOpenInTheViewer() {
    let here = URL(fileURLWithPath: "/tmp/one.png")
    let files = [
      Self.file("one.png", url: here, size: CGSize(width: 4, height: 3)),
      Self.file("rates.csv", url: URL(fileURLWithPath: "/tmp/rates.csv"), size: nil),
      Self.file("elsewhere.png", url: nil, size: CGSize(width: 4, height: 3)),
    ]
    #expect(files.compactMap(SentFilesView.picture) == [.init(id: "one.png", url: here, name: "one.png")])
  }
}
