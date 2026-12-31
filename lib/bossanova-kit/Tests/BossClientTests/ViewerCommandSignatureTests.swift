import BossCrypto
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

@Suite struct ViewerCommandSignatureTests {
  private static func base64URLDecode(_ value: String) throws -> Data {
    var base64 = value
      .replacingOccurrences(of: "-", with: "+")
      .replacingOccurrences(of: "_", with: "/")
    let remainder = base64.count % 4
    if remainder != 0 {
      base64 += String(repeating: "=", count: 4 - remainder)
    }
    return try #require(Data(base64Encoded: base64))
  }

  private static func makeKeys() throws -> DeviceKeys {
    try MemoryDeviceKeyStore().loadOrCreate()
  }

  @Test func headerNameAndSigningDomainMatchWireContract() {
    #expect(ViewerCommand.headerName == "Bossanova-Viewer-Command")
    #expect(ViewerCommand.signingDomain == "bossanova viewer command v1\0")
    #expect(Data(ViewerCommand.signingDomain.utf8).count == 28)
    #expect(Data(ViewerCommand.signingDomain.utf8).last == 0x00)
    #expect(ViewerCommand.nonceSize == 16)
  }

  @Test func headerDecodesToVerifiedStatementWithCleanCommand() throws {
    let keys = try Self.makeKeys()
    let issuedAt = Date(timeIntervalSince1970: 1_764_460_800)
    let fixedNonce = Data((1...16).map(UInt8.init))

    var archive = Bossanova_V1_ArchiveSessionCommand()
    archive.sessionID = "sess_123"
    var contaminated = Bossanova_V1_OrchestratorCommand()
    contaminated.commandID = "cmd_should_be_cleared"
    contaminated.viewerSignature = Bossanova_V1_ViewerCommandSignature.with {
      $0.statement = Data([1, 2, 3])
      $0.signature = Data([4, 5, 6])
    }
    contaminated.archive = archive

    let headerValue = try ViewerCommand.header(
      daemonID: "dmn_target",
      command: contaminated,
      keys: keys,
      now: issuedAt,
      nonce: fixedNonce
    )

    #expect(!headerValue.contains("+"))
    #expect(!headerValue.contains("/"))
    #expect(!headerValue.contains("="))

    let wire = try Self.base64URLDecode(headerValue)
    let envelope = try Bossanova_V1_ViewerCommandSignature(serializedBytes: wire)
    #expect(envelope.signature.count == 64)

    var signingInput = Data(ViewerCommand.signingDomain.utf8)
    signingInput.append(envelope.statement)
    let publicKey = try Curve25519.Signing.PublicKey(rawRepresentation: keys.signingPublicKey)
    #expect(publicKey.isValidSignature(envelope.signature, for: signingInput))

    var tamperedInput = signingInput
    tamperedInput[tamperedInput.count - 1] ^= 0x01
    #expect(!publicKey.isValidSignature(envelope.signature, for: tamperedInput))

    let statement = try Bossanova_V1_ViewerCommandStatement(serializedBytes: envelope.statement)
    #expect(statement.daemonID == "dmn_target")
    #expect(statement.viewerDeviceID == keys.deviceID)
    #expect(statement.nonce == fixedNonce)
    #expect(statement.nonce.count == 16)
    #expect(statement.hasIssuedAt)
    #expect(statement.issuedAt == Google_Protobuf_Timestamp(date: issuedAt))
    #expect(statement.hasCommand)
    #expect(statement.command.commandID.isEmpty)
    #expect(!statement.command.hasViewerSignature)
    #expect(statement.command.cmd == .archive(archive))
  }

  @Test func defaultNonceGeneratesFreshSixteenByteValues() throws {
    let keys = try Self.makeKeys()
    var req = Bossanova_V1_ProxyPauseSessionRequest()
    req.id = "sess_pause"
    let command = ViewerCommand.pauseSession(req)

    let firstHeader = try ViewerCommand.header(daemonID: "dmn_1", command: command, keys: keys)
    let secondHeader = try ViewerCommand.header(daemonID: "dmn_1", command: command, keys: keys)

    let firstEnv = try Bossanova_V1_ViewerCommandSignature(serializedBytes: try Self.base64URLDecode(firstHeader))
    let secondEnv = try Bossanova_V1_ViewerCommandSignature(serializedBytes: try Self.base64URLDecode(secondHeader))
    let firstStmt = try Bossanova_V1_ViewerCommandStatement(serializedBytes: firstEnv.statement)
    let secondStmt = try Bossanova_V1_ViewerCommandStatement(serializedBytes: secondEnv.statement)

    #expect(firstStmt.nonce.count == 16)
    #expect(secondStmt.nonce.count == 16)
    #expect(firstStmt.nonce != secondStmt.nonce)
    #expect(firstStmt.hasIssuedAt)
    #expect(secondStmt.hasIssuedAt)
  }

