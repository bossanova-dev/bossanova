import BossProto
#if canImport(CryptoKit)
import CryptoKit
#else
import Crypto
#endif
import Foundation
import SwiftProtobuf
import Testing

@testable import BossClient

/// The chat arms the Mac signs, against bosso's command builders and the signature vectors
/// bossd's verifier and the web both replay (`services/bossd/internal/streamseal/testdata/command_vectors.json`).
@Suite struct ViewerCommandChatTests {
  private struct Vectors: Decodable {
    struct Command: Decodable {
      var kind: String
      var sessionId: String
      var agentSessionId: String
    }
    struct Case: Decodable {
      var name: String
      var daemonId: String
      var viewerDeviceId: String
      var nonce: String
      var issuedAtUnixSeconds: Double
      var issuedAtNanos: Double
      var signingDomain: String
      var command: Command
      var statement: String
      var signature: String
      var viewerSignature: String
      var expectedError: String
    }
    var domain: String
    var signingSeed: String
    var signingPublicKey: String
    var cases: [Case]
  }

  private static let vectors: Vectors = {
    let url = URL(fileURLWithPath: #filePath)
      .deletingLastPathComponent().deletingLastPathComponent().deletingLastPathComponent()
      .deletingLastPathComponent().deletingLastPathComponent()
      .appendingPathComponent("services/bossd/internal/streamseal/testdata/command_vectors.json")
    let data = try! Data(contentsOf: url)
    return try! JSONDecoder().decode(Vectors.self, from: data)
  }()

  private static func hex(_ s: String) -> Data {
    var out = Data(capacity: s.utf8.count / 2)
    var digits = s.utf8.makeIterator()
    while let high = digits.next(), let low = digits.next() {
      out.append(UInt8(String(decoding: [high, low], as: UTF8.self), radix: 16)!)
    }
    return out
  }

  private static func stopChatCommand(_ c: Vectors.Command) -> Bossanova_V1_OrchestratorCommand {
    var req = Bossanova_V1_ProxyStopChatRequest()
    req.sessionID = c.sessionId
    req.agentSessionID = c.agentSessionId
    return ViewerCommand.stopChat(req)
  }

  @Test func signingDomainMatchesTheSharedVectors() {
    #expect(ViewerCommand.signingDomain == Self.vectors.domain)
  }

  /// The Go generator wrote these bytes; bossd verifies against them. A statement the Mac encodes
  /// differently, or an arm it fills differently, is refused as `command_mismatch`. CryptoKit
  /// randomizes Ed25519 signatures, so the Mac's own signature cannot equal the vector's byte for
  /// byte; the vector's signature verifying over the Mac's signing input proves the input instead.
  @Test func validStopChatVectorReproducesStatementSigningInputAndEnvelopeByteForByte() throws {
    let vectors = Self.vectors
    let valid = try #require(vectors.cases.first { $0.name == "valid" })
    #expect(valid.command.kind == "stop_chat")
    #expect(valid.expectedError.isEmpty)

    let statement = try ViewerCommand.statement(
      daemonID: valid.daemonId,
      viewerDeviceID: valid.viewerDeviceId,
      nonce: Self.hex(valid.nonce),
      issuedAt: Date(timeIntervalSince1970: valid.issuedAtUnixSeconds + valid.issuedAtNanos / 1_000_000_000),
      command: Self.stopChatCommand(valid.command))
    #expect(statement == Self.hex(valid.statement))

    let signingKey = try Curve25519.Signing.PrivateKey(rawRepresentation: Self.hex(vectors.signingSeed))
    #expect(signingKey.publicKey.rawRepresentation == Self.hex(vectors.signingPublicKey))
    let signingInput = ViewerCommand.signingInput(statement)
    #expect(signingKey.publicKey.isValidSignature(Self.hex(valid.signature), for: signingInput))
    var tamperedInput = signingInput
    tamperedInput[tamperedInput.count - 1] ^= 0x01
    #expect(!signingKey.publicKey.isValidSignature(Self.hex(valid.signature), for: tamperedInput))
    #expect(signingKey.publicKey.isValidSignature(try signingKey.signature(for: signingInput), for: signingInput))

    var envelope = Bossanova_V1_ViewerCommandSignature()
    envelope.statement = statement
    envelope.signature = Self.hex(valid.signature)
    #expect(try envelope.serializedData() == Self.hex(valid.viewerSignature))
  }

  /// Mirrors `dispatchGetChatTranscript` in `services/bosso/api/orchestrator/chats/transcript.go`.
  @Test func getChatTranscriptArmMatchesBossoDispatchGetChatTranscript() {
    var req = Bossanova_V1_ProxyGetChatTranscriptRequest()
    req.sessionID = "sess_tx_1"
    req.agentSessionID = "chat_tx_1"
    req.maxMessages = 40
    req.shouldIncludeActivity = true
    req.knownRevision = "rev-1"
    req.maxWaitMs = 20000

    var expected = Bossanova_V1_OrchestratorCommand()
    expected.getChatTranscript = Bossanova_V1_GetChatTranscriptCommand.with {
      $0.sessionID = "sess_tx_1"
      $0.agentSessionID = "chat_tx_1"
      $0.maxMessages = 40
      $0.shouldIncludeActivity = true
      $0.knownRevision = "rev-1"
      $0.maxWaitMs = 20000
    }
    #expect(ViewerCommand.getChatTranscript(req) == expected)

    var bare = Bossanova_V1_ProxyGetChatTranscriptRequest()
    bare.sessionID = "sess_tx_2"
    bare.agentSessionID = "chat_tx_2"
    var expectedBare = Bossanova_V1_OrchestratorCommand()
    expectedBare.getChatTranscript = Bossanova_V1_GetChatTranscriptCommand.with {
      $0.sessionID = "sess_tx_2"
      $0.agentSessionID = "chat_tx_2"
    }
    #expect(ViewerCommand.getChatTranscript(bare) == expectedBare)
  }

  /// Mirrors `ProxyStopChat` in `services/bosso/api/orchestrator/chats/proxy_chat_agent.go`.
  @Test func stopChatArmMatchesBossoProxyStopChat() {
    var req = Bossanova_V1_ProxyStopChatRequest()
    req.sessionID = "sess_stop_1"
    req.agentSessionID = "chat_stop_1"

    var expected = Bossanova_V1_OrchestratorCommand()
    expected.stopChat = Bossanova_V1_StopChatCommand.with {
      $0.sessionID = "sess_stop_1"
      $0.agentSessionID = "chat_stop_1"
    }
    #expect(ViewerCommand.stopChat(req) == expected)
  }

  /// Mirrors `ProxyRecordChat` in `services/bosso/api/orchestrator/chats/proxy.go`.
  @Test func recordChatArmMatchesBossoProxyRecordChat() {
    var req = Bossanova_V1_ProxyRecordChatRequest()
    req.sessionID = "sess_rec_1"
    req.agentSessionID = "chat_rec_1"
    req.title = "Nightly report"
    req.resume = true
    req.agentName = "claude"
    req.model = "opus"
    req.effort = "high"

    var expected = Bossanova_V1_OrchestratorCommand()
    expected.recordChat = Bossanova_V1_RecordChatCommand.with {
      $0.sessionID = "sess_rec_1"
      $0.agentSessionID = "chat_rec_1"
      $0.title = "Nightly report"
      $0.resume = true
      $0.agentName = "claude"
      $0.model = "opus"
      $0.effort = "high"
    }
    #expect(ViewerCommand.recordChat(req) == expected)

    var bare = Bossanova_V1_ProxyRecordChatRequest()
    bare.sessionID = "sess_rec_2"
    bare.agentSessionID = "chat_rec_2"
    var expectedBare = Bossanova_V1_OrchestratorCommand()
    expectedBare.recordChat = Bossanova_V1_RecordChatCommand.with {
      $0.sessionID = "sess_rec_2"
      $0.agentSessionID = "chat_rec_2"
    }
    #expect(ViewerCommand.recordChat(bare) == expectedBare)
  }

  /// Mirrors the session-scoped `ProxyDeleteChat` in `services/bosso/api/orchestrator/chats/proxy.go`.
  @Test func deleteChatArmMatchesBossoProxyDeleteChat() {
    var req = Bossanova_V1_ProxyDeleteChatRequest()
    req.sessionID = "sess_del_1"
    req.agentSessionID = "chat_del_1"

    var expected = Bossanova_V1_OrchestratorCommand()
    expected.deleteChat = Bossanova_V1_DeleteChatCommand.with {
      $0.sessionID = "sess_del_1"
      $0.agentSessionID = "chat_del_1"
    }
    #expect(ViewerCommand.deleteChat(req) == expected)
  }

  /// Mirrors `ProxyRestoreChat` in `services/bosso/api/orchestrator/chats/proxy.go`.
  @Test func restoreChatArmMatchesBossoProxyRestoreChat() {
    var req = Bossanova_V1_ProxyRestoreChatRequest()
    req.sessionID = "sess_res_1"
    req.agentSessionID = "chat_res_1"

    var expected = Bossanova_V1_OrchestratorCommand()
    expected.restoreChat = Bossanova_V1_RestoreChatCommand.with {
      $0.sessionID = "sess_res_1"
      $0.agentSessionID = "chat_res_1"
    }
    #expect(ViewerCommand.restoreChat(req) == expected)
  }
}
