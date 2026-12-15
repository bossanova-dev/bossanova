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
      var expectedPendingIDs: [String]?
      var expectedTrustedHead: HeadVector?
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
    #expect(Self.vectors.entries.count == 11)
    #expect(Self.vectors.verifyCases.count == 26)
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
      let pendingIDs = roster.devices.filter(\.isPending).map(\.id)
      let revokedIDs = roster.devices.filter { !($0.isActive || $0.isPending) }.map(\.id)
      #expect(activeIDs == (tc.expectedActiveIDs ?? []))
      #expect(pendingIDs == (tc.expectedPendingIDs ?? []))
      #expect(revokedIDs == (tc.expectedRevokedIDs ?? []))
      let wantTrusted = tc.expectedTrustedHead ?? tc.expectedHead
      if let wantTrusted {
        #expect(roster.trustedHead.seq == wantTrusted.seq)
        #expect(roster.trustedHead.hash == Self.hex(wantTrusted.hash))
      }
      #expect((roster.pendingReset != nil) == !pendingIDs.isEmpty)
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

  private static func buildRawDeviceEntry(
    version: UInt8 = DeviceRoster.entryVersion,
    userScope: String = "user_vec_01",
    seq: UInt64,
    prevHash: Data,
    kind: Data,
    deviceID: String = "",
    deviceKind: String = "",
    label: String = "",
    signingPub: Data = Data(),
    sealingPub: Data = Data(),
    cloudID: String = "",
    recoveryPub: Data = Data(),
    createdAt: UInt64 = 1_700_000_009_000,
    signer: String
  ) -> Data {
    var seqBytes = Data()
    seqBytes.appendUInt64(seq)
    var createdAtBytes = Data()
    createdAtBytes.appendUInt64(createdAt)
    var framed = Data(DeviceRoster.domainEntry.utf8)
    framed.appendField(Data([version]))
    framed.appendField(Data(userScope.utf8))
    framed.appendField(seqBytes)
    framed.appendField(prevHash)
    framed.appendField(kind)
    framed.appendField(Data(deviceID.utf8))
    framed.appendField(Data(deviceKind.utf8))
    framed.appendField(Data(label.utf8))
    framed.appendField(signingPub)
    framed.appendField(sealingPub)
    framed.appendField(Data(cloudID.utf8))
    framed.appendField(recoveryPub)
    framed.appendField(createdAtBytes)
    framed.appendField(Data(signer.utf8))
    return framed
  }

  @Test func unknownEntryKindThrowsUpgradeErrorWhileEmptyKindStaysInvalidEntry() throws {
    let daemonSeed = Self.hex(try #require(Self.vectors.entries.first { $0.name == "genesis_daemon" }).signerSeed)
    let daemonKey = try Curve25519.Signing.PrivateKey(rawRepresentation: daemonSeed)
    let daemonID = try DeviceRoster.deviceID(daemonKey.publicKey.rawRepresentation)
    let lifecycleCase = try #require(Self.vectors.verifyCases.first { $0.name == "valid_full_lifecycle" })
    let genesis = RosterRecord(
      entry: Self.hex(lifecycleCase.records[0].entry),
      signature: Self.hex(lifecycleCase.records[0].signature)
    )
    let genesisHash = DeviceRoster.entryHash(genesis.entry)

    let unknownRaw = Self.buildRawDeviceEntry(
      seq: 1,
      prevHash: genesisHash,
      kind: Data("future_entry_kind".utf8),
      deviceID: daemonID,
      signer: daemonID
    )
    let unknownRecord = RosterRecord(
      entry: unknownRaw,
      signature: try daemonKey.signature(for: unknownRaw)
    )

    #expect(throws: RosterError.unknownEntryKind) {
      try DeviceRoster.decode(unknownRaw)
    }
    #expect(throws: RosterError.unknownEntryKind) {
      try RosterVerifier.verify(userScope: "user_vec_01", records: [genesis, unknownRecord])
    }
    #expect(throws: RosterError.unknownEntryKind) {
      try RosterVerifier.checkNext(
        userScope: "user_vec_01",
        previous: RosterHead(seq: 0, hash: genesisHash),
        record: unknownRecord
      )
    }

    // Unsigned, forged, unlinked, or unauthorized unknown-kind entries must fail tampering checks
    // instead of telling the user to upgrade.
    let badSigRecord = RosterRecord(entry: unknownRaw, signature: Data(repeating: 0, count: 64))
    #expect(throws: RosterError.badSignature) {
      try RosterVerifier.verify(userScope: "user_vec_01", records: [genesis, badSigRecord])
    }
    let shortSigRecord = RosterRecord(entry: unknownRaw, signature: Data([1, 2, 3]))
    #expect(throws: RosterError.badSignature) {
      try RosterVerifier.verify(userScope: "user_vec_01", records: [genesis, shortSigRecord])
    }
    #expect(throws: RosterError.badSignature) {
      try RosterVerifier.checkNext(
        userScope: "user_vec_01",
        previous: RosterHead(seq: 0, hash: genesisHash),
        record: shortSigRecord
      )
    }
    let unlinkedRaw = Self.buildRawDeviceEntry(
      seq: 1,
      prevHash: Data(repeating: 0xAB, count: 32),
      kind: Data("future_entry_kind".utf8),
      deviceID: daemonID,
      signer: daemonID
    )
    let unlinkedRecord = RosterRecord(
      entry: unlinkedRaw,
      signature: try daemonKey.signature(for: unlinkedRaw)
    )
    #expect(throws: RosterError.badPrevHash) {
      try RosterVerifier.verify(userScope: "user_vec_01", records: [genesis, unlinkedRecord])
    }
    #expect(throws: RosterError.badPrevHash) {
      try RosterVerifier.checkNext(
        userScope: "user_vec_01",
        previous: RosterHead(seq: 0, hash: genesisHash),
        record: unlinkedRecord
      )
    }
    let unauthorizedRaw = Self.buildRawDeviceEntry(
      seq: 1,
      prevHash: genesisHash,
      kind: Data("future_entry_kind".utf8),
      deviceID: daemonID,
      signer: "dev_unknown"
    )
    let unauthorizedRecord = RosterRecord(
      entry: unauthorizedRaw,
      signature: try daemonKey.signature(for: unauthorizedRaw)
    )
    #expect(throws: RosterError.unauthorizedSigner) {
      try RosterVerifier.verify(userScope: "user_vec_01", records: [genesis, unauthorizedRecord])
    }

    let description = try #require(RosterError.unknownEntryKind.errorDescription)
    #expect(description.contains("Upgrade Bossanova on this machine"))
    #expect(description.contains("device roster uses a newer format"))
    #expect(RosterError.unknownEntryKind.localizedDescription == description)

    let emptyKindRaw = Self.buildRawDeviceEntry(
      seq: 1,
      prevHash: genesisHash,
      kind: Data(),
      deviceID: daemonID,
      signer: daemonID
    )
    let emptyKindRecord = RosterRecord(
      entry: emptyKindRaw,
      signature: try daemonKey.signature(for: emptyKindRaw)
    )
    #expect(throws: RosterError.invalidEntry) {
      try DeviceRoster.decode(emptyKindRaw)
    }
    #expect(throws: RosterError.invalidEntry) {
      try RosterVerifier.verify(userScope: "user_vec_01", records: [genesis, emptyKindRecord])
    }

    let invalidUTF8KindRaw = Self.buildRawDeviceEntry(
      seq: 1,
      prevHash: genesisHash,
      kind: Data([0xFF]),
      deviceID: daemonID,
      signer: daemonID
    )
    #expect(throws: RosterError.invalidEntry) {
      try DeviceRoster.decode(invalidUTF8KindRaw)
    }

    let badVersionUnknownKindRaw = Self.buildRawDeviceEntry(
      version: 2,
      seq: 1,
      prevHash: genesisHash,
      kind: Data("future_entry_kind".utf8),
      deviceID: daemonID,
      signer: daemonID
    )
    #expect(throws: RosterError.invalidEntry) {
      try DeviceRoster.decode(badVersionUnknownKindRaw)
    }
  }

  @Test func unknownEntryKindRejectsPendingResetAndPinnedForks() throws {
    let scope = "user_f18"
    let daemonKey = Curve25519.Signing.PrivateKey()
    let daemonPub = daemonKey.publicKey.rawRepresentation
    let daemonID = try DeviceRoster.deviceID(daemonPub)
    let browserKey = Curve25519.Signing.PrivateKey()
    let browserPub = browserKey.publicKey.rawRepresentation
    let browserID = try DeviceRoster.deviceID(browserPub)
    let cliKey = Curve25519.Signing.PrivateKey()
    let cliPub = cliKey.publicKey.rawRepresentation
    let cliID = try DeviceRoster.deviceID(cliPub)
    let evilKey = Curve25519.Signing.PrivateKey()
    let evilPub = evilKey.publicKey.rawRepresentation
    let evilID = try DeviceRoster.deviceID(evilPub)

    func makeUnknown(
      seq: UInt64,
      prevHash: Data,
      signerID: String,
      key: Curve25519.Signing.PrivateKey
    ) throws -> RosterRecord {
      let raw = Self.buildRawDeviceEntry(
        userScope: scope,
        seq: seq,
        prevHash: prevHash,
        kind: Data("future_capability".utf8),
        deviceID: signerID,
        createdAt: 1_700_000_010_000 + seq,
        signer: signerID
      )
      return RosterRecord(entry: raw, signature: try key.signature(for: raw))
    }

    let genesisRaw = try DeviceRoster.encode(
      RosterEntry(
        userScope: scope,
        seq: 0,
        kind: .genesis,
        deviceID: daemonID,
        deviceKind: .daemon,
        label: "Daemon",
        signingPub: daemonPub,
        createdAt: 1_700_000_000_000,
        signer: daemonID
      )
    )
    let genesis = RosterRecord(entry: genesisRaw, signature: try daemonKey.signature(for: genesisRaw))
    let pin0 = RosterHead(seq: 0, hash: DeviceRoster.entryHash(genesisRaw))

    let addBrowserRaw = try DeviceRoster.encode(
      RosterEntry(
        userScope: scope,
        seq: 1,
        prevHash: pin0.hash,
        kind: .add,
        deviceID: browserID,
        deviceKind: .browser,
        label: "Browser",
        signingPub: browserPub,
        createdAt: 1_700_000_001_000,
        signer: daemonID
      )
    )
    let addBrowser = RosterRecord(entry: addBrowserRaw, signature: try daemonKey.signature(for: addBrowserRaw))
    let pin1 = RosterHead(seq: 1, hash: DeviceRoster.entryHash(addBrowserRaw))

    let addCLIRaw = try DeviceRoster.encode(
      RosterEntry(
        userScope: scope,
        seq: 2,
        prevHash: pin1.hash,
        kind: .add,
        deviceID: cliID,
        deviceKind: .cli,
        label: "CLI",
        signingPub: cliPub,
        createdAt: 1_700_000_002_000,
        signer: daemonID
      )
    )
    let addCLI = RosterRecord(entry: addCLIRaw, signature: try daemonKey.signature(for: addCLIRaw))
    let pin2 = RosterHead(seq: 2, hash: DeviceRoster.entryHash(addCLIRaw))
    _ = try RosterVerifier.verify(userScope: scope, records: [genesis, addBrowser, addCLI])

    // 1. Self-signed reset past pinned head (isPending = true) + unknown-kind signed by pending
    //    attacker device must throw unauthorizedSigner, NOT unknownEntryKind.
    let resetRaw = try DeviceRoster.encode(
      RosterEntry(
        userScope: scope,
        seq: 1,
        prevHash: pin0.hash,
        kind: .reset,
        deviceID: evilID,
        deviceKind: .daemon,
        label: "Evil",
        signingPub: evilPub,
        createdAt: 1_700_000_005_000,
        signer: evilID
      )
    )
    let resetRec = RosterRecord(entry: resetRaw, signature: try evilKey.signature(for: resetRaw))
    let resetHash = DeviceRoster.entryHash(resetRaw)
    let unknownByEvil = try makeUnknown(seq: 2, prevHash: resetHash, signerID: evilID, key: evilKey)
    let pendingResetChain = [genesis, resetRec, unknownByEvil]

    #expect(throws: RosterError.unauthorizedSigner) {
      try RosterVerifier.verify(userScope: scope, records: pendingResetChain, pinned: pin0)
    }
    // Once the client explicitly pins at the reset head, evilID is active and trusted.
    #expect(throws: RosterError.unknownEntryKind) {
      try RosterVerifier.verify(
        userScope: scope,
        records: pendingResetChain,
        pinned: RosterHead(seq: 1, hash: resetHash)
      )
    }

    // 2. Forked chain before or at pinned head must throw rollback, NOT unknownEntryKind.
    let forgedGenesisRaw = try DeviceRoster.encode(
      RosterEntry(
        userScope: scope,
        seq: 0,
        kind: .genesis,
        deviceID: evilID,
        deviceKind: .daemon,
        label: "Forged",
        signingPub: evilPub,
        createdAt: 1_700_000_000_000,
        signer: evilID
      )
    )
    let forgedGenesis = RosterRecord(entry: forgedGenesisRaw, signature: try evilKey.signature(for: forgedGenesisRaw))
    let forgedUnknown1 = try makeUnknown(
      seq: 1,
      prevHash: DeviceRoster.entryHash(forgedGenesisRaw),
      signerID: evilID,
      key: evilKey
    )
    let forgedUnknown2 = try makeUnknown(
      seq: 2,
      prevHash: DeviceRoster.entryHash(forgedUnknown1.entry),
      signerID: evilID,
      key: evilKey
    )
    #expect(throws: RosterError.rollback) {
      try RosterVerifier.verify(userScope: scope, records: [forgedGenesis, forgedUnknown1], pinned: pin0)
    }
    #expect(throws: RosterError.rollback) {
      try RosterVerifier.verify(userScope: scope, records: [forgedGenesis, forgedUnknown1], pinned: pin1)
    }
    #expect(throws: RosterError.rollback) {
      try RosterVerifier.verify(
        userScope: scope,
        records: [forgedGenesis, forgedUnknown1, forgedUnknown2],
        pinned: pin2
      )
    }

    // 3. Genuine unknown-kind entry at seq > pinned.seq signed by an active device still throws
    //    unknownEntryKind.
    let genuineUnknown = try makeUnknown(seq: 2, prevHash: pin1.hash, signerID: daemonID, key: daemonKey)
    #expect(throws: RosterError.unknownEntryKind) {
      try RosterVerifier.verify(
        userScope: scope,
        records: [genesis, addBrowser, genuineUnknown],
        pinned: pin1
      )
    }

    // 4. Saved pin at or past an authentic unknown-kind entry surfaces unknownEntryKind, not rollback.
    let unknownAt1 = try makeUnknown(seq: 1, prevHash: pin0.hash, signerID: daemonID, key: daemonKey)
    let unknownAt1Hash = DeviceRoster.entryHash(unknownAt1.entry)
    let laterKey = Curve25519.Signing.PrivateKey()
    let laterPub = laterKey.publicKey.rawRepresentation
    let laterID = try DeviceRoster.deviceID(laterPub)
    let laterAddRaw = try DeviceRoster.encode(
      RosterEntry(
        userScope: scope,
        seq: 2,
        prevHash: unknownAt1Hash,
        kind: .add,
        deviceID: laterID,
        deviceKind: .cli,
        label: "Later",
        signingPub: laterPub,
        createdAt: 1_700_000_015_000,
        signer: daemonID
      )
    )
    let laterAdd = RosterRecord(entry: laterAddRaw, signature: try daemonKey.signature(for: laterAddRaw))
    let pinAtUnknown = RosterHead(seq: 1, hash: unknownAt1Hash)
    let pinPastUnknown = RosterHead(seq: 2, hash: DeviceRoster.entryHash(laterAddRaw))

    #expect(throws: RosterError.unknownEntryKind) {
      try RosterVerifier.verify(
        userScope: scope,
        records: [genesis, unknownAt1],
        pinned: pinAtUnknown
      )
    }
    #expect(throws: RosterError.unknownEntryKind) {
      try RosterVerifier.verify(
        userScope: scope,
        records: [genesis, unknownAt1, laterAdd],
        pinned: pinPastUnknown
      )
    }
  }
}