  @Test func updateSessionArmMatchesBossoProxyUpdateSession() {
    var fullReq = Bossanova_V1_ProxyUpdateSessionRequest()
    fullReq.id = "sess_upd_1"
    fullReq.title = "Renamed session"
    fullReq.trackerURL = "https://linear.app/bossanova/issue/BOS-2951"
    fullReq.trackerID = "BOS-2951"
    fullReq.isOrchestrator = true
    fullReq.stackOnPrNumber = 7
    fullReq.shouldFold = true
    fullReq.sameCode = .init(otherSessionID: "sess_older", shouldIgnore: false)

    var expectedFull = Bossanova_V1_OrchestratorCommand()
    expectedFull.updateSession = Bossanova_V1_UpdateSessionCommand.with {
      $0.sessionID = "sess_upd_1"
      $0.title = "Renamed session"
      $0.trackerURL = "https://linear.app/bossanova/issue/BOS-2951"
      $0.trackerID = "BOS-2951"
      $0.isOrchestrator = true
      $0.stackOnPrNumber = 7
      $0.shouldFold = true
      $0.sameCode = .init(otherSessionID: "sess_older", shouldIgnore: false)
    }
    let builtFull = ViewerCommand.updateSession(fullReq)
    #expect(builtFull == expectedFull)
    #expect(builtFull.updateSession.hasTitle)
    #expect(builtFull.updateSession.hasTrackerURL)
    #expect(builtFull.updateSession.hasTrackerID)
    #expect(builtFull.updateSession.hasIsOrchestrator)
    #expect(builtFull.updateSession.isOrchestrator == true)

    var renameReq = Bossanova_V1_ProxyUpdateSessionRequest()
    renameReq.id = "sess_upd_2"
    renameReq.title = "Only title"

    var expectedRename = Bossanova_V1_OrchestratorCommand()
    expectedRename.updateSession = Bossanova_V1_UpdateSessionCommand.with {
      $0.sessionID = "sess_upd_2"
      $0.title = "Only title"
    }
    let builtRename = ViewerCommand.updateSession(renameReq)
    #expect(builtRename == expectedRename)
    #expect(builtRename.updateSession.hasTitle)
    #expect(!builtRename.updateSession.hasTrackerURL)
    #expect(!builtRename.updateSession.hasTrackerID)
    #expect(!builtRename.updateSession.hasIsOrchestrator)

    var orchestratorOffReq = Bossanova_V1_ProxyUpdateSessionRequest()
    orchestratorOffReq.id = "sess_upd_3"
    orchestratorOffReq.isOrchestrator = false

    var expectedOrchestratorOff = Bossanova_V1_OrchestratorCommand()
    expectedOrchestratorOff.updateSession = Bossanova_V1_UpdateSessionCommand.with {
      $0.sessionID = "sess_upd_3"
      $0.isOrchestrator = false
    }
    let builtOrchestratorOff = ViewerCommand.updateSession(orchestratorOffReq)
    #expect(builtOrchestratorOff == expectedOrchestratorOff)
    #expect(builtOrchestratorOff.updateSession.hasIsOrchestrator)
    #expect(builtOrchestratorOff.updateSession.isOrchestrator == false)
    #expect(!builtOrchestratorOff.updateSession.hasTitle)

    var bareReq = Bossanova_V1_ProxyUpdateSessionRequest()
    bareReq.id = "sess_upd_4"

    var expectedBare = Bossanova_V1_OrchestratorCommand()
    expectedBare.updateSession = Bossanova_V1_UpdateSessionCommand.with {
      $0.sessionID = "sess_upd_4"
    }
    let builtBare = ViewerCommand.updateSession(bareReq)
    #expect(builtBare == expectedBare)
    #expect(!builtBare.updateSession.hasTitle)
    #expect(!builtBare.updateSession.hasTrackerURL)
    #expect(!builtBare.updateSession.hasTrackerID)
    #expect(!builtBare.updateSession.hasIsOrchestrator)
    #expect(builtBare != builtOrchestratorOff)
  }

  @Test func archiveSessionArmMatchesBossoProxyArchiveSession() {
    var req = Bossanova_V1_ProxyArchiveSessionRequest()
    req.id = "sess_arch_1"

    var expected = Bossanova_V1_OrchestratorCommand()
    expected.archive = Bossanova_V1_ArchiveSessionCommand.with {
      $0.sessionID = "sess_arch_1"
    }
    #expect(ViewerCommand.archiveSession(req) == expected)

    req.shouldDiscardFiles = true
    expected.archive.shouldDiscardFiles = true
    #expect(ViewerCommand.archiveSession(req) == expected)
  }

