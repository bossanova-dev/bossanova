import BossCrypto
import BossProto
import Foundation
#if canImport(Security)
import Security
#endif
import SwiftProtobuf

public enum ViewerCommandError: Error, Equatable, Sendable, LocalizedError {
  case missingDaemonID
  case missingCommandArm
  case invalidNonceLength(Int)
  case randomGenerationFailed

  public var errorDescription: String? {
    switch self {
    case .missingDaemonID:
      "Daemon ID is required to sign a viewer command."
    case .missingCommandArm:
      "Command arm is required to sign a viewer command."
    case .invalidNonceLength(let count):
      "Viewer command nonce must be \(ViewerCommand.nonceSize) bytes (got \(count))."
    case .randomGenerationFailed:
      "Could not generate random bytes for a viewer command nonce."
    }
  }
}

/// Builds and signs `Bossanova-Viewer-Command` headers authorizing control commands relayed by
/// bosso to bossd (`services/bosso/api/orchestrator/viewer_signature_interceptor.go`,
/// `services/bossd/internal/streamseal/command.go`).
public enum ViewerCommand {
  /// HTTP header carrying the unpadded base64url-encoded `ViewerCommandSignature`.
  public static let headerName = "Bossanova-Viewer-Command"

  /// Domain prefix prepended to serialized `ViewerCommandStatement` bytes before Ed25519 signing.
  /// Matches `ViewerCommandDomain` in `services/bossd/internal/streamseal/command.go`.
  public static let signingDomain = "bossanova viewer command v1\0"

  /// Required nonce length in bytes (`ViewerCommandNonceSize` in
  /// `services/bossd/internal/streamseal/command.go`).
  public static let nonceSize = 16

  /// Builds the unpadded base64url `Bossanova-Viewer-Command` header value authorizing `command`
  /// for `daemonID` under `keys`.
  ///
  /// Strips everything on `command` except the `cmd` arm (so `commandID` and `viewerSignature` are
  /// unset, matching `verifyViewerCommandArm` in `services/bossd/internal/streamseal/command.go`),
  /// signs `signingDomain || statementBytes` with `keys`, and encodes the `ViewerCommandSignature`
  /// envelope using unpadded base64url.
  public static func header(
    daemonID: String,
    command: Bossanova_V1_OrchestratorCommand,
    keys: DeviceKeys,
    now: Date = Date(),
    nonce: Data? = nil
  ) throws -> String {
    DeviceSignature.base64URLEncode(
      try envelope(daemonID: daemonID, command: command, keys: keys, now: now, nonce: nonce).serializedData())
  }

  /// The signature `header` encodes, for a request that carries it in its body.
  static func envelope(
    daemonID: String,
    command: Bossanova_V1_OrchestratorCommand,
    keys: DeviceKeys,
    now: Date = Date(),
    nonce: Data? = nil
  ) throws -> Bossanova_V1_ViewerCommandSignature {
    guard !daemonID.isEmpty else {
      throw ViewerCommandError.missingDaemonID
    }

    let statementNonce: Data
    if let nonce {
      guard nonce.count == Self.nonceSize else {
        throw ViewerCommandError.invalidNonceLength(nonce.count)
      }
      statementNonce = nonce
    } else {
      statementNonce = try generateNonce()
    }

    let statementBytes = try statement(
      daemonID: daemonID, viewerDeviceID: keys.deviceID, nonce: statementNonce, issuedAt: now, command: command)
    let signature = try keys.sign(signingInput(statementBytes))
    var envelope = Bossanova_V1_ViewerCommandSignature()
    envelope.statement = statementBytes
    envelope.signature = signature
    return envelope
  }

  /// The serialized `ViewerCommandStatement` a device signs: the command reduced to its `cmd` arm
  /// (so `commandID` and `viewerSignature` are unset, matching `verifyViewerCommandArm` in
  /// `services/bossd/internal/streamseal/command.go`), bound to `daemonID`, `viewerDeviceID`, a
  /// nonce and its issue time.
  static func statement(
    daemonID: String,
    viewerDeviceID: String,
    nonce: Data,
    issuedAt: Date,
    command: Bossanova_V1_OrchestratorCommand
  ) throws -> Data {
    guard let cmd = command.cmd else {
      throw ViewerCommandError.missingCommandArm
    }
    var cleanCommand = Bossanova_V1_OrchestratorCommand()
    cleanCommand.cmd = cmd

    var statement = Bossanova_V1_ViewerCommandStatement()
    statement.daemonID = daemonID
    statement.viewerDeviceID = viewerDeviceID
    statement.nonce = nonce
    statement.issuedAt = Google_Protobuf_Timestamp(date: issuedAt)
    statement.command = cleanCommand
    return try statement.serializedData()
  }

