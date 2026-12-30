import Foundation
import ImageIO
import Testing
import UIKit
import UniformTypeIdentifiers

@testable import BossMobile

/// A Live Photo came as a folder and was refused as an empty file, and agents cannot open HEIC.
@Test func aLivePhotoIsSentAsItsPictureInAFormatAgentsOpen() throws {
  let folder = URL.temporaryDirectory.appending(path: "\(UUID().uuidString)/IMG_8977.pvt")
  try FileManager.default.createDirectory(at: folder, withIntermediateDirectories: true)
  let photo = UIGraphicsImageRenderer(size: .init(width: 40, height: 30)).image { $0.fill(.init(x: 0, y: 0, width: 40, height: 30)) }
  try #require(photo.heicData()).write(to: folder.appending(path: "IMG_8977.HEIC"))
  try Data("video".utf8).write(to: folder.appending(path: "IMG_8977.MOV"))

  let kept = try #require(PickedFile.keep(folder))
  #expect(kept.lastPathComponent == "IMG_8977.jpg")
  let source = try #require(CGImageSourceCreateWithURL(kept as CFURL, nil))
  #expect(CGImageSourceGetType(source) as String? == UTType.jpeg.identifier)

  let screenshot = folder.deletingLastPathComponent().appending(path: "IMG_8978.PNG")
  try #require(photo.pngData()).write(to: screenshot)
  let same = try #require(PickedFile.keep(screenshot))
  #expect(same.lastPathComponent == "IMG_8978.PNG")
  #expect(try Data(contentsOf: same) == Data(contentsOf: screenshot))
}
