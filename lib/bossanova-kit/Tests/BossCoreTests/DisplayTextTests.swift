import BossCore
import Foundation
import Testing

/// The cases Go and the web run too (`deviceroster/testdata/display-text.json`).
@Suite struct DisplayTextTests {
  struct Case: Decodable, Sendable, CustomTestStringConvertible {
    let name, value, text, quoted: String
    var testDescription: String { name }
  }
  struct Cases: Decodable { let cases: [Case] }

  static let cases: [Case] = {
    let root = (0..<5).reduce(URL(fileURLWithPath: #filePath)) { url, _ in url.deletingLastPathComponent() }
    let data = try! Data(contentsOf: root.appendingPathComponent("lib/bossalib/contract/cloud/deviceroster/testdata/display-text.json"))
    return try! JSONDecoder().decode(Cases.self, from: data).cases
  }()

  @Test("cleans a name another device or the cloud chose @device-roster.AC535905", arguments: cases)
  func cleansANameFromElsewhere(_ c: Case) {
    #expect(DisplayText.clean(c.value).unicodeScalars.elementsEqual(c.text.unicodeScalars))
    #expect(DisplayText.quoted(c.value).unicodeScalars.elementsEqual(c.quoted.unicodeScalars))
  }
}
