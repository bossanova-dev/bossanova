import BossCore
import BossCrypto
import BossProto
import Connect
#if canImport(CryptoKit)
import CryptoKit
#else
import Crypto
#endif
import Foundation
import SwiftProtobuf
import Synchronization
import Testing

@testable import BossClient

@Suite struct OrgRosterReaderTests {
  private struct Vectors: Decodable {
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

    struct VerifyCaseVector: Decodable {
      var name: String
      var organizationID: String
      var userRosterSet: String
      var records: [RecordVector]
      var pinned: HeadVector?
      var expectedHead: HeadVector?
    }

    var userRosters: [UserRosterVector]
    var userRosterSets: [String: [String]]
    var verifyCases: [VerifyCaseVector]
  }

  private struct LoadedUserRoster {
    var name: String
    var userScope: String
    var records: [RosterRecord]
    var roster: VerifiedRoster

    var proto: Bossanova_V1_OrganizationMemberRoster {
      var m = Bossanova_V1_OrganizationMemberRoster()
      m.userID = userScope
      m.entries = records.enumerated().map { index, record in
        var e = Bossanova_V1_DeviceRosterEntry()
        e.seq = UInt64(index)
        e.entry = record.entry
        e.signature = record.signature
        e.entryHash = DeviceRoster.entryHash(record.entry)
        return e
      }
      var h = Bossanova_V1_DeviceRosterHead()
      h.seq = roster.head.seq
      h.entryHash = roster.head.hash
      m.head = h
      return m
    }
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
      .appendingPathComponent("lib/bossalib/contract/cloud/orgroster/testdata/vectors.json")
    let data = try! Data(contentsOf: url)
    return try! JSONDecoder().decode(Vectors.self, from: data)
  }()

  private static func loadUserRosterSet(_ setName: String) throws -> [LoadedUserRoster] {
    let names = try #require(vectors.userRosterSets[setName])
    return try names.map { name in
      let raw = try #require(vectors.userRosters.first { $0.name == name })
      let records = raw.records.map { RosterRecord(entry: hex($0.entry), signature: hex($0.signature)) }
      let roster = try RosterVerifier.verify(userScope: raw.userScope, records: records)
      return LoadedUserRoster(name: name, userScope: raw.userScope, records: records, roster: roster)
    }
  }

  private static func lifecycleCase() throws -> (
    organizationID: String,
    records: [OrgRoster.Record],
    pinned: OrgRoster.Head,
    head: OrgRoster.Head
  ) {
    let vc = try #require(vectors.verifyCases.first { $0.name == "valid_full_lifecycle" })
    let records = vc.records.map { OrgRoster.Record(entry: hex($0.entry), signature: hex($0.signature)) }
    let pinnedVec = try #require(vc.pinned)
    let headVec = try #require(vc.expectedHead)
    return (
      vc.organizationID,
      records,
      OrgRoster.Head(seq: pinnedVec.seq, hash: hex(pinnedVec.hash)),
      OrgRoster.Head(seq: headVec.seq, hash: hex(headVec.hash))
    )
  }

  private static func orgResponse(
    organizationID: String,
    records: [OrgRoster.Record],
    head: OrgRoster.Head? = nil,
    omitHead: Bool = false
  ) -> Bossanova_V1_ListOrganizationRosterEntriesResponse {
    var resp = Bossanova_V1_ListOrganizationRosterEntriesResponse()
    resp.entries = records.map { rec in
      var e = Bossanova_V1_OrganizationRosterEntry()
      e.entry = rec.entry
      e.signature = rec.signature
      return e
    }
    if !omitHead {
      let resolvedHead: OrgRoster.Head
      if let head {
        resolvedHead = head
      } else if let last = records.last {
        resolvedHead = OrgRoster.Head(seq: UInt64(records.count - 1), hash: OrgRoster.entryHash(last.entry))
      } else {
        resolvedHead = OrgRoster.Head(seq: 0, hash: Data())
      }
      var h = Bossanova_V1_OrganizationRosterHead()
      h.organizationID = organizationID
      h.seq = resolvedHead.seq
      h.entryHash = resolvedHead.hash
      resp.head = h
    }
    return resp
  }

  private static func membersResponse(
    _ users: [Bossanova_V1_OrganizationMemberRoster]
  ) -> Bossanova_V1_ListOrganizationMemberRostersResponse {
    var resp = Bossanova_V1_ListOrganizationMemberRostersResponse()
    resp.rosters = users
    return resp
  }

  private static func makeTempDir() throws -> URL {
    let dir = FileManager.default.temporaryDirectory
      .appendingPathComponent("boss-org-roster-tests-\(UUID().uuidString)", isDirectory: true)
    try FileManager.default.createDirectory(at: dir, withIntermediateDirectories: true)
    return dir
  }

  private static func makeReader(
    directory: URL,
    organizationID: String,
    pins: any OrgRosterPinStore,
    orgResp: Bossanova_V1_ListOrganizationRosterEntriesResponse,
    membersResp: Bossanova_V1_ListOrganizationMemberRostersResponse
  ) -> OrganizationRosterReader {
    OrganizationRosterReader(
      listEntries: { _ in orgResp },
      listMemberRosters: { _ in membersResp },
      pins: pins,
      memberRosters: { userID in
        RosterStore(
          fileURL: FileOrgRosterPinStore.fileURL(
            in: directory,
            environmentName: CloudEnvironment.production.name,
            key: OrganizationRosterReader.memberRosterKey(organizationID: organizationID, userID: userID)
          )
        )
      }
    )
  }

