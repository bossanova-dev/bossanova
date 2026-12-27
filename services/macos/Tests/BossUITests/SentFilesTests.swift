import AppKit
import SwiftUI
import Testing

@testable import BossClient
@testable import BossUI

/// Files another device sent, under the message they went with.
@MainActor @Suite struct SentFilesTests {
  func file(_ name: String, isPicture: Bool, _ arrival: ReceivedFiles.Arrival) -> ShownFile {
    ShownFile(
      id: name, name: name, fileExtension: "", isPicture: isPicture, url: nil, size: nil, recordedName: name, arrival: arrival)
  }

  @Test("A picture from another device is asked for as it shows, and any other file waits for a click @chat.AC545303")
  func aPictureComesByItself() async throws {
    let window = OffscreenWindow(width: 400, height: 400)
    var asked: [String] = []
    let files = [file("upload-1.png", isPicture: true, .offered(bytes: nil)), file("upload-2.csv", isPicture: false, .offered(bytes: nil))]
    window.contentView = NSHostingView(
      rootView: SentFilesView(files: files).environment(\.bringFile) { file, isAsked in asked.append("\(file.name) \(isAsked)") })
    defer { window.close() }
    window.orderFront(nil)
    for _ in 0..<100 where asked.isEmpty { try await Task.sleep(for: .milliseconds(20)) }
    #expect(asked == ["upload-1.png false"])
  }

  @Test("A picture that is gone is a card that says so, with nothing to click @chat.AC545304")
  func aPictureThatIsGoneSaysSo() {
    let gone = file("upload-1.png", isPicture: true, .gone)
    #expect(!SentFilesView.isTile(gone))
    #expect(!SentFilesView.canBring(gone))
    #expect(FileCard(file: gone).detail == "No longer on the computer")
  }
}
