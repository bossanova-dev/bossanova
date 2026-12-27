import BossCore
import BossProto
import Connect
import Dependencies
import Foundation
import SwiftProtobuf
import Testing

@testable import BossApp
@testable import BossClient

/// Holding and taking back a reply through bosso, by an enrolled Mac.
@MainActor
@Suite struct CloudHeldReplyTests {
  private static func mac(responses: [String: Data] = [:]) throws -> SignedMac {
    try SignedMac(
      session: SignedMac.session(id: "s1", daemonID: "d1", organizationID: "org-1"),
      daemons: [SignedMac.daemon("d1", organizationID: "org-1")], responses: responses, contentKeys: FakeContentKeys())
  }

  @Test("A holding send through the relay signs the flag @chat.AC536005")
  func aHoldingSendSignsTheFlagAndReadsTheHeldAnswer() async throws {
    var answered = Bossanova_V1_ProxySendChatMessageResponse()
    answered.deliveryState = .held
    answered.heldReplyID = "h1"
    let mac = try Self.mac(responses: ["ProxySendChatMessage": try answered.serializedData()])

    let outcome = try await mac.backend.sendMessage(
      sessionID: "s1", chatID: "c1", text: "go on", uploadIDs: [], shouldHoldIfBlocked: true)

    #expect(outcome == .held(id: "h1"))
    let request = try mac.request("ProxySendChatMessage")
    #expect(try mac.sent(Bossanova_V1_ProxySendChatMessageRequest.self, request).shouldHoldIfBlocked)
    #expect(try mac.statement(of: request).command.sendChatMessage.shouldHoldIfBlocked)
  }