  /// `signingDomain || statement`, the bytes Ed25519 signs (`ViewerCommandSigningInput` in
  /// `services/bossd/internal/streamseal/command.go`).
  static func signingInput(_ statement: Data) -> Data {
    var input = Data(capacity: Self.signingDomain.utf8.count + statement.count)
    input.append(contentsOf: Self.signingDomain.utf8)
    input.append(statement)
    return input
  }

  /// Mirrors `ProxyUpdateSession` in `services/bosso/api/orchestrator/sessions/proxy.go`.
  /// Preserves the presence of every optional field.
  public static func updateSession(_ request: Bossanova_V1_ProxyUpdateSessionRequest) -> Bossanova_V1_OrchestratorCommand {
    var arm = Bossanova_V1_UpdateSessionCommand()
    arm.sessionID = request.id
    if request.hasTitle { arm.title = request.title }
    if request.hasTrackerURL { arm.trackerURL = request.trackerURL }
    if request.hasTrackerID { arm.trackerID = request.trackerID }
    if request.hasIsOrchestrator { arm.isOrchestrator = request.isOrchestrator }
    if request.hasStackOnPrNumber { arm.stackOnPrNumber = request.stackOnPrNumber }
    arm.shouldFold = request.shouldFold
    if request.hasSameCode { arm.sameCode = request.sameCode }
    var command = Bossanova_V1_OrchestratorCommand()
    command.updateSession = arm
    return command
  }

  public static func archiveSession(_ request: Bossanova_V1_ProxyArchiveSessionRequest) -> Bossanova_V1_OrchestratorCommand {
    var arm = Bossanova_V1_ArchiveSessionCommand()
    arm.sessionID = request.id
    arm.shouldDiscardFiles = request.shouldDiscardFiles
    var command = Bossanova_V1_OrchestratorCommand()
    command.archive = arm
    return command
  }

  public static func operatorMergeSession(
    _ request: Bossanova_V1_ProxyOperatorMergeSessionRequest
  ) -> Bossanova_V1_OrchestratorCommand {
    var arm = Bossanova_V1_OperatorMergeSessionCommand()
    arm.sessionID = request.id
    arm.expectedHeadSha = request.expectedHeadSha
    arm.shouldApprove = request.shouldApprove
    arm.waives = request.waives
    var command = Bossanova_V1_OrchestratorCommand()
    command.operatorMergeSession = arm
    return command
  }

  public static func pauseSession(_ request: Bossanova_V1_ProxyPauseSessionRequest) -> Bossanova_V1_OrchestratorCommand {
    var arm = Bossanova_V1_PauseSessionCommand()
    arm.sessionID = request.id
    var command = Bossanova_V1_OrchestratorCommand()
    command.pause = arm
    return command
  }

  public static func resumeSession(_ request: Bossanova_V1_ProxyResumeSessionRequest) -> Bossanova_V1_OrchestratorCommand {
    var arm = Bossanova_V1_ResumeSessionCommand()
    arm.sessionID = request.id
    var command = Bossanova_V1_OrchestratorCommand()
    command.resume = arm
    return command
  }

  public static func resumeSessionRun(
    _ request: Bossanova_V1_ProxyResumeSessionRunRequest
  ) -> Bossanova_V1_OrchestratorCommand {
    var arm = Bossanova_V1_ResumeSessionRunCommand()
    arm.sessionID = request.id
    var command = Bossanova_V1_OrchestratorCommand()
    command.resumeSessionRun = arm
    return command
  }

  public static func markDraftReady(
    _ request: Bossanova_V1_ProxyMarkDraftReadyRequest
  ) -> Bossanova_V1_OrchestratorCommand {
    var arm = Bossanova_V1_MarkDraftReadyCommand()
    arm.sessionID = request.id
    var command = Bossanova_V1_OrchestratorCommand()
    command.markDraftReady = arm
    return command
  }

  public static func setSessionLabels(
    _ request: Bossanova_V1_ProxySetSessionLabelsRequest
  ) -> Bossanova_V1_OrchestratorCommand {
    var arm = Bossanova_V1_SetSessionLabelsCommand()
    arm.sessionID = request.sessionID
    arm.labelIds = request.labelIds
    var command = Bossanova_V1_OrchestratorCommand()
    command.setSessionLabels = arm
    return command
  }

  public static func createSessionLabel(
    _ request: Bossanova_V1_ProxyCreateSessionLabelRequest
  ) -> Bossanova_V1_OrchestratorCommand {
    var arm = Bossanova_V1_CreateSessionLabelCommand()
    arm.name = request.name
    arm.color = request.color
    arm.description_p = request.description_p
    var command = Bossanova_V1_OrchestratorCommand()
    command.createSessionLabel = arm
    return command
  }

