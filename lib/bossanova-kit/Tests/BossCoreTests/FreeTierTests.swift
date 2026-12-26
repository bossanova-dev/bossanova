import Foundation
import Testing

@testable import BossCore

struct FreeTierTests {
  @Test func refusalIsTheSentenceTheCLIPrints() throws {
    let fixture = URL(fileURLWithPath: #filePath)
      .deletingLastPathComponent().deletingLastPathComponent().deletingLastPathComponent().deletingLastPathComponent()
      .appendingPathComponent("bossalib/contract/cloud/freetier/testdata/refused_message.txt")
    #expect(try FreeTier.refusedMessage(maxMachineCount: 2) == String(contentsOf: fixture, encoding: .utf8))
  }
}
