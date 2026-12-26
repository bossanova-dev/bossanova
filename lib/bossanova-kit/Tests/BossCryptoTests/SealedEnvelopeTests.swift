import Foundation
import Testing

@testable import BossCrypto

@Suite struct SealedEnvelopeTests {
  struct SessionFixture: Decodable {
    var Key: String
    var Session: String
    var Title: String
    var Plan: String

    var keyData: Data { Data(base64Encoded: Key)! }
    var sessionData: Data { Data(base64Encoded: Session)! }
  }

  private func loadFixture() throws -> SessionFixture {
    let url = URL(fileURLWithPath: #filePath)
      .deletingLastPathComponent().deletingLastPathComponent().deletingLastPathComponent()
      .deletingLastPathComponent().deletingLastPathComponent()
      .appendingPathComponent("lib/bossalib/kit/envelope/testdata/sealed-session.json")
    return try JSONDecoder().decode(SessionFixture.self, from: Data(contentsOf: url))
  }

  private func fieldNumber(_ typeName: String, _ fieldName: String) throws -> UInt32 {
    let message = try #require(SealSchema.bundled.message(named: typeName))
    let field = try #require(message.field(named: fieldName))
    return field.number
  }

  private func stringField(in wire: Data, typeName: String, fieldName: String) throws -> String? {
    let num = try fieldNumber(typeName, fieldName)
    let fields = try ProtoWireReader.decodeFields(wire)
    var last: Data?
    for f in fields where f.number == num {
      if case .lengthDelimited(let d) = f.value { last = d }
    }
    return last.map { String(decoding: $0, as: UTF8.self) }
  }

  private func varintField(in wire: Data, typeName: String, fieldName: String) throws -> UInt64? {
    let num = try fieldNumber(typeName, fieldName)
    let fields = try ProtoWireReader.decodeFields(wire)
    var last: UInt64?
    for f in fields where f.number == num {
      if case .varint(let v) = f.value { last = v }
    }
    return last
  }

  private func messageField(in wire: Data, typeName: String, fieldName: String) throws -> Data? {
    let num = try fieldNumber(typeName, fieldName)
    let fields = try ProtoWireReader.decodeFields(wire)
    var merged: Data?
    for f in fields where f.number == num {
      if case .lengthDelimited(let d) = f.value {
        if merged == nil { merged = d } else { merged?.append(d) }
      }
    }
    return merged
  }

  private func repeatedMessageFields(in wire: Data, typeName: String, fieldName: String) throws -> [Data] {
    let num = try fieldNumber(typeName, fieldName)
    let fields = try ProtoWireReader.decodeFields(wire)
    return fields.compactMap { f -> Data? in
      guard f.number == num, case .lengthDelimited(let d) = f.value else { return nil }
      return d
    }
  }

  private func buildPlaintextFixtureSession(_ fixture: SessionFixture) throws -> Data {
    var w = ProtoWireWriter()
    w.writeStringField(try fieldNumber("bossanova.v1.Session", "id"), "sealed-fixture")
    w.writeStringField(try fieldNumber("bossanova.v1.Session", "organization_id"), "org-fixture")
    w.writeStringField(try fieldNumber("bossanova.v1.Session", "repo_id"), "repo-fixture")
    w.writeStringField(try fieldNumber("bossanova.v1.Session", "owner_user_id"), "user-fixture")
    w.writeStringField(try fieldNumber("bossanova.v1.Session", "title"), fixture.Title)
    w.writeStringField(try fieldNumber("bossanova.v1.Session", "plan"), fixture.Plan)
    return w.data
  }

  @Test func opensGoFixtureAndRetainsHydratedHeader() throws {
    let fixture = try loadFixture()
    var hydrated = fixture.sessionData
    var extra = ProtoWireWriter()
    extra.writeInt32Field(try fieldNumber("bossanova.v1.Session", "pr_number"), 123)
    hydrated.append(extra.data)

    let opened = SealedEnvelope.open(type: "bossanova.v1.Session", message: hydrated) { _ in
      fixture.keyData
    }

    #expect(try stringField(in: opened, typeName: "bossanova.v1.Session", fieldName: "title") == fixture.Title)
    #expect(try stringField(in: opened, typeName: "bossanova.v1.Session", fieldName: "plan") == fixture.Plan)
    #expect(try varintField(in: opened, typeName: "bossanova.v1.Session", fieldName: "pr_number") == 123)
    #expect(try messageField(in: opened, typeName: "bossanova.v1.Session", fieldName: "sealed_body") == nil)
  }

  @Test func sealsFixtureSessionToExactGoBytes() throws {
    let fixture = try loadFixture()
    let plaintext = try buildPlaintextFixtureSession(fixture)
    let ref = KeyRef(scopeKind: .organization, scopeID: "org-fixture", version: 1)
    let salt = Data(repeating: 0x09, count: 32)

    let sealed = try SealedEnvelope.seal(
      type: "bossanova.v1.Session",
      message: plaintext,
      key: fixture.keyData,
      ref: ref,
      salt: salt
    )

    let swiftBody = try #require(
      try messageField(in: sealed, typeName: "bossanova.v1.Session", fieldName: "sealed_body")
    )
    let goBody = try #require(
      try messageField(in: fixture.sessionData, typeName: "bossanova.v1.Session", fieldName: "sealed_body")
    )

