#if canImport(CryptoKit)
import CryptoKit
#else
import Crypto
#endif
import Foundation
import Testing

@testable import BossCrypto

@Suite struct DeviceRosterVectorTests {
  struct Vectors: Decodable {
    struct DeviceIDVector: Decodable, CustomTestStringConvertible {
      var name: String
      var signingPub: String
      var deviceID: String
      var testDescription: String { name }
    }

    struct LegacyDeviceIDVector: Decodable, CustomTestStringConvertible {
      var name: String
      var sealingPub: String
      var deviceID: String
      var testDescription: String { name }
    }

    struct FingerprintVector: Decodable, CustomTestStringConvertible {
      var name: String
      var signingPub: String
      var sealingPub: String
      var fingerprint: String
      var testDescription: String { name }
    }

    struct EntryFields: Decodable {
      var version: UInt8
      var userScope: String
      var seq: UInt64
      var prevHash: String
      var kind: String
      var deviceID: String
      var deviceKind: String
      var label: String
      var signingPub: String
      var sealingPub: String
      var cloudID: String
      var recoveryPub: String
      var createdAt: UInt64
      var signer: String
    }

    struct EntryVector: Decodable, CustomTestStringConvertible {
      var name: String
      var entry: EntryFields
      var signerSeed: String
      var canonical: String
      var entryHash: String
      var signature: String
      var testDescription: String { name }
    }

    struct RecordVector: Decodable {
      var entry: String
      var signature: String
    }

    struct SealingVector: Decodable {
      var deviceID: String
      var addedSeq: UInt64
      var sealingPub: String
    }

    struct HeadVector: Decodable {
      var seq: UInt64
      var hash: String
    }

    struct VerifyCaseVector: Decodable, CustomTestStringConvertible {
      var name: String
      var userScope: String
      var records: [RecordVector]
      var pinned: HeadVector?
      var expectValid: Bool
      var expectError: String?
      var expectedHead: HeadVector?
      var expectedActiveIDs: [String]?
      var expectedRevokedIDs: [String]?
      var expectedRecoveryPub: String?
      var expectedSealing: [SealingVector]?
      var testDescription: String { name }
    }

    var version: Int
    var deviceIDs: [DeviceIDVector]
    var legacyDeviceIDs: [LegacyDeviceIDVector]
    var fingerprints: [FingerprintVector]
    var entries: [EntryVector]
    var verifyCases: [VerifyCaseVector]
  }