  /// Mirrors `dispatchGetChatTranscript` in `services/bosso/api/orchestrator/chats/transcript.go`.
  public static func getChatTranscript(
    _ request: Bossanova_V1_ProxyGetChatTranscriptRequest
  ) -> Bossanova_V1_OrchestratorCommand {
    var arm = Bossanova_V1_GetChatTranscriptCommand()
    arm.sessionID = request.sessionID
    arm.agentSessionID = request.agentSessionID
    arm.maxMessages = request.maxMessages
    arm.shouldIncludeActivity = request.shouldIncludeActivity
    arm.knownRevision = request.knownRevision
    arm.maxWaitMs = request.maxWaitMs
    arm.shouldFoldAgentTurns = request.shouldFoldAgentTurns
    arm.agentTurnsID = request.agentTurnsID
    var command = Bossanova_V1_OrchestratorCommand()
    command.getChatTranscript = arm
    return command
  }

  /// Mirrors `ProxyStopChat` in `services/bosso/api/orchestrator/chats/proxy_chat_agent.go`.
  public static func stopChat(_ request: Bossanova_V1_ProxyStopChatRequest) -> Bossanova_V1_OrchestratorCommand {
    var arm = Bossanova_V1_StopChatCommand()
    arm.sessionID = request.sessionID
    arm.agentSessionID = request.agentSessionID
    var command = Bossanova_V1_OrchestratorCommand()
    command.stopChat = arm
    return command
  }

  /// Mirrors `ProxyWithdrawHeldReply` in `services/bosso/api/orchestrator/chats/proxy_chat_agent.go`.
  public static func withdrawHeldReply(
    _ request: Bossanova_V1_ProxyWithdrawHeldReplyRequest
  ) -> Bossanova_V1_OrchestratorCommand {
    var arm = Bossanova_V1_WithdrawHeldReplyCommand()
    arm.sessionID = request.sessionID
    arm.agentSessionID = request.agentSessionID
    arm.heldReplyID = request.heldReplyID
    var command = Bossanova_V1_OrchestratorCommand()
    command.withdrawHeldReply = arm
    return command
  }

  /// Mirrors `ProxyReadChatFile` in `services/bosso/api/orchestrator/chats/proxy_chat_file.go`.
  public static func readChatFile(_ request: Bossanova_V1_ProxyReadChatFileRequest) -> Bossanova_V1_OrchestratorCommand {
    var arm = Bossanova_V1_ReadChatFileCommand()
    arm.sessionID = request.sessionID
    arm.agentSessionID = request.agentSessionID
    arm.fileName = request.fileName
    arm.offset = request.offset
    var command = Bossanova_V1_OrchestratorCommand()
    command.readChatFile = arm
    return command
  }

  /// Mirrors `ProxyRecordChat` in `services/bosso/api/orchestrator/chats/proxy.go`.
  public static func recordChat(_ request: Bossanova_V1_ProxyRecordChatRequest) -> Bossanova_V1_OrchestratorCommand {
    var arm = Bossanova_V1_RecordChatCommand()
    arm.sessionID = request.sessionID
    arm.agentSessionID = request.agentSessionID
    arm.title = request.title
    arm.resume = request.resume
    arm.agentName = request.agentName
    arm.model = request.model
    arm.effort = request.effort
    var command = Bossanova_V1_OrchestratorCommand()
    command.recordChat = arm
    return command
  }

  /// Mirrors the session-scoped `ProxyDeleteChat` in `services/bosso/api/orchestrator/chats/proxy.go`.
  public static func deleteChat(_ request: Bossanova_V1_ProxyDeleteChatRequest) -> Bossanova_V1_OrchestratorCommand {
    var arm = Bossanova_V1_DeleteChatCommand()
    arm.sessionID = request.sessionID
    arm.agentSessionID = request.agentSessionID
    var command = Bossanova_V1_OrchestratorCommand()
    command.deleteChat = arm
    return command
  }

  /// Mirrors `ProxyRestoreChat` in `services/bosso/api/orchestrator/chats/proxy.go`.
  public static func restoreChat(_ request: Bossanova_V1_ProxyRestoreChatRequest) -> Bossanova_V1_OrchestratorCommand {
    var arm = Bossanova_V1_RestoreChatCommand()
    arm.sessionID = request.sessionID
    arm.agentSessionID = request.agentSessionID
    var command = Bossanova_V1_OrchestratorCommand()
    command.restoreChat = arm
    return command
  }

  static func generateNonce() throws -> Data {
    #if canImport(Security)
    var bytes = Data(count: Self.nonceSize)
    let status = bytes.withUnsafeMutableBytes { ptr in
      SecRandomCopyBytes(kSecRandomDefault, Self.nonceSize, ptr.baseAddress!)
    }
    guard status == errSecSuccess else {
      throw ViewerCommandError.randomGenerationFailed
    }
    return bytes
    #else
    var rng = SystemRandomNumberGenerator()
    var bytes = Data(capacity: Self.nonceSize)
    for _ in 0..<Self.nonceSize {
      bytes.append(UInt8.random(in: 0...255, using: &rng))
    }
    return bytes
    #endif
  }
}
