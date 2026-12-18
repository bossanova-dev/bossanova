import BossProto
import Connect
import Foundation

/// Decides which cloud orchestrator RPC procedures may leave this client.
public struct CloudContentGate: Sendable, Equatable {
  private enum Mode: Sendable, Equatable {
    case keyless
    case enrolled(DeviceEnrolment, DeviceKeys)
    case admitsAll(DeviceKeys?)

    static func == (lhs: Mode, rhs: Mode) -> Bool {
      switch (lhs, rhs) {
      case (.keyless, .keyless):
        return true
      case (.admitsAll(let lhsKeys), .admitsAll(let rhsKeys)):
        return lhsKeys?.deviceID == rhsKeys?.deviceID
      case (.enrolled(let lhsEnrolment, let lhsKeys), .enrolled(let rhsEnrolment, let rhsKeys)):
        return lhsEnrolment == rhsEnrolment
          && lhsKeys.deviceID == rhsKeys.deviceID
          && lhsKeys.signingPublicKey == rhsKeys.signingPublicKey
          && lhsKeys.sealingPublicKey == rhsKeys.sealingPublicKey
      default:
        return false
      }
    }
  }

  private static let keylessAdmittedProxyProcedures: Set<String> = [
    "ProxyListSessions",
    "ProxyGetSession",
    "ProxyListReposAggregated",
  ]

  private static let keylessRefusedProcedures: Set<String> = [
    "IssueAttachToken",
    "MintProofViewLink",
    "GetProofPageKey",
    "SnoozeSession",
    "UnsnoozeSession",
    "ListSyncedAgentAccounts",
    "UpdateSyncedAgentAccount",
    "LinkSyncedAgentAccounts",
    "SeparateSyncedAgentAccounts",
  ]

  private static let sessionActionProcedures: Set<String> = [
    "ProxyUpdateSession",
    "ProxyArchiveSession",
    "ProxyOperatorMergeSession",
    "ProxyPauseSession",
    "ProxyResumeSession",
    "ProxyResumeSessionRun",
    "ProxySetSessionLabels",
    "ProxyCreateSessionLabel",
    "ProxyListSessionLabels",
    "SnoozeSession",
    "UnsnoozeSession",
  ]

  public static let enrolledContentProcedures: Set<String> = [
    "ProxyStreamChats",
    "ProxyGetChatTranscript",
    "ProxySendChatMessage",
    "ProxyAnswerChatQuestion",
    "ProxyRecordChat",
    "ProxyCreateSession",
    "ProxyStopChat",
    "ProxyUpdateChatTitle",
    "ProxyDeleteChat",
    "ProxyListTrashedChats",
    "ProxyRestoreChat",
    "ProxyListCronJobs",
    "ProxyCreateCronJob",
    "ProxyUpdateCronJob",
    "ProxyDeleteCronJob",
    "ProxyRunCronJobNow",
    "ProxyManageListAgentAccounts",
    "ProxyAddAgentAccount",
    "ProxyUpdateAgentAccount",
    "ProxyRemoveAgentAccount",
    "ProxyTestAgentAccount",
  ]

  private let mode: Mode

  private init(mode: Mode) {
    self.mode = mode
  }

  /// Default-deny gate for a client with no enrolled device: allows session-list headers and
  /// account-level RPCs, and refuses machine content and session actions before any bytes leave.
  public static let keyless = CloudContentGate(mode: .keyless)

  /// Gate carrying an enrolled device identity and its signing/sealing keys. Admits session
  /// actions, `enrolledContentProcedures` and sealed `EDITOR`/`VIEWER`/`UPLOAD` attach tokens bound
  /// to this device on top of `.keyless`, while unknown `Proxy*` procedures stay refused.
  public static func enrolled(_ enrolment: DeviceEnrolment, keys: DeviceKeys) -> CloudContentGate {
    guard keys.deviceID == enrolment.deviceID else { return .keyless }
    return CloudContentGate(mode: .enrolled(enrolment, keys))
  }

  internal static let admitsAll = CloudContentGate(mode: .admitsAll(nil))

  /// Admits every procedure and signs with `keys`: the enrolled gate's signing with none of its
  /// refusals, so a test can watch a procedure the enrolled gate still holds back leave signed.
  internal static func admittingAll(keys: DeviceKeys) -> CloudContentGate {
    CloudContentGate(mode: .admitsAll(keys))
  }

  public var enrolment: DeviceEnrolment? {
    if case .enrolled(let enrolment, _) = mode {
      return enrolment
    }
    return nil
  }

  public var deviceKeys: DeviceKeys? {
    switch mode {
    case .enrolled(_, let keys): return keys
    case .admitsAll(let keys): return keys
    case .keyless: return nil
    }
  }

  public var admitsSessionActions: Bool {
    Self.sessionActionProcedures.allSatisfy(admits(procedure:))
  }

  public func admits(procedure: String) -> Bool {
    admits(procedure: procedure, message: nil)
  }

  public func admits(attachToken request: Bossanova_V1_IssueAttachTokenRequest) -> Bool {
    admits(procedure: "IssueAttachToken", message: request)
  }

  func admits(procedure: String, message: Any?) -> Bool {
    switch mode {
    case .admitsAll:
      return true
    case .enrolled(let enrolment, _):
      if procedure == "IssueAttachToken" {
        guard let request = message as? Bossanova_V1_IssueAttachTokenRequest else {
          return false
        }
        return !enrolment.deviceID.isEmpty
          && request.viewerDeviceID == enrolment.deviceID
          && (request.scope == .editor || request.scope == .viewer || request.scope == .upload)
      }
      if Self.sessionActionProcedures.contains(procedure) || Self.enrolledContentProcedures.contains(procedure) {
        return true
      }
      return admitsKeyless(procedure: procedure)
    case .keyless:
      return admitsKeyless(procedure: procedure)
    }
  }

  private func admitsKeyless(procedure: String) -> Bool {
    if procedure.hasPrefix("Proxy") {
      return Self.keylessAdmittedProxyProcedures.contains(procedure)
    }
    return !Self.keylessRefusedProcedures.contains(procedure)
  }

  public final class Interceptor: UnaryInterceptor, StreamInterceptor, Sendable {
    let gate: CloudContentGate

    public init(_ gate: CloudContentGate) {
      self.gate = gate
    }

    public static func factory(_ gate: CloudContentGate) -> InterceptorFactory {
      InterceptorFactory { _ in Interceptor(gate) }
    }

    private func check<T>(
      _ request: HTTPRequest<T>,
      message: Any?,
      _ proceed: @escaping @Sendable (Result<HTTPRequest<T>, ConnectError>) -> Void
    ) {
      if gate.admits(procedure: request.url.lastPathComponent, message: message) {
        proceed(.success(request))
      } else {
        proceed(.failure(ConnectError(code: .permissionDenied, message: BackendError.deviceNotVerified.message)))
      }
    }

    @Sendable
    public func handleUnaryRequest<Message: ProtobufMessage>(
      _ request: HTTPRequest<Message>,
      proceed: @escaping @Sendable (Result<HTTPRequest<Message>, ConnectError>) -> Void
    ) {
      check(request, message: request.message, proceed)
    }

    @Sendable
    public func handleStreamStart(
      _ request: HTTPRequest<Void>,
      proceed: @escaping @Sendable (Result<HTTPRequest<Void>, ConnectError>) -> Void
    ) {
      check(request, message: nil, proceed)
    }
  }
}
