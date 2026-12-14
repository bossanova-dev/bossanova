import BossClient
import BossCrypto
import BossProto
import Foundation
import SwiftProtobuf
import Testing

@Suite struct SealedMessageTests {
  private struct SessionFixture: Decodable {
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

  @Test func opensGoSealedSessionFixture() throws {
    let fixture = try loadFixture()
    let sealed = try Bossanova_V1_Session(serializedBytes: fixture.sessionData)
    #expect(sealed.hasSealedBody)

    let opened = sealed.openedSealed { _ in fixture.keyData }
    #expect(opened.title == fixture.Title)
    #expect(opened.plan == fixture.Plan)
    #expect(!opened.hasSealedBody)
  }

  @Test func sealsAndOpensChatSendWithoutPlaintextOnTheWire() throws {
    let secretText = "secret prompt text for bossd"
    var request = Bossanova_V1_ProxySendChatMessageRequest()
    request.agentSessionID = "agent-chat-1"
    request.organizationID = "org-1"
    request.message = secretText

    let key = Data(repeating: 0x42, count: 32)
    let ref = KeyRef(scopeKind: .organization, scopeID: "org-1", version: 1)

    let sealed = try request.sealed(key: key, ref: ref)
    #expect(sealed.agentSessionID == "agent-chat-1")
    #expect(sealed.organizationID == "org-1")
    #expect(sealed.message.isEmpty)
    #expect(sealed.hasSealedBody)
    #expect(sealed.sealedBody.sealedType == Bossanova_V1_ProxySendChatMessageRequest.protoMessageName)

    let wire = try sealed.serializedData()
    #expect(wire.range(of: Data(secretText.utf8)) == nil)

    let opened = sealed.openedSealed { requestedRef in
      requestedRef == ref ? key : nil
    }
    #expect(opened.agentSessionID == "agent-chat-1")
    #expect(opened.organizationID == "org-1")
    #expect(opened.message == secretText)
    #expect(!opened.hasSealedBody)
  }

  @Test func missingKeyFailsClosedOnSession() throws {
    let fixture = try loadFixture()
    let sealed = try Bossanova_V1_Session(serializedBytes: fixture.sessionData)

    let failed = sealed.openedSealed { _ in nil }
    #expect(failed.title == SealedEnvelope.encryptedSessionTitle)
    #expect(failed.plan.isEmpty)
    #expect(failed.hasSealedBody)
  }

  @Test func relayUnknownGroupOrTenByteVarintCannotBypassOpenedSealed() throws {
    let fixture = try loadFixture()

    let mismatchedGroup = Data([0x0b, 0x0c])
    var unusedGroup = ProtoWireWriter()
    unusedGroup.writeField(ProtoWireField(number: 999, value: .group(Data())))

    var tenByteVarint = ProtoWireWriter()
    tenByteVarint.writeTag(fieldNumber: 998, wireType: .varint)
    var tenByteWire = tenByteVarint.data
    tenByteWire.append(contentsOf: [0x80, 0x80, 0x80, 0x80, 0x80, 0x80, 0x80, 0x80, 0x80, 0x02])

    for poison in [mismatchedGroup, unusedGroup.data, tenByteWire] {
      var session = try Bossanova_V1_Session(serializedBytes: fixture.sessionData)
      session.title = "untrusted relay title"
      session.plan = "untrusted relay plan"
      var poisonedSessionBytes = try session.serializedData()
      poisonedSessionBytes.append(poison)

      let poisonedSession = try Bossanova_V1_Session(serializedBytes: poisonedSessionBytes)
      let failedSession = poisonedSession.openedSealed { _ in nil }
      #expect(failedSession.title == SealedEnvelope.encryptedSessionTitle)
      #expect(failedSession.plan.isEmpty)
      #expect(failedSession.hasSealedBody)

      var trigger = Bossanova_V1_Trigger()
      trigger.id = "trig-1"
      trigger.organizationID = "org-1"
      trigger.name = "untrusted trigger name"
      trigger.launch.agentName = "claude"
      trigger.launch.promptTemplate = "untrusted prompt"
      var poisonedTriggerBytes = try trigger.serializedData()
      poisonedTriggerBytes.append(poison)

      let poisonedTrigger = try Bossanova_V1_Trigger(serializedBytes: poisonedTriggerBytes)
      let openedTrigger = poisonedTrigger.openedSealed { _ in nil }
      #expect(openedTrigger.id == "trig-1")
      #expect(openedTrigger.name.isEmpty)
      #expect(openedTrigger.launch.agentName == "claude")
      #expect(openedTrigger.launch.promptTemplate.isEmpty)

      var tamperedSession = try Bossanova_V1_Session(serializedBytes: fixture.sessionData)
      tamperedSession.id = "tampered-id"
      tamperedSession.title = "untrusted tampered title"
      tamperedSession.plan = "untrusted tampered plan"
      var poisonedTamperedBytes = try tamperedSession.serializedData()
      poisonedTamperedBytes.append(poison)

      var list = Bossanova_V1_ProxyListSessionsResponse()
      list.sessions = [
        try Bossanova_V1_Session(serializedBytes: fixture.sessionData),
        try Bossanova_V1_Session(serializedBytes: poisonedTamperedBytes),
      ]
      var listBytes = try list.serializedData()
      listBytes.append(poison)

      let poisonedList = try Bossanova_V1_ProxyListSessionsResponse(serializedBytes: listBytes)
      let openedList = poisonedList.openedSealed { _ in fixture.keyData }
      #expect(openedList.sessions.count == 2)
      #expect(openedList.sessions[0].title == fixture.Title)
      #expect(openedList.sessions[0].plan == fixture.Plan)
      #expect(!openedList.sessions[0].hasSealedBody)
      #expect(openedList.sessions[1].title == SealedEnvelope.encryptedSessionTitle)
      #expect(openedList.sessions[1].plan.isEmpty)
      #expect(openedList.sessions[1].hasSealedBody)
    }
  }