  private static func expectOrgRosterError(
    rule: OrgRosterError.Rule,
    seq: UInt64? = nil,
    _ body: () async throws -> some Any
  ) async {
    do {
      _ = try await body()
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

  private struct HostedGatewaySpec {
    var id: String
    var signingPub: Data
    var sealingPub: Data
  }

  private struct SignedTestUser {
    var userScope: String
    var priv: Curve25519.Signing.PrivateKey
    var devID: String
    var records: [RosterRecord]
    var roster: VerifiedRoster

    var proto: Bossanova_V1_OrganizationMemberRoster {
      var m = Bossanova_V1_OrganizationMemberRoster()
      m.userID = userScope
      m.entries = records.enumerated().map { index, rec in
        var e = Bossanova_V1_DeviceRosterEntry()
        e.seq = UInt64(index)
        e.entry = rec.entry
        e.signature = rec.signature
        e.entryHash = DeviceRoster.entryHash(rec.entry)
        return e
      }
      var h = Bossanova_V1_DeviceRosterHead()
      h.seq = roster.head.seq
      h.entryHash = roster.head.hash
      m.head = h
      return m
    }
  }

  private static func signDeviceEntry(
    _ entry: RosterEntry,
    with key: Curve25519.Signing.PrivateKey
  ) throws -> (record: RosterRecord, hash: Data) {
    let encoded = try DeviceRoster.encode(entry)
    let sig = try key.signature(for: encoded)
    return (RosterRecord(entry: encoded, signature: sig), DeviceRoster.entryHash(encoded))
  }

  private static func makeSingleDeviceUser(userScope: String) throws -> SignedTestUser {
    let priv = Curve25519.Signing.PrivateKey()
    let pub = priv.publicKey.rawRepresentation
    let devID = try DeviceRoster.deviceID(pub)
    let r0 = try signDeviceEntry(
      RosterEntry(
        userScope: userScope,
        seq: 0,
        kind: .genesis,
        deviceID: devID,
        deviceKind: .daemon,
        signingPub: pub,
        sealingPub: Data(repeating: 0x11, count: 32),
        createdAt: 1,
        signer: devID
      ),
      with: priv
    )
    let records = [r0.record]
    let roster = try RosterVerifier.verify(userScope: userScope, records: records)
    return SignedTestUser(userScope: userScope, priv: priv, devID: devID, records: records, roster: roster)
  }

  private static func makeHostedUser(
    userScope: String,
    gateway: HostedGatewaySpec,
    revokeGateway: Bool
  ) throws -> SignedTestUser {
    let priv = Curve25519.Signing.PrivateKey()
    let pub = priv.publicKey.rawRepresentation
    let devID = try DeviceRoster.deviceID(pub)

    let r0 = try signDeviceEntry(
      RosterEntry(
        userScope: userScope,
        seq: 0,
        kind: .genesis,
        deviceID: devID,
        deviceKind: .daemon,
        signingPub: pub,
        sealingPub: Data(repeating: 0x11, count: 32),
        createdAt: 1,
        signer: devID
      ),
      with: priv
    )
    let r1 = try signDeviceEntry(
      RosterEntry(
        userScope: userScope,
        seq: 1,
        prevHash: r0.hash,
        kind: .add,
        deviceID: gateway.id,
        deviceKind: .hostedService,
        signingPub: gateway.signingPub,
        sealingPub: gateway.sealingPub,
        createdAt: 2,
        signer: devID
      ),
      with: priv
    )
    var records = [r0.record, r1.record]
    if revokeGateway {
      let r2 = try signDeviceEntry(
        RosterEntry(
          userScope: userScope,
          seq: 2,
          prevHash: r1.hash,
          kind: .revoke,
          deviceID: gateway.id,
          createdAt: 3,
          signer: devID
        ),
        with: priv
      )
      records.append(r2.record)
    }
    let roster = try RosterVerifier.verify(userScope: userScope, records: records)
    return SignedTestUser(userScope: userScope, priv: priv, devID: devID, records: records, roster: roster)
  }

  private static func revokeGatewayOnUser(
    _ user: SignedTestUser,
    gatewayID: String
  ) throws -> SignedTestUser {
    let next = try signDeviceEntry(
      RosterEntry(
        userScope: user.userScope,
        seq: user.roster.head.seq + 1,
        prevHash: user.roster.head.hash,
        kind: .revoke,
        deviceID: gatewayID,
        createdAt: 10,
        signer: user.devID
      ),
      with: user.priv
    )
    let records = user.records + [next.record]
    let roster = try RosterVerifier.verify(userScope: user.userScope, records: records)
    return SignedTestUser(userScope: user.userScope, priv: user.priv, devID: user.devID, records: records, roster: roster)
  }

  private static func signOrgEntry(
    organizationID: String,
    seq: UInt64,
    prevHash: Data,
    kind: OrgRoster.Kind,
    subject: OrgRoster.Subject,
    signerUserID: String,
    signerDeviceID: String,
    with key: Curve25519.Signing.PrivateKey
  ) throws -> (record: OrgRoster.Record, hash: Data) {
    let encoded = try OrgRoster.encode(
      OrgRoster.Entry(
        organizationID: organizationID,
        seq: seq,
        prevHash: prevHash,
        kind: kind,
        subject: subject,
        createdAt: seq + 1,
        signerUserID: signerUserID,
        signerDeviceID: signerDeviceID
      )
    )
    let sig = try key.signature(for: encoded)
    return (OrgRoster.Record(entry: encoded, signature: sig), OrgRoster.entryHash(encoded))
  }

  @Test func firstReadWithInitialThenSecondReadWithCurrentPinsAndProjectsRevokedIDs() async throws {
    let dir = try Self.makeTempDir()
    defer { try? FileManager.default.removeItem(at: dir) }

    let (orgID, records, _, expectedHead) = try Self.lifecycleCase()
    let initialUsers = try Self.loadUserRosterSet("initial")
    let currentUsers = try Self.loadUserRosterSet("current")
    let aliceInitial = try #require(initialUsers.first { $0.userScope == "user_alice" })
    let aliceCurrent = try #require(currentUsers.first { $0.userScope == "user_alice" })

    let pinStore = FileOrgRosterPinStore(directory: dir, environment: .production)
    let pinKey = OrganizationRosterReader.pinKey(ownUserScope: aliceInitial.userScope, organizationID: orgID)

    let unpinnedCurrentReader = Self.makeReader(
      directory: dir,
      organizationID: orgID,
      pins: pinStore,
      orgResp: Self.orgResponse(organizationID: orgID, records: records, head: expectedHead),
      membersResp: Self.membersResponse(currentUsers.map(\.proto))
    )
    await Self.expectOrgRosterError(rule: .signerDeviceRevoked, seq: 0) {
      try await unpinnedCurrentReader.state(own: aliceCurrent.roster, organizationID: orgID)
    }
    #expect(try await pinStore.load(pinKey) == nil)

    let initialReader = Self.makeReader(
      directory: dir,
      organizationID: orgID,
      pins: pinStore,
      orgResp: Self.orgResponse(organizationID: orgID, records: records, head: expectedHead),
      membersResp: Self.membersResponse(initialUsers.map(\.proto))
    )
    let first = try await initialReader.state(own: aliceInitial.roster, organizationID: orgID)
    #expect(first.admins.map(\.userScope) == ["user_alice", "user_bob"])
    #expect(try await pinStore.load(pinKey) == expectedHead)

    let bobStoreURL = FileOrgRosterPinStore.fileURL(
      in: dir,
      environmentName: CloudEnvironment.production.name,
      key: OrganizationRosterReader.memberRosterKey(organizationID: orgID, userID: "user_bob")
    )
    let aliceStoreURL = FileOrgRosterPinStore.fileURL(
      in: dir,
      environmentName: CloudEnvironment.production.name,
      key: OrganizationRosterReader.memberRosterKey(organizationID: orgID, userID: "user_alice")
    )
    #expect(FileManager.default.fileExists(atPath: bobStoreURL.path))
    #expect(!FileManager.default.fileExists(atPath: aliceStoreURL.path))

    let secondReader = Self.makeReader(
      directory: dir,
      organizationID: orgID,
      pins: pinStore,
      orgResp: Self.orgResponse(organizationID: orgID, records: records, head: expectedHead),
      membersResp: Self.membersResponse(currentUsers.map(\.proto))
    )
    let second = try await secondReader.state(own: aliceCurrent.roster, organizationID: orgID)
    #expect(second.admins.map(\.userScope) == ["user_alice", "user_bob"])
    #expect(try await pinStore.load(pinKey) == expectedHead)

    let aliceRevokedDev = try #require(aliceCurrent.roster.devices.first { !$0.isActive }).id
    let aliceActiveDev = try #require(aliceCurrent.roster.devices.first { $0.isActive }).id
    // Unbound non-members (user_dave, user_mallory) in the server response are ignored;
    // only active and historical org-bound members contribute to revokedDeviceIDs.
    #expect(second.revokedDeviceIDs == Set([aliceRevokedDev]))
    #expect(!second.revokedDeviceIDs.contains(aliceActiveDev))
  }

  @Test func rollbackAndForkFailClosedLeavingPinUnchanged() async throws {
    let dir = try Self.makeTempDir()
    defer { try? FileManager.default.removeItem(at: dir) }

    let (orgID, records, seq1Pin, fullHead) = try Self.lifecycleCase()
    let initialUsers = try Self.loadUserRosterSet("initial")
    let alice = try #require(initialUsers.first { $0.userScope == "user_alice" })
    let pinStore = FileOrgRosterPinStore(directory: dir, environment: .production)
    let pinKey = OrganizationRosterReader.pinKey(ownUserScope: alice.userScope, organizationID: orgID)

    let initialReader = Self.makeReader(
      directory: dir,
      organizationID: orgID,
      pins: pinStore,
      orgResp: Self.orgResponse(organizationID: orgID, records: records, head: fullHead),
      membersResp: Self.membersResponse(initialUsers.map(\.proto))
    )
    _ = try await initialReader.state(own: alice.roster, organizationID: orgID)
    #expect(try await pinStore.load(pinKey) == fullHead)

    let shortRecords = Array(records.prefix(3))
    let rollbackReader = Self.makeReader(
      directory: dir,
      organizationID: orgID,
      pins: pinStore,
      orgResp: Self.orgResponse(organizationID: orgID, records: shortRecords),
      membersResp: Self.membersResponse(initialUsers.map(\.proto))
    )
    await Self.expectOrgRosterError(rule: .rollback, seq: 3) {
      try await rollbackReader.state(own: alice.roster, organizationID: orgID)
    }
    #expect(try await pinStore.load(pinKey) == fullHead)

    let emptyReader = Self.makeReader(
      directory: dir,
      organizationID: orgID,
      pins: pinStore,
      orgResp: Self.orgResponse(organizationID: orgID, records: [], head: fullHead),
      membersResp: Self.membersResponse(initialUsers.map(\.proto))
    )
    await Self.expectOrgRosterError(rule: .rollback, seq: 0) {
      try await emptyReader.state(own: alice.roster, organizationID: orgID)
    }
    #expect(try await pinStore.load(pinKey) == fullHead)

    let forkDir = try Self.makeTempDir()
    defer { try? FileManager.default.removeItem(at: forkDir) }
    let forkPins = FileOrgRosterPinStore(directory: forkDir, environment: .production)
    var forkedHash = seq1Pin.hash
    forkedHash[0] ^= 0xFF
    let forkedPin = OrgRoster.Head(seq: seq1Pin.seq, hash: forkedHash)
    let seeded = try await forkPins.compareAndSwap(pinKey, expected: nil, new: forkedPin)
    #expect(seeded)

    let forkReader = Self.makeReader(
      directory: forkDir,
      organizationID: orgID,
      pins: forkPins,
      orgResp: Self.orgResponse(organizationID: orgID, records: records, head: fullHead),
      membersResp: Self.membersResponse(initialUsers.map(\.proto))
    )
    await Self.expectOrgRosterError(rule: .fork, seq: seq1Pin.seq) {
      try await forkReader.state(own: alice.roster, organizationID: orgID)
    }
    #expect(try await forkPins.load(pinKey) == forkedPin)
  }

  @Test func serverOrgHeadMismatchAndMissingHeadFailClosed() async throws {
    let dir = try Self.makeTempDir()
    defer { try? FileManager.default.removeItem(at: dir) }

    let (orgID, records, seq1Pin, fullHead) = try Self.lifecycleCase()
    let currentUsers = try Self.loadUserRosterSet("current")
    let alice = try #require(currentUsers.first { $0.userScope == "user_alice" })
    let pinStore = FileOrgRosterPinStore(directory: dir, environment: .production)
    let pinKey = OrganizationRosterReader.pinKey(ownUserScope: alice.userScope, organizationID: orgID)
    #expect(try await pinStore.compareAndSwap(pinKey, expected: nil, new: seq1Pin))

    var wrongHash = fullHead.hash
    wrongHash[0] ^= 0xAA
    let badHashReader = Self.makeReader(
      directory: dir,
      organizationID: orgID,
      pins: pinStore,
      orgResp: Self.orgResponse(
        organizationID: orgID,
        records: records,
        head: OrgRoster.Head(seq: fullHead.seq, hash: wrongHash)
      ),
      membersResp: Self.membersResponse(currentUsers.map(\.proto))
    )
    await #expect(throws: OrganizationRosterReader.Failure.organizationHeadMismatch) {
      try await badHashReader.state(own: alice.roster, organizationID: orgID)
    }
    #expect(try await pinStore.load(pinKey) == seq1Pin)

    let badSeqReader = Self.makeReader(
      directory: dir,
      organizationID: orgID,
      pins: pinStore,
      orgResp: Self.orgResponse(
        organizationID: orgID,
        records: records,
        head: OrgRoster.Head(seq: fullHead.seq + 1, hash: fullHead.hash)
      ),
      membersResp: Self.membersResponse(currentUsers.map(\.proto))
    )
    await #expect(throws: OrganizationRosterReader.Failure.organizationHeadMismatch) {
      try await badSeqReader.state(own: alice.roster, organizationID: orgID)
    }
    #expect(try await pinStore.load(pinKey) == seq1Pin)

    let badOrgIDReader = Self.makeReader(
      directory: dir,
      organizationID: orgID,
      pins: pinStore,
      orgResp: Self.orgResponse(organizationID: "org_other", records: records, head: fullHead),
      membersResp: Self.membersResponse(currentUsers.map(\.proto))
    )
    await #expect(throws: OrganizationRosterReader.Failure.organizationHeadMismatch) {
      try await badOrgIDReader.state(own: alice.roster, organizationID: orgID)
    }
    #expect(try await pinStore.load(pinKey) == seq1Pin)

