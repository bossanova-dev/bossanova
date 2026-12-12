#if canImport(CryptoKit)
import CryptoKit
#else
import Crypto
#endif
import Foundation
import Testing

@testable import BossCrypto

@Suite struct OrgRosterVectorTests {
  struct Vectors: Decodable {
    struct RecordVector: Decodable {
      var entry: String
      var signature: String
    }

    struct HeadVector: Decodable {
      var seq: UInt64
      var hash: String
    }

    struct UserRosterVector: Decodable {
      var name: String
      var userScope: String
      var rosterRoot: String
      var records: [RecordVector]
    }

    struct SubjectVector: Decodable {
      var userID: String
      var role: String
      var rosterRoot: String
    }

    struct EntryFields: Decodable {
      var version: UInt8
      var organizationID: String
      var seq: UInt64
      var prevHash: String
      var kind: String
      var subject: SubjectVector
      var createdAt: UInt64
      var signerUserID: String
      var signerDeviceID: String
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

    struct ExpectedMemberVector: Decodable {
      var userID: String
      var role: String
      var rosterRoot: String
    }

    struct VerifyCaseVector: Decodable, CustomTestStringConvertible {
      var name: String
      var organizationID: String
      var userRosterSet: String
      var records: [RecordVector]
      var pinned: HeadVector?
      var expectValid: Bool
      var expectError: String?
      var expectSeq: UInt64?
      var expectedHead: HeadVector?
      var expectedMembers: [ExpectedMemberVector]?
      var testDescription: String { name }
    }

    var version: Int
    var userRosters: [UserRosterVector]
    var userRosterSets: [String: [String]]
    var entries: [EntryVector]
    var verifyCases: [VerifyCaseVector]
  }

  struct RosterKey: Hashable {
    var userID: String
    var root: Data
  }

  struct VerifiedUserRoster {
    var userScope: String
    var root: Data
    var roster: VerifiedRoster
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
      .appendingPathComponent("lib/bossalib/contract/cloud/orgroster/testdata/vectors.json")
    let data = try! Data(contentsOf: url)
    return try! JSONDecoder().decode(Vectors.self, from: data)
  }

  static let vectors = loadVectors()

  static func verifiedUserRosters() throws -> [String: VerifiedUserRoster] {
    var out: [String: VerifiedUserRoster] = [:]
    for ur in vectors.userRosters {
      let root = hex(ur.rosterRoot)
      let records = ur.records.map { RosterRecord(entry: hex($0.entry), signature: hex($0.signature)) }
      let verified = try RosterVerifier.verify(
        userScope: ur.userScope,
        records: records,
        pinned: RosterHead(seq: 0, hash: root)
      )
      #expect(verified.genesisHash == root)
      out[ur.name] = VerifiedUserRoster(userScope: ur.userScope, root: root, roster: verified)
    }
    return out
  }

  static func makeEntry(_ f: Vectors.EntryFields) throws -> OrgRoster.Entry {
    let role: OrgRoster.Role?
    if f.subject.role.isEmpty {
      role = nil
    } else {
      let parsed: OrgRoster.Role = try #require(OrgRoster.Role(rawValue: f.subject.role))
      role = parsed
    }
    return OrgRoster.Entry(
      version: f.version,
      organizationID: f.organizationID,
      seq: f.seq,
      prevHash: hex(f.prevHash),
      kind: f.kind,
      subject: OrgRoster.Subject(
        userID: f.subject.userID,
        role: role,
        rosterRoot: hex(f.subject.rosterRoot)
      ),
      createdAt: f.createdAt,
      signerUserID: f.signerUserID,
      signerDeviceID: f.signerDeviceID
    )
  }

  static func buildRawFields(domain: Data = OrgRoster.domainEntry, _ fields: [Data]) -> Data {
    var out = domain
    for field in fields {
      var length = UInt32(field.count).bigEndian
      Swift.withUnsafeBytes(of: &length) { out.append(contentsOf: $0) }
      out.append(field)
    }
    return out
  }

  static func expectOrgRosterError(
    rule: OrgRosterError.Rule,
    seq: UInt64? = nil,
    _ body: () throws -> some Any
  ) {
    do {
      _ = try body()
      Issue.record("Expected OrgRosterError(\(rule.rawValue)), but call succeeded")
    } catch let error as OrgRosterError {
      #expect(error.rule == rule)
      if let seq {
        #expect(error.seq == seq)
      }
    } catch {
      Issue.record("Expected OrgRosterError(\(rule.rawValue)), got \(error)")
    }
  }

