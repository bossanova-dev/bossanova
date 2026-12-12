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
    guard !daemonID.isEmpty else {
      throw ViewerCommandError.missingDaemonID
    }
    guard let cmd = command.cmd else {
      throw ViewerCommandError.missingCommandArm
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

    var cleanCommand = Bossanova_V1_OrchestratorCommand()
    cleanCommand.cmd = cmd

    var statement = Bossanova_V1_ViewerCommandStatement()
    statement.daemonID = daemonID
    statement.viewerDeviceID = keys.deviceID
    statement.nonce = statementNonce
    statement.issuedAt = Google_Protobuf_Timestamp(date: now)
    statement.command = cleanCommand

    let statementBytes = try statement.serializedData()
    var signingInput = Data(capacity: Self.signingDomain.utf8.count + statementBytes.count)
    signingInput.append(contentsOf: Self.signingDomain.utf8)
    signingInput.append(statementBytes)

    let signature = try keys.sign(signingInput)
    var envelope = Bossanova_V1_ViewerCommandSignature()
    envelope.statement = statementBytes
    envelope.signature = signature

    return DeviceSignature.base64URLEncode(try envelope.serializedData())
  }

  /// Mirrors `ProxyUpdateSession` in `services/bosso/api/orchestrator/sessions/proxy.go`.
  /// Preserves optional field presence on `title`, `trackerURL`, `trackerID` and `isOrchestrator`.
  public static func updateSession(_ request: Bossanova_V1_ProxyUpdateSessionRequest) -> Bossanova_V1_OrchestratorCommand {
    var arm = Bossanova_V1_UpdateSessionCommand()
    arm.sessionID = request.id
    if request.hasTitle { arm.title = request.title }
    if request.hasTrackerURL { arm.trackerURL = request.trackerURL }
    if request.hasTrackerID { arm.trackerID = request.trackerID }
    if request.hasIsOrchestrator { arm.isOrchestrator = request.isOrchestrator }
    var command = Bossanova_V1_OrchestratorCommand()
    command.updateSession = arm
    return command
  }

  public static func archiveSession(_ request: Bossanova_V1_ProxyArchiveSessionRequest) -> Bossanova_V1_OrchestratorCommand {
    var arm = Bossanova_V1_ArchiveSessionCommand()
    arm.sessionID = request.id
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

  private static func generateNonce() throws -> Data {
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
