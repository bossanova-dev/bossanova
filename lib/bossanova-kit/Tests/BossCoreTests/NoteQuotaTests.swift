import Foundation
import Testing

@testable import BossCore

// The web's quota wording (services/web/src/features/notes/lib/organizationNotes.test.ts).
@Suite struct NoteQuotaTests {
  @Test func theLedeSaysHowManyOfTheHoursWritesAreUsed() {
    #expect(NoteQuota(hourlyLimit: 1000, usedCount: 0).usage == "0 of 1000 note writes used this hour.")
  }

  @Test func aRefusedWriteNamesTheResetTimeWhenTheQuotaCarriesOne() throws {
    let resets = try #require(ISO8601DateFormatter().date(from: "2026-11-19T15:00:00Z"))
    let utc = try #require(TimeZone(identifier: "UTC"))
    #expect(
      NoteQuota(hourlyLimit: 10, usedCount: 10, resetsAt: resets).exhaustedMessage(timeZone: utc)
        == "10 of 10 note writes used this hour. The limit resets at 15:00.")
    #expect(NoteQuota(hourlyLimit: 10, usedCount: 10).exhaustedMessage() == "10 of 10 note writes used this hour.")
  }

  @Test func theQuotaIsSpentOnlyAtItsLimit() {
    #expect(!NoteQuota(hourlyLimit: 10, usedCount: 9).isSpent)
    #expect(NoteQuota(hourlyLimit: 10, usedCount: 10).isSpent)
  }
}