  /// bossd checks the signature against the arm bosso relays for `ProxyWithdrawHeldReply`
  /// (`services/bosso/api/orchestrator/chats/proxy_chat_agent.go`).
  @Test("A withdrawal through the relay is signed @chat.AC536005")
  func aWithdrawalIsSignedOverTheArmBossoRelays() async throws {
    var withdrawn = Bossanova_V1_ProxyWithdrawHeldReplyResponse()
    withdrawn.isWithdrawn = true
    withdrawn.reply.id = "h1"
    withdrawn.reply.text = "go on"
    withdrawn.reply.state = .failed
    withdrawn.reply.attachments = [.with { $0.uploadID = "u1"; $0.name = "a.png" }]
    let mac = try Self.mac(responses: ["ProxyWithdrawHeldReply": try withdrawn.serializedData()])

    let reply = try await mac.backend.withdrawHeldReply(sessionID: "s1", chatID: "c1", replyID: "h1")

    #expect(
      reply == HeldReply(id: "h1", state: .failed, text: "go on", attachments: [.init(uploadID: "u1", name: "a.png")]))
    let statement = try mac.statement(of: try mac.request("ProxyWithdrawHeldReply"))
    var expected = Bossanova_V1_OrchestratorCommand()
    expected.withdrawHeldReply = .with {
      $0.sessionID = "s1"
      $0.agentSessionID = "c1"
      $0.heldReplyID = "h1"
    }
    #expect(statement.command == expected)
    #expect(statement.daemonID == "d1")
  }

  /// Before its request leaves, a send looks up the session's machine and seals the words.
  @Test(
    "A send that never left the Mac gives the words back with the reason @chat.AC536009",
    arguments: ["session lookup", "key fetch", "encryption"])
  func aSendThatNeverLeftGivesTheWordsBack(failing: String) async throws {
    let timedOut = ConnectError(code: .deadlineExceeded, message: "The request timed out", exception: URLError(.timedOut))
    let keys = FakeContentKeys()
    if failing == "key fetch" { keys.organization = .throwingError(timedOut) }
    if failing == "encryption" { keys.organization = .throwing }
    let mac = try SignedMac(
      session: SignedMac.session(id: "s1", daemonID: "d1", organizationID: "org-1"),
      failures: failing == "session lookup" ? ["ProxyGetSession": timedOut] : [:], contentKeys: keys)

    try await withDependencies {
      $0.backend = BackendRouter(mac.backend)
    } operation: {
      let model = AppModel(preferences: UserDefaults(suiteName: "cloud-hold-\(UUID().uuidString)")!)
      model.replyDrafts["c1"] = "go on"
      let sending = try #require(
        model.sendReply(
          session: Session(id: "s1", title: "Work"), chatID: "c1", transcript: Transcript(canHoldReplies: true)))
      await sending.value

      #expect(model.replyDrafts["c1"] == "go on")
      #expect(model.shownReplies("c1") == [])
      #expect(model.banner?.text.isEmpty == false)
      if failing != "encryption" { #expect(model.banner?.text == "The request timed out") }
      #expect(!mac.procedures.contains("ProxySendChatMessage"))
    }
    let error = await #expect(throws: BackendError.self) {
      try await mac.backend.sendMessage(sessionID: "s1", chatID: "c1", text: "go on")
    }
    #expect(try HeldMessage.Reason(#require(error)) == nil, "this device has a network")
  }

  /// The iPhone holds a message it could not send for want of a network, and says it is offline.
  @Test(arguments: [(.notConnectedToInternet, .phoneOffline), (.timedOut, nil)] as [(URLError.Code, HeldMessage.Reason?)])
  func aFailedKeyFetchSaysTheDeviceIsOfflineOnlyWhenItIs(code: URLError.Code, reason: HeldMessage.Reason?) async throws {
    let keys = FakeContentKeys()
    keys.organization = .throwingError(ConnectError(code: .unavailable, message: "No answer", exception: URLError(code)))
    let mac = try SignedMac(session: SignedMac.session(id: "s1", daemonID: "d1", organizationID: "org-1"), contentKeys: keys)
    let error = await #expect(throws: BackendError.self) {
      try await mac.backend.sendMessage(sessionID: "s1", chatID: "c1", text: "go on")
    }
    #expect(try HeldMessage.Reason(#require(error)) == reason)
  }

  @Test("A withdrawal that never left the Mac is not a lost answer @chat.AC536002")
  func aWithdrawalThatNeverLeftIsNotALostAnswer() async throws {
    let mac = try SignedMac(
      failures: ["ProxyGetSession": ConnectError(code: .unavailable, message: "The request timed out")],
      contentKeys: FakeContentKeys())
    await #expect(throws: BackendError(.failed, "The request timed out")) {
      try await mac.backend.withdrawHeldReply(sessionID: "s1", chatID: "c1", replyID: "h1")
    }
  }

  @Test func aReplyNoLongerHeldIsNotAnError() async throws {
    let mac = try Self.mac(
      responses: ["ProxyWithdrawHeldReply": try Bossanova_V1_ProxyWithdrawHeldReplyResponse().serializedData()])
    #expect(try await mac.backend.withdrawHeldReply(sessionID: "s1", chatID: "c1", replyID: "h1") == nil)
  }

  @Test func aTranscriptCarriesItsHeldRepliesWhetherOrNotItExists() {
    var response = Bossanova_V1_ProxyGetChatTranscriptResponse()
    response.exists = false
    response.heldReplies = [
      .with {
        $0.id = "h1"
        $0.state = .delivering
        $0.text = "go on"
        $0.createdAt = .init(date: Date(timeIntervalSince1970: 60))
      },
      .with {
        $0.id = "h2"
        $0.state = .unconfirmed
        $0.reason = "why"
      },
    ]

    #expect(
      CloudBackend.transcript(from: response).heldReplies == [
        HeldReply(id: "h1", state: .delivering, text: "go on", createdAt: Date(timeIntervalSince1970: 60)),
        HeldReply(id: "h2", state: .unconfirmed, text: "", reason: "why"),
      ])
  }

  /// bossd seals a held reply's words, file names and reason on their own, beside the transcript.
  @Test("A sealed held reply is opened @chat.AC536005")
  func aSealedHeldReplyIsOpenedInTheTranscriptAndTheWithdrawal() async throws {
    var reply = Bossanova_V1_HeldReply()
    reply.id = "h1"
    reply.agentSessionID = "c1"
    reply.state = .waiting
    reply.text = "marker-words"
    reply.reason = "marker-reason"
    reply.attachments = [.with { $0.uploadID = "u1"; $0.name = "marker-file.png" }]
    let sealed = try reply.sealed(key: FakeContentKeys.organizationKey, ref: FakeContentKeys.organizationRef)
    #expect(sealed.text.isEmpty)
    #expect(sealed.hasSealedBody)

    var transcript = Bossanova_V1_ProxyGetChatTranscriptResponse()
    transcript.exists = true
    transcript.heldReplies = [sealed]
    var withdrawn = Bossanova_V1_ProxyWithdrawHeldReplyResponse()
    withdrawn.isWithdrawn = true
    withdrawn.reply = sealed
    let mac = try Self.mac(responses: [
      "ProxyGetChatTranscript": try transcript.serializedData(),
      "ProxyWithdrawHeldReply": try withdrawn.serializedData(),
    ])
    let opened = HeldReply(
      id: "h1", state: .waiting, text: "marker-words",
      attachments: [.init(uploadID: "u1", name: "marker-file.png")], reason: "marker-reason")

    #expect(try await mac.backend.transcript(sessionID: "s1", chatID: "c1").heldReplies == [opened])
    #expect(try await mac.backend.withdrawHeldReply(sessionID: "s1", chatID: "c1", replyID: "h1") == opened)
  }

  /// `canHold` nil is a bosso older than the field, which leaves it out and would drop the flag
  /// from the command the daemon checks the signature against.
  @Test(
    "A reply asks to be held through the relay only when the transcript says it can @chat.AC536005",
    arguments: [true, false, nil] as [Bool?])
  func aSendAsksToHoldOnlyWhenTheTranscriptSaysSo(canHold: Bool?) async throws {
    var read = Bossanova_V1_ProxyGetChatTranscriptResponse()
    read.exists = true
    if let canHold { read.canHoldReplies = canHold }
    var delivered = Bossanova_V1_ProxySendChatMessageResponse()
    delivered.delivered = true
    let mac = try Self.mac(responses: [
      "ProxyGetChatTranscript": try read.serializedData(),
      "ProxySendChatMessage": try delivered.serializedData(),
    ])

    try await withDependencies {
      $0.backend = BackendRouter(mac.backend)
    } operation: {
      let model = AppModel(preferences: UserDefaults(suiteName: "cloud-hold-\(UUID().uuidString)")!)
      let transcript = try await mac.backend.transcript(sessionID: "s1", chatID: "c1")
      model.replyDrafts["c1"] = "go on"
      let sending = try #require(
        model.sendReply(
          session: Session(id: "s1", title: "Work"), chatID: "c1",
          transcript: transcript))
      await sending.value
    }

    let request = try mac.request("ProxySendChatMessage")
    #expect(try mac.sent(Bossanova_V1_ProxySendChatMessageRequest.self, request).shouldHoldIfBlocked == (canHold == true))
    #expect(try mac.statement(of: request).command.sendChatMessage.shouldHoldIfBlocked == (canHold == true))
  }

  /// bosso copies the field beside the sealed body it relays, so opening the body must keep it.
  @Test("A sealed transcript still says replies can be held @chat.AC536005")
  func aSealedTranscriptKeepsWhetherRepliesCanBeHeld() async throws {
    var inner = Bossanova_V1_GetChatTranscriptResponse()
    inner.exists = true
    inner.messages = [.with { $0.role = "assistant"; $0.text = "marker" }]
    let sealed = try inner.sealed(key: FakeContentKeys.organizationKey, ref: FakeContentKeys.organizationRef)
    var relayed = try Bossanova_V1_ProxyGetChatTranscriptResponse(serializedBytes: try sealed.serializedData())
    relayed.canHoldReplies = true
    let mac = try Self.mac(responses: ["ProxyGetChatTranscript": try relayed.serializedData()])

    let transcript = try await mac.backend.transcript(sessionID: "s1", chatID: "c1")

    #expect(transcript.messages.map(\.text) == ["marker"])
    #expect(transcript.canHoldReplies)
  }
}