  static func hex(_ s: String) -> Data {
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

  static func loadVectors() -> Vectors {
    let url = URL(fileURLWithPath: #filePath)
      .deletingLastPathComponent().deletingLastPathComponent().deletingLastPathComponent()
      .deletingLastPathComponent().deletingLastPathComponent()
      .appendingPathComponent("lib/bossalib/contract/cloud/deviceroster/testdata/vectors.json")
    let data = try! Data(contentsOf: url)
    return try! JSONDecoder().decode(Vectors.self, from: data)
  }

  static let vectors = loadVectors()

  static func makeEntry(_ f: Vectors.EntryFields) throws -> RosterEntry {
    let kind = try #require(RosterEntryKind(rawValue: f.kind))
    let deviceKind: RosterDeviceKind? = f.deviceKind.isEmpty ? nil : try #require(RosterDeviceKind(rawValue: f.deviceKind))
    return RosterEntry(
      version: f.version,
      userScope: f.userScope,
      seq: f.seq,
      prevHash: hex(f.prevHash),
      kind: kind,
      deviceID: f.deviceID,
      deviceKind: deviceKind,
      label: f.label,
      signingPub: hex(f.signingPub),
      sealingPub: hex(f.sealingPub),
      cloudID: f.cloudID,
      recoveryPub: hex(f.recoveryPub),
      createdAt: f.createdAt,
      signer: f.signer
    )
  }

  @Test func vectorCountsMatchContract() {
    #expect(Self.vectors.version == 1)
    #expect(Self.vectors.entries.count == 9)
    #expect(Self.vectors.verifyCases.count == 19)
  }

  @Test(arguments: Self.vectors.deviceIDs)
  func deviceIDMatchesVector(_ tc: Vectors.DeviceIDVector) throws {
    let got = try DeviceRoster.deviceID(Self.hex(tc.signingPub))
    #expect(got == tc.deviceID)
  }

  @Test(arguments: Self.vectors.legacyDeviceIDs)
  func legacyDeviceIDMatchesVector(_ tc: Vectors.LegacyDeviceIDVector) throws {
    let got = try DeviceRoster.legacyDeviceID(Self.hex(tc.sealingPub))
    #expect(got == tc.deviceID)
  }

  @Test func deviceIDRejectsWrongKeyLengths() {
    #expect(throws: RosterError.invalidEntry) { try DeviceRoster.deviceID(Data()) }
    #expect(throws: RosterError.invalidEntry) { try DeviceRoster.deviceID(Data(repeating: 1, count: 31)) }
    #expect(throws: RosterError.invalidEntry) { try DeviceRoster.legacyDeviceID(Data()) }
    #expect(throws: RosterError.invalidEntry) { try DeviceRoster.legacyDeviceID(Data(repeating: 1, count: 31)) }
  }

  @Test(arguments: Self.vectors.fingerprints)
  func fingerprintMatchesVector(_ tc: Vectors.FingerprintVector) throws {
    let got = try Fingerprint.device(
      signingPublicKey: Self.hex(tc.signingPub),
      sealingPublicKey: Self.hex(tc.sealingPub)
    )
    #expect(got == tc.fingerprint)
  }

  @Test func fingerprintRejectsEmptyPairAndWrongKeyLengths() {
    #expect(throws: RosterError.invalidEntry) {
      try Fingerprint.device(signingPublicKey: Data(), sealingPublicKey: Data())
    }
    #expect(throws: RosterError.invalidEntry) {
      try Fingerprint.device(signingPublicKey: Data(repeating: 1, count: 31), sealingPublicKey: Data())
    }
    #expect(throws: RosterError.invalidEntry) {
      try Fingerprint.device(signingPublicKey: Data(), sealingPublicKey: Data(repeating: 2, count: 31))
    }
    #expect(throws: RosterError.invalidEntry) {
      try Fingerprint.device(
        signingPublicKey: Data(repeating: 1, count: 32),
        sealingPublicKey: Data(repeating: 2, count: 33)
      )
    }
  }

  @Test(arguments: Self.vectors.entries)
  func entryMatchesVector(_ tc: Vectors.EntryVector) throws {
    let expected = try Self.makeEntry(tc.entry)
    let canonical = Self.hex(tc.canonical)

    let encoded = try DeviceRoster.encode(expected)
    #expect(encoded == canonical)

    var zeroVersion = expected
    zeroVersion.version = 0
    #expect(try DeviceRoster.encode(zeroVersion) == canonical)

    let decoded = try DeviceRoster.decode(canonical)
    #expect(decoded == expected)

    let hash = DeviceRoster.entryHash(canonical)
    #expect(hash == Self.hex(tc.entryHash))

    let signerKey = try Curve25519.Signing.PrivateKey(rawRepresentation: Self.hex(tc.signerSeed))
    #expect(signerKey.publicKey.isValidSignature(Self.hex(tc.signature), for: canonical))
  }

  @Test(arguments: Self.vectors.verifyCases)
  func verifyCaseMatchesVector(_ tc: Vectors.VerifyCaseVector) throws {
    let records = tc.records.map { RosterRecord(entry: Self.hex($0.entry), signature: Self.hex($0.signature)) }
    let pinned = tc.pinned.map { RosterHead(seq: $0.seq, hash: Self.hex($0.hash)) }

    if tc.expectValid {
      let roster = try RosterVerifier.verify(userScope: tc.userScope, records: records, pinned: pinned)
      if let wantHead = tc.expectedHead {
        #expect(roster.head.seq == wantHead.seq)
        #expect(roster.head.hash == Self.hex(wantHead.hash))
      }
      #expect(roster.genesisHash == DeviceRoster.entryHash(records[0].entry))
      let activeIDs = roster.devices.filter(\.isActive).map(\.id)
      let revokedIDs = roster.devices.filter { !$0.isActive }.map(\.id)
      #expect(activeIDs == (tc.expectedActiveIDs ?? []))
      #expect(revokedIDs == (tc.expectedRevokedIDs ?? []))
      #expect(roster.recoveryPub == Self.hex(tc.expectedRecoveryPub ?? ""))
      for want in tc.expectedSealing ?? [] {
        let device = try #require(roster.devices.first { $0.id == want.deviceID })
        #expect(device.addedSeq == want.addedSeq)
        #expect(device.sealingPub == Self.hex(want.sealingPub))
      }

      for device in roster.devices {
        let entry = try DeviceRoster.decode(records[Int(device.addedSeq)].entry)
        #expect(device.addedBy == entry.signer)
        #expect(device.addedAt == entry.createdAt)
      }

      var prev: RosterHead?
      for record in records {
        let next = try RosterVerifier.checkNext(userScope: tc.userScope, previous: prev, record: record)
        prev = next.head
      }
      #expect(prev == roster.head)
    } else {
      let code = try #require(tc.expectError)
      let wantError = try #require(RosterError(rawValue: code), "unknown expectError code \(code)")
      #expect(throws: wantError) {
        try RosterVerifier.verify(userScope: tc.userScope, records: records, pinned: pinned)
      }
    }
  }

  @Test func decodeFailsClosedOnMalformedInputs() throws {
    let raw = Self.hex(try #require(Self.vectors.entries.first).canonical)

    var trailing = raw
    trailing.append(0x00)
    #expect(throws: RosterError.invalidEntry) { try DeviceRoster.decode(trailing) }

    let truncatedLength = raw.prefix(DeviceRoster.domainEntry.utf8.count + 2)
    #expect(throws: RosterError.invalidEntry) { try DeviceRoster.decode(Data(truncatedLength)) }

    #expect(throws: RosterError.invalidEntry) { try DeviceRoster.decode(Data(raw.dropLast())) }

    var wrongDomain = raw
    wrongDomain[0] ^= 0x01
    #expect(throws: RosterError.invalidEntry) { try DeviceRoster.decode(wrongDomain) }

    var badVersion = raw
    badVersion[DeviceRoster.domainEntry.utf8.count + 4] = 2
    #expect(throws: RosterError.invalidEntry) { try DeviceRoster.decode(badVersion) }

    let marker = Data("Work".utf8)
    let range = try #require(raw.range(of: marker))
    var invalidUTF8 = raw
    invalidUTF8[range.lowerBound] = 0xFF
    #expect(throws: RosterError.invalidEntry) { try DeviceRoster.decode(invalidUTF8) }
  }

  @Test func verifierCoversAdditionalErrorCodes() throws {
    let daemonSeed = Self.hex(try #require(Self.vectors.entries.first { $0.name == "genesis_daemon" }).signerSeed)
    let daemonKey = try Curve25519.Signing.PrivateKey(rawRepresentation: daemonSeed)
    let daemonPub = daemonKey.publicKey.rawRepresentation
    let daemonID = try DeviceRoster.deviceID(daemonPub)

    let lifecycleCase = try #require(Self.vectors.verifyCases.first { $0.name == "valid_full_lifecycle" })
    let lifecycleRecords = lifecycleCase.records.map {
      RosterRecord(entry: Self.hex($0.entry), signature: Self.hex($0.signature))
    }
    let genesis = lifecycleRecords[0]
    let genesisHash = DeviceRoster.entryHash(genesis.entry)

    #expect(throws: RosterError.emptyChain) {
      try RosterVerifier.verify(userScope: "user_vec_01", records: [])
    }
    #expect(throws: RosterError.rollback) {
      try RosterVerifier.verify(
        userScope: "user_vec_01",
        records: [],
        pinned: RosterHead(seq: 0, hash: genesisHash)
      )
    }

    let cliKey = Curve25519.Signing.PrivateKey()
    let cliID = try DeviceRoster.deviceID(cliKey.publicKey.rawRepresentation)
    let noRecEntry = try DeviceRoster.encode(
      RosterEntry(
        userScope: "user_vec_01",
        seq: 1,
        prevHash: genesisHash,
        kind: .add,
        deviceID: cliID,
        deviceKind: .cli,
        label: "CLI",
        signingPub: cliKey.publicKey.rawRepresentation,
        createdAt: 1_700_000_001_000,
        signer: DeviceRoster.recoverySigner
      )
    )
    let noRecSig = try daemonKey.signature(for: noRecEntry)
    #expect(throws: RosterError.noRecoveryKey) {
      try RosterVerifier.verify(
        userScope: "user_vec_01",
        records: [genesis, RosterRecord(entry: noRecEntry, signature: noRecSig)]
      )
    }

    let dupEntry = try DeviceRoster.encode(
      RosterEntry(
        userScope: "user_vec_01",
        seq: 1,
        prevHash: genesisHash,
        kind: .add,
        deviceID: daemonID,
        deviceKind: .daemon,
        label: "Dup",
        signingPub: daemonPub,
        createdAt: 1_700_000_001_000,
        signer: daemonID
      )
    )
    #expect(throws: RosterError.duplicateDevice) {
      try RosterVerifier.verify(
        userScope: "user_vec_01",
        records: [genesis, RosterRecord(entry: dupEntry, signature: try daemonKey.signature(for: dupEntry))]
      )
    }

    let dupCloudEntry = try DeviceRoster.encode(
      RosterEntry(
        userScope: "user_vec_01",
        seq: 1,
        prevHash: genesisHash,
        kind: .add,
        deviceID: cliID,
        deviceKind: .daemon,
        label: "Other Daemon",
        signingPub: cliKey.publicKey.rawRepresentation,
        cloudID: "dmn_vec_01",
        createdAt: 1_700_000_001_000,
        signer: daemonID
      )
    )
    #expect(throws: RosterError.duplicateCloudID) {
      try RosterVerifier.verify(
        userScope: "user_vec_01",
        records: [genesis, RosterRecord(entry: dupCloudEntry, signature: try daemonKey.signature(for: dupCloudEntry))]
      )
    }

    let missingRevokeEntry = try DeviceRoster.encode(
      RosterEntry(
        userScope: "user_vec_01",
        seq: 1,
        prevHash: genesisHash,
        kind: .revoke,
        deviceID: cliID,
        createdAt: 1_700_000_001_000,
        signer: daemonID
      )
    )
    #expect(throws: RosterError.deviceNotFound) {
      try RosterVerifier.verify(
        userScope: "user_vec_01",
        records: [genesis, RosterRecord(entry: missingRevokeEntry, signature: try daemonKey.signature(for: missingRevokeEntry))]
      )
    }

    let browserID = try #require(Self.vectors.entries.first { $0.name == "add_browser" }).entry.deviceID
    let lifecycleHead = DeviceRoster.entryHash(lifecycleRecords[lifecycleRecords.count - 1].entry)
    let doubleRevokeEntry = try DeviceRoster.encode(
      RosterEntry(
        userScope: "user_vec_01",
        seq: UInt64(lifecycleRecords.count),
        prevHash: lifecycleHead,
        kind: .revoke,
        deviceID: browserID,
        createdAt: 1_700_000_008_000,
        signer: daemonID
      )
    )
    #expect(throws: RosterError.alreadyRevoked) {
      try RosterVerifier.verify(
        userScope: "user_vec_01",
        records: lifecycleRecords + [RosterRecord(entry: doubleRevokeEntry, signature: try daemonKey.signature(for: doubleRevokeEntry))]
      )
    }

    #expect(throws: RosterError.invalidEntry) {
      try DeviceRoster.encode(
        RosterEntry(
          userScope: "user_vec_01",
          seq: 0,
          kind: .genesis,
          deviceID: cliID,
          deviceKind: .hostedService,
          signingPub: cliKey.publicKey.rawRepresentation,
          createdAt: 1_700_000_000_000,
          signer: cliID
        )
      )
    }
    let gatewayEntry = try #require(Self.vectors.entries.first { $0.name == "add_hosted_service" })
    let gatewayID = gatewayEntry.entry.deviceID
    let hostedMutationEntry = try DeviceRoster.encode(
      RosterEntry(
        userScope: "user_vec_01",
        seq: UInt64(lifecycleRecords.count),
        prevHash: lifecycleHead,
        kind: .add,
        deviceID: cliID,
        deviceKind: .cli,
        signingPub: cliKey.publicKey.rawRepresentation,
        createdAt: 1_700_000_008_000,
        signer: gatewayID
      )
    )
    #expect(throws: RosterError.unauthorizedSigner) {
      try RosterVerifier.verify(
        userScope: "user_vec_01",
        records: lifecycleRecords + [RosterRecord(entry: hostedMutationEntry, signature: Data(repeating: 0, count: 64))]
      )
    }

    #expect(throws: RosterError.wrongUserScope) {
      try RosterVerifier.checkNext(userScope: "", previous: nil, record: genesis)
    }
    #expect(throws: RosterError.badSignature) {
      try RosterVerifier.checkNext(
        userScope: "user_vec_01",
        previous: nil,
        record: RosterRecord(entry: genesis.entry, signature: Data(repeating: 0, count: 63))
      )
    }
    #expect(throws: RosterError.badPrevHash) {
      try RosterVerifier.checkNext(
        userScope: "user_vec_01",
        previous: RosterHead(seq: 0, hash: Data(repeating: 0xAA, count: 32)),
        record: lifecycleRecords[1]
      )
    }
  }
}
