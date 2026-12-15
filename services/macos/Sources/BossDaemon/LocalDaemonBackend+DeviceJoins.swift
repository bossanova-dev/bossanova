import BossClient
import BossCore
import BossCrypto
import BossProto
import Connect
import Foundation

extension LocalDaemonBackend: LocalDeviceApprover {
  public func approveOwnDeviceJoin(id: String, requesterPayload: String) async throws {
    var req = Bossanova_V1_ApproveLocalDeviceJoinRequest()
    req.id = id
    req.requesterPayload = requesterPayload
    _ = try deviceJoinCall(await client.approveLocalDeviceJoin(request: req, headers: [:]))
  }
}

extension LocalDaemonBackend: DeviceJoinApprovals {
  public func pendingDeviceJoins() async throws -> [PendingDeviceJoin] {
    let response = try deviceJoinCall(await client.listDeviceJoinRequests(request: .init(), headers: [:]))
    return Self.mapDeviceJoins(response.joinRequests)
  }

  public func beginDeviceJoinApproval(id: String) async throws -> String {
    var req = Bossanova_V1_BeginDeviceJoinApprovalRequest()
    req.id = id
    return try deviceJoinCall(await client.beginDeviceJoinApproval(request: req, headers: [:]), duringBegin: true).code
  }

  public func confirmDeviceJoinApproval(id: String) async throws {
    var req = Bossanova_V1_ConfirmDeviceJoinApprovalRequest()
    req.id = id
    _ = try deviceJoinCall(await client.confirmDeviceJoinApproval(request: req, headers: [:]))
  }

  public func denyDeviceJoin(id: String) async throws {
    var req = Bossanova_V1_DenyDeviceJoinRequestRequest()
    req.id = id
    _ = try deviceJoinCall(await client.denyDeviceJoinRequest(request: req, headers: [:]))
  }

  public static func mapDeviceJoins(_ requests: [Bossanova_V1_LocalDeviceJoinRequest]) -> [PendingDeviceJoin] {
    requests.compactMap(mapDeviceJoin)
  }

  private static let liveDeviceJoinStates: Set<String> = ["pending", "committed", "revealed"]

  public static func mapDeviceJoin(_ proto: Bossanova_V1_LocalDeviceJoinRequest) -> PendingDeviceJoin? {
    guard Self.liveDeviceJoinStates.contains(proto.state.lowercased()) else { return nil }

    let decoded = proto.requesterPayload.isEmpty ? nil : (try? DeviceRoster.decodeJoinPayload(proto.requesterPayload))
    let deviceLabel = proto.requesterDeviceLabel.isEmpty ? (decoded?.label ?? "") : proto.requesterDeviceLabel
    let deviceKind = decoded?.deviceKind.rawValue ?? ""

    let location: ApproximateLocation?
    if proto.hasRequesterLocation {
      let loc = proto.requesterLocation
      let mapped = ApproximateLocation(
        city: loc.city,
        region: loc.region,
        countryCode: loc.countryCode,
        latitude: loc.latitudeDegrees,
        longitude: loc.longitudeDegrees,
        networkPrefix: loc.networkPrefix
      )
      let hasNetworkPrefix = !mapped.networkPrefix.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
      location = (mapped.hasCoordinates || mapped.nearLabel != nil || hasNetworkPrefix) ? mapped : nil
    } else {
      location = nil
    }

    return PendingDeviceJoin(
      id: proto.id,
      requesterName: proto.requesterDisplayName,
      requesterEmail: proto.requesterEmail,
      deviceLabel: deviceLabel,
      deviceKind: deviceKind,
      location: location,
      isOtherUser: proto.isOtherUser,
      organizationName: proto.organizationName,
      expiresAt: proto.hasExpiresAt ? proto.expiresAt.dateValue : nil
    )
  }

  public static func mapDeviceJoinError(_ error: ConnectError, duringBegin: Bool = false) -> Error {
    switch error.code {
    case .alreadyExists:
      return DeviceJoinApprovalError.handledByAnotherDevice
    case .deadlineExceeded where duringBegin:
      return BackendError(.failed, "The requesting device did not respond in time. Keep it open and try again.")
    case .failedPrecondition:
      let message = (error.message ?? "").lowercased()
      if message.contains("compare codes before confirming") {
        return DeviceJoinApprovalError.notBegun
      }
      if message.contains("step is out of order")
        || message.contains("already committed")
        || message.contains("already claimed")
        || message.contains("already handled")
        || message.contains("another device")
      {
        return DeviceJoinApprovalError.handledByAnotherDevice
      }
      return Self.map(error)
    default:
      return Self.map(error)
    }
  }

  private func deviceJoinCall<T>(_ response: ResponseMessage<T>, duringBegin: Bool = false) throws -> T {
    switch response.result {
    case .success(let message): return message
    case .failure(let error): throw Self.mapDeviceJoinError(error, duringBegin: duringBegin)
    }
  }
}