  @Test func vectorCountsMatchContract() throws {
    #expect(Self.vectors.version == 1)
    #expect(Self.vectors.entries.count == 7)
    #expect(Self.vectors.verifyCases.count == 14)
    let userRosters = try Self.verifiedUserRosters()
    #expect(userRosters.count == Self.vectors.userRosters.count)
  }

  @Test(arguments: Self.vectors.entries)
  func entryMatchesVector(_ tc: Vectors.EntryVector) throws {
    let expected = try Self.makeEntry(tc.entry)
    let canonical = Self.hex(tc.canonical)

    let encoded = try OrgRoster.encode(expected)
    #expect(encoded == canonical)

    var zeroVersion = expected
    zeroVersion.version = 0
    #expect(try OrgRoster.encode(zeroVersion) == canonical)

    let decoded = try OrgRoster.decode(canonical)
    #expect(decoded == expected)

    let padded = Data([0xAA, 0xBB]) + canonical
    #expect(try OrgRoster.decode(padded.dropFirst(2)) == expected)

    let hash = OrgRoster.entryHash(canonical)
    #expect(hash == Self.hex(tc.entryHash))

    let signerKey = try Curve25519.Signing.PrivateKey(rawRepresentation: Self.hex(tc.signerSeed))
    #expect(signerKey.publicKey.isValidSignature(Self.hex(tc.signature), for: canonical))
  }

  @Test(arguments: Self.vectors.verifyCases)
  func verifyCaseMatchesVector(_ tc: Vectors.VerifyCaseVector) throws {
    let byName = try Self.verifiedUserRosters()
    let setNames = try #require(Self.vectors.userRosterSets[tc.userRosterSet])
    var index: [RosterKey: VerifiedRoster] = [:]
    for name in setNames {
      let ur = try #require(byName[name])
      index[RosterKey(userID: ur.userScope, root: ur.root)] = ur.roster
    }

    let records = tc.records.map { OrgRoster.Record(entry: Self.hex($0.entry), signature: Self.hex($0.signature)) }
    let pinned = tc.pinned.map { OrgRoster.Head(seq: $0.seq, hash: Self.hex($0.hash)) }
    let resolver: (String, Data) throws -> VerifiedRoster? = { userID, root in
      index[RosterKey(userID: userID, root: root)]
    }

    if tc.expectValid {
      let roster = try OrgRoster.verify(
        organizationID: tc.organizationID,
        records: records,
        pinned: pinned,
        userRoster: resolver
      )
      #expect(roster.organizationID == tc.organizationID)
      if let wantHead = tc.expectedHead {
        #expect(roster.head.seq == wantHead.seq)
        #expect(roster.head.hash == Self.hex(wantHead.hash))
      }
      let wantMembers = try (tc.expectedMembers ?? []).map { m in
        OrgRoster.Member(
          userID: m.userID,
          role: try #require(OrgRoster.Role(rawValue: m.role)),
          rosterRoot: Self.hex(m.rosterRoot)
        )
      }
      #expect(roster.members == wantMembers)
      for member in wantMembers {
        let lookedUp = try #require(roster.role(of: member.userID))
        #expect(lookedUp.0 == member.role)
        #expect(lookedUp.1 == member.rosterRoot)
      }
      #expect(roster.role(of: "user_nonexistent") == nil)
    } else {
      let code = try #require(tc.expectError)
      let wantRule = try #require(OrgRosterError.Rule(rawValue: code), "unknown expectError code \(code)")
      let wantSeq = try #require(tc.expectSeq)
      Self.expectOrgRosterError(rule: wantRule, seq: wantSeq) {
        try OrgRoster.verify(
          organizationID: tc.organizationID,
          records: records,
          pinned: pinned,
          userRoster: resolver
        )
      }
    }
  }

