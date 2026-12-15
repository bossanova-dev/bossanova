import BossCrypto
import BossProto
import Foundation
import Synchronization
import Testing

@testable import BossClient

@Suite struct RosterReaderTests {
  private struct Vectors: Decodable {
    struct RecordVector: Decodable {
      var entry: String
      var signature: String
    }

    struct HeadVector: Decodable {
      var seq: UInt64
      var hash: String
    }

    struct VerifyCaseVector: Decodable {
      var name: String
      var userScope: String
      var records: [RecordVector]
      var expectedHead: HeadVector?
    }

    var verifyCases: [VerifyCaseVector]
  }

  private static func hex(_ s: String) -> Data {
    var d = Data()
    d.reserveCapacity(s.count / 2)
    var i = s.startIndex
    while i < s.endIndex {
      let j = s.index(i, offsetBy: 2)
      d.append(UInt8(s[i..<j], radix: 16)!)
      i = j
    }
    return d
  }

  private static let vectors: Vectors = {
    let url = URL(fileURLWithPath: #filePath)
      .deletingLastPathComponent().deletingLastPathComponent().deletingLastPathComponent()
      .deletingLastPathComponent().deletingLastPathComponent()
      .appendingPathComponent("lib/bossalib/contract/cloud/deviceroster/testdata/vectors.json")
    let data = try! Data(contentsOf: url)
    return try! JSONDecoder().decode(Vectors.self, from: data)
  }()

  private static func verifyCase(_ name: String) throws -> (records: [RosterRecord], head: RosterHead?) {
    let found = try #require(vectors.verifyCases.first { $0.name == name })
    let records = found.records.map { RosterRecord(entry: hex($0.entry), signature: hex($0.signature)) }
    let head = found.expectedHead.map { RosterHead(seq: $0.seq, hash: hex($0.hash)) }
    return (records, head)
  }

  private static func makeTempDir() throws -> URL {
    let dir = FileManager.default.temporaryDirectory
      .appendingPathComponent("boss-roster-tests-\(UUID().uuidString)", isDirectory: true)
    try FileManager.default.createDirectory(at: dir, withIntermediateDirectories: true)
    return dir
  }

  @Test func firstReadPersistsChainAndSecondReadListsSinceNine() async throws {
    let dir = try Self.makeTempDir()
    defer { try? FileManager.default.removeItem(at: dir) }

    let (records, maybeHead) = try Self.verifyCase("valid_full_lifecycle")
    let fullHead = try #require(maybeHead)
    #expect(records.count == 9)
    #expect(fullHead.seq == 8)

    let store = RosterStore(directory: dir, environment: .production)
    let seenSince = Mutex<[UInt64]>([])
    let reader = RosterReader(store: store) { sinceSeq in
      let callIndex = seenSince.withLock { calls in
        calls.append(sinceSeq)
        return calls.count
      }
      if callIndex == 1 {
        return RosterPage(entries: records, head: fullHead)
      }
      return RosterPage(entries: [], head: fullHead)
    }

    let first = try await reader.refresh(userSubject: "user_workos_01")
    guard case .verified(let firstRoster) = first else {
      Issue.record("Expected verified roster on first read, got \(first)")
      return
    }
    #expect(firstRoster.head == fullHead)
    #expect(firstRoster.userScope == "user_vec_01")

    let reloaded = try #require(try RosterStore(directory: dir, environment: .production).load(userSubject: "user_workos_01"))
    #expect(reloaded.roster.head == fullHead)
    #expect(reloaded.records == records)

    let second = try await reader.refresh(userSubject: "user_workos_01")
    guard case .verified(let secondRoster) = second else {
      Issue.record("Expected verified roster on second read, got \(second)")
      return
    }
    #expect(secondRoster.head == fullHead)
    #expect(seenSince.withLock { $0 } == [0, 9])
  }

  @Test func incrementalReadAppendsServedEntries() async throws {
    let dir = try Self.makeTempDir()
    defer { try? FileManager.default.removeItem(at: dir) }

    let (records, maybeHead) = try Self.verifyCase("valid_full_lifecycle")
    let fullHead = try #require(maybeHead)
    let store = RosterStore(directory: dir, environment: .production)

    let saved = try store.accept(userSubject: "user_workos_01", records: Array(records.prefix(4)))
    #expect(saved.roster.head.seq == 3)

    let seenSince = Mutex<[UInt64]>([])
    let reader = RosterReader(store: store) { sinceSeq in
      seenSince.withLock { $0.append(sinceSeq) }
      return RosterPage(entries: Array(records.dropFirst(4)), head: fullHead)
    }

    let result = try await reader.refresh(userSubject: "user_workos_01")
    guard case .verified(let roster) = result else {
      Issue.record("Expected verified roster on incremental read, got \(result)")
      return
    }
    #expect(seenSince.withLock { $0 } == [4])
    #expect(roster.head == fullHead)
    let persisted = try #require(try store.load(userSubject: "user_workos_01"))
    #expect(persisted.records == records)
    #expect(persisted.roster.head == fullHead)
  }

  @Test func readerRefusesRollbackAndStaleHeadWithoutOverwritingStoredFile() async throws {
    let dir = try Self.makeTempDir()
    defer { try? FileManager.default.removeItem(at: dir) }

    let (records, _) = try Self.verifyCase("valid_full_lifecycle")
    let store = RosterStore(directory: dir, environment: .production)
    let subject = "user_workos_01"
    _ = try store.accept(userSubject: subject, records: records)

    let fileURL = store.fileURL(for: subject)
    let beforeBytes = try Data(contentsOf: fileURL)

    let noHeadReader = RosterReader(store: store) { _ in
      RosterPage(entries: [], head: nil)
    }
    await #expect(throws: RosterError.rollback) {
      try await noHeadReader.refresh(userSubject: subject)
    }
    #expect(try Data(contentsOf: fileURL) == beforeBytes)

    let seq1Head = RosterHead(seq: 1, hash: DeviceRoster.entryHash(records[1].entry))
    let staleHeadReader = RosterReader(store: store) { _ in
      RosterPage(entries: [], head: seq1Head)
    }
    await #expect(throws: RosterError.headMismatch) {
      try await staleHeadReader.refresh(userSubject: subject)
    }
    #expect(try Data(contentsOf: fileURL) == beforeBytes)
  }

  @Test func storeRefusesRollbackAndForkWithoutOverwritingStoredFile() throws {
    let dir = try Self.makeTempDir()
    defer { try? FileManager.default.removeItem(at: dir) }

    let (records, _) = try Self.verifyCase("valid_full_lifecycle")
    let (forkRecords, _) = try Self.verifyCase("reject_fork_at_pinned_head")
    let store = RosterStore(directory: dir, environment: .production)

    let subjectA = "user_rollback"
    _ = try store.accept(userSubject: subjectA, records: records)
    let urlA = store.fileURL(for: subjectA)
    let beforeA = try Data(contentsOf: urlA)
    #expect(throws: RosterError.rollback) {
      try store.accept(userSubject: subjectA, records: Array(records.prefix(2)))
    }
    #expect(try Data(contentsOf: urlA) == beforeA)

    let subjectB = "user_fork"
    _ = try store.accept(userSubject: subjectB, records: Array(records.prefix(2)))
    let urlB = store.fileURL(for: subjectB)
    let beforeB = try Data(contentsOf: urlB)
    #expect(throws: RosterError.rollback) {
      try store.accept(userSubject: subjectB, records: forkRecords)
    }
    #expect(try Data(contentsOf: urlB) == beforeB)
  }

  @Test func servedHeadMismatchThrowsWithoutWritingOrOverwritingFile() async throws {
    let dir = try Self.makeTempDir()
    defer { try? FileManager.default.removeItem(at: dir) }

    let (records, maybeHead) = try Self.verifyCase("valid_full_lifecycle")
    let fullHead = try #require(maybeHead)
    var wrongHash = fullHead.hash
    wrongHash[0] ^= 0xff
    let wrongHead = RosterHead(seq: fullHead.seq, hash: wrongHash)

    let store = RosterStore(directory: dir, environment: .production)

    let subjectFresh = "user_fresh_mismatch"
    let freshReader = RosterReader(store: store) { _ in
      RosterPage(entries: records, head: wrongHead)
    }
    await #expect(throws: RosterError.headMismatch) {
      try await freshReader.refresh(userSubject: subjectFresh)
    }
    #expect(!FileManager.default.fileExists(atPath: store.fileURL(for: subjectFresh).path))
    #expect(try store.load(userSubject: subjectFresh) == nil)

    let subjectInc = "user_incremental_mismatch"
    _ = try store.accept(userSubject: subjectInc, records: Array(records.prefix(4)))
    let urlInc = store.fileURL(for: subjectInc)
    let beforeInc = try Data(contentsOf: urlInc)
    let incReader = RosterReader(store: store) { _ in
      RosterPage(entries: Array(records.dropFirst(4)), head: wrongHead)
    }
    await #expect(throws: RosterError.headMismatch) {
      try await incReader.refresh(userSubject: subjectInc)
    }
    #expect(try Data(contentsOf: urlInc) == beforeInc)
  }

  @Test func noHeadWithNothingSavedReturnsEmptyOrThrowsOnStrayEntries() async throws {
    let dir = try Self.makeTempDir()
    defer { try? FileManager.default.removeItem(at: dir) }

    let (records, _) = try Self.verifyCase("valid_full_lifecycle")
    let store = RosterStore(directory: dir, environment: .production)
    let subject = "user_empty"

    let emptyReader = RosterReader(store: store) { _ in
      RosterPage(entries: [], head: nil)
    }
    let read = try await emptyReader.refresh(userSubject: subject)
    #expect(read == .empty)
    #expect(!FileManager.default.fileExists(atPath: store.fileURL(for: subject).path))

    let strayReader = RosterReader(store: store) { _ in
      RosterPage(entries: [records[0]], head: nil)
    }
    await #expect(throws: RosterError.invalidEntry) {
      try await strayReader.refresh(userSubject: subject)
    }
    #expect(!FileManager.default.fileExists(atPath: store.fileURL(for: subject).path))
  }

  @Test func tamperedStoredFileThrowsAndReaderDoesNotStartOver() async throws {
    let dir = try Self.makeTempDir()
    defer { try? FileManager.default.removeItem(at: dir) }

    let (records, maybeHead) = try Self.verifyCase("valid_full_lifecycle")
    let fullHead = try #require(maybeHead)
    let store = RosterStore(directory: dir, environment: .production)
    let subject = "user_tamper"
    _ = try store.accept(userSubject: subject, records: records)

    let fileURL = store.fileURL(for: subject)

    struct StoredFile: Codable {
      var userScope: String
      var head: RosterHead
      var records: [RosterRecord]
    }
    var decoded = try JSONDecoder().decode(StoredFile.self, from: Data(contentsOf: fileURL))
    decoded.records[0].signature[0] ^= 0x01
    let tamperedBytes = try JSONEncoder().encode(decoded)
    try tamperedBytes.write(to: fileURL, options: .atomic)

    #expect(throws: RosterError.badSignature) {
      try store.load(userSubject: subject)
    }

    let listCalled = Mutex(false)
    let reader = RosterReader(store: store) { _ in
      listCalled.withLock { $0 = true }
      return RosterPage(entries: records, head: fullHead)
    }
    await #expect(throws: RosterError.badSignature) {
      try await reader.refresh(userSubject: subject)
    }
    #expect(!listCalled.withLock { $0 })
    #expect(try Data(contentsOf: fileURL) == tamperedBytes)

    var mismatchedHeadFile = try JSONDecoder().decode(StoredFile.self, from: tamperedBytes)
    mismatchedHeadFile.records[0].signature[0] ^= 0x01
    mismatchedHeadFile.head = RosterHead(seq: 1, hash: DeviceRoster.entryHash(records[1].entry))
    try JSONEncoder().encode(mismatchedHeadFile).write(to: fileURL, options: .atomic)
    #expect(throws: RosterError.headMismatch) {
      try store.load(userSubject: subject)
    }

    let garbage = Data("{not-valid-json".utf8)
    try garbage.write(to: fileURL, options: .atomic)
    #expect(throws: (any Error).self) {
      try store.load(userSubject: subject)
    }
    await #expect(throws: (any Error).self) {
      try await reader.refresh(userSubject: subject)
    }
    #expect(!listCalled.withLock { $0 })
    #expect(try Data(contentsOf: fileURL) == garbage)
  }

  @Test func rosterPageMapsProtoResponseEntriesAndHead() throws {
    let (records, maybeHead) = try Self.verifyCase("valid_full_lifecycle")
    let fullHead = try #require(maybeHead)

    var response = Bossanova_V1_ListDeviceRosterResponse()
    response.entries = records.prefix(2).enumerated().map { index, record in
      var entry = Bossanova_V1_DeviceRosterEntry()
      entry.seq = UInt64(index)
      entry.entry = record.entry
      entry.signature = record.signature
      entry.entryHash = DeviceRoster.entryHash(record.entry)
      return entry
    }
    var protoHead = Bossanova_V1_DeviceRosterHead()
    protoHead.seq = fullHead.seq
    protoHead.entryHash = fullHead.hash
    response.head = protoHead

    let page = RosterPage(response)
    #expect(page.entries == Array(records.prefix(2)))
    #expect(page.head == fullHead)

    let emptyPage = RosterPage(Bossanova_V1_ListDeviceRosterResponse())
    #expect(emptyPage.entries.isEmpty)
    #expect(emptyPage.head == nil)
  }

  @Test func cloudTokensSubjectReadsTheJWTClaim() {
    let payload = Data(#"{"sub":"user_01JXYZ","exp":1800000000}"#.utf8).base64EncodedString()
      .replacingOccurrences(of: "=", with: "")
      .replacingOccurrences(of: "+", with: "-")
      .replacingOccurrences(of: "/", with: "_")
    let token = CloudTokens(accessToken: "h.\(payload).s", refreshToken: "r", email: "", environment: .production)
    #expect(token.subject == "user_01JXYZ")
    #expect(token.expiresAt == Date(timeIntervalSince1970: 1_800_000_000))

    let noSubPayload = Data(#"{"exp":1800000000}"#.utf8).base64EncodedString()
      .replacingOccurrences(of: "=", with: "")
      .replacingOccurrences(of: "+", with: "-")
      .replacingOccurrences(of: "/", with: "_")
    #expect(CloudTokens(accessToken: "h.\(noSubPayload).s", refreshToken: "r", email: "", environment: .production).subject == nil)

    let emptySubPayload = Data(#"{"sub":""}"#.utf8).base64EncodedString()
      .replacingOccurrences(of: "=", with: "")
      .replacingOccurrences(of: "+", with: "-")
      .replacingOccurrences(of: "/", with: "_")
    #expect(CloudTokens(accessToken: "h.\(emptySubPayload).s", refreshToken: "r", email: "", environment: .production).subject == nil)

    #expect(CloudTokens(accessToken: "opaque", refreshToken: "r", email: "", environment: .production).subject == nil)
  }

  @Test func storeCompareAndSwapHandlesConcurrentWritesAndDeletion() throws {
    let dir = try Self.makeTempDir()
    defer { try? FileManager.default.removeItem(at: dir) }

    let (records, maybeHead) = try Self.verifyCase("valid_full_lifecycle")
    let fullHead = try #require(maybeHead)
    let subject = "user_cas"

    let winner = RosterStore(directory: dir, environment: .production)
    _ = try winner.accept(userSubject: subject, records: Array(records.prefix(2)))

    let staleRacer = RosterStore(directory: dir, environment: .production) {
      _ = try winner.accept(userSubject: subject, records: records)
    }
    #expect(throws: RosterError.rollback) {
      try staleRacer.accept(userSubject: subject, records: Array(records.prefix(3)))
    }
    #expect(try winner.load(userSubject: subject)?.roster.head == fullHead)

    let subjectSame = "user_cas_same"
    let sameRacer = RosterStore(directory: dir, environment: .production) {
      _ = try winner.accept(userSubject: subjectSame, records: records)
    }
    let converged = try sameRacer.accept(userSubject: subjectSame, records: records)
    #expect(converged.roster.head == fullHead)

    let subjectDeleted = "user_cas_deleted"
    _ = try winner.accept(userSubject: subjectDeleted, records: Array(records.prefix(2)))
    let deletedRacer = RosterStore(directory: dir, environment: .production) {
      try FileManager.default.removeItem(at: winner.fileURL(for: subjectDeleted))
    }
    #expect(throws: RosterError.storageChanged) {
      try deletedRacer.accept(userSubject: subjectDeleted, records: records)
    }
  }

  @Test func storeIsolatesUsersAndSanitizesSubjectPath() throws {
    let dir = try Self.makeTempDir()
    defer { try? FileManager.default.removeItem(at: dir) }

    let (records, _) = try Self.verifyCase("valid_full_lifecycle")
    let store = RosterStore(directory: dir, environment: .staging)
    let dangerousSubject = "../../etc/passwd"

    let targetURL = store.fileURL(for: dangerousSubject)
    #expect(targetURL.deletingLastPathComponent().standardizedFileURL == dir.standardizedFileURL)

    _ = try store.accept(userSubject: dangerousSubject, records: Array(records.prefix(2)))
    #expect(try store.load(userSubject: dangerousSubject)?.roster.head.seq == 1)
    #expect(try store.load(userSubject: "other_user") == nil)

    let fixedURL = dir.appendingPathComponent("custom-roster.json")
    let fixedStore = RosterStore(fileURL: fixedURL)
    _ = try fixedStore.accept(userSubject: "any_user", records: Array(records.prefix(2)))
    #expect(FileManager.default.fileExists(atPath: fixedURL.path))
    #expect(try fixedStore.load(userSubject: "any_user")?.roster.head.seq == 1)
  }

  @Test("A pre-reset pin holds the reset pending, persists only the prefix, and trustReset re-pins at the reset @device-roster.AC302007")
  func preResetPinHoldsTheResetPendingPersistsOnlyThePrefixAndTrustRepinsAtTheReset() async throws {
    let dir = try Self.makeTempDir()
    defer { try? FileManager.default.removeItem(at: dir) }

    let (records, maybeHead) = try Self.verifyCase("valid_reset_pending_with_pre_reset_pin")
    let servedHead = try #require(maybeHead)
    #expect(records.count == 11)
    let store = RosterStore(directory: dir, environment: .production)
    _ = try store.accept(userSubject: "subject", records: Array(records.prefix(9)))

    let reader = RosterReader(store: store) { sinceSeq in
      #expect(sinceSeq == 9)
      return RosterPage(entries: Array(records.dropFirst(9)), head: servedHead)
    }
    let read = try await reader.refresh(userSubject: "subject")
    guard case .pendingReset(let pending) = read else {
      Issue.record("expected a pending reset, got \(read)")
      return
    }
    #expect(pending.reset.seq == 9)
    #expect(pending.reset.deviceKind == .browser)
    #expect(pending.resetAt == Date(timeIntervalSince1970: TimeInterval(pending.reset.createdAt)))
    let resetEntry = try DeviceRoster.decode(records[9].entry)
    #expect(
      pending.reset.fingerprint
        == (try Fingerprint.device(signingPublicKey: resetEntry.signingPub, sealingPublicKey: resetEntry.sealingPub))
    )
    #expect(pending.roster.devices.allSatisfy { !$0.isActive })
    #expect(pending.roster.trustedHead.seq == 8)

    let stored = try #require(try store.load(userSubject: "subject"))
    #expect(stored.roster.head.seq == 8)
    #expect(stored.records.count == 9)

    let trusted = try reader.trustReset(userSubject: "subject", pending: pending)
    guard case .verified(let roster) = trusted else {
      Issue.record("expected a verified roster after trusting the reset, got \(trusted)")
      return
    }
    #expect(roster.pendingReset == nil)
    #expect(roster.devices.filter(\.isActive).map(\.id) == [resetEntry.deviceID, try DeviceRoster.decode(records[10].entry).deviceID])
    let repinned = try #require(try store.load(userSubject: "subject"))
    #expect(repinned.roster.head == servedHead)
  }

  @Test func refreshWithoutAPinTrustsAResetAsTheChainItWasServed() async throws {
    let dir = try Self.makeTempDir()
    defer { try? FileManager.default.removeItem(at: dir) }

    let (records, maybeHead) = try Self.verifyCase("valid_reset_trusted_without_pin")
    let servedHead = try #require(maybeHead)
    let reader = RosterReader(store: RosterStore(directory: dir, environment: .production)) { _ in
      RosterPage(entries: records, head: servedHead)
    }
    guard case .verified(let roster) = try await reader.refresh(userSubject: "subject") else {
      Issue.record("expected a verified roster")
      return
    }
    #expect(roster.trustedHead == servedHead)
    #expect(roster.resets.count == 1)
  }

  @Test func storeAcceptRejectsForgedSeq0UnknownKindAsInvalidGenesisNotUpgrade() throws {
    let dir = try Self.makeTempDir()
    defer { try? FileManager.default.removeItem(at: dir) }

    func appendField(_ data: inout Data, _ value: Data) {
      var len = UInt32(value.count).bigEndian
      withUnsafeBytes(of: &len) { data.append(contentsOf: $0) }
      data.append(value)
    }

    let seqZero = Data(count: 8)
    var createdAt = Data(count: 8)
    createdAt[7] = 1
    var raw = Data(DeviceRoster.domainEntry.utf8)
    appendField(&raw, Data([DeviceRoster.entryVersion]))
    appendField(&raw, Data("user_forged_scope".utf8))
    appendField(&raw, seqZero)
    appendField(&raw, Data())
    appendField(&raw, Data("future_entry_kind".utf8))
    appendField(&raw, Data("dev_forged".utf8))
    appendField(&raw, Data())
    appendField(&raw, Data())
    appendField(&raw, Data())
    appendField(&raw, Data())
    appendField(&raw, Data())
    appendField(&raw, Data())
    appendField(&raw, createdAt)
    appendField(&raw, Data("dev_forged".utf8))

    #expect(try DeviceRoster.decodeUserScope(raw) == "user_forged_scope")

    let store = RosterStore(directory: dir, environment: .production)
    let subject = "user_forged_seq0"

    // Forged seq 0 unknown-kind entry must fail verification as invalidGenesis rather than
    // leaking unknownEntryKind during pre-verify userScope decoding.
    let forgedRecord = RosterRecord(entry: raw, signature: Data(repeating: 0, count: 64))
    #expect(throws: RosterError.invalidGenesis) {
      try store.accept(userSubject: subject, records: [forgedRecord])
    }
    #expect(!FileManager.default.fileExists(atPath: store.fileURL(for: subject).path))

    let shortSigRecord = RosterRecord(entry: raw, signature: Data([1, 2, 3]))
    #expect(throws: RosterError.badSignature) {
      try store.accept(userSubject: subject, records: [shortSigRecord])
    }
    #expect(!FileManager.default.fileExists(atPath: store.fileURL(for: subject).path))
  }
}
