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
      var pinned: HeadVector?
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
      var expectPendingRefound: Bool?
      var memberUserID: String?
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
        pinned: ur.pinned.map { RosterHead(seq: $0.seq, hash: hex($0.hash)) } ?? RosterHead(seq: 0, hash: root)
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
    #expect(Self.vectors.verifyCases.count == 19)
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
      var roster = try OrgRoster.verify(
        organizationID: tc.organizationID,
        records: records,
        pinned: pinned,
        userRoster: resolver
      )
      if tc.expectPendingRefound == true {
        #expect(roster.pendingRefound != nil)
        #expect(roster.members.isEmpty)
        roster = try OrgRoster.verifyAsMember(
          organizationID: tc.organizationID,
          records: records,
          pinned: pinned,
          memberUserID: try #require(tc.memberUserID),
          userRoster: resolver
        )
      }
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
    Self.expectOrgRosterError(rule: .unknownEntryKind) { try OrgRoster.decode(unknownKindRaw) }

    let emptyKindRaw = Self.buildRawFields([
      Data([1]),
      Data("org_vec_01".utf8),
      Data(count: 8),
      Data(),
      Data(),
      Data("user_alice".utf8),
      Data("admin".utf8),
      root,
      Data(count: 8),
      Data("user_alice".utf8),
      Data("dev_1".utf8),
    ])
    Self.expectOrgRosterError(rule: .invalidEntry) { try OrgRoster.decode(emptyKindRaw) }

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

    Self.expectOrgRosterError(rule: .unknownEntryKind) {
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

    Self.expectOrgRosterError(rule: .invalidEntry) {
      try OrgRoster.encode(
        OrgRoster.Entry(
          organizationID: "org_vec_01",
          seq: 1,
          prevHash: root,
          kind: "",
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

  @Test func unknownEntryKindFailsClosedWithUpgradeGuidance() throws {
    let byName = try Self.verifiedUserRosters()
    let alice = try #require(byName["alice_initial"])
    let foundVec = try #require(Self.vectors.entries.first { $0.name == "found_alice" })
    let aliceKey = try Curve25519.Signing.PrivateKey(rawRepresentation: Self.hex(foundVec.signerSeed))
    let aliceDevID = foundVec.entry.signerDeviceID
    let rec0 = OrgRoster.Record(entry: Self.hex(foundVec.canonical), signature: Self.hex(foundVec.signature))
    let h0 = OrgRoster.entryHash(rec0.entry)

    var seq1 = Data()
    seq1.appendUInt64(1)
    var created1 = Data()
    created1.appendUInt64(1_700_100_001_000)

    let unknownRaw = Self.buildRawFields([
      Data([OrgRoster.entryVersion]),
      Data("org_vec_01".utf8),
      seq1,
      h0,
      Data("future_org_action".utf8),
      Data(alice.userScope.utf8),
      Data("admin".utf8),
      Data(),
      created1,
      Data(alice.userScope.utf8),
      Data(aliceDevID.utf8),
    ])
    let unknownRec = OrgRoster.Record(
      entry: unknownRaw,
      signature: try aliceKey.signature(for: unknownRaw)
    )

    let resolver: (String, Data) throws -> VerifiedRoster? = { userID, root in
      userID == alice.userScope && root == alice.root ? alice.roster : nil
    }

    do {
      _ = try OrgRoster.verify(
        organizationID: "org_vec_01",
        records: [rec0, unknownRec],
        userRoster: resolver
      )
      Issue.record("Expected OrgRosterError(.unknownEntryKind), but verify succeeded")
    } catch let error as OrgRosterError {
      #expect(error.rule == .unknownEntryKind)
      #expect(error.seq == 1)
      #expect(error.description.contains("Upgrade Bossanova on this machine"))
      #expect(error.description.contains("organization roster uses a newer format"))
      #expect(error.description.contains("unknown kind future_org_action"))
      #expect(error.localizedDescription == error.description)
    }

    // Forged or unlinked unknown-kind entries must fail tampering checks rather than upgrade.
    let badSigRec = OrgRoster.Record(entry: unknownRaw, signature: Data(repeating: 0, count: 64))
    Self.expectOrgRosterError(rule: .badSignature, seq: 1) {
      try OrgRoster.verify(
        organizationID: "org_vec_01",
        records: [rec0, badSigRec],
        userRoster: resolver
      )
    }
    let unlinkedRaw = Self.buildRawFields([
      Data([OrgRoster.entryVersion]),
      Data("org_vec_01".utf8),
      seq1,
      Data(repeating: 0xBE, count: 32),
      Data("future_org_action".utf8),
      Data(alice.userScope.utf8),
      Data("admin".utf8),
      Data(),
      created1,
      Data(alice.userScope.utf8),
      Data(aliceDevID.utf8),
    ])
    let unlinkedRec = OrgRoster.Record(
      entry: unlinkedRaw,
      signature: try aliceKey.signature(for: unlinkedRaw)
    )
    Self.expectOrgRosterError(rule: .badPrevHash, seq: 1) {
      try OrgRoster.verify(
        organizationID: "org_vec_01",
        records: [rec0, unlinkedRec],
        userRoster: resolver
      )
    }

    let emptyKindRaw = Self.buildRawFields([
      Data([OrgRoster.entryVersion]),
      Data("org_vec_01".utf8),
      seq1,
      h0,
      Data(),
      Data(alice.userScope.utf8),
      Data("admin".utf8),
      Data(),
      created1,
      Data(alice.userScope.utf8),
      Data(aliceDevID.utf8),
    ])
    let emptyKindRec = OrgRoster.Record(
      entry: emptyKindRaw,
      signature: try aliceKey.signature(for: emptyKindRaw)
    )
    Self.expectOrgRosterError(rule: .invalidEntry, seq: 1) {
      try OrgRoster.verify(
        organizationID: "org_vec_01",
        records: [rec0, emptyKindRec],
        userRoster: resolver
      )
    }

    #expect(throws: RosterError.unknownEntryKind) {
      try OrgRoster.verify(organizationID: "org_vec_01", records: [rec0]) { _, _ in
        throw RosterError.unknownEntryKind
      }
    }
  }

  @Test func unknownEntryKindRejectsRefoundSpoofingAndPendingRefound() throws {
    let orgID = "org_vec_01"
    let byName = try Self.verifiedUserRosters()
    let alice = try #require(byName["alice_initial"])
    let foundVec = try #require(Self.vectors.entries.first { $0.name == "found_alice" })
    let aliceKey = try Curve25519.Signing.PrivateKey(rawRepresentation: Self.hex(foundVec.signerSeed))
    let aliceDevID = foundVec.entry.signerDeviceID
    let rec0 = OrgRoster.Record(entry: Self.hex(foundVec.canonical), signature: Self.hex(foundVec.signature))
    let h0 = OrgRoster.entryHash(rec0.entry)
    let pin0 = OrgRoster.Head(seq: 0, hash: h0)

    let evilUserID = "user_evil"
    let evilKey = Curve25519.Signing.PrivateKey()
    let evilPub = evilKey.publicKey.rawRepresentation
    let evilDevID = try DeviceRoster.deviceID(evilPub)
    let evilGenesisRaw = try DeviceRoster.encode(
      RosterEntry(
        userScope: evilUserID,
        seq: 0,
        kind: .genesis,
        deviceID: evilDevID,
        deviceKind: .daemon,
        label: "Evil",
        signingPub: evilPub,
        createdAt: 1_700_000_000_000,
        signer: evilDevID
      )
    )
    let evilGenesis = RosterRecord(entry: evilGenesisRaw, signature: try evilKey.signature(for: evilGenesisRaw))
    let evilRoster = try RosterVerifier.verify(userScope: evilUserID, records: [evilGenesis])

    let evilResetKey = Curve25519.Signing.PrivateKey()
    let evilResetPub = evilResetKey.publicKey.rawRepresentation
    let evilResetDevID = try DeviceRoster.deviceID(evilResetPub)
    let evilResetRaw = try DeviceRoster.encode(
      RosterEntry(
        userScope: evilUserID,
        seq: 1,
        prevHash: evilRoster.genesisHash,
        kind: .reset,
        deviceID: evilResetDevID,
        deviceKind: .daemon,
        label: "Evil Reset",
        signingPub: evilResetPub,
        createdAt: 1_700_000_005_000,
        signer: evilResetDevID
      )
    )
    let evilResetRec = RosterRecord(entry: evilResetRaw, signature: try evilResetKey.signature(for: evilResetRaw))
    let evilResetRoster = try RosterVerifier.verify(
      userScope: evilUserID,
      records: [evilGenesis, evilResetRec]
    )

    func makeUnknown(
      seq: UInt64,
      prevHash: Data,
      signerUserID: String,
      signerDeviceID: String,
      key: Curve25519.Signing.PrivateKey
    ) throws -> OrgRoster.Record {
      var seqRaw = Data()
      seqRaw.appendUInt64(seq)
      var createdRaw = Data()
      createdRaw.appendUInt64(1_700_100_010_000 + seq)
      let raw = Self.buildRawFields([
        Data([OrgRoster.entryVersion]),
        Data(orgID.utf8),
        seqRaw,
        prevHash,
        Data("future_org_action".utf8),
        Data(signerUserID.utf8),
        Data("admin".utf8),
        Data(),
        createdRaw,
        Data(signerUserID.utf8),
        Data(signerDeviceID.utf8),
      ])
      return OrgRoster.Record(entry: raw, signature: try key.signature(for: raw))
    }

    let addEvilRaw = try OrgRoster.encode(
      OrgRoster.Entry(
        organizationID: orgID,
        seq: 1,
        prevHash: h0,
        kind: .addMember,
        subject: OrgRoster.Subject(userID: evilUserID, role: .admin, rosterRoot: evilRoster.genesisHash),
        createdAt: 1_700_100_001_000,
        signerUserID: alice.userScope,
        signerDeviceID: aliceDevID
      )
    )
    let addEvilDummy = OrgRoster.Record(entry: addEvilRaw, signature: Data(repeating: 0, count: 64))
    let addEvilHash = OrgRoster.entryHash(addEvilRaw)

    // 1. Exact f15 attack: trailing dummy refound cannot skip signature checks before an
    //    unknown-kind entry.
    let unknownByEvilAt2 = try makeUnknown(
      seq: 2,
      prevHash: addEvilHash,
      signerUserID: evilUserID,
      signerDeviceID: evilDevID,
      key: evilKey
    )
    let dummyRefoundRaw = try OrgRoster.encode(
      OrgRoster.Entry(
        organizationID: orgID,
        seq: 3,
        prevHash: OrgRoster.entryHash(unknownByEvilAt2.entry),
        kind: .refound,
        subject: OrgRoster.Subject(userID: evilUserID, role: .admin, rosterRoot: evilRoster.genesisHash),
        createdAt: 1_700_100_003_000,
        signerUserID: evilUserID,
        signerDeviceID: evilDevID
      )
    )
    let dummyRefound = OrgRoster.Record(entry: dummyRefoundRaw, signature: Data(repeating: 0, count: 64))
    let f15Resolver: (String, Data) throws -> VerifiedRoster? = { userID, root in
      if userID == alice.userScope && root == alice.root { return alice.roster }
      if userID == evilUserID && root == evilRoster.genesisHash { return evilRoster }
      return nil
    }
    Self.expectOrgRosterError(rule: .badSignature, seq: 1) {
      try OrgRoster.verify(
        organizationID: orgID,
        records: [rec0, addEvilDummy, unknownByEvilAt2, dummyRefound],
        pinned: pin0,
        userRoster: f15Resolver
      )
    }
    Self.expectOrgRosterError(rule: .badSignature, seq: 1) {
      try OrgRoster.verify(
        organizationID: orgID,
        records: [rec0, addEvilDummy, unknownByEvilAt2, dummyRefound],
        userRoster: f15Resolver
      )
    }

    // 2. Pending-refound attack: unknown-kind entry appended after an untrusted refound must fail
    //    with untrustedRefound, NOT unknownEntryKind.
    let removeAliceRaw = try OrgRoster.encode(
      OrgRoster.Entry(
        organizationID: orgID,
        seq: 2,
        prevHash: addEvilHash,
        kind: .removeMember,
        subject: OrgRoster.Subject(userID: alice.userScope),
        createdAt: 1_700_100_002_000,
        signerUserID: evilUserID,
        signerDeviceID: evilDevID
      )
    )
    let removeAliceDummy = OrgRoster.Record(entry: removeAliceRaw, signature: Data(repeating: 0, count: 64))
    let evilRefoundRaw = try OrgRoster.encode(
      OrgRoster.Entry(
        organizationID: orgID,
        seq: 3,
        prevHash: OrgRoster.entryHash(removeAliceRaw),
        kind: .refound,
        subject: OrgRoster.Subject(userID: evilUserID, role: .admin, rosterRoot: evilResetRoster.genesisHash),
        createdAt: 1_700_100_003_000,
        signerUserID: evilUserID,
        signerDeviceID: evilResetDevID
      )
    )
    let evilRefound = OrgRoster.Record(
      entry: evilRefoundRaw,
      signature: try evilResetKey.signature(for: evilRefoundRaw)
    )
    let unknownAfterRefound = try makeUnknown(
      seq: 4,
      prevHash: OrgRoster.entryHash(evilRefoundRaw),
      signerUserID: evilUserID,
      signerDeviceID: evilResetDevID,
      key: evilResetKey
    )
    let pendingRefoundRecords = [rec0, addEvilDummy, removeAliceDummy, evilRefound, unknownAfterRefound]
    let resetResolver: (String, Data) throws -> VerifiedRoster? = { userID, root in
      if userID == alice.userScope && root == alice.root { return alice.roster }
      if userID == evilUserID && root == evilResetRoster.genesisHash { return evilResetRoster }
      return nil
    }
    Self.expectOrgRosterError(rule: .untrustedRefound, seq: 3) {
      try OrgRoster.verify(
        organizationID: orgID,
        records: pendingRefoundRecords,
        pinned: pin0,
        userRoster: resetResolver
      )
    }
    Self.expectOrgRosterError(rule: .untrustedRefound, seq: 3) {
      try OrgRoster.verifyAsMember(
        organizationID: orgID,
        records: pendingRefoundRecords,
        pinned: pin0,
        memberUserID: alice.userScope,
        userRoster: resetResolver
      )
    }

    // 3. Legitimate unknown-kind entry signed by active admin after, at, or before a matching
    //    pinned head throws unknownEntryKind; a mismatched pin throws fork.
    let unknownByAlice = try makeUnknown(
      seq: 1,
      prevHash: h0,
      signerUserID: alice.userScope,
      signerDeviceID: aliceDevID,
      key: aliceKey
    )
    Self.expectOrgRosterError(rule: .unknownEntryKind, seq: 1) {
      try OrgRoster.verify(
        organizationID: orgID,
        records: [rec0, unknownByAlice],
        pinned: pin0,
        userRoster: f15Resolver
      )
    }
    Self.expectOrgRosterError(rule: .unknownEntryKind, seq: 1) {
      try OrgRoster.verifyAsMember(
        organizationID: orgID,
        records: [rec0, unknownByAlice],
        pinned: pin0,
        memberUserID: alice.userScope,
        userRoster: f15Resolver
      )
    }
    let unknownHash = OrgRoster.entryHash(unknownByAlice.entry)
    let pinAtUnknown = OrgRoster.Head(seq: 1, hash: unknownHash)
    Self.expectOrgRosterError(rule: .unknownEntryKind, seq: 1) {
      try OrgRoster.verify(
        organizationID: orgID,
        records: [rec0, unknownByAlice],
        pinned: pinAtUnknown,
        userRoster: f15Resolver
      )
    }
    let laterAddRaw = try OrgRoster.encode(
      OrgRoster.Entry(
        organizationID: orgID,
        seq: 2,
        prevHash: unknownHash,
        kind: .addMember,
        subject: OrgRoster.Subject(userID: evilUserID, role: .member, rosterRoot: evilRoster.genesisHash),
        createdAt: 1_700_100_012_000,
        signerUserID: alice.userScope,
        signerDeviceID: aliceDevID
      )
    )
    let laterAdd = OrgRoster.Record(entry: laterAddRaw, signature: try aliceKey.signature(for: laterAddRaw))
    let pinPastUnknown = OrgRoster.Head(seq: 2, hash: OrgRoster.entryHash(laterAddRaw))
    Self.expectOrgRosterError(rule: .unknownEntryKind, seq: 1) {
      try OrgRoster.verify(
        organizationID: orgID,
        records: [rec0, unknownByAlice, laterAdd],
        pinned: pinPastUnknown,
        userRoster: f15Resolver
      )
    }
    Self.expectOrgRosterError(rule: .fork, seq: 2) {
      try OrgRoster.verify(
        organizationID: orgID,
        records: [rec0, unknownByAlice, laterAdd],
        pinned: OrgRoster.Head(seq: 2, hash: h0),
        userRoster: f15Resolver
      )
    }

    // 4. Member's own refound followed by a validly signed unknown kind surfaces unknownEntryKind
    //    via verifyAsMember, while other members and plain verify still report untrustedRefound.
    let aliceVec = try #require(Self.vectors.userRosters.first { $0.name == "alice_initial" })
    let aliceBaseRecords = aliceVec.records.map {
      RosterRecord(entry: Self.hex($0.entry), signature: Self.hex($0.signature))
    }
    let aliceResetKey = Curve25519.Signing.PrivateKey()
    let aliceResetPub = aliceResetKey.publicKey.rawRepresentation
    let aliceResetDevID = try DeviceRoster.deviceID(aliceResetPub)
    let aliceResetRaw = try DeviceRoster.encode(
      RosterEntry(
        userScope: alice.userScope,
        seq: UInt64(aliceBaseRecords.count),
        prevHash: alice.roster.head.hash,
        kind: .reset,
        deviceID: aliceResetDevID,
        deviceKind: .daemon,
        label: "Alice Reset",
        signingPub: aliceResetPub,
        createdAt: 1_700_000_009_000,
        signer: aliceResetDevID
      )
    )
    let aliceResetRec = RosterRecord(
      entry: aliceResetRaw,
      signature: try aliceResetKey.signature(for: aliceResetRaw)
    )
    let aliceResetRoster = try RosterVerifier.verify(
      userScope: alice.userScope,
      records: aliceBaseRecords + [aliceResetRec]
    )
    let aliceRefoundRaw = try OrgRoster.encode(
      OrgRoster.Entry(
        organizationID: orgID,
        seq: 1,
        prevHash: h0,
        kind: .refound,
        subject: OrgRoster.Subject(userID: alice.userScope, role: .admin, rosterRoot: aliceResetRoster.genesisHash),
        createdAt: 1_700_100_005_000,
        signerUserID: alice.userScope,
        signerDeviceID: aliceResetDevID
      )
    )
    let aliceRefound = OrgRoster.Record(
      entry: aliceRefoundRaw,
      signature: try aliceResetKey.signature(for: aliceRefoundRaw)
    )
    let unknownAfterOwnRefound = try makeUnknown(
      seq: 2,
      prevHash: OrgRoster.entryHash(aliceRefound.entry),
      signerUserID: alice.userScope,
      signerDeviceID: aliceResetDevID,
      key: aliceResetKey
    )
    let ownRefoundResolver: (String, Data) throws -> VerifiedRoster? = { userID, root in
      if userID == alice.userScope && root == aliceResetRoster.genesisHash { return aliceResetRoster }
      return nil
    }
    Self.expectOrgRosterError(rule: .unknownEntryKind, seq: 2) {
      try OrgRoster.verifyAsMember(
        organizationID: orgID,
        records: [rec0, aliceRefound, unknownAfterOwnRefound],
        pinned: pin0,
        memberUserID: alice.userScope,
        userRoster: ownRefoundResolver
      )
    }
    Self.expectOrgRosterError(rule: .untrustedRefound, seq: 1) {
      try OrgRoster.verify(
        organizationID: orgID,
        records: [rec0, aliceRefound, unknownAfterOwnRefound],
        pinned: pin0,
        userRoster: ownRefoundResolver
      )
    }
    Self.expectOrgRosterError(rule: .untrustedRefound, seq: 1) {
      try OrgRoster.verifyAsMember(
        organizationID: orgID,
        records: [rec0, aliceRefound, unknownAfterOwnRefound],
        pinned: pin0,
        memberUserID: "user_other",
        userRoster: ownRefoundResolver
      )
    }
    let forgedAfterOwnRefound = OrgRoster.Record(
      entry: unknownAfterOwnRefound.entry,
      signature: Data(repeating: 0, count: 64)
    )
    Self.expectOrgRosterError(rule: .badSignature, seq: 2) {
      try OrgRoster.verifyAsMember(
        organizationID: orgID,
        records: [rec0, aliceRefound, forgedAfterOwnRefound],
        pinned: pin0,
        memberUserID: alice.userScope,
        userRoster: ownRefoundResolver
      )
    }
  }

  @Test func verifyAsMemberRejectsUntrustedRefoundBeforeMemberRosterLookup() throws {
    let orgID = "org_vec_01"
    let byName = try Self.verifiedUserRosters()
    let alice = try #require(byName["alice_initial"])
    let foundVec = try #require(Self.vectors.entries.first { $0.name == "found_alice" })
    let aliceDevID = foundVec.entry.signerDeviceID
    let rec0 = OrgRoster.Record(entry: Self.hex(foundVec.canonical), signature: Self.hex(foundVec.signature))
    let h0 = OrgRoster.entryHash(rec0.entry)
    let pin0 = OrgRoster.Head(seq: 0, hash: h0)

    let malloryUserID = "user_mallory"
    let malloryKey = Curve25519.Signing.PrivateKey()
    let malloryPub = malloryKey.publicKey.rawRepresentation
    let malloryDevID = try DeviceRoster.deviceID(malloryPub)
    let malloryGenesisRaw = try DeviceRoster.encode(
      RosterEntry(
        userScope: malloryUserID,
        seq: 0,
        kind: .genesis,
        deviceID: malloryDevID,
        deviceKind: .daemon,
        label: "Mallory",
        signingPub: malloryPub,
        createdAt: 1_700_000_000_000,
        signer: malloryDevID
      )
    )
    let malloryGenesis = RosterRecord(
      entry: malloryGenesisRaw,
      signature: try malloryKey.signature(for: malloryGenesisRaw)
    )
    let malloryRoot = DeviceRoster.entryHash(malloryGenesisRaw)

    let malloryResetKey = Curve25519.Signing.PrivateKey()
    let malloryResetPub = malloryResetKey.publicKey.rawRepresentation
    let malloryResetDevID = try DeviceRoster.deviceID(malloryResetPub)
    let malloryResetRaw = try DeviceRoster.encode(
      RosterEntry(
        userScope: malloryUserID,
        seq: 1,
        prevHash: malloryRoot,
        kind: .reset,
        deviceID: malloryResetDevID,
        deviceKind: .daemon,
        label: "Mallory Reset",
        signingPub: malloryResetPub,
        createdAt: 1_700_000_005_000,
        signer: malloryResetDevID
      )
    )
    let malloryResetRec = RosterRecord(
      entry: malloryResetRaw,
      signature: try malloryResetKey.signature(for: malloryResetRaw)
    )
    let malloryResetRoster = try RosterVerifier.verify(
      userScope: malloryUserID,
      records: [malloryGenesis, malloryResetRec]
    )

    let addMalloryRaw = try OrgRoster.encode(
      OrgRoster.Entry(
        organizationID: orgID,
        seq: 1,
        prevHash: h0,
        kind: .addMember,
        subject: OrgRoster.Subject(userID: malloryUserID, role: .admin, rosterRoot: malloryRoot),
        createdAt: 1_700_100_001_000,
        signerUserID: alice.userScope,
        signerDeviceID: aliceDevID
      )
    )
    let addMallory = OrgRoster.Record(entry: addMalloryRaw, signature: Data(repeating: 0, count: 64))
    let addMalloryHash = OrgRoster.entryHash(addMalloryRaw)

    let removeAliceRaw = try OrgRoster.encode(
      OrgRoster.Entry(
        organizationID: orgID,
        seq: 2,
        prevHash: addMalloryHash,
        kind: .removeMember,
        subject: OrgRoster.Subject(userID: alice.userScope),
        createdAt: 1_700_100_002_000,
        signerUserID: malloryUserID,
        signerDeviceID: malloryDevID
      )
    )
    let removeAlice = OrgRoster.Record(entry: removeAliceRaw, signature: Data(repeating: 0, count: 64))
    let removeAliceHash = OrgRoster.entryHash(removeAliceRaw)

    let refoundMalloryRaw = try OrgRoster.encode(
      OrgRoster.Entry(
        organizationID: orgID,
        seq: 3,
        prevHash: removeAliceHash,
        kind: .refound,
        subject: OrgRoster.Subject(userID: malloryUserID, role: .admin, rosterRoot: malloryRoot),
        createdAt: 1_700_100_003_000,
        signerUserID: malloryUserID,
        signerDeviceID: malloryResetDevID
      )
    )
    let refoundMallory = OrgRoster.Record(
      entry: refoundMalloryRaw,
      signature: try malloryResetKey.signature(for: refoundMalloryRaw)
    )
    let records = [rec0, addMallory, removeAlice, refoundMallory]

    for memberUserID in [alice.userScope, ""] {
      var lookups: [String] = []
      Self.expectOrgRosterError(rule: .untrustedRefound, seq: 3) {
        try OrgRoster.verifyAsMember(
          organizationID: orgID,
          records: records,
          pinned: pin0,
          memberUserID: memberUserID
        ) { userID, _ in
          lookups.append(userID)
          if userID == malloryUserID {
            throw RosterError.unknownEntryKind
          }
          return alice.roster
        }
      }
      #expect(lookups.isEmpty)
    }

    // Structural refound preconditions still fire before the trust check.
    let invalidRefoundRaw = try OrgRoster.encode(
      OrgRoster.Entry(
        organizationID: orgID,
        seq: 2,
        prevHash: addMalloryHash,
        kind: .refound,
        subject: OrgRoster.Subject(userID: malloryUserID, role: .admin, rosterRoot: malloryRoot),
        createdAt: 1_700_100_002_000,
        signerUserID: malloryUserID,
        signerDeviceID: malloryResetDevID
      )
    )
    let invalidRefound = OrgRoster.Record(
      entry: invalidRefoundRaw,
      signature: try malloryResetKey.signature(for: invalidRefoundRaw)
    )
    var invalidLookups: [String] = []
    Self.expectOrgRosterError(rule: .invalidRefound, seq: 2) {
      try OrgRoster.verifyAsMember(
        organizationID: orgID,
        records: [rec0, addMallory, invalidRefound],
        pinned: pin0,
        memberUserID: alice.userScope
      ) { userID, _ in
        invalidLookups.append(userID)
        throw RosterError.unknownEntryKind
      }
    }
    #expect(invalidLookups.isEmpty)

    // Public verify still returns a Roster with pendingRefound set when given a valid refounder roster.
    let pending = try OrgRoster.verify(
      organizationID: orgID,
      records: records,
      pinned: pin0
    ) { userID, root in
      if userID == malloryUserID && root == malloryRoot { return malloryResetRoster }
      if userID == alice.userScope && root == alice.root { return alice.roster }
      return nil
    }
    #expect(pending.pendingRefound?.seq == 3)
    #expect(pending.pendingRefound?.userID == malloryUserID)
    #expect(pending.members.isEmpty)
  }
}
