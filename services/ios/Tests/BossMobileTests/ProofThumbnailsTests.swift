import CoreGraphics
import Foundation
import Testing
import UIKit

@testable import BossApp
@testable import BossCore

@MainActor @Suite struct ProofThumbnailsTests {
  let directory = FileManager.default.temporaryDirectory.appending(path: UUID().uuidString)

  func session(digest: String = "d1") -> Session {
    var s = Session(id: "s1", title: "A merge")
    s.prProofURL = "https://proof.example/p/1"
    s.prProofDigest = digest
    return s
  }

  func jpeg() -> Data {
    UIGraphicsImageRenderer(size: CGSize(width: 200, height: 100)).jpegData(withCompressionQuality: 0.8) { $0.fill(CGRect(x: 0, y: 0, width: 200, height: 100)) }
  }

  func settle(_ done: () -> Bool) async {
    for _ in 0..<200 where !done() { try? await Task.sleep(for: .milliseconds(10)) }
  }

  @Test func aPageIsReadOnceAndItsPictureIsThereOnTheNextLaunch() async {
    let picture = jpeg()
    var reads = 0
    let first = ProofThumbnails(directory: directory) { _ in reads += 1; return .picture(picture) }
    first.want(session()) { URL(string: $0.prProofURL) }
    await settle { first.picture(for: session()) != nil }
    #expect(first.picture(for: session()) != nil)

    let second = ProofThumbnails(directory: directory) { _ in reads += 1; return .none }
    second.want(session()) { URL(string: $0.prProofURL) }
    #expect(second.picture(for: session()) != nil)
    #expect(reads == 1)
    // A new proof is a new page.
    #expect(second.picture(for: session(digest: "d2")) == nil)
  }

  @Test func signingOutForgetsEveryPicture() async {
    let picture = jpeg()
    let thumbnails = ProofThumbnails(directory: directory) { _ in .picture(picture) }
    thumbnails.want(session()) { URL(string: $0.prProofURL) }
    await settle { thumbnails.picture(for: session()) != nil }
    thumbnails.clear()
    #expect(thumbnails.picture(for: session()) == nil)
    #expect(!FileManager.default.fileExists(atPath: directory.path))
  }
}