    let missingHeadReader = Self.makeReader(
      directory: dir,
      organizationID: orgID,
      pins: pinStore,
      orgResp: Self.orgResponse(organizationID: orgID, records: records, omitHead: true),
      membersResp: Self.membersResponse(currentUsers.map(\.proto))
    )
    await #expect(throws: OrganizationRosterReader.Failure.missingOrganizationHead) {
      try await missingHeadReader.state(own: alice.roster, organizationID: orgID)
    }
    #expect(try await pinStore.load(pinKey) == seq1Pin)
  }

  @Test func memberRosterHeadMismatchAndMissingHeadFailClosed() async throws {
    let dir = try Self.makeTempDir()
    defer { try? FileManager.default.removeItem(at: dir) }

    let (orgID, records, seq1Pin, fullHead) = try Self.lifecycleCase()
    let currentUsers = try Self.loadUserRosterSet("current")
    let alice = try #require(currentUsers.first { $0.userScope == "user_alice" })
    let pinStore = FileOrgRosterPinStore(directory: dir, environment: .production)
    let pinKey = OrganizationRosterReader.pinKey(ownUserScope: alice.userScope, organizationID: orgID)
    #expect(try await pinStore.compareAndSwap(pinKey, expected: nil, new: seq1Pin))

    var badMemberProtos = currentUsers.map(\.proto)
    let bobIndex = try #require(badMemberProtos.firstIndex { $0.userID == "user_bob" })
    badMemberProtos[bobIndex].head.entryHash[0] ^= 0x55
    let badMemberReader = Self.makeReader(
      directory: dir,
      organizationID: orgID,
      pins: pinStore,
      orgResp: Self.orgResponse(organizationID: orgID, records: records, head: fullHead),
      membersResp: Self.membersResponse(badMemberProtos)
    )
    await #expect(throws: OrganizationRosterReader.Failure.memberHeadMismatch(userID: "user_bob")) {
      try await badMemberReader.state(own: alice.roster, organizationID: orgID)
    }
    #expect(try await pinStore.load(pinKey) == seq1Pin)

    var missingHeadProtos = currentUsers.map(\.proto)
    missingHeadProtos[bobIndex].clearHead()
    let missingMemberHeadReader = Self.makeReader(
      directory: dir,
      organizationID: orgID,
      pins: pinStore,
      orgResp: Self.orgResponse(organizationID: orgID, records: records, head: fullHead),
      membersResp: Self.membersResponse(missingHeadProtos)
    )
    await #expect(throws: OrganizationRosterReader.Failure.missingMemberHead(userID: "user_bob")) {
      try await missingMemberHeadReader.state(own: alice.roster, organizationID: orgID)
    }
    #expect(try await pinStore.load(pinKey) == seq1Pin)

    let duplicateProtos = currentUsers.map(\.proto) + [currentUsers[bobIndex].proto]
    let duplicateReader = Self.makeReader(
      directory: dir,
      organizationID: orgID,
      pins: pinStore,
      orgResp: Self.orgResponse(organizationID: orgID, records: records, head: fullHead),
      membersResp: Self.membersResponse(duplicateProtos)
    )
    await #expect(throws: OrganizationRosterReader.Failure.duplicateMemberRoster(userID: "user_bob")) {
      try await duplicateReader.state(own: alice.roster, organizationID: orgID)
    }
    #expect(try await pinStore.load(pinKey) == seq1Pin)

    let withoutCarol = currentUsers.filter { $0.userScope != "user_carol" }.map(\.proto)
    let missingCarolReader = Self.makeReader(
      directory: dir,
      organizationID: orgID,
      pins: pinStore,
      orgResp: Self.orgResponse(organizationID: orgID, records: records, head: fullHead),
      membersResp: Self.membersResponse(withoutCarol)
    )
    await #expect(throws: OrganizationRosterReader.Failure.memberRosterUnavailable(userID: "user_carol")) {
      try await missingCarolReader.state(own: alice.roster, organizationID: orgID)
    }
    #expect(try await pinStore.load(pinKey) == seq1Pin)
  }

  @Test func memberRosterRollbackFailsClosedWithoutUpdatingPinOrMemberStore() async throws {
    let dir = try Self.makeTempDir()
    defer { try? FileManager.default.removeItem(at: dir) }

    let (orgID, records, seq1Pin, fullHead) = try Self.lifecycleCase()
    let initialUsers = try Self.loadUserRosterSet("initial")
    let currentUsers = try Self.loadUserRosterSet("current")
    let bob = try #require(currentUsers.first { $0.userScope == "user_bob" })
    let aliceInitial = try #require(initialUsers.first { $0.userScope == "user_alice" })
    let pinStore = FileOrgRosterPinStore(directory: dir, environment: .production)
    let pinKey = OrganizationRosterReader.pinKey(ownUserScope: bob.userScope, organizationID: orgID)
    #expect(try await pinStore.compareAndSwap(pinKey, expected: nil, new: seq1Pin))

    let firstReader = Self.makeReader(
      directory: dir,
      organizationID: orgID,
      pins: pinStore,
      orgResp: Self.orgResponse(organizationID: orgID, records: records, head: fullHead),
      membersResp: Self.membersResponse(currentUsers.map(\.proto))
    )
    _ = try await firstReader.state(own: bob.roster, organizationID: orgID)
    #expect(try await pinStore.load(pinKey) == fullHead)

    var rolledBackMembers = currentUsers.filter { $0.userScope != "user_alice" }.map(\.proto)
    rolledBackMembers.append(aliceInitial.proto)
    let rollbackReader = Self.makeReader(
      directory: dir,
      organizationID: orgID,
      pins: pinStore,
      orgResp: Self.orgResponse(organizationID: orgID, records: records, head: fullHead),
      membersResp: Self.membersResponse(rolledBackMembers)
    )
    await #expect(throws: RosterError.rollback) {
      try await rollbackReader.state(own: bob.roster, organizationID: orgID)
    }
    #expect(try await pinStore.load(pinKey) == fullHead)
    let aliceStore = RosterStore(
      fileURL: FileOrgRosterPinStore.fileURL(
        in: dir,
        environmentName: CloudEnvironment.production.name,
        key: OrganizationRosterReader.memberRosterKey(organizationID: orgID, userID: "user_alice")
      )
    )
    #expect(try aliceStore.load(userSubject: "user_alice")?.roster.head.seq == 2)
  }

  @Test func ownUserNotMemberFailsClosedWithoutUpdatingPin() async throws {
    let dir = try Self.makeTempDir()
    defer { try? FileManager.default.removeItem(at: dir) }

    let (orgID, records, seq1Pin, fullHead) = try Self.lifecycleCase()
    let currentUsers = try Self.loadUserRosterSet("current")
    let dave = try #require(currentUsers.first { $0.userScope == "user_dave" })
    let pinStore = FileOrgRosterPinStore(directory: dir, environment: .production)
    let pinKey = OrganizationRosterReader.pinKey(ownUserScope: dave.userScope, organizationID: orgID)
    #expect(try await pinStore.compareAndSwap(pinKey, expected: nil, new: seq1Pin))

    let reader = Self.makeReader(
      directory: dir,
      organizationID: orgID,
      pins: pinStore,
      orgResp: Self.orgResponse(organizationID: orgID, records: records, head: fullHead),
      membersResp: Self.membersResponse(currentUsers.map(\.proto))
    )
    await #expect(throws: OrganizationRosterReader.Failure.ownUserNotMember) {
      try await reader.state(own: dave.roster, organizationID: orgID)
    }
    #expect(try await pinStore.load(pinKey) == seq1Pin)
  }

  @Test func lostCompareAndSwapFailsAndLeavesRacersPinInPlace() async throws {
    let dir = try Self.makeTempDir()
    defer { try? FileManager.default.removeItem(at: dir) }

    let (orgID, records, seq1Pin, fullHead) = try Self.lifecycleCase()
    let currentUsers = try Self.loadUserRosterSet("current")
    let alice = try #require(currentUsers.first { $0.userScope == "user_alice" })
    let pinKey = OrganizationRosterReader.pinKey(ownUserScope: alice.userScope, organizationID: orgID)
    let racerHead = OrgRoster.Head(seq: 99, hash: Data(repeating: 0xCC, count: 32))

    let memoryPins = InMemoryOrgRosterPinStore(initial: [pinKey: seq1Pin])
    await memoryPins.setBeforeCompareAndSwap { key in
      await memoryPins.set(racerHead, forKey: key)
    }

    let reader = Self.makeReader(
      directory: dir,
      organizationID: orgID,
      pins: memoryPins,
      orgResp: Self.orgResponse(organizationID: orgID, records: records, head: fullHead),
      membersResp: Self.membersResponse(currentUsers.map(\.proto))
    )
    await #expect(throws: OrganizationRosterReader.Failure.pinCompareAndSwapFailed) {
      try await reader.state(own: alice.roster, organizationID: orgID)
    }
    #expect(await memoryPins.load(pinKey) == racerHead)
  }

  @Test func sharedHostedServiceSameKeysNotRevokedUntilAllMembersRevoke() async throws {
    let dir = try Self.makeTempDir()
    defer { try? FileManager.default.removeItem(at: dir) }

    let gwPriv = Curve25519.Signing.PrivateKey()
    let gwPub = gwPriv.publicKey.rawRepresentation
    let gw = HostedGatewaySpec(
      id: try DeviceRoster.deviceID(gwPub),
      signingPub: gwPub,
      sealingPub: Data(repeating: 0x55, count: 32)
    )

    let uAlice = try Self.makeHostedUser(userScope: "u_alice", gateway: gw, revokeGateway: false)
    let uBob = try Self.makeHostedUser(userScope: "u_bob", gateway: gw, revokeGateway: true)
    let uCarol = try Self.makeHostedUser(userScope: "u_carol", gateway: gw, revokeGateway: false)

    let orgID = "org_shared"
    let o0 = try Self.signOrgEntry(
      organizationID: orgID,
      seq: 0,
      prevHash: Data(),
      kind: .found,
      subject: OrgRoster.Subject(userID: "u_alice", role: .admin, rosterRoot: uAlice.roster.genesisHash),
      signerUserID: "u_alice",
      signerDeviceID: uAlice.devID,
      with: uAlice.priv
    )
    let o1 = try Self.signOrgEntry(
      organizationID: orgID,
      seq: 1,
      prevHash: o0.hash,
      kind: .addMember,
      subject: OrgRoster.Subject(userID: "u_bob", role: .member, rosterRoot: uBob.roster.genesisHash),
      signerUserID: "u_alice",
      signerDeviceID: uAlice.devID,
      with: uAlice.priv
    )
    let o2 = try Self.signOrgEntry(
      organizationID: orgID,
      seq: 2,
      prevHash: o1.hash,
      kind: .addMember,
      subject: OrgRoster.Subject(userID: "u_carol", role: .member, rosterRoot: uCarol.roster.genesisHash),
      signerUserID: "u_alice",
      signerDeviceID: uAlice.devID,
      with: uAlice.priv
    )
    let o3 = try Self.signOrgEntry(
      organizationID: orgID,
      seq: 3,
      prevHash: o2.hash,
      kind: .removeMember,
      subject: OrgRoster.Subject(userID: "u_carol"),
      signerUserID: "u_alice",
      signerDeviceID: uAlice.devID,
      with: uAlice.priv
    )
    let orgRecords = [o0.record, o1.record, o2.record, o3.record]

    let pinStore = FileOrgRosterPinStore(directory: dir, environment: .production)
    let reader = Self.makeReader(
      directory: dir,
      organizationID: orgID,
      pins: pinStore,
      orgResp: Self.orgResponse(organizationID: orgID, records: orgRecords),
      membersResp: Self.membersResponse([uAlice.proto, uBob.proto, uCarol.proto])
    )
    let state = try await reader.state(own: uAlice.roster, organizationID: orgID)
    #expect(state.admins.map(\.userScope) == ["u_alice"])
    #expect(state.revokedDeviceIDs == Set([uCarol.devID]))
    #expect(!state.revokedDeviceIDs.contains(gw.id))

    let uAliceRevoked = try Self.revokeGatewayOnUser(uAlice, gatewayID: gw.id)
    let readerAllRevoked = Self.makeReader(
      directory: dir,
      organizationID: orgID,
      pins: pinStore,
      orgResp: Self.orgResponse(organizationID: orgID, records: orgRecords),
      membersResp: Self.membersResponse([uAliceRevoked.proto, uBob.proto, uCarol.proto])
    )
    let stateAllRevoked = try await readerAllRevoked.state(own: uAliceRevoked.roster, organizationID: orgID)
    #expect(stateAllRevoked.revokedDeviceIDs == Set([uCarol.devID, gw.id]))
  }

  @Test func hostedServiceRevokedWithDifferentKeysIsRevoked() async throws {
    let dir = try Self.makeTempDir()
    defer { try? FileManager.default.removeItem(at: dir) }

    let gwPriv = Curve25519.Signing.PrivateKey()
    let gwPub = gwPriv.publicKey.rawRepresentation
    let gwID = try DeviceRoster.deviceID(gwPub)
    let genuineGw = HostedGatewaySpec(id: gwID, signingPub: gwPub, sealingPub: Data(repeating: 0x55, count: 32))
    let rogueGw = HostedGatewaySpec(id: gwID, signingPub: gwPub, sealingPub: Data(repeating: 0x66, count: 32))

    let uAlice = try Self.makeHostedUser(userScope: "u_alice", gateway: genuineGw, revokeGateway: false)
    let uBob = try Self.makeHostedUser(userScope: "u_bob", gateway: rogueGw, revokeGateway: true)

    let orgID = "org_mismatched"
    let o0 = try Self.signOrgEntry(
      organizationID: orgID,
      seq: 0,
      prevHash: Data(),
      kind: .found,
      subject: OrgRoster.Subject(userID: "u_alice", role: .admin, rosterRoot: uAlice.roster.genesisHash),
      signerUserID: "u_alice",
      signerDeviceID: uAlice.devID,
      with: uAlice.priv
    )
    let o1 = try Self.signOrgEntry(
      organizationID: orgID,
      seq: 1,
      prevHash: o0.hash,
      kind: .addMember,
      subject: OrgRoster.Subject(userID: "u_bob", role: .member, rosterRoot: uBob.roster.genesisHash),
      signerUserID: "u_alice",
      signerDeviceID: uAlice.devID,
      with: uAlice.priv
    )
    let reader = Self.makeReader(
      directory: dir,
      organizationID: orgID,
      pins: FileOrgRosterPinStore(directory: dir, environment: .production),
      orgResp: Self.orgResponse(organizationID: orgID, records: [o0.record, o1.record]),
      membersResp: Self.membersResponse([uAlice.proto, uBob.proto])
    )
    let state = try await reader.state(own: uAlice.roster, organizationID: orgID)
    #expect(state.revokedDeviceIDs.contains(gwID))
  }

  @Test func hostedServiceTwoActiveDifferentKeysWithoutRevokedListingNotRevoked() async throws {
    let dir = try Self.makeTempDir()
    defer { try? FileManager.default.removeItem(at: dir) }

    let gwPriv = Curve25519.Signing.PrivateKey()
    let gwPub = gwPriv.publicKey.rawRepresentation
    let gwID = try DeviceRoster.deviceID(gwPub)
    let gwA = HostedGatewaySpec(id: gwID, signingPub: gwPub, sealingPub: Data(repeating: 0x55, count: 32))
    let gwB = HostedGatewaySpec(id: gwID, signingPub: gwPub, sealingPub: Data(repeating: 0x66, count: 32))

    let uAlice = try Self.makeHostedUser(userScope: "u_alice", gateway: gwA, revokeGateway: false)
    let uBob = try Self.makeHostedUser(userScope: "u_bob", gateway: gwB, revokeGateway: false)
    let uCarol = try Self.makeHostedUser(userScope: "u_carol", gateway: gwA, revokeGateway: true)

    let orgID = "org_two_active"
    let o0 = try Self.signOrgEntry(
      organizationID: orgID,
      seq: 0,
      prevHash: Data(),
      kind: .found,
      subject: OrgRoster.Subject(userID: "u_alice", role: .admin, rosterRoot: uAlice.roster.genesisHash),
      signerUserID: "u_alice",
      signerDeviceID: uAlice.devID,
      with: uAlice.priv
    )
    let o1 = try Self.signOrgEntry(
      organizationID: orgID,
      seq: 1,
      prevHash: o0.hash,
      kind: .addMember,
      subject: OrgRoster.Subject(userID: "u_bob", role: .member, rosterRoot: uBob.roster.genesisHash),
      signerUserID: "u_alice",
      signerDeviceID: uAlice.devID,
      with: uAlice.priv
    )

    let readerActiveOnly = Self.makeReader(
      directory: dir,
      organizationID: orgID,
      pins: FileOrgRosterPinStore(directory: dir, environment: .production),
      orgResp: Self.orgResponse(organizationID: orgID, records: [o0.record, o1.record]),
      membersResp: Self.membersResponse([uAlice.proto, uBob.proto])
    )
    let activeOnlyState = try await readerActiveOnly.state(own: uAlice.roster, organizationID: orgID)
    #expect(!activeOnlyState.revokedDeviceIDs.contains(gwID))

    let o2 = try Self.signOrgEntry(
      organizationID: orgID,
      seq: 2,
      prevHash: o1.hash,
      kind: .addMember,
      subject: OrgRoster.Subject(userID: "u_carol", role: .member, rosterRoot: uCarol.roster.genesisHash),
      signerUserID: "u_alice",
      signerDeviceID: uAlice.devID,
      with: uAlice.priv
    )
    let readerWithRevoked = Self.makeReader(
      directory: dir,
      organizationID: orgID,
      pins: FileOrgRosterPinStore(directory: dir, environment: .production),
      orgResp: Self.orgResponse(organizationID: orgID, records: [o0.record, o1.record, o2.record]),
      membersResp: Self.membersResponse([uAlice.proto, uBob.proto, uCarol.proto])
    )
    let withRevokedState = try await readerWithRevoked.state(own: uAlice.roster, organizationID: orgID)
    #expect(withRevokedState.revokedDeviceIDs.contains(gwID))
  }

  @Test func filePinStoreEnforcesCASAndSanitizesKeys() async throws {
    let dir = try Self.makeTempDir()
    defer { try? FileManager.default.removeItem(at: dir) }

    let prodStore = FileOrgRosterPinStore(directory: dir, environment: .production)
    let stagingStore = FileOrgRosterPinStore(directory: dir, environment: .staging)
    let key = "content-org:../../etc/passwd:org_1"

    let url = prodStore.fileURL(for: key)
    #expect(url.deletingLastPathComponent().standardizedFileURL == dir.standardizedFileURL)

    let h1 = OrgRoster.Head(seq: 1, hash: Data(repeating: 0x11, count: 32))
    let h2 = OrgRoster.Head(seq: 2, hash: Data(repeating: 0x22, count: 32))

    #expect(try await prodStore.load(key) == nil)
    #expect(try await prodStore.compareAndSwap(key, expected: h1, new: h2) == false)
    #expect(try await prodStore.compareAndSwap(key, expected: nil, new: h1) == true)
    #expect(try await prodStore.load(key) == h1)
    #expect(try await stagingStore.load(key) == nil)
    #expect(try await prodStore.compareAndSwap(key, expected: nil, new: h2) == false)
    #expect(try await prodStore.load(key) == h1)
    #expect(try await prodStore.compareAndSwap(key, expected: h1, new: h2) == true)
    #expect(try await prodStore.load(key) == h2)
  }

  @Test func cloudBackendOrganizationRosterReaderWiresRPCsAndPersistsUnderDirectory() async throws {
    let dir = try Self.makeTempDir()
    defer { try? FileManager.default.removeItem(at: dir) }

    let (orgID, records, _, fullHead) = try Self.lifecycleCase()
    let initialUsers = try Self.loadUserRosterSet("initial")
    let alice = try #require(initialUsers.first { $0.userScope == "user_alice" })
    let orgResp = Self.orgResponse(organizationID: orgID, records: records, head: fullHead)
    let membersResp = Self.membersResponse(initialUsers.map(\.proto))

    let http = StubOrgRosterHTTPClient(orgResponse: orgResp, membersResponse: membersResp)
    let tokens = CloudTokens(
      accessToken: "h.eyJleHAiOjQ3MzM4NTYwMDB9.s",
      refreshToken: "r",
      email: "alice@acme.dev",
      environment: .staging
    )
    let backend = CloudBackend(
      environment: .staging,
      auth: CloudAuth(store: StubTokenStore(tokens)),
      httpClient: http
    )

    let reader = backend.organizationRosterReader(organizationID: orgID, directory: dir)
    let verified = try await reader.state(own: alice.roster, organizationID: orgID)
    #expect(verified.admins.map(\.userScope) == ["user_alice", "user_bob"])
    #expect(http.requestedSinceSeqs == [0])
    #expect(http.requestedOrgIDs == [orgID, orgID])

    let pinStore = FileOrgRosterPinStore(directory: dir, environment: .staging)
    let pinKey = OrganizationRosterReader.pinKey(ownUserScope: alice.userScope, organizationID: orgID)
    #expect(try await pinStore.load(pinKey) == fullHead)

    let failingBackend = CloudBackend(
      environment: .staging,
      auth: CloudAuth(store: StubTokenStore(tokens)),
      httpClient: FailingHTTPClient(code: .unavailable)
    )
    let failingReader = failingBackend.organizationRosterReader(organizationID: orgID, directory: dir)
    do {
      _ = try await failingReader.state(own: alice.roster, organizationID: orgID)
      Issue.record("Expected BackendError on unavailable transport")
    } catch let error as BackendError {
      #expect(error.kind == .offline)
    }
  }

  @Test func organizationRosterReaderSharesMemberRosterStoreAcrossCalls() async throws {
    let dir = try Self.makeTempDir()
    defer { try? FileManager.default.removeItem(at: dir) }

    let (orgID, records, _, fullHead) = try Self.lifecycleCase()
    let initialUsers = try Self.loadUserRosterSet("initial")
    let currentUsers = try Self.loadUserRosterSet("current")
    let aliceInitial = try #require(initialUsers.first { $0.userScope == "user_alice" })
    let aliceCurrent = try #require(currentUsers.first { $0.userScope == "user_alice" })
    let orgResp = Self.orgResponse(organizationID: orgID, records: records, head: fullHead)
    let membersResp = Self.membersResponse(initialUsers.map(\.proto))

    let http = StubOrgRosterHTTPClient(orgResponse: orgResp, membersResponse: membersResp)
    let tokens = CloudTokens(
      accessToken: "h.eyJleHAiOjQ3MzM4NTYwMDB9.s",
      refreshToken: "r",
      email: "bob@acme.dev",
      environment: .staging
    )
    let backend = CloudBackend(
      environment: .staging,
      auth: CloudAuth(store: StubTokenStore(tokens)),
      httpClient: http
    )

    let reader = backend.organizationRosterReader(organizationID: orgID, directory: dir)
    let firstAliceStore = reader.memberRosters("user_alice")
    let secondAliceStore = reader.memberRosters("user_alice")
    let bobStore = reader.memberRosters("user_bob")
    #expect(firstAliceStore === secondAliceStore)
    #expect(firstAliceStore !== bobStore)

    let subject = OrganizationRosterReader.memberRosterKey(organizationID: orgID, userID: "user_alice")
    let olderRecords = aliceInitial.records
    let olderHead = aliceInitial.roster.head
    let newerRecords = aliceCurrent.records
    let newerHead = aliceCurrent.roster.head

    var newerCommitted = false
    try await withThrowingTaskGroup(of: (Bool, Bool).self) { group in
      group.addTask {
        let store = reader.memberRosters("user_alice")
        do {
          _ = try store.accept(userSubject: subject, records: newerRecords, expectedHead: newerHead)
          return (true, true)
        } catch RosterError.rollback {
          return (true, false)
        }
      }
      group.addTask {
        let store = reader.memberRosters("user_alice")
        do {
          _ = try store.accept(userSubject: subject, records: olderRecords, expectedHead: olderHead)
          return (false, true)
        } catch RosterError.rollback {
          return (false, false)
        }
      }
      for try await (isNewer, succeeded) in group where isNewer && succeeded {
        newerCommitted = true
      }
    }

    let loaded = try reader.memberRosters("user_alice").load(userSubject: subject)
    let persisted = try #require(loaded)
    if newerCommitted {
      #expect(persisted.roster.head == newerHead)
    } else {
      #expect(persisted.roster.head == olderHead)
    }
  }

  @Test func unauthenticatedNonMemberRosterIsNotPersistedAndCannotPoisonFutureMember() async throws {
    let dir = try Self.makeTempDir()
    defer { try? FileManager.default.removeItem(at: dir) }

    let uAlice = try Self.makeSingleDeviceUser(userScope: "u_alice")
    let fabricatedFuture = try Self.makeSingleDeviceUser(userScope: "u_future")
    let realFuture = try Self.makeSingleDeviceUser(userScope: "u_future")

    let orgID = "org_poison"
    let o0 = try Self.signOrgEntry(
      organizationID: orgID,
      seq: 0,
      prevHash: Data(),
      kind: .found,
      subject: OrgRoster.Subject(userID: "u_alice", role: .admin, rosterRoot: uAlice.roster.genesisHash),
      signerUserID: "u_alice",
      signerDeviceID: uAlice.devID,
      with: uAlice.priv
    )

    let pinStore = FileOrgRosterPinStore(directory: dir, environment: .production)
    let firstReader = Self.makeReader(
      directory: dir,
      organizationID: orgID,
      pins: pinStore,
      orgResp: Self.orgResponse(organizationID: orgID, records: [o0.record]),
      membersResp: Self.membersResponse([uAlice.proto, fabricatedFuture.proto])
    )
    let firstState = try await firstReader.state(own: uAlice.roster, organizationID: orgID)
    #expect(firstState.admins.map(\.userScope) == ["u_alice"])

    let futureStoreURL = FileOrgRosterPinStore.fileURL(
      in: dir,
      environmentName: CloudEnvironment.production.name,
      key: OrganizationRosterReader.memberRosterKey(organizationID: orgID, userID: "u_future")
    )
    #expect(!FileManager.default.fileExists(atPath: futureStoreURL.path))

    let o1 = try Self.signOrgEntry(
      organizationID: orgID,
      seq: 1,
      prevHash: o0.hash,
      kind: .addMember,
      subject: OrgRoster.Subject(userID: "u_future", role: .member, rosterRoot: realFuture.roster.genesisHash),
      signerUserID: "u_alice",
      signerDeviceID: uAlice.devID,
      with: uAlice.priv
    )
    let secondReader = Self.makeReader(
      directory: dir,
      organizationID: orgID,
      pins: pinStore,
      orgResp: Self.orgResponse(organizationID: orgID, records: [o0.record, o1.record]),
      membersResp: Self.membersResponse([uAlice.proto, realFuture.proto])
    )
    let secondState = try await secondReader.state(own: uAlice.roster, organizationID: orgID)
    #expect(secondState.admins.map(\.userScope) == ["u_alice"])

    let persistedFuture = try RosterStore(fileURL: futureStoreURL).load(
      userSubject: OrganizationRosterReader.memberRosterKey(organizationID: orgID, userID: "u_future")
    )
    #expect(persistedFuture?.roster.head == realFuture.roster.head)
  }

  @Test func caseVariantKeysDoNotCollideOnCaseInsensitiveDisk() async throws {
    let dir = try Self.makeTempDir()
    defer { try? FileManager.default.removeItem(at: dir) }

    let pinStore = FileOrgRosterPinStore(directory: dir, environment: .production)
    let lowerKey = "content-org:user_01:org_01"
    let upperKey = "content-org:USER_01:org_01"
    #expect(
      pinStore.fileURL(for: lowerKey).lastPathComponent.lowercased()
        != pinStore.fileURL(for: upperKey).lastPathComponent.lowercased()
    )

    let h1 = OrgRoster.Head(seq: 1, hash: Data(repeating: 0x11, count: 32))
    let h2 = OrgRoster.Head(seq: 2, hash: Data(repeating: 0x22, count: 32))
    #expect(try await pinStore.compareAndSwap(lowerKey, expected: nil, new: h1) == true)
    #expect(try await pinStore.compareAndSwap(upperKey, expected: nil, new: h2) == true)
    #expect(try await pinStore.load(lowerKey) == h1)
    #expect(try await pinStore.load(upperKey) == h2)

    let uAlice = try Self.makeSingleDeviceUser(userScope: "u_alice")
    let upperMember = try Self.makeSingleDeviceUser(userScope: "USER_01")
    let lowerMember = try Self.makeSingleDeviceUser(userScope: "user_01")

    let orgID = "org_case"
    let o0 = try Self.signOrgEntry(
      organizationID: orgID,
      seq: 0,
      prevHash: Data(),
      kind: .found,
      subject: OrgRoster.Subject(userID: "u_alice", role: .admin, rosterRoot: uAlice.roster.genesisHash),
      signerUserID: "u_alice",
      signerDeviceID: uAlice.devID,
      with: uAlice.priv
    )
    let o1 = try Self.signOrgEntry(
      organizationID: orgID,
      seq: 1,
      prevHash: o0.hash,
      kind: .addMember,
      subject: OrgRoster.Subject(userID: "USER_01", role: .member, rosterRoot: upperMember.roster.genesisHash),
      signerUserID: "u_alice",
      signerDeviceID: uAlice.devID,
      with: uAlice.priv
    )
    let o2 = try Self.signOrgEntry(
      organizationID: orgID,
      seq: 2,
      prevHash: o1.hash,
      kind: .addMember,
      subject: OrgRoster.Subject(userID: "user_01", role: .member, rosterRoot: lowerMember.roster.genesisHash),
      signerUserID: "u_alice",
      signerDeviceID: uAlice.devID,
      with: uAlice.priv
    )

    let reader = Self.makeReader(
      directory: dir,
      organizationID: orgID,
      pins: pinStore,
      orgResp: Self.orgResponse(organizationID: orgID, records: [o0.record, o1.record, o2.record]),
      membersResp: Self.membersResponse([uAlice.proto, upperMember.proto, lowerMember.proto])
    )
    let first = try await reader.state(own: uAlice.roster, organizationID: orgID)
    #expect(first.admins.map(\.userScope) == ["u_alice"])
    let second = try await reader.state(own: uAlice.roster, organizationID: orgID)
    #expect(second.admins.map(\.userScope) == ["u_alice"])
  }

  @Test func unboundNonMemberAndMismatchedGenesisCannotSpoofUnknownEntryKind() async throws {
    let dir = try Self.makeTempDir()
    defer { try? FileManager.default.removeItem(at: dir) }

    let uAlice = try Self.makeSingleDeviceUser(userScope: "u_alice")
    let uBob = try Self.makeSingleDeviceUser(userScope: "u_bob")
    let outsider = try Self.makeSingleDeviceUser(userScope: "u_outsider")

    func buildUnknownDeviceRecord(for user: SignedTestUser) throws -> RosterRecord {
      var seqRaw = Data()
      var seqBE = (user.roster.head.seq + 1).bigEndian
      Swift.withUnsafeBytes(of: &seqBE) { seqRaw.append(contentsOf: $0) }
      var tsRaw = Data()
      var tsBE = UInt64(99).bigEndian
      Swift.withUnsafeBytes(of: &tsBE) { tsRaw.append(contentsOf: $0) }
      let fields: [Data] = [
        Data([DeviceRoster.entryVersion]),
        Data(user.userScope.utf8),
        seqRaw,
        user.roster.head.hash,
        Data("future_device_op".utf8),
        Data(user.devID.utf8),
        Data(),
        Data(),
        Data(),
        Data(),
        Data(),
        Data(),
        tsRaw,
        Data(user.devID.utf8),
      ]
      var raw = Data(DeviceRoster.domainEntry.utf8)
      for field in fields {
        var lenBE = UInt32(field.count).bigEndian
        Swift.withUnsafeBytes(of: &lenBE) { raw.append(contentsOf: $0) }
        raw.append(field)
      }
      let sig = try user.priv.signature(for: raw)
      return RosterRecord(entry: raw, signature: sig)
    }

    let outsiderUnknown = try buildUnknownDeviceRecord(for: outsider)
    let outsiderRecords = outsider.records + [outsiderUnknown]
    var outsiderProto = Bossanova_V1_OrganizationMemberRoster()
    outsiderProto.userID = outsider.userScope
    outsiderProto.entries = outsiderRecords.enumerated().map { idx, rec in
      var entry = Bossanova_V1_DeviceRosterEntry()
      entry.seq = UInt64(idx)
      entry.entry = rec.entry
      entry.signature = rec.signature
      entry.entryHash = DeviceRoster.entryHash(rec.entry)
      return entry
    }
    var outsiderHead = Bossanova_V1_DeviceRosterHead()
    outsiderHead.seq = UInt64(outsiderRecords.count - 1)
    outsiderHead.entryHash = DeviceRoster.entryHash(outsiderUnknown.entry)
    outsiderProto.head = outsiderHead

    let orgID = "org_bound_members"
    let o0 = try Self.signOrgEntry(
      organizationID: orgID,
      seq: 0,
      prevHash: Data(),
      kind: .found,
      subject: OrgRoster.Subject(userID: "u_alice", role: .admin, rosterRoot: uAlice.roster.genesisHash),
      signerUserID: "u_alice",
      signerDeviceID: uAlice.devID,
      with: uAlice.priv
    )
    let o1 = try Self.signOrgEntry(
      organizationID: orgID,
      seq: 1,
      prevHash: o0.hash,
      kind: .addMember,
      subject: OrgRoster.Subject(userID: "u_bob", role: .member, rosterRoot: uBob.roster.genesisHash),
      signerUserID: "u_alice",
      signerDeviceID: uAlice.devID,
      with: uAlice.priv
    )
    let orgResp = Self.orgResponse(organizationID: orgID, records: [o0.record, o1.record])
    let pinStore = FileOrgRosterPinStore(directory: dir, environment: .production)

    // Pin the legitimate organization first.
    let initialReader = Self.makeReader(
      directory: dir,
      organizationID: orgID,
      pins: pinStore,
      orgResp: orgResp,
      membersResp: Self.membersResponse([uAlice.proto, uBob.proto])
    )
    _ = try await initialReader.state(own: uAlice.roster, organizationID: orgID)

    // Injecting an unbound non-member with a valid attacker-signed unknown kind must be ignored.
    let spoofedReader = Self.makeReader(
      directory: dir,
      organizationID: orgID,
      pins: pinStore,
      orgResp: orgResp,
      membersResp: Self.membersResponse([uAlice.proto, uBob.proto, outsiderProto])
    )
    let verified = try await spoofedReader.state(own: uAlice.roster, organizationID: orgID)
    #expect(verified.admins.map(\.userScope) == ["u_alice"])

    // Replacing a real member's roster with a mismatched genesis + unknown kind must fail as
    // memberRosterUnavailable rather than RosterError.unknownEntryKind.
    var substitutedBob = outsiderProto
    substitutedBob.userID = "u_bob"
    let substitutedReader = Self.makeReader(
      directory: dir,
      organizationID: orgID,
      pins: pinStore,
      orgResp: orgResp,
      membersResp: Self.membersResponse([uAlice.proto, substitutedBob])
    )
    await #expect(throws: OrganizationRosterReader.Failure.memberRosterUnavailable(userID: "u_bob")) {
      try await substitutedReader.state(own: uAlice.roster, organizationID: orgID)
    }
  }

  @Test func untrustedRefoundWithAttackerUnknownDeviceEntryFailsAsUntrustedRefound() async throws {
    let dir = try Self.makeTempDir()
    defer { try? FileManager.default.removeItem(at: dir) }

    let uAlice = try Self.makeSingleDeviceUser(userScope: "u_alice")
    let uMallory = try Self.makeSingleDeviceUser(userScope: "u_mallory")
    let malloryResetKey = Curve25519.Signing.PrivateKey()
    let malloryResetPub = malloryResetKey.publicKey.rawRepresentation
    let malloryResetDevID = try DeviceRoster.deviceID(malloryResetPub)
    let malloryReset = try Self.signDeviceEntry(
      RosterEntry(
        userScope: uMallory.userScope,
        seq: 1,
        prevHash: uMallory.roster.head.hash,
        kind: .reset,
        deviceID: malloryResetDevID,
        deviceKind: .daemon,
        signingPub: malloryResetPub,
        sealingPub: Data(repeating: 0x22, count: 32),
        createdAt: 2,
        signer: malloryResetDevID
      ),
      with: malloryResetKey
    )

    var seq2Raw = Data()
    var seq2BE = UInt64(2).bigEndian
    Swift.withUnsafeBytes(of: &seq2BE) { seq2Raw.append(contentsOf: $0) }
    var tsRaw = Data()
    var tsBE = UInt64(3).bigEndian
    Swift.withUnsafeBytes(of: &tsBE) { tsRaw.append(contentsOf: $0) }
    let unknownFields: [Data] = [
      Data([DeviceRoster.entryVersion]),
      Data(uMallory.userScope.utf8),
      seq2Raw,
      malloryReset.hash,
      Data("future_device_op".utf8),
      Data(malloryResetDevID.utf8),
      Data(),
      Data(),
      Data(),
      Data(),
      Data(),
      Data(),
      tsRaw,
      Data(malloryResetDevID.utf8),
    ]
    var unknownRaw = Data(DeviceRoster.domainEntry.utf8)
    for field in unknownFields {
      var lenBE = UInt32(field.count).bigEndian
      Swift.withUnsafeBytes(of: &lenBE) { unknownRaw.append(contentsOf: $0) }
      unknownRaw.append(field)
    }
    let unknownRec = RosterRecord(entry: unknownRaw, signature: try malloryResetKey.signature(for: unknownRaw))
    let malloryRecords = uMallory.records + [malloryReset.record, unknownRec]
    var malloryProto = Bossanova_V1_OrganizationMemberRoster()
    malloryProto.userID = uMallory.userScope
    malloryProto.entries = malloryRecords.enumerated().map { idx, rec in
      var entry = Bossanova_V1_DeviceRosterEntry()
      entry.seq = UInt64(idx)
      entry.entry = rec.entry
      entry.signature = rec.signature
      entry.entryHash = DeviceRoster.entryHash(rec.entry)
      return entry
    }
    var malloryHead = Bossanova_V1_DeviceRosterHead()
    malloryHead.seq = UInt64(malloryRecords.count - 1)
    malloryHead.entryHash = DeviceRoster.entryHash(unknownRec.entry)
    malloryProto.head = malloryHead

    let orgID = "org_refound_spoof"
    let o0 = try Self.signOrgEntry(
      organizationID: orgID,
      seq: 0,
      prevHash: Data(),
      kind: .found,
      subject: OrgRoster.Subject(userID: uAlice.userScope, role: .admin, rosterRoot: uAlice.roster.genesisHash),
      signerUserID: uAlice.userScope,
      signerDeviceID: uAlice.devID,
      with: uAlice.priv
    )
    let pinStore = FileOrgRosterPinStore(directory: dir, environment: .production)
    let pinKey = OrganizationRosterReader.pinKey(ownUserScope: uAlice.userScope, organizationID: orgID)

    let initialReader = Self.makeReader(
      directory: dir,
      organizationID: orgID,
      pins: pinStore,
      orgResp: Self.orgResponse(organizationID: orgID, records: [o0.record]),
      membersResp: Self.membersResponse([uAlice.proto])
    )
    _ = try await initialReader.state(own: uAlice.roster, organizationID: orgID)
    let expectedPin = OrgRoster.Head(seq: 0, hash: o0.hash)
    #expect(try await pinStore.load(pinKey) == expectedPin)

    let addMalloryRaw = try OrgRoster.encode(
      OrgRoster.Entry(
        organizationID: orgID,
        seq: 1,
        prevHash: o0.hash,
        kind: .addMember,
        subject: OrgRoster.Subject(userID: uMallory.userScope, role: .admin, rosterRoot: uMallory.roster.genesisHash),
        createdAt: 2,
        signerUserID: uAlice.userScope,
        signerDeviceID: uAlice.devID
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
        subject: OrgRoster.Subject(userID: uAlice.userScope),
        createdAt: 3,
        signerUserID: uMallory.userScope,
        signerDeviceID: uMallory.devID
      )
    )
    let removeAlice = OrgRoster.Record(entry: removeAliceRaw, signature: Data(repeating: 0, count: 64))
    let removeAliceHash = OrgRoster.entryHash(removeAliceRaw)

    let refoundMallory = try Self.signOrgEntry(
      organizationID: orgID,
      seq: 3,
      prevHash: removeAliceHash,
      kind: .refound,
      subject: OrgRoster.Subject(userID: uMallory.userScope, role: .admin, rosterRoot: uMallory.roster.genesisHash),
      signerUserID: uMallory.userScope,
      signerDeviceID: malloryResetDevID,
      with: malloryResetKey
    )

    let attackReader = Self.makeReader(
      directory: dir,
      organizationID: orgID,
      pins: pinStore,
      orgResp: Self.orgResponse(
        organizationID: orgID,
        records: [o0.record, addMallory, removeAlice, refoundMallory.record]
      ),
      membersResp: Self.membersResponse([uAlice.proto, malloryProto])
    )
    await Self.expectOrgRosterError(rule: .untrustedRefound, seq: 3) {
      try await attackReader.state(own: uAlice.roster, organizationID: orgID)
    }
    #expect(try await pinStore.load(pinKey) == expectedPin)
  }

  @Test func unpinnedTeammateResetCannotSpoofUnknownEntryKind() async throws {
    let dir = try Self.makeTempDir()
    defer { try? FileManager.default.removeItem(at: dir) }

    let uAlice = try Self.makeSingleDeviceUser(userScope: "u_alice")
    let uBob = try Self.makeSingleDeviceUser(userScope: "u_bob")
    let attackerKey = Curve25519.Signing.PrivateKey()
    let attackerPub = attackerKey.publicKey.rawRepresentation
    let attackerDevID = try DeviceRoster.deviceID(attackerPub)
    let bobReset = try Self.signDeviceEntry(
      RosterEntry(
        userScope: uBob.userScope,
        seq: 1,
        prevHash: uBob.roster.head.hash,
        kind: .reset,
        deviceID: attackerDevID,
        deviceKind: .daemon,
        signingPub: attackerPub,
        sealingPub: Data(repeating: 0x33, count: 32),
        createdAt: 2,
        signer: attackerDevID
      ),
      with: attackerKey
    )

    func makeUnknownDeviceRecord(
      seq: UInt64,
      prevHash: Data,
      signerID: String,
      with key: Curve25519.Signing.PrivateKey
    ) throws -> RosterRecord {
      var seqRaw = Data()
      var seqBE = seq.bigEndian
      Swift.withUnsafeBytes(of: &seqBE) { seqRaw.append(contentsOf: $0) }
      var tsRaw = Data()
      var tsBE = UInt64(10 + seq).bigEndian
      Swift.withUnsafeBytes(of: &tsBE) { tsRaw.append(contentsOf: $0) }
      let fields: [Data] = [
        Data([DeviceRoster.entryVersion]),
        Data(uBob.userScope.utf8),
        seqRaw,
        prevHash,
        Data("future_device_op".utf8),
        Data(signerID.utf8),
        Data(), Data(), Data(), Data(), Data(), Data(),
        tsRaw,
        Data(signerID.utf8),
      ]
      var raw = Data(DeviceRoster.domainEntry.utf8)
      for field in fields {
        var lenBE = UInt32(field.count).bigEndian
        Swift.withUnsafeBytes(of: &lenBE) { raw.append(contentsOf: $0) }
        raw.append(field)
      }
      return RosterRecord(entry: raw, signature: try key.signature(for: raw))
    }

    func makeMemberProto(_ records: [RosterRecord]) -> Bossanova_V1_OrganizationMemberRoster {
      var proto = Bossanova_V1_OrganizationMemberRoster()
      proto.userID = uBob.userScope
      proto.entries = records.enumerated().map { idx, rec in
        var entry = Bossanova_V1_DeviceRosterEntry()
        entry.seq = UInt64(idx)
        entry.entry = rec.entry
        entry.signature = rec.signature
        entry.entryHash = DeviceRoster.entryHash(rec.entry)
        return entry
      }
      var head = Bossanova_V1_DeviceRosterHead()
      head.seq = UInt64(records.count - 1)
      head.entryHash = DeviceRoster.entryHash(records.last!.entry)
      proto.head = head
      return proto
    }

    let orgID = "org_reset_spoof"
    let o0 = try Self.signOrgEntry(
      organizationID: orgID,
      seq: 0,
      prevHash: Data(),
      kind: .found,
      subject: OrgRoster.Subject(userID: uAlice.userScope, role: .admin, rosterRoot: uAlice.roster.genesisHash),
      signerUserID: uAlice.userScope,
      signerDeviceID: uAlice.devID,
      with: uAlice.priv
    )
    let o1 = try Self.signOrgEntry(
      organizationID: orgID,
      seq: 1,
      prevHash: o0.hash,
      kind: .addMember,
      subject: OrgRoster.Subject(userID: uBob.userScope, role: .admin, rosterRoot: uBob.roster.genesisHash),
      signerUserID: uAlice.userScope,
      signerDeviceID: uAlice.devID,
      with: uAlice.priv
    )

    var seq2Raw = Data()
    var seq2BE = UInt64(2).bigEndian
    Swift.withUnsafeBytes(of: &seq2BE) { seq2Raw.append(contentsOf: $0) }
    var ts2Raw = Data()
    var ts2BE = UInt64(20).bigEndian
    Swift.withUnsafeBytes(of: &ts2BE) { ts2Raw.append(contentsOf: $0) }
    var orgUnknownRaw = Data(OrgRoster.domainEntry)
    for field in [
      Data([OrgRoster.entryVersion]),
      Data(orgID.utf8),
      seq2Raw,
      o1.hash,
      Data("future_org_op".utf8),
      Data(uBob.userScope.utf8),
      Data(),
      Data(),
      ts2Raw,
      Data(uBob.userScope.utf8),
      Data(attackerDevID.utf8),
    ] {
      var lenBE = UInt32(field.count).bigEndian
      Swift.withUnsafeBytes(of: &lenBE) { orgUnknownRaw.append(contentsOf: $0) }
      orgUnknownRaw.append(field)
    }
    let orgUnknownRec = OrgRoster.Record(
      entry: orgUnknownRaw,
      signature: try attackerKey.signature(for: orgUnknownRaw)
    )

    let forgedDeviceUnknown = try makeUnknownDeviceRecord(
      seq: 2,
      prevHash: bobReset.hash,
      signerID: attackerDevID,
      with: attackerKey
    )
    let genuineDeviceUnknown = try makeUnknownDeviceRecord(
      seq: 1,
      prevHash: uBob.roster.head.hash,
      signerID: uBob.devID,
      with: uBob.priv
    )

    // 1. Unpinned teammate with forged reset + unknown device kind fails with unauthorizedSigner, not unknownEntryKind.
    let deviceSpoofDir = dir.appendingPathComponent("device-spoof", isDirectory: true)
    try FileManager.default.createDirectory(at: deviceSpoofDir, withIntermediateDirectories: true)
    let deviceSpoofReader = Self.makeReader(
      directory: deviceSpoofDir,
      organizationID: orgID,
      pins: FileOrgRosterPinStore(directory: deviceSpoofDir, environment: .production),
      orgResp: Self.orgResponse(organizationID: orgID, records: [o0.record, o1.record]),
      membersResp: Self.membersResponse([uAlice.proto, makeMemberProto(uBob.records + [bobReset.record, forgedDeviceUnknown])])
    )
    await #expect(throws: RosterError.unauthorizedSigner) {
      try await deviceSpoofReader.state(own: uAlice.roster, organizationID: orgID)
    }

    // 2. Unpinned teammate with forged reset + unknown org kind fails with untrustedReset, not OrgRosterError.unknownEntryKind.
    let orgSpoofDir = dir.appendingPathComponent("org-spoof", isDirectory: true)
    try FileManager.default.createDirectory(at: orgSpoofDir, withIntermediateDirectories: true)
    let orgSpoofReader = Self.makeReader(
      directory: orgSpoofDir,
      organizationID: orgID,
      pins: FileOrgRosterPinStore(directory: orgSpoofDir, environment: .production),
      orgResp: Self.orgResponse(organizationID: orgID, records: [o0.record, o1.record, orgUnknownRec]),
      membersResp: Self.membersResponse([uAlice.proto, makeMemberProto(uBob.records + [bobReset.record])])
    )
    await #expect(throws: RosterError.untrustedReset) {
      try await orgSpoofReader.state(own: uAlice.roster, organizationID: orgID)
    }

    // 3. Genuine unknown device kind without a reset still throws RosterError.unknownEntryKind.
    let genuineDir = dir.appendingPathComponent("genuine-unknown", isDirectory: true)
    try FileManager.default.createDirectory(at: genuineDir, withIntermediateDirectories: true)
    let genuineReader = Self.makeReader(
      directory: genuineDir,
      organizationID: orgID,
      pins: FileOrgRosterPinStore(directory: genuineDir, environment: .production),
      orgResp: Self.orgResponse(organizationID: orgID, records: [o0.record, o1.record]),
      membersResp: Self.membersResponse([uAlice.proto, makeMemberProto(uBob.records + [genuineDeviceUnknown])])
    )
    await #expect(throws: RosterError.unknownEntryKind) {
      try await genuineReader.state(own: uAlice.roster, organizationID: orgID)
    }

    // 4. First sight of a reset teammate with all known device & org kinds still succeeds.
    let knownResetDir = dir.appendingPathComponent("known-reset", isDirectory: true)
    try FileManager.default.createDirectory(at: knownResetDir, withIntermediateDirectories: true)
    let knownResetReader = Self.makeReader(
      directory: knownResetDir,
      organizationID: orgID,
      pins: FileOrgRosterPinStore(directory: knownResetDir, environment: .production),
      orgResp: Self.orgResponse(organizationID: orgID, records: [o0.record, o1.record]),
      membersResp: Self.membersResponse([uAlice.proto, makeMemberProto(uBob.records + [bobReset.record])])
    )
    let state = try await knownResetReader.state(own: uAlice.roster, organizationID: orgID)
    #expect(state.admins.count == 2)
  }
}