  @Test func operatorMergeSessionArmMatchesBossoProxyOperatorMergeSession() {
    var req = Bossanova_V1_ProxyOperatorMergeSessionRequest()
    req.id = "sess_merge_1"
    req.expectedHeadSha = "0123456789abcdef0123456789abcdef01234567"
    req.shouldApprove = true
    req.waives = ["ci-flake", "review-stale"]

    var expected = Bossanova_V1_OrchestratorCommand()
    expected.operatorMergeSession = Bossanova_V1_OperatorMergeSessionCommand.with {
      $0.sessionID = "sess_merge_1"
      $0.expectedHeadSha = "0123456789abcdef0123456789abcdef01234567"
      $0.shouldApprove = true
      $0.waives = ["ci-flake", "review-stale"]
    }
    #expect(ViewerCommand.operatorMergeSession(req) == expected)
  }

  @Test func pauseSessionArmMatchesBossoProxyPauseSession() {
    var req = Bossanova_V1_ProxyPauseSessionRequest()
    req.id = "sess_pause_1"

    var expected = Bossanova_V1_OrchestratorCommand()
    expected.pause = Bossanova_V1_PauseSessionCommand.with {
      $0.sessionID = "sess_pause_1"
    }
    #expect(ViewerCommand.pauseSession(req) == expected)
  }

  @Test func resumeSessionArmMatchesBossoProxyResumeSession() {
    var req = Bossanova_V1_ProxyResumeSessionRequest()
    req.id = "sess_resume_1"

    var expected = Bossanova_V1_OrchestratorCommand()
    expected.resume = Bossanova_V1_ResumeSessionCommand.with {
      $0.sessionID = "sess_resume_1"
    }
    #expect(ViewerCommand.resumeSession(req) == expected)
  }

  @Test func resumeSessionRunArmMatchesBossoProxyResumeSessionRun() {
    var req = Bossanova_V1_ProxyResumeSessionRunRequest()
    req.id = "sess_run_1"

    var expected = Bossanova_V1_OrchestratorCommand()
    expected.resumeSessionRun = Bossanova_V1_ResumeSessionRunCommand.with {
      $0.sessionID = "sess_run_1"
    }
    #expect(ViewerCommand.resumeSessionRun(req) == expected)
  }

  @Test func markDraftReadyArmMatchesBossoProxyMarkDraftReady() {
    var req = Bossanova_V1_ProxyMarkDraftReadyRequest()
    req.id = "sess_draft_1"

    var expected = Bossanova_V1_OrchestratorCommand()
    expected.markDraftReady = Bossanova_V1_MarkDraftReadyCommand.with {
      $0.sessionID = "sess_draft_1"
    }
    #expect(ViewerCommand.markDraftReady(req) == expected)
  }

  @Test func setSessionLabelsArmMatchesBossoProxySetSessionLabels() {
    var req = Bossanova_V1_ProxySetSessionLabelsRequest()
    req.sessionID = "sess_lbl_1"
    req.labelIds = ["lbl_a", "lbl_b"]

    var expected = Bossanova_V1_OrchestratorCommand()
    expected.setSessionLabels = Bossanova_V1_SetSessionLabelsCommand.with {
      $0.sessionID = "sess_lbl_1"
      $0.labelIds = ["lbl_a", "lbl_b"]
    }
    #expect(ViewerCommand.setSessionLabels(req) == expected)
  }

  @Test func createSessionLabelArmMatchesBossoProxyCreateSessionLabel() {
    var req = Bossanova_V1_ProxyCreateSessionLabelRequest()
    req.daemonID = "dmn_lbl_1"
    req.name = "Urgent"
    req.color = "#ef4444"
    req.description_p = "Needs immediate review"

    var expected = Bossanova_V1_OrchestratorCommand()
    expected.createSessionLabel = Bossanova_V1_CreateSessionLabelCommand.with {
      $0.name = "Urgent"
      $0.color = "#ef4444"
      $0.description_p = "Needs immediate review"
    }
    #expect(ViewerCommand.createSessionLabel(req) == expected)
  }

  @Test func emptyDaemonIDThrows() throws {
    let keys = try Self.makeKeys()
    var req = Bossanova_V1_ProxyArchiveSessionRequest()
    req.id = "sess_1"
    let command = ViewerCommand.archiveSession(req)

    #expect(throws: ViewerCommandError.missingDaemonID) {
      _ = try ViewerCommand.header(daemonID: "", command: command, keys: keys)
    }
  }

  @Test func emptyCommandArmThrows() throws {
    let keys = try Self.makeKeys()
    let empty = Bossanova_V1_OrchestratorCommand()

    #expect(throws: ViewerCommandError.missingCommandArm) {
      _ = try ViewerCommand.header(daemonID: "dmn_1", command: empty, keys: keys)
    }
  }

  @Test func invalidNonceLengthThrows() throws {
    let keys = try Self.makeKeys()
    var req = Bossanova_V1_ProxyArchiveSessionRequest()
    req.id = "sess_1"
    let command = ViewerCommand.archiveSession(req)

    for badLength in [0, 15, 17] {
      #expect(throws: ViewerCommandError.invalidNonceLength(badLength)) {
        _ = try ViewerCommand.header(
          daemonID: "dmn_1",
          command: command,
          keys: keys,
          nonce: Data(repeating: 0xAB, count: badLength)
        )
      }
    }
  }
}
