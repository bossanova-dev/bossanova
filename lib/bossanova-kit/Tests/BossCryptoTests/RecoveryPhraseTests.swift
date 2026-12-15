import Foundation
import Testing

@testable import BossCrypto

@Suite struct RecoveryPhraseTests {
  struct Vector: Decodable {
    var seedHex: String
    var phrase: String
  }

  @Test func matchesTheGoInteroperabilityVector() throws {
    let url = URL(fileURLWithPath: #filePath)
      .deletingLastPathComponent().deletingLastPathComponent().deletingLastPathComponent()
      .deletingLastPathComponent().deletingLastPathComponent()
      .appendingPathComponent("lib/bossalib/contract/cloud/deviceroster/testdata/recovery-phrase.json")
    let vector = try JSONDecoder().decode(Vector.self, from: Data(contentsOf: url))
    let seed = Data(stride(from: 0, to: vector.seedHex.count, by: 2).map { i -> UInt8 in
      let start = vector.seedHex.index(vector.seedHex.startIndex, offsetBy: i)
      return UInt8(vector.seedHex[start..<vector.seedHex.index(start, offsetBy: 2)], radix: 16)!
    })
    #expect(try RecoveryPhrase(seed: seed).text == vector.phrase)
  }

  @Test func generatesFourteenGroupsAndConfirmsTheLastOne() throws {
    let phrase = try RecoveryPhrase.generate()
    let groups = phrase.text.split(separator: " ")
    #expect(groups.count == 14)
    #expect(phrase.publicKey.count == 32)
    #expect(phrase.confirms(" \(phrase.lastGroup.lowercased())\n"))
    #expect(!phrase.confirms("WRONG"))
  }
}