private final class FailingHTTPClient: HTTPClientInterface, Sendable {
  private let code: Code
  init(code: Code) { self.code = code }

  func unary(
    request: HTTPRequest<Data?>,
    onMetrics: @escaping @Sendable (HTTPMetrics) -> Void,
    onResponse: @escaping @Sendable (HTTPResponse) -> Void
  ) -> Cancelable {
    onResponse(
      HTTPResponse(
        code: code,
        headers: [:],
        message: nil,
        trailers: [:],
        error: ConnectError(code: code, message: "offline", exception: nil, details: [], metadata: [:]),
        tracingInfo: nil
      )
    )
    return Cancelable {}
  }

  func stream(
    request: HTTPRequest<Data?>,
    responseCallbacks: ResponseCallbacks
  ) -> RequestCallbacks<Data> {
    RequestCallbacks(cancel: {}, sendData: { _ in }, sendClose: {})
  }
}

private final class StubTokenStore: TokenStore, Sendable {
  private let tokens: CloudTokens?
  init(_ tokens: CloudTokens?) { self.tokens = tokens }
  func load() -> CloudTokens? { tokens }
  func save(_ tokens: CloudTokens?) throws {}
}

private final class StubOrgRosterHTTPClient: HTTPClientInterface, Sendable {
  private let orgResponse: Bossanova_V1_ListOrganizationRosterEntriesResponse
  private let membersResponse: Bossanova_V1_ListOrganizationMemberRostersResponse
  private let recordedSinceSeqs = Mutex<[UInt64]>([])
  private let recordedOrgIDs = Mutex<[String]>([])