    let swiftSalt = try #require(try messageField(in: swiftBody, typeName: "bossanova.v1.SealedBody", fieldName: "salt"))
    let goSalt = try #require(try messageField(in: goBody, typeName: "bossanova.v1.SealedBody", fieldName: "salt"))
    let swiftCiphertext = try #require(
      try messageField(in: swiftBody, typeName: "bossanova.v1.SealedBody", fieldName: "ciphertext")
    )
    let goCiphertext = try #require(
      try messageField(in: goBody, typeName: "bossanova.v1.SealedBody", fieldName: "ciphertext")
    )
    let swiftType = try stringField(in: swiftBody, typeName: "bossanova.v1.SealedBody", fieldName: "sealed_type")

    #expect(swiftSalt == goSalt)
    #expect(swiftCiphertext == goCiphertext)
    #expect(swiftType == "bossanova.v1.Session")
    #expect(try stringField(in: sealed, typeName: "bossanova.v1.Session", fieldName: "title") == nil)
    #expect(try stringField(in: sealed, typeName: "bossanova.v1.Session", fieldName: "plan") == nil)
  }

  @Test func failsClosedWhenKeyIsMissing() throws {
    let fixture = try loadFixture()
    var withUntrusted = fixture.sessionData
    var injected = ProtoWireWriter()
    injected.writeStringField(try fieldNumber("bossanova.v1.Session", "title"), "untrusted")
    injected.writeStringField(try fieldNumber("bossanova.v1.Session", "plan"), "leaked")
    withUntrusted.append(injected.data)

    let opened = SealedEnvelope.open(type: "bossanova.v1.Session", message: withUntrusted) { _ in nil }

    #expect(
      try stringField(in: opened, typeName: "bossanova.v1.Session", fieldName: "title")
        == SealedEnvelope.encryptedSessionTitle
    )
    #expect(try stringField(in: opened, typeName: "bossanova.v1.Session", fieldName: "plan") == nil)
    #expect(try messageField(in: opened, typeName: "bossanova.v1.Session", fieldName: "sealed_body") != nil)
  }

  @Test func failsClosedWhenIdentityFieldChanges() throws {
    let fixture = try loadFixture()
    var tampered = fixture.sessionData
    var override = ProtoWireWriter()
    override.writeStringField(try fieldNumber("bossanova.v1.Session", "id"), "tampered-id")
    tampered.append(override.data)

    let opened = SealedEnvelope.open(type: "bossanova.v1.Session", message: tampered) { _ in
      fixture.keyData
    }

    #expect(
      try stringField(in: opened, typeName: "bossanova.v1.Session", fieldName: "title")
        == SealedEnvelope.encryptedSessionTitle
    )
    #expect(try stringField(in: opened, typeName: "bossanova.v1.Session", fieldName: "plan") == nil)
    #expect(try messageField(in: opened, typeName: "bossanova.v1.Session", fieldName: "sealed_body") != nil)
  }

  @Test func failsClosedWhenSealedTypeMismatches() throws {
    let fixture = try loadFixture()
    let sealedBodyNum = try fieldNumber("bossanova.v1.Session", "sealed_body")
    let sealedTypeNum = try fieldNumber("bossanova.v1.SealedBody", "sealed_type")

    let origBody = try #require(
      try messageField(in: fixture.sessionData, typeName: "bossanova.v1.Session", fieldName: "sealed_body")
    )
    var wrongBody = origBody
    var extraType = ProtoWireWriter()
    extraType.writeStringField(sealedTypeNum, "bossanova.v1.AgentAccount")
    wrongBody.append(extraType.data)

    let fields = try ProtoWireReader.decodeFields(fixture.sessionData).filter { $0.number != sealedBodyNum }
    var w = ProtoWireWriter()
    w.writeFields(fields)
    w.writeMessageField(sealedBodyNum, wrongBody)

    let opened = SealedEnvelope.open(type: "bossanova.v1.Session", message: w.data) { _ in
      fixture.keyData
    }

    #expect(
      try stringField(in: opened, typeName: "bossanova.v1.Session", fieldName: "title")
        == SealedEnvelope.encryptedSessionTitle
    )
    #expect(try stringField(in: opened, typeName: "bossanova.v1.Session", fieldName: "plan") == nil)
    #expect(try messageField(in: opened, typeName: "bossanova.v1.Session", fieldName: "sealed_body") != nil)
  }

  @Test func isolatesTamperedRowInProxyListSessionsResponse() throws {
    let fixture = try loadFixture()
    let good = fixture.sessionData
    var tampered = fixture.sessionData
    var mod = ProtoWireWriter()
    mod.writeStringField(try fieldNumber("bossanova.v1.Session", "id"), "other-id")
    mod.writeStringField(try fieldNumber("bossanova.v1.Session", "title"), "untrusted")
    tampered.append(mod.data)

    let sessionsFieldNum = try fieldNumber("bossanova.v1.ProxyListSessionsResponse", "sessions")
    var listWriter = ProtoWireWriter()
    listWriter.writeMessageField(sessionsFieldNum, good)
    listWriter.writeMessageField(sessionsFieldNum, tampered)

    let opened = SealedEnvelope.open(
      type: "bossanova.v1.ProxyListSessionsResponse",
      message: listWriter.data
    ) { _ in fixture.keyData }

    let rows = try repeatedMessageFields(
      in: opened,
      typeName: "bossanova.v1.ProxyListSessionsResponse",
      fieldName: "sessions"
    )
    #expect(rows.count == 2)
    #expect(try stringField(in: rows[0], typeName: "bossanova.v1.Session", fieldName: "title") == fixture.Title)
    #expect(try stringField(in: rows[0], typeName: "bossanova.v1.Session", fieldName: "plan") == fixture.Plan)
    #expect(try messageField(in: rows[0], typeName: "bossanova.v1.Session", fieldName: "sealed_body") == nil)

    #expect(
      try stringField(in: rows[1], typeName: "bossanova.v1.Session", fieldName: "title")
        == SealedEnvelope.encryptedSessionTitle
    )
    #expect(try stringField(in: rows[1], typeName: "bossanova.v1.Session", fieldName: "plan") == nil)
    #expect(try messageField(in: rows[1], typeName: "bossanova.v1.Session", fieldName: "sealed_body") != nil)
  }

  @Test func failedOpenKeepsAnOlderComputersHeaderTitle() throws {
    let key = ContentSeal.newKey()
    var keyRefWriter = ProtoWireWriter()
    keyRefWriter.writeVarintField(try fieldNumber("bossanova.v1.ContentKeyRef", "scope_kind"), 2)
    keyRefWriter.writeStringField(try fieldNumber("bossanova.v1.ContentKeyRef", "scope_id"), "org-1")
    keyRefWriter.writeUInt32Field(try fieldNumber("bossanova.v1.ContentKeyRef", "key_version"), 1)

    var sealedBodyWriter = ProtoWireWriter()
    sealedBodyWriter.writeMessageField(try fieldNumber("bossanova.v1.SealedBody", "key_ref"), keyRefWriter.data)
    sealedBodyWriter.writeBytesField(try fieldNumber("bossanova.v1.SealedBody", "salt"), Data(repeating: 1, count: 32))
    sealedBodyWriter.writeBytesField(
      try fieldNumber("bossanova.v1.SealedBody", "ciphertext"),
      Data(repeating: 2, count: 32)
    )
    sealedBodyWriter.writeStringField(
      try fieldNumber("bossanova.v1.SealedBody", "sealed_type"),
      "bossanova.v1.TrackerIssue"
    )

    var issueWriter = ProtoWireWriter()
    issueWriter.writeStringField(try fieldNumber("bossanova.v1.TrackerIssue", "external_id"), "BOS-2952")
    issueWriter.writeStringField(try fieldNumber("bossanova.v1.TrackerIssue", "title"), "Visible tracker title")
    issueWriter.writeStringField(try fieldNumber("bossanova.v1.TrackerIssue", "description"), "Untrusted body text")
    issueWriter.writeMessageField(try fieldNumber("bossanova.v1.TrackerIssue", "sealed_body"), sealedBodyWriter.data)

    let opened = SealedEnvelope.open(type: "bossanova.v1.TrackerIssue", message: issueWriter.data) { _ in key }

    #expect(try stringField(in: opened, typeName: "bossanova.v1.TrackerIssue", fieldName: "title") == "Visible tracker title")
    #expect(try stringField(in: opened, typeName: "bossanova.v1.TrackerIssue", fieldName: "description") == nil)
    #expect(try messageField(in: opened, typeName: "bossanova.v1.TrackerIssue", fieldName: "sealed_body") != nil)
  }

  @Test func openingParentPreservesNestedSealedRootForItsOwnOpen() throws {
    let parentKey = ContentSeal.newKey()
    let parentRef = KeyRef(scopeKind: .user, scopeID: "user-parent", version: 1)
    let childKey = ContentSeal.newKey()
    let childRef = KeyRef(scopeKind: .user, scopeID: "user-child", version: 2)

    var memberWriter = ProtoWireWriter()
    memberWriter.writeStringField(try fieldNumber("bossanova.v1.SyncedAgentAccountMember", "daemon_id"), "daemon-1")
    memberWriter.writeStringField(
      try fieldNumber("bossanova.v1.SyncedAgentAccountMember", "local_agent_account_id"),
      "local-1"
    )
    memberWriter.writeStringField(
      try fieldNumber("bossanova.v1.SyncedAgentAccountMember", "reported_label"),
      "Work Laptop Claude"
    )
    let sealedMember = try SealedEnvelope.seal(
      type: "bossanova.v1.SyncedAgentAccountMember",
      message: memberWriter.data,
      key: childKey,
      ref: childRef
    )

    var legacyMemberWriter = ProtoWireWriter()
    legacyMemberWriter.writeStringField(
      try fieldNumber("bossanova.v1.SyncedAgentAccountMember", "daemon_id"),
      "daemon-legacy"
    )
    legacyMemberWriter.writeStringField(
      try fieldNumber("bossanova.v1.SyncedAgentAccountMember", "local_agent_account_id"),
      "local-legacy"
    )
    legacyMemberWriter.writeStringField(
      try fieldNumber("bossanova.v1.SyncedAgentAccountMember", "reported_label"),
      "Legacy Desktop Claude"
    )

    var parentWriter = ProtoWireWriter()
    parentWriter.writeStringField(try fieldNumber("bossanova.v1.SyncedAgentAccount", "id"), "sync-1")
    parentWriter.writeStringField(try fieldNumber("bossanova.v1.SyncedAgentAccount", "provider"), "claude")
    parentWriter.writeStringField(try fieldNumber("bossanova.v1.SyncedAgentAccount", "label"), "Work Primary")
    var sealedParent = try SealedEnvelope.seal(
      type: "bossanova.v1.SyncedAgentAccount",
      message: parentWriter.data,
      key: parentKey,
      ref: parentRef
    )

    let membersNum = try fieldNumber("bossanova.v1.SyncedAgentAccount", "members")
    var attachMembers = ProtoWireWriter()
    attachMembers.writeMessageField(membersNum, sealedMember)
    attachMembers.writeMessageField(membersNum, legacyMemberWriter.data)
    sealedParent.append(attachMembers.data)

    let opened = SealedEnvelope.open(type: "bossanova.v1.SyncedAgentAccount", message: sealedParent) { ref in
      if ref == parentRef { return parentKey }
      if ref == childRef { return childKey }
      return nil
    }

    #expect(try stringField(in: opened, typeName: "bossanova.v1.SyncedAgentAccount", fieldName: "label") == "Work Primary")
    #expect(try messageField(in: opened, typeName: "bossanova.v1.SyncedAgentAccount", fieldName: "sealed_body") == nil)

    let members = try repeatedMessageFields(
      in: opened,
      typeName: "bossanova.v1.SyncedAgentAccount",
      fieldName: "members"
    )
    #expect(members.count == 2)
    #expect(
      try stringField(in: members[0], typeName: "bossanova.v1.SyncedAgentAccountMember", fieldName: "reported_label")
        == "Work Laptop Claude"
    )
    #expect(
      try messageField(in: members[0], typeName: "bossanova.v1.SyncedAgentAccountMember", fieldName: "sealed_body")
        == nil
    )
    #expect(
      try stringField(in: members[1], typeName: "bossanova.v1.SyncedAgentAccountMember", fieldName: "reported_label")
        == "Legacy Desktop Claude"
    )

    let childOnlyOpened = SealedEnvelope.open(type: "bossanova.v1.SyncedAgentAccount", message: sealedParent) { ref in
      ref == childRef ? childKey : nil
    }
    #expect(try stringField(in: childOnlyOpened, typeName: "bossanova.v1.SyncedAgentAccount", fieldName: "label") == nil)
    #expect(
      try messageField(in: childOnlyOpened, typeName: "bossanova.v1.SyncedAgentAccount", fieldName: "sealed_body")
        != nil
    )
    let childOnlyMembers = try repeatedMessageFields(
      in: childOnlyOpened,
      typeName: "bossanova.v1.SyncedAgentAccount",
      fieldName: "members"
    )
    #expect(childOnlyMembers.count == 2)
    #expect(
      try stringField(
        in: childOnlyMembers[0],
        typeName: "bossanova.v1.SyncedAgentAccountMember",
        fieldName: "reported_label"
      ) == "Work Laptop Claude"
    )
  }

  @Test func bindsCreatedAtTimestampIntoHeaderAAD() throws {
    let key = ContentSeal.newKey()
    let ref = KeyRef(scopeKind: .organization, scopeID: "org-ts", version: 1)

    var tsWriter = ProtoWireWriter()
    tsWriter.writeInt64Field(1, 1_764_410_400)
    tsWriter.writeInt32Field(2, 500_000_000)

    var sessionWriter = ProtoWireWriter()
    sessionWriter.writeStringField(try fieldNumber("bossanova.v1.Session", "id"), "sess-ts")
    sessionWriter.writeStringField(try fieldNumber("bossanova.v1.Session", "organization_id"), "org-ts")
    sessionWriter.writeStringField(try fieldNumber("bossanova.v1.Session", "repo_id"), "repo-ts")
    sessionWriter.writeStringField(try fieldNumber("bossanova.v1.Session", "owner_user_id"), "user-ts")
    sessionWriter.writeMessageField(try fieldNumber("bossanova.v1.Session", "created_at"), tsWriter.data)
    sessionWriter.writeStringField(try fieldNumber("bossanova.v1.Session", "title"), "Timestamped title")
    sessionWriter.writeStringField(try fieldNumber("bossanova.v1.Session", "plan"), "Timestamped plan")

    var splitTS1 = ProtoWireWriter()
    splitTS1.writeInt64Field(1, 1_764_410_400)
    var splitTS2 = ProtoWireWriter()
    splitTS2.writeInt32Field(2, 500_000_000)
    var mergedSessionWriter = ProtoWireWriter()
    mergedSessionWriter.writeStringField(try fieldNumber("bossanova.v1.Session", "id"), "sess-ts")
    mergedSessionWriter.writeStringField(try fieldNumber("bossanova.v1.Session", "organization_id"), "org-ts")
    mergedSessionWriter.writeStringField(try fieldNumber("bossanova.v1.Session", "repo_id"), "repo-ts")
    mergedSessionWriter.writeStringField(try fieldNumber("bossanova.v1.Session", "owner_user_id"), "user-ts")
    mergedSessionWriter.writeMessageField(try fieldNumber("bossanova.v1.Session", "created_at"), splitTS1.data)
    mergedSessionWriter.writeMessageField(try fieldNumber("bossanova.v1.Session", "created_at"), splitTS2.data)
    #expect(
      try SealedEnvelope.headerAAD(type: "bossanova.v1.Session", header: sessionWriter.data)
        == SealedEnvelope.headerAAD(type: "bossanova.v1.Session", header: mergedSessionWriter.data)
    )

    let sealed = try SealedEnvelope.seal(
      type: "bossanova.v1.Session",
      message: sessionWriter.data,
      key: key,
      ref: ref
    )

    let opened = SealedEnvelope.open(type: "bossanova.v1.Session", message: sealed) { _ in key }
    #expect(try stringField(in: opened, typeName: "bossanova.v1.Session", fieldName: "title") == "Timestamped title")
    #expect(try stringField(in: opened, typeName: "bossanova.v1.Session", fieldName: "plan") == "Timestamped plan")

    let createdAtNum = try fieldNumber("bossanova.v1.Session", "created_at")
    var badTS = ProtoWireWriter()
    badTS.writeInt64Field(1, 1_764_410_401)
    badTS.writeInt32Field(2, 500_000_000)

    let withoutTS = try ProtoWireReader.decodeFields(sealed).filter { $0.number != createdAtNum }
    var tamperedWriter = ProtoWireWriter()
    tamperedWriter.writeFields(withoutTS)
    tamperedWriter.writeMessageField(createdAtNum, badTS.data)

    let failed = SealedEnvelope.open(type: "bossanova.v1.Session", message: tamperedWriter.data) { _ in key }
    #expect(
      try stringField(in: failed, typeName: "bossanova.v1.Session", fieldName: "title")
        == SealedEnvelope.encryptedSessionTitle
    )
    #expect(try stringField(in: failed, typeName: "bossanova.v1.Session", fieldName: "plan") == nil)
    #expect(try messageField(in: failed, typeName: "bossanova.v1.Session", fieldName: "sealed_body") != nil)
  }

  @Test func deterministicSealWithIdempotencyKeyRoundTrips() throws {
    let fixture = try loadFixture()
    let plaintext = try buildPlaintextFixtureSession(fixture)
    let ref = KeyRef(scopeKind: .organization, scopeID: "org-fixture", version: 1)

    let first = try SealedEnvelope.seal(
      type: "bossanova.v1.Session",
      message: plaintext,
      key: fixture.keyData,
      ref: ref,
      idempotencyKey: "idem-1"
    )
    let second = try SealedEnvelope.seal(
      type: "bossanova.v1.Session",
      message: plaintext,
      key: fixture.keyData,
      ref: ref,
      idempotencyKey: "idem-1"
    )
    let other = try SealedEnvelope.seal(
      type: "bossanova.v1.Session",
      message: plaintext,
      key: fixture.keyData,
      ref: ref,
      idempotencyKey: "idem-2"
    )
    #expect(first == second)
    #expect(first != other)

    let opened = SealedEnvelope.open(type: "bossanova.v1.Session", message: first) { _ in fixture.keyData }
    #expect(try stringField(in: opened, typeName: "bossanova.v1.Session", fieldName: "title") == fixture.Title)
    #expect(try stringField(in: opened, typeName: "bossanova.v1.Session", fieldName: "plan") == fixture.Plan)
  }

  @Test func refusesDedicatedSealerRequestTypes() throws {
    let key = ContentSeal.newKey()
    let ref = KeyRef(scopeKind: .organization, scopeID: "org-1", version: 1)
    let dedicated = [
      "bossanova.v1.CreateSavedViewRequest",
      "bossanova.v1.UpdateSavedViewRequest",
      "bossanova.v1.UpdateUserPreferencesRequest",
      "bossanova.v1.CreateOrganizationNoteRequest",
      "bossanova.v1.UpdateOrganizationNoteRequest",
    ]
    for typeName in dedicated {
      #expect(throws: SealedEnvelopeError.requiresDedicatedSealer(typeName)) {
        try SealedEnvelope.seal(type: typeName, message: Data(), key: key, ref: ref)
      }
    }
  }

  @Test func plaintextSessionStaysIntactWhilePlaintextTriggerLosesBodyFields() throws {
    var sessionWriter = ProtoWireWriter()
    sessionWriter.writeStringField(try fieldNumber("bossanova.v1.Session", "id"), "sess-plain")
    sessionWriter.writeStringField(try fieldNumber("bossanova.v1.Session", "title"), "Legacy plaintext title")

    let openedSession = SealedEnvelope.open(type: "bossanova.v1.Session", message: sessionWriter.data) { _ in nil }
    #expect(
      try stringField(in: openedSession, typeName: "bossanova.v1.Session", fieldName: "title")
        == "Legacy plaintext title"
    )

    var launchWriter = ProtoWireWriter()
    launchWriter.writeStringField(
      try fieldNumber("bossanova.v1.TriggerLaunchSettings", "prompt_template"),
      "Secret prompt"
    )
    launchWriter.writeStringField(
      try fieldNumber("bossanova.v1.TriggerLaunchSettings", "agent_name"),
      "claude"
    )

    var triggerWriter = ProtoWireWriter()
    triggerWriter.writeStringField(try fieldNumber("bossanova.v1.Trigger", "id"), "trig-1")
    triggerWriter.writeStringField(try fieldNumber("bossanova.v1.Trigger", "organization_id"), "org-1")
    triggerWriter.writeStringField(try fieldNumber("bossanova.v1.Trigger", "name"), "Secret trigger name")
    triggerWriter.writeMessageField(try fieldNumber("bossanova.v1.Trigger", "launch"), launchWriter.data)

    let openedTrigger = SealedEnvelope.open(type: "bossanova.v1.Trigger", message: triggerWriter.data) { _ in nil }
    #expect(try stringField(in: openedTrigger, typeName: "bossanova.v1.Trigger", fieldName: "id") == "trig-1")
    #expect(try stringField(in: openedTrigger, typeName: "bossanova.v1.Trigger", fieldName: "name") == nil)
    let launchOut = try #require(
      try messageField(in: openedTrigger, typeName: "bossanova.v1.Trigger", fieldName: "launch")
    )
    #expect(
      try stringField(in: launchOut, typeName: "bossanova.v1.TriggerLaunchSettings", fieldName: "agent_name")
        == "claude"
    )
    #expect(
      try stringField(in: launchOut, typeName: "bossanova.v1.TriggerLaunchSettings", fieldName: "prompt_template")
        == nil
    )
  }

  @Test func schemaDrivenNestedHeaderMessageRoundTrip() throws {
    let schema = SealSchema.bundled
    var match: (
      root: SealMessageDescriptor,
      headerChildField: SealFieldDescriptor,
      childMessage: SealMessageDescriptor,
      childHeaderField: SealFieldDescriptor,
      childBodyField: SealFieldDescriptor
    )?

    outer: for msg in schema.allMessages {
      guard
        msg.isSealedRoot,
        SealedEnvelope.identities[msg.fullName] != nil,
        !SealedEnvelope.dedicatedSealerTypes.contains(msg.fullName)
      else { continue }

      for field in msg.fields {
        guard
          field.sealPart == .header,
          !field.isSealedBody,
          !field.isRepeated,
          !field.isMap,
          field.isMessage,
          let targetName = field.typeName,
          let childMsg = schema.message(named: targetName),
          !childMsg.isSealedRoot,
          !childMsg.isWellKnown
        else { continue }

        if
          let childHeader = childMsg.fields.first(where: {
            $0.sealPart == .header && !$0.isRepeated && !$0.isMap && $0.type == .string
          }),
          let childBody = childMsg.fields.first(where: {
            $0.sealPart == .body && !$0.isRepeated && !$0.isMap && $0.type == .string
          })
        {
          match = (msg, field, childMsg, childHeader, childBody)
          break outer
        }
      }
    }

    let picked = try #require(match, "Expected at least one sealed root with a HEADER message having HEADER and BODY string fields")

    var childWriter = ProtoWireWriter()
    childWriter.writeStringField(picked.childHeaderField.number, "public-nested-header")
    childWriter.writeStringField(picked.childBodyField.number, "secret-nested-body")

    var rootWriter = ProtoWireWriter()
    for identityName in SealedEnvelope.identities[picked.root.fullName] ?? [] {
      if let idField = picked.root.field(named: identityName), idField.type == .string, !idField.isRepeated {
        rootWriter.writeStringField(idField.number, "id-\(identityName)")
      }
    }
    let topBodyField = picked.root.fields.first {
      $0.sealPart == .body && !$0.isRepeated && !$0.isMap && $0.type == .string
    }
    if let topBodyField {
      rootWriter.writeStringField(topBodyField.number, "secret-top-body")
    }
    rootWriter.writeMessageField(picked.headerChildField.number, childWriter.data)

    let key = ContentSeal.newKey()
    let ref = KeyRef(scopeKind: .organization, scopeID: "org-nested", version: 1)

    let sealed = try SealedEnvelope.seal(
      type: picked.root.fullName,
      message: rootWriter.data,
      key: key,
      ref: ref
    )

    if let topBodyField {
      #expect(try stringField(in: sealed, typeName: picked.root.fullName, fieldName: topBodyField.name) == nil)
    }
    let sealedChild = try #require(
      try messageField(in: sealed, typeName: picked.root.fullName, fieldName: picked.headerChildField.name)
    )
    #expect(
      try stringField(in: sealedChild, typeName: picked.childMessage.fullName, fieldName: picked.childHeaderField.name)
        == "public-nested-header"
    )
    #expect(
      try stringField(in: sealedChild, typeName: picked.childMessage.fullName, fieldName: picked.childBodyField.name)
        == nil
    )
    #expect(try messageField(in: sealed, typeName: picked.root.fullName, fieldName: "sealed_body") != nil)

    let opened = SealedEnvelope.open(type: picked.root.fullName, message: sealed) { _ in key }
    if let topBodyField {
      #expect(
        try stringField(in: opened, typeName: picked.root.fullName, fieldName: topBodyField.name)
          == "secret-top-body"
      )
    }
    let openedChild = try #require(
      try messageField(in: opened, typeName: picked.root.fullName, fieldName: picked.headerChildField.name)
    )
    #expect(
      try stringField(in: openedChild, typeName: picked.childMessage.fullName, fieldName: picked.childHeaderField.name)
        == "public-nested-header"
    )
    #expect(
      try stringField(in: openedChild, typeName: picked.childMessage.fullName, fieldName: picked.childBodyField.name)
        == "secret-nested-body"
    )
    #expect(try messageField(in: opened, typeName: picked.root.fullName, fieldName: "sealed_body") == nil)
  }

  @Test func schemaScopesRequestRootsAndIdentityMarksHold() throws {
    let schema = SealSchema.bundled
    #expect(schema.sealScope(for: "bossanova.v1.UserPreferences") == .user)
    #expect(schema.sealScope(for: "bossanova.v1.Session") == .organization)

    for root in SealedEnvelope.requestRoots {
      #expect(schema.isSealedRoot(root), "\(root) must be a sealed root")
    }

    for (typeName, identityFields) in SealedEnvelope.identities {
      let msg = try #require(schema.message(named: typeName), "Missing descriptor for \(typeName)")
      #expect(msg.isSealedRoot, "\(typeName) in identities must be a sealed root")
      for fieldName in identityFields {
        let field = try #require(msg.field(named: fieldName), "Missing identity field \(typeName).\(fieldName)")
        #expect(field.sealPart == .header, "\(typeName).\(fieldName) must be HEADER-marked")
        #expect(!field.isSealedBody, "\(typeName).\(fieldName) must not be sealed_body")
      }
    }
  }

  /// Go's fixture, sealed as a computer seals a scheduled job.
  @Test("opens a scheduled job's prompt and gate command @terminal-encryption.AC309501")
  func opensASealedScheduledJob() throws {
    struct Fixture: Decodable {
      var Key: Data
      var Response: Data
      var Prompt: String
      var GateCommand: String
    }
    let url = URL(fileURLWithPath: #filePath)
      .deletingLastPathComponent().deletingLastPathComponent().deletingLastPathComponent()
      .deletingLastPathComponent().deletingLastPathComponent()
      .appendingPathComponent("lib/bossalib/kit/envelope/testdata/sealed-cron-job.json")
    let fixture = try JSONDecoder().decode(Fixture.self, from: Data(contentsOf: url))
    let answer = "bossanova.v1.ProxyGetCronJobResponse"
    let job = "bossanova.v1.CronJob"

    let sealed = try #require(try messageField(in: fixture.Response, typeName: answer, fieldName: "cron_job"))
    #expect(try stringField(in: sealed, typeName: job, fieldName: "prompt") == nil)

    let wire = SealedEnvelope.open(type: answer, message: fixture.Response) { _ in fixture.Key }
    let opened = try #require(try messageField(in: wire, typeName: answer, fieldName: "cron_job"))
    #expect(try stringField(in: opened, typeName: job, fieldName: "prompt") == fixture.Prompt)
    #expect(try stringField(in: opened, typeName: job, fieldName: "gate_command") == fixture.GateCommand)
    #expect(try stringField(in: opened, typeName: job, fieldName: "name") == "Nightly sweep")
  }

  /// A sealed message with no identity never opens: its fields come back blank, with no error.
  @Test("has an identity for every sealed message a cloud answer carries @terminal-encryption.AC309502")
  func everySealedMessageInAnAnswerCanBeOpened() {
    let schema = SealSchema.bundled
    var unopenable: Set<String> = []
    var seen: Set<String> = []
    var pending = schema.allMessages.filter { $0.fullName.hasPrefix("bossanova.v1.Proxy") && $0.fullName.hasSuffix("Response") }
    #expect(!pending.isEmpty)
    while let message = pending.popLast() {
      guard seen.insert(message.fullName).inserted else { continue }
      if message.isSealedRoot, SealedEnvelope.identities[message.fullName] == nil { unopenable.insert(message.fullName) }
      pending += message.fields.compactMap { $0.typeName.flatMap(schema.message(named:)) }
    }
    // Two are sealed under another message's name. SealedBodyInterceptor opens a transcript as that
    // message. CloudContentGate refuses the calls that carry RepoSettings, so nothing opens one yet.
    #expect(unopenable == ["bossanova.v1.ProxyGetChatTranscriptResponse", "bossanova.v1.RepoSettings"])
  }

  @Test func wireReaderRejectsMalformedInputs() {
    #expect(throws: ProtoWireError.self) {
      _ = try ProtoWireReader.decodeFields(Data([0x08, 0x80]))
    }
    #expect(throws: ProtoWireError.self) {
      _ = try ProtoWireReader.decodeFields(Data([0x80]))
    }
    #expect(throws: ProtoWireError.self) {
      _ = try ProtoWireReader.decodeFields(Data([0x0a, 0x05, 0x61, 0x62]))
    }
    #expect(throws: ProtoWireError.self) {
      _ = try ProtoWireReader.decodeFields(Data([0x0b]))
    }
    #expect(throws: ProtoWireError.self) {
      _ = try ProtoWireReader.decodeFields(Data([0x0c]))
    }
    #expect(throws: ProtoWireError.self) {
      _ = try ProtoWireReader.decodeFields(Data([0x00, 0x01]))
    }
    #expect(throws: ProtoWireError.self) {
      _ = try ProtoWireReader.decodeFields(Data([0x0d, 0x01, 0x02]))
    }
    #expect(throws: ProtoWireError.self) {
      _ = try ProtoWireReader.decodeFields(Data([0x09, 0x01, 0x02, 0x03, 0x04]))
    }
    #expect(throws: ProtoWireError.self) {
      _ = try ProtoWireReader.decodeFields(Data([0x0b, 0x14]))
    }
    #expect(throws: ProtoWireError.varintOverflow) {
      _ = try ProtoWireReader.decodeFields(
        Data([0x08, 0x80, 0x80, 0x80, 0x80, 0x80, 0x80, 0x80, 0x80, 0x80, 0x80, 0x00])
      )
    }
    var deepGroups = Data(repeating: 0x0b, count: 101)
    deepGroups.append(contentsOf: Array(repeating: UInt8(0x0c), count: 101))
    #expect(throws: ProtoWireError.recursionLimitExceeded) {
      _ = try ProtoWireReader.decodeFields(deepGroups)
    }
  }

  @Test func wireReaderHandlesBalancedGroupsAndTenByteVarints() throws {
    let emptyGroup = Data([0x0b, 0x0c])
    let emptyFields = try ProtoWireReader.decodeFields(emptyGroup)
    #expect(emptyFields == [ProtoWireField(number: 1, value: .group(Data()))])
    #expect(ProtoWireWriter.encodeFields(emptyFields) == emptyGroup)

    let nestedGroup = Data([0x0b, 0x10, 0x2a, 0x1b, 0x1c, 0x0c])
    let nestedFields = try ProtoWireReader.decodeFields(nestedGroup)
    #expect(nestedFields == [ProtoWireField(number: 1, value: .group(Data([0x10, 0x2a, 0x1b, 0x1c])))])
    #expect(ProtoWireWriter.encodeFields(nestedFields) == nestedGroup)

    let tenByteZero = Data([0x08, 0x80, 0x80, 0x80, 0x80, 0x80, 0x80, 0x80, 0x80, 0x80, 0x02])
    #expect(try ProtoWireReader.decodeFields(tenByteZero) == [ProtoWireField(number: 1, value: .varint(0))])

    let tenByteHighBit = Data([0x08, 0x80, 0x80, 0x80, 0x80, 0x80, 0x80, 0x80, 0x80, 0x80, 0x03])
    #expect(
      try ProtoWireReader.decodeFields(tenByteHighBit) == [ProtoWireField(number: 1, value: .varint(UInt64(1) << 63))]
    )
  }

  @Test func openFailsClosedOnMalformedWireBytes() throws {
    var payload = ProtoWireWriter()
    payload.writeStringField(try fieldNumber("bossanova.v1.Session", "id"), "sess-malformed")
    payload.writeStringField(try fieldNumber("bossanova.v1.Session", "title"), "untrusted-title")
    payload.writeStringField(try fieldNumber("bossanova.v1.Session", "plan"), "untrusted-plan")
    var malformed = payload.data
    malformed.append(contentsOf: [0x0a, 0x05, 0x61])

    let opened = SealedEnvelope.open(type: "bossanova.v1.Session", message: malformed) { _ in nil }
    #expect(opened.isEmpty)
  }

  @Test func openHandlesUnknownGroupsAndTenByteVarintsWithoutBypass() throws {
    let fixture = try loadFixture()
    var unknownGroup = ProtoWireWriter()
    unknownGroup.writeField(ProtoWireField(number: 999, value: .group(Data())))

    var unknownTenByteVarint = ProtoWireWriter()
    unknownTenByteVarint.writeTag(fieldNumber: 998, wireType: .varint)
    var tenByteWire = unknownTenByteVarint.data
    tenByteWire.append(contentsOf: [0x80, 0x80, 0x80, 0x80, 0x80, 0x80, 0x80, 0x80, 0x80, 0x02])

    for suffix in [unknownGroup.data, tenByteWire] {
      var session = fixture.sessionData
      var injected = ProtoWireWriter()
      injected.writeStringField(try fieldNumber("bossanova.v1.Session", "title"), "untrusted")
      injected.writeStringField(try fieldNumber("bossanova.v1.Session", "plan"), "leaked")
      session.append(injected.data)
      session.append(suffix)

      let opened = SealedEnvelope.open(type: "bossanova.v1.Session", message: session) { _ in nil }
      #expect(
        try stringField(in: opened, typeName: "bossanova.v1.Session", fieldName: "title")
          == SealedEnvelope.encryptedSessionTitle
      )
      #expect(try stringField(in: opened, typeName: "bossanova.v1.Session", fieldName: "plan") == nil)
      #expect(try messageField(in: opened, typeName: "bossanova.v1.Session", fieldName: "sealed_body") != nil)

      let sessionsFieldNum = try fieldNumber("bossanova.v1.ProxyListSessionsResponse", "sessions")
      var listWriter = ProtoWireWriter()
      listWriter.writeMessageField(sessionsFieldNum, fixture.sessionData)
      listWriter.writeMessageField(sessionsFieldNum, session)
      var listWire = listWriter.data
      listWire.append(suffix)

      let openedList = SealedEnvelope.open(
        type: "bossanova.v1.ProxyListSessionsResponse",
        message: listWire
      ) { _ in fixture.keyData }
      let rows = try repeatedMessageFields(
        in: openedList,
        typeName: "bossanova.v1.ProxyListSessionsResponse",
        fieldName: "sessions"
      )
      #expect(rows.count == 2)
      #expect(try stringField(in: rows[0], typeName: "bossanova.v1.Session", fieldName: "title") == fixture.Title)
      #expect(try stringField(in: rows[1], typeName: "bossanova.v1.Session", fieldName: "title") == fixture.Title)
      #expect(try stringField(in: rows[1], typeName: "bossanova.v1.Session", fieldName: "plan") == fixture.Plan)
    }
  }

  @Test func rejectsInvalidUTF8InStringFields() throws {
    var badSingular = ProtoWireWriter()
    badSingular.writeBytesField(try fieldNumber("bossanova.v1.Session", "title"), Data([0xFF, 0xFE]))
    #expect(throws: SealedEnvelopeError.invalidWireFormat(.invalidUTF8)) {
      _ = try SealedEnvelope.split(type: "bossanova.v1.Session", message: badSingular.data)
    }

    var badRepeated = ProtoWireWriter()
    let tagsNum = try fieldNumber("bossanova.v1.OrganizationNote", "tags")
    badRepeated.writeStringField(tagsNum, "valid-tag")
    badRepeated.writeBytesField(tagsNum, Data([0xC0, 0xAF]))
    #expect(throws: SealedEnvelopeError.invalidWireFormat(.invalidUTF8)) {
      _ = try SealedEnvelope.split(type: "bossanova.v1.OrganizationNote", message: badRepeated.data)
    }

    let configNum = try fieldNumber("bossanova.v1.AgentSettings", "config")
    var badMapKeyEntry = ProtoWireWriter()
    badMapKeyEntry.writeBytesField(1, Data([0xED, 0xA0, 0x80]))
    badMapKeyEntry.writeStringField(2, "ok")
    var badMapKey = ProtoWireWriter()
    badMapKey.writeMessageField(configNum, badMapKeyEntry.data)
    #expect(throws: SealedEnvelopeError.invalidWireFormat(.invalidUTF8)) {
      _ = try SealedEnvelope.split(type: "bossanova.v1.AgentSettings", message: badMapKey.data)
    }

    var badMapValEntry = ProtoWireWriter()
    badMapValEntry.writeStringField(1, "key")
    badMapValEntry.writeBytesField(2, Data([0x80]))
    var badMapVal = ProtoWireWriter()
    badMapVal.writeMessageField(configNum, badMapValEntry.data)
    #expect(throws: SealedEnvelopeError.invalidWireFormat(.invalidUTF8)) {
      _ = try SealedEnvelope.split(type: "bossanova.v1.AgentSettings", message: badMapVal.data)
    }

    var validBytes = ProtoWireWriter()
    validBytes.writeBytesField(try fieldNumber("bossanova.v1.SealedBody", "ciphertext"), Data([0xFF, 0xFE]))
    _ = try SealedEnvelope.split(type: "bossanova.v1.SealedBody", message: validBytes.data)
  }

  @Test func isolatesRowWhoseDecryptedBodyContainsInvalidUTF8() throws {
    let fixture = try loadFixture()
    let ref = KeyRef(scopeKind: .organization, scopeID: "org-fixture", version: 1)

    var headerWriter = ProtoWireWriter()
    headerWriter.writeStringField(try fieldNumber("bossanova.v1.Session", "id"), "sess-bad-utf8")
    headerWriter.writeStringField(try fieldNumber("bossanova.v1.Session", "organization_id"), "org-fixture")
    headerWriter.writeStringField(try fieldNumber("bossanova.v1.Session", "repo_id"), "repo-fixture")
    headerWriter.writeStringField(try fieldNumber("bossanova.v1.Session", "owner_user_id"), "user-fixture")

    let aad = try SealedEnvelope.headerAAD(type: "bossanova.v1.Session", header: headerWriter.data)
    var badBodyWriter = ProtoWireWriter()
    badBodyWriter.writeBytesField(try fieldNumber("bossanova.v1.Session", "title"), Data([0xFF, 0xFE]))
    badBodyWriter.writeStringField(try fieldNumber("bossanova.v1.Session", "plan"), "should-not-leak")
    let sealed = try ContentSeal.seal(key: fixture.keyData, ref: ref, header: aad, plaintext: badBodyWriter.data)

    var keyRefWriter = ProtoWireWriter()
    keyRefWriter.writeVarintField(try fieldNumber("bossanova.v1.ContentKeyRef", "scope_kind"), UInt64(ref.scopeKind.rawValue))
    keyRefWriter.writeStringField(try fieldNumber("bossanova.v1.ContentKeyRef", "scope_id"), ref.scopeID)
    keyRefWriter.writeUInt32Field(try fieldNumber("bossanova.v1.ContentKeyRef", "key_version"), ref.version)

    var sealedBodyWriter = ProtoWireWriter()
    sealedBodyWriter.writeMessageField(try fieldNumber("bossanova.v1.SealedBody", "key_ref"), keyRefWriter.data)
    sealedBodyWriter.writeBytesField(try fieldNumber("bossanova.v1.SealedBody", "salt"), sealed.salt)
    sealedBodyWriter.writeBytesField(try fieldNumber("bossanova.v1.SealedBody", "ciphertext"), sealed.ciphertext)
    sealedBodyWriter.writeStringField(try fieldNumber("bossanova.v1.SealedBody", "sealed_type"), "bossanova.v1.Session")

    var badSession = headerWriter.data
    var attachBody = ProtoWireWriter()
    attachBody.writeMessageField(try fieldNumber("bossanova.v1.Session", "sealed_body"), sealedBodyWriter.data)
    badSession.append(attachBody.data)

    let sessionsFieldNum = try fieldNumber("bossanova.v1.ProxyListSessionsResponse", "sessions")
    var listWriter = ProtoWireWriter()
    listWriter.writeMessageField(sessionsFieldNum, fixture.sessionData)
    listWriter.writeMessageField(sessionsFieldNum, badSession)

    let opened = SealedEnvelope.open(
      type: "bossanova.v1.ProxyListSessionsResponse",
      message: listWriter.data
    ) { _ in fixture.keyData }

    let rows = try repeatedMessageFields(
      in: opened,
      typeName: "bossanova.v1.ProxyListSessionsResponse",
      fieldName: "sessions"
    )
    #expect(rows.count == 2)
    #expect(try stringField(in: rows[0], typeName: "bossanova.v1.Session", fieldName: "title") == fixture.Title)
    #expect(try stringField(in: rows[0], typeName: "bossanova.v1.Session", fieldName: "plan") == fixture.Plan)
    #expect(try messageField(in: rows[0], typeName: "bossanova.v1.Session", fieldName: "sealed_body") == nil)

    #expect(
      try stringField(in: rows[1], typeName: "bossanova.v1.Session", fieldName: "title")
        == SealedEnvelope.encryptedSessionTitle
    )
    #expect(try stringField(in: rows[1], typeName: "bossanova.v1.Session", fieldName: "plan") == nil)
    #expect(try messageField(in: rows[1], typeName: "bossanova.v1.Session", fieldName: "sealed_body") != nil)
  }
}