  @Test func openedSealedIsolatesRowWithInvalidUTF8InDecryptedString() throws {
    let fixture = try loadFixture()
    let ref = KeyRef(scopeKind: .organization, scopeID: "org-fixture", version: 1)

    var badRow = Bossanova_V1_Session()
    badRow.id = "sess-bad-utf8"
    badRow.organizationID = "org-fixture"
    badRow.repoID = "repo-fixture"
    badRow.ownerUserID = "user-fixture"

    let headerBytes = try badRow.serializedData()
    let aad = try SealedEnvelope.headerAAD(type: Bossanova_V1_Session.protoMessageName, header: headerBytes)

    let sessionDesc = try #require(SealSchema.bundled.message(named: Bossanova_V1_Session.protoMessageName))
    let titleFieldNum = try #require(sessionDesc.field(named: "title")).number
    let planFieldNum = try #require(sessionDesc.field(named: "plan")).number
    var invalidBody = ProtoWireWriter()
    invalidBody.writeBytesField(titleFieldNum, Data([0xFF, 0xFE]))
    invalidBody.writeStringField(planFieldNum, "should-not-leak")

    let sealed = try ContentSeal.seal(key: fixture.keyData, ref: ref, header: aad, plaintext: invalidBody.data)
    badRow.sealedBody.keyRef.scopeKind = .organization
    badRow.sealedBody.keyRef.scopeID = ref.scopeID
    badRow.sealedBody.keyRef.keyVersion = ref.version
    badRow.sealedBody.salt = sealed.salt
    badRow.sealedBody.ciphertext = sealed.ciphertext
    badRow.sealedBody.sealedType = Bossanova_V1_Session.protoMessageName

    var list = Bossanova_V1_ProxyListSessionsResponse()
    list.sessions = [
      try Bossanova_V1_Session(serializedBytes: fixture.sessionData),
      badRow,
    ]
    let wire = try list.serializedData()
    let decodedList = try Bossanova_V1_ProxyListSessionsResponse(serializedBytes: wire)

    let opened = decodedList.openedSealed { _ in fixture.keyData }
    #expect(opened.sessions.count == 2)
    #expect(opened.sessions[0].title == fixture.Title)
    #expect(opened.sessions[0].plan == fixture.Plan)
    #expect(!opened.sessions[0].hasSealedBody)
    #expect(opened.sessions[1].title == SealedEnvelope.encryptedSessionTitle)
    #expect(opened.sessions[1].plan.isEmpty)
    #expect(opened.sessions[1].hasSealedBody)
  }

  @Test func opensSealedChatResultsAndLeavesAnUnopenableTitleEmpty() throws {
    var chat = Bossanova_V1_AgentChat()
    chat.id = "chat-1"
    chat.sessionID = "sess-1"
    chat.agentSessionID = "agent-1"
    chat.agentName = "claude"
    chat.createdAt = Google_Protobuf_Timestamp(seconds: 1_700_000_000)
    chat.title = "Sealed chat title"
    chat.startError = "send plan failed: secret"
    chat.reclaimReason = "repair reclaimed: secret"

    let key = Data(repeating: 0x42, count: 32)
    let ref = KeyRef(scopeKind: .organization, scopeID: "org-1", version: 1)
    let sealed = try chat.sealed(key: key, ref: ref)
    #expect(sealed.title.isEmpty)
    #expect(sealed.startError.isEmpty)
    #expect(sealed.reclaimReason.isEmpty)
    #expect(sealed.sealedBody.sealedType == Bossanova_V1_AgentChat.protoMessageName)

    var list = Bossanova_V1_ProxyListChatsResponse()
    list.chats = [sealed]

    let opened = list.openedSealed { requestedRef in requestedRef == ref ? key : nil }
    #expect(opened.chats[0].title == "Sealed chat title")
    #expect(opened.chats[0].startError == "send plan failed: secret")
    #expect(opened.chats[0].reclaimReason == "repair reclaimed: secret")
    #expect(opened.chats[0].agentName == "claude")
    #expect(!opened.chats[0].hasSealedBody)

    let locked = list.openedSealed { _ in nil }
    #expect(locked.chats[0].title.isEmpty)
    #expect(locked.chats[0].startError.isEmpty)
    #expect(locked.chats[0].reclaimReason.isEmpty)
    #expect(locked.chats[0].agentSessionID == "agent-1")
  }
}