  var requestedSinceSeqs: [UInt64] { recordedSinceSeqs.withLock { $0 } }
  var requestedOrgIDs: [String] { recordedOrgIDs.withLock { $0 } }

  init(
    orgResponse: Bossanova_V1_ListOrganizationRosterEntriesResponse,
    membersResponse: Bossanova_V1_ListOrganizationMemberRostersResponse
  ) {
    self.orgResponse = orgResponse
    self.membersResponse = membersResponse
  }

  func unary(
    request: HTTPRequest<Data?>,
    onMetrics: @escaping @Sendable (HTTPMetrics) -> Void,
    onResponse: @escaping @Sendable (HTTPResponse) -> Void
  ) -> Cancelable {
    let path = request.url.path
    do {
      let body: Data
      if path.hasSuffix("/ListOrganizationRosterEntries") {
        let req = try Bossanova_V1_ListOrganizationRosterEntriesRequest(serializedBytes: request.message ?? Data())
        recordedSinceSeqs.withLock { $0.append(req.sinceSeq) }
        recordedOrgIDs.withLock { $0.append(req.organizationID) }
        body = try orgResponse.serializedData()
      } else if path.hasSuffix("/ListOrganizationMemberRosters") {
        let req = try Bossanova_V1_ListOrganizationMemberRostersRequest(serializedBytes: request.message ?? Data())
        recordedOrgIDs.withLock { $0.append(req.organizationID) }
        body = try membersResponse.serializedData()
      } else {
        onResponse(HTTPResponse(code: .unimplemented, headers: [:], message: nil, trailers: [:], error: nil, tracingInfo: nil))
        return Cancelable {}
      }
      onResponse(
        HTTPResponse(
          code: .ok,
          headers: ["content-type": ["application/proto"]],
          message: body,
          trailers: [:],
          error: nil,
          tracingInfo: nil
        )
      )
    } catch {
      onResponse(HTTPResponse(code: .internalError, headers: [:], message: nil, trailers: [:], error: error, tracingInfo: nil))
    }
    return Cancelable {}
  }

  func stream(
    request: HTTPRequest<Data?>,
    responseCallbacks: ResponseCallbacks
  ) -> RequestCallbacks<Data> {
    RequestCallbacks(cancel: {}, sendData: { _ in }, sendClose: {})
  }
}
