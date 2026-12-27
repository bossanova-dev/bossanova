import Foundation
import Testing

@testable import BossCore

@Suite struct PlainErrorsTests {
  /// The web's plainErrors.test.ts reads the same table.
  @Test("an error never tells a person to run a command @settings.AC544601 @sessions.AC549301 @settings.AC549701")
  func anErrorNamesNoCommand() throws {
    let url = try #require(Bundle.module.url(forResource: "Fixtures/plain-errors", withExtension: "json"))
    let cases = try JSONDecoder().decode([[String]].self, from: Data(contentsOf: url))
    #expect(!cases.isEmpty)
    for c in cases { #expect(PlainErrors.words(c[0]) == c[1]) }
  }
}
