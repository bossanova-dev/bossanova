import BossCore
import BossProto
import Connect
import Foundation
import SwiftProtobuf
import Testing

@testable import BossClient

@Suite struct NoteQuotaBackendTests {
  /// The server refuses a note once the hour's writes are spent, and the refusal carries the quota.
  @Test func theFakeRefusesANoteAtTheLimitAndSpendsOneBelowIt() async throws {
    var w = FakeBackend.World()
    w.noteQuotas["o"] = NoteQuota(hourlyLimit: 2, usedCount: 1)
    let fake = FakeBackend(w)
    try await fake.addNote(organizationID: "o", body: "first")
    #expect(try await fake.noteQuota(organizationID: "o").usedCount == 2)
    await #expect(throws: NoteQuotaExceeded(quota: NoteQuota(hourlyLimit: 2, usedCount: 2))) {
      try await fake.addNote(organizationID: "o", body: "second")
    }
    #expect(try await fake.notes(organizationID: "o").count == 1)
  }

  @Test func theCloudReadsTheQuotaFromAResourceExhaustedWritesDetail() throws {
    var quota = Bossanova_V1_OrganizationNoteQuota()
    quota.hourlyLimit = 10
    quota.usedCount = 10
    var detail = Bossanova_V1_OrganizationNoteQuotaExceeded()
    detail.quota = quota
    let payload: Data = try detail.serializedBytes()
    let exhausted = ConnectError(
      code: .resourceExhausted, message: "spent",
      details: [.init(type: Bossanova_V1_OrganizationNoteQuotaExceeded.protoMessageName, payload: payload)])
    #expect(CloudBackend.spentQuota(exhausted) == NoteQuota(hourlyLimit: 10, usedCount: 10))
    #expect(CloudBackend.spentQuota(ConnectError(code: .resourceExhausted, message: "spent")) == nil)
    #expect(CloudBackend.spentQuota(ConnectError(code: .permissionDenied, message: "denied")) == nil)
  }
}