  @Test func decodeStrictnessRejectsMalformedInputs() throws {
    let foundVector = try #require(Self.vectors.entries.first { $0.name == "found_alice" })
    let raw = Self.hex(foundVector.canonical)
    let root = Self.hex(foundVector.entry.subject.rosterRoot)

    var trailing = raw
    trailing.append(0x00)
    Self.expectOrgRosterError(rule: .invalidEntry) { try OrgRoster.decode(trailing) }

    var wrongDomain = raw
    wrongDomain[0] ^= 0x01
    Self.expectOrgRosterError(rule: .invalidEntry) { try OrgRoster.decode(wrongDomain) }

    let truncatedLength = Data(raw.prefix(OrgRoster.domainEntry.count + 2))
    Self.expectOrgRosterError(rule: .invalidEntry) { try OrgRoster.decode(truncatedLength) }

    Self.expectOrgRosterError(rule: .invalidEntry) { try OrgRoster.decode(Data(raw.dropLast())) }

    let twoByteVersion = Self.buildRawFields([
      Data([1, 2]),
      Data("org_vec_01".utf8),
      Data(count: 8),
      Data(),
      Data("found".utf8),
      Data("user_alice".utf8),
      Data("admin".utf8),
      root,
      Data(count: 8),
      Data("user_alice".utf8),
      Data("dev_1".utf8),
    ])
    Self.expectOrgRosterError(rule: .invalidEntry) { try OrgRoster.decode(twoByteVersion) }

    var badVersion = raw
    badVersion[OrgRoster.domainEntry.count + 4] = 2
    Self.expectOrgRosterError(rule: .invalidEntry) { try OrgRoster.decode(badVersion) }

    let badSeqLen = Self.buildRawFields([
      Data([1]),
      Data("org_vec_01".utf8),
      Data(count: 4),
      Data(),
      Data("found".utf8),
      Data("user_alice".utf8),
      Data("admin".utf8),
      root,
      Data(count: 8),
      Data("user_alice".utf8),
      Data("dev_1".utf8),
    ])
    Self.expectOrgRosterError(rule: .invalidEntry) { try OrgRoster.decode(badSeqLen) }

    let badCreatedAtLen = Self.buildRawFields([
      Data([1]),
      Data("org_vec_01".utf8),
      Data(count: 8),
      Data(),
      Data("found".utf8),
      Data("user_alice".utf8),
      Data("admin".utf8),
      root,
      Data(count: 4),
      Data("user_alice".utf8),
      Data("dev_1".utf8),
    ])
    Self.expectOrgRosterError(rule: .invalidEntry) { try OrgRoster.decode(badCreatedAtLen) }

    let marker = Data("user_alice".utf8)
    let range = try #require(raw.range(of: marker))
    var nonUTF8UserID = raw
    nonUTF8UserID[range.lowerBound] = 0xFF
    Self.expectOrgRosterError(rule: .invalidEntry) { try OrgRoster.decode(nonUTF8UserID) }

    let unknownKindRaw = Self.buildRawFields([
      Data([1]),
      Data("org_vec_01".utf8),
      Data(count: 8),
      Data(),
      Data("promote".utf8),
      Data("user_alice".utf8),
      Data("admin".utf8),
      root,
      Data(count: 8),
      Data("user_alice".utf8),
      Data("dev_1".utf8),
    ])
    Self.expectOrgRosterError(rule: .invalidEntry) { try OrgRoster.decode(unknownKindRaw) }

    let unknownRoleRaw = Self.buildRawFields([
      Data([1]),
      Data("org_vec_01".utf8),
      Data(count: 8),
      Data(),
      Data("found".utf8),
      Data("user_alice".utf8),
      Data("owner".utf8),
      root,
      Data(count: 8),
      Data("user_alice".utf8),
      Data("dev_1".utf8),
    ])
    Self.expectOrgRosterError(rule: .invalidEntry) { try OrgRoster.decode(unknownRoleRaw) }

    Self.expectOrgRosterError(rule: .invalidEntry) {
      try OrgRoster.encode(
        OrgRoster.Entry(
          organizationID: "org_vec_01",
          seq: 1,
          prevHash: root,
          kind: "promote",
          subject: OrgRoster.Subject(userID: "user_alice", role: .admin),
          createdAt: 1_700_100_000_000,
          signerUserID: "user_alice",
          signerDeviceID: "dev_1"
        )
      )
    }
  }

  @Test func verifyCoversAdditionalRulesAndEdgeCases() throws {
    let byName = try Self.verifiedUserRosters()
    let alice = try #require(byName["alice_initial"])
    let bob = try #require(byName["bob"])
    let foundVec = try #require(Self.vectors.entries.first { $0.name == "found_alice" })
    let addBobVec = try #require(Self.vectors.entries.first { $0.name == "add_bob_admin" })
    let aliceKey = try Curve25519.Signing.PrivateKey(rawRepresentation: Self.hex(foundVec.signerSeed))
    let aliceDevID = foundVec.entry.signerDeviceID
    let rec0 = OrgRoster.Record(entry: Self.hex(foundVec.canonical), signature: Self.hex(foundVec.signature))
    let rec1 = OrgRoster.Record(entry: Self.hex(addBobVec.canonical), signature: Self.hex(addBobVec.signature))
    let h0 = OrgRoster.entryHash(rec0.entry)
    let h1 = OrgRoster.entryHash(rec1.entry)

    let resolver: (String, Data) throws -> VerifiedRoster? = { userID, root in
      if userID == alice.userScope && root == alice.root { return alice.roster }
      if userID == bob.userScope && root == bob.root { return bob.roster }
      return nil
    }

    Self.expectOrgRosterError(rule: .wrongOrganization, seq: 0) {
      try OrgRoster.verify(organizationID: "", records: [rec0], userRoster: resolver)
    }

    Self.expectOrgRosterError(rule: .emptyChain, seq: 0) {
      try OrgRoster.verify(organizationID: "org_vec_01", records: [], userRoster: resolver)
    }

    Self.expectOrgRosterError(rule: .rollback, seq: 0) {
      try OrgRoster.verify(
        organizationID: "org_vec_01",
        records: [],
        pinned: OrgRoster.Head(seq: 0, hash: h0),
        userRoster: resolver
      )
    }

    Self.expectOrgRosterError(rule: .invalidEntry, seq: 1) {
      try OrgRoster.verify(
        organizationID: "org_vec_01",
        records: [rec0, OrgRoster.Record(entry: Data("corrupt".utf8), signature: rec1.signature)],
        userRoster: resolver
      )
    }

    Self.expectOrgRosterError(rule: .badSignature, seq: 1) {
      try OrgRoster.verify(
        organizationID: "org_vec_01",
        records: [rec0, OrgRoster.Record(entry: rec1.entry, signature: Data(rec1.signature.prefix(10)))],
        userRoster: resolver
      )
    }

    var wrongPrev = h0
    wrongPrev[0] ^= 0xFF
    let badPrevEntry = try OrgRoster.encode(
      OrgRoster.Entry(
        organizationID: "org_vec_01",
        seq: 1,
        prevHash: wrongPrev,
        kind: .addMember,
        subject: OrgRoster.Subject(userID: bob.userScope, role: .member, rosterRoot: bob.root),
        createdAt: 1_700_100_001_000,
        signerUserID: alice.userScope,
        signerDeviceID: aliceDevID
      )
    )
    Self.expectOrgRosterError(rule: .badPrevHash, seq: 1) {
      try OrgRoster.verify(
        organizationID: "org_vec_01",
        records: [rec0, OrgRoster.Record(entry: badPrevEntry, signature: try aliceKey.signature(for: badPrevEntry))],
        userRoster: resolver
      )
    }

    let badFoundRoleEntry = try OrgRoster.encode(
      OrgRoster.Entry(
        organizationID: "org_vec_01",
        seq: 0,
        kind: .found,
        subject: OrgRoster.Subject(userID: alice.userScope, role: .member, rosterRoot: alice.root),
        createdAt: 1_700_100_000_000,
        signerUserID: alice.userScope,
        signerDeviceID: aliceDevID
      )
    )
    Self.expectOrgRosterError(rule: .invalidFound, seq: 0) {
      try OrgRoster.verify(
        organizationID: "org_vec_01",
        records: [OrgRoster.Record(entry: badFoundRoleEntry, signature: try aliceKey.signature(for: badFoundRoleEntry))],
        userRoster: resolver
      )
    }

    let badFoundSignerEntry = try OrgRoster.encode(
      OrgRoster.Entry(
        organizationID: "org_vec_01",
        seq: 0,
        kind: .found,
        subject: OrgRoster.Subject(userID: alice.userScope, role: .admin, rosterRoot: alice.root),
        createdAt: 1_700_100_000_000,
        signerUserID: bob.userScope,
        signerDeviceID: aliceDevID
      )
    )
    Self.expectOrgRosterError(rule: .invalidFound, seq: 0) {
      try OrgRoster.verify(
        organizationID: "org_vec_01",
        records: [OrgRoster.Record(entry: badFoundSignerEntry, signature: try aliceKey.signature(for: badFoundSignerEntry))],
        userRoster: resolver
      )
    }

    let dupMemberEntry = try OrgRoster.encode(
      OrgRoster.Entry(
        organizationID: "org_vec_01",
        seq: 2,
        prevHash: h1,
        kind: .addMember,
        subject: OrgRoster.Subject(userID: bob.userScope, role: .member, rosterRoot: bob.root),
        createdAt: 1_700_100_002_000,
        signerUserID: alice.userScope,
        signerDeviceID: aliceDevID
      )
    )
    Self.expectOrgRosterError(rule: .memberAlreadyExists, seq: 2) {
      try OrgRoster.verify(
        organizationID: "org_vec_01",
        records: [rec0, rec1, OrgRoster.Record(entry: dupMemberEntry, signature: try aliceKey.signature(for: dupMemberEntry))],
        userRoster: resolver
      )
    }

    let missingMemberEntry = try OrgRoster.encode(
      OrgRoster.Entry(
        organizationID: "org_vec_01",
        seq: 1,
        prevHash: h0,
        kind: .setRole,
        subject: OrgRoster.Subject(userID: bob.userScope, role: .admin),
        createdAt: 1_700_100_001_000,
        signerUserID: alice.userScope,
        signerDeviceID: aliceDevID
      )
    )
    Self.expectOrgRosterError(rule: .memberNotFound, seq: 1) {
      try OrgRoster.verify(
        organizationID: "org_vec_01",
        records: [rec0, OrgRoster.Record(entry: missingMemberEntry, signature: try aliceKey.signature(for: missingMemberEntry))],
        userRoster: resolver
      )
    }

    let missingRemoveEntry = try OrgRoster.encode(
      OrgRoster.Entry(
        organizationID: "org_vec_01",
        seq: 1,
        prevHash: h0,
        kind: .removeMember,
        subject: OrgRoster.Subject(userID: bob.userScope),
        createdAt: 1_700_100_001_000,
        signerUserID: alice.userScope,
        signerDeviceID: aliceDevID
      )
    )
    Self.expectOrgRosterError(rule: .memberNotFound, seq: 1) {
      try OrgRoster.verify(
        organizationID: "org_vec_01",
        records: [rec0, OrgRoster.Record(entry: missingRemoveEntry, signature: try aliceKey.signature(for: missingRemoveEntry))],
        userRoster: resolver
      )
    }

    struct LookupFailure: Error {}
    Self.expectOrgRosterError(rule: .rosterUnavailable, seq: 0) {
      try OrgRoster.verify(organizationID: "org_vec_01", records: [rec0]) { _, _ in
        throw LookupFailure()
      }
    }

    Self.expectOrgRosterError(rule: .rosterUnavailable, seq: 0) {
      try OrgRoster.verify(organizationID: "org_vec_01", records: [rec0]) { _, _ in
        bob.roster
      }
    }

    let hostedKey = Curve25519.Signing.PrivateKey()
    let hostedID = try DeviceRoster.deviceID(hostedKey.publicKey.rawRepresentation)
    let rosterWithHosted = VerifiedRoster(
      userScope: alice.userScope,
      genesisHash: alice.root,
      head: alice.roster.head,
      devices: alice.roster.devices + [
        RosterDevice(
          id: hostedID,
          kind: .hostedService,
          label: "Gateway",
          signingPub: hostedKey.publicKey.rawRepresentation,
          sealingPub: Data(repeating: 0x79, count: 32),
          cloudID: "",
          isActive: true,
          addedSeq: 2,
          addedAt: 1_700_000_006_000,
          addedBy: aliceDevID
        )
      ]
    )
    let hostedSignedEntry = try OrgRoster.encode(
      OrgRoster.Entry(
        organizationID: "org_vec_01",
        seq: 1,
        prevHash: h0,
        kind: .addMember,
        subject: OrgRoster.Subject(userID: bob.userScope, role: .member, rosterRoot: bob.root),
        createdAt: 1_700_100_001_000,
        signerUserID: alice.userScope,
        signerDeviceID: hostedID
      )
    )
    Self.expectOrgRosterError(rule: .unauthorizedSigner, seq: 1) {
      try OrgRoster.verify(
        organizationID: "org_vec_01",
        records: [rec0, OrgRoster.Record(entry: hostedSignedEntry, signature: try hostedKey.signature(for: hostedSignedEntry))]
      ) { userID, root in
        userID == alice.userScope && root == alice.root ? rosterWithHosted : nil
      }
    }

    let unknownKey = Curve25519.Signing.PrivateKey()
    let unknownDevID = try DeviceRoster.deviceID(unknownKey.publicKey.rawRepresentation)
    let unknownDevEntry = try OrgRoster.encode(
      OrgRoster.Entry(
        organizationID: "org_vec_01",
        seq: 1,
        prevHash: h0,
        kind: .addMember,
        subject: OrgRoster.Subject(userID: bob.userScope, role: .member, rosterRoot: bob.root),
        createdAt: 1_700_100_001_000,
        signerUserID: alice.userScope,
        signerDeviceID: unknownDevID
      )
    )
    Self.expectOrgRosterError(rule: .unauthorizedSigner, seq: 1) {
      try OrgRoster.verify(
        organizationID: "org_vec_01",
        records: [rec0, OrgRoster.Record(entry: unknownDevEntry, signature: try unknownKey.signature(for: unknownDevEntry))],
        userRoster: resolver
      )
    }

    let legacySealingPub = Curve25519.KeyAgreement.PrivateKey().publicKey.rawRepresentation
    let legacyDevID = try DeviceRoster.legacyDeviceID(legacySealingPub)
    let rosterWithLegacy = VerifiedRoster(
      userScope: alice.userScope,
      genesisHash: alice.root,
      head: alice.roster.head,
      devices: alice.roster.devices + [
        RosterDevice(
          id: legacyDevID,
          kind: .browser,
          label: "Legacy Browser",
          signingPub: Data(),
          sealingPub: legacySealingPub,
          cloudID: "",
          isActive: true,
          addedSeq: 2,
          addedAt: 1_700_000_005_000,
          addedBy: aliceDevID
        )
      ]
    )
    let legacySignedEntry = try OrgRoster.encode(
      OrgRoster.Entry(
        organizationID: "org_vec_01",
        seq: 1,
        prevHash: h0,
        kind: .addMember,
        subject: OrgRoster.Subject(userID: bob.userScope, role: .member, rosterRoot: bob.root),
        createdAt: 1_700_100_001_000,
        signerUserID: alice.userScope,
        signerDeviceID: legacyDevID
      )
    )
    Self.expectOrgRosterError(rule: .unauthorizedSigner, seq: 1) {
      try OrgRoster.verify(
        organizationID: "org_vec_01",
        records: [rec0, OrgRoster.Record(entry: legacySignedEntry, signature: try aliceKey.signature(for: legacySignedEntry))]
      ) { userID, root in
        userID == alice.userScope && root == alice.root ? rosterWithLegacy : nil
      }
    }

    let pinnedAtHead = try OrgRoster.verify(
      organizationID: "org_vec_01",
      records: [rec0, rec1],
      pinned: OrgRoster.Head(seq: 1, hash: h1)
    ) { _, _ in
      throw LookupFailure()
    }
    #expect(pinnedAtHead.head == OrgRoster.Head(seq: 1, hash: h1))
    #expect(pinnedAtHead.members.map(\.userID) == ["user_alice", "user_bob"])

    Self.expectOrgRosterError(rule: .rollback, seq: 2) {
      try OrgRoster.verify(
        organizationID: "org_vec_01",
        records: [rec0, rec1],
        pinned: OrgRoster.Head(seq: UInt64.max, hash: h1),
        userRoster: resolver
      )
    }

    let head = OrgRoster.Head(seq: 6, hash: h1)
    let encodedHead = try JSONEncoder().encode(head)
    let decodedHead = try JSONDecoder().decode(OrgRoster.Head.self, from: encodedHead)
    #expect(decodedHead == head)
  }
}
