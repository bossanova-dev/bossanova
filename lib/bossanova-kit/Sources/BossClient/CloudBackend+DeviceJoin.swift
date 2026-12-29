import BossProto
import Foundation

extension DeviceJoinRequestState {
  init(_ proto: Bossanova_V1_DeviceJoinRequestState) {
    switch proto {
    case .pending: self = .pending
    case .committed: self = .committed
    case .revealed: self = .revealed
    case .completed: self = .completed
    case .expired: self = .expired
    case .canceled: self = .canceled
    default: self = .unspecified
    }
  }
}

extension DeviceJoinRequestRecord {
  init(_ proto: Bossanova_V1_DeviceJoinRequest) {
    self.init(
      id: proto.id,
      requesterPayload: proto.requesterPayload,
      approverCommit: proto.approverCommit,
      approverSigningPublicKey: proto.approverSigningPublicKey,
      requesterNonce: proto.requesterNonce,
      approverNonce: proto.approverNonce,
      state: DeviceJoinRequestState(proto.state),
      expiresAt: proto.hasExpiresAt ? proto.expiresAt.dateValue : nil
    )
  }
}

extension CloudBackend: DeviceJoinTransport {
  public func createDeviceJoinRequest(requesterPayload: Data) async throws -> DeviceJoinRequestRecord? {
    var req = Bossanova_V1_CreateDeviceJoinRequestRequest()
    req.requesterPayload = requesterPayload
    let response = try call(await client.createDeviceJoinRequest(request: req, headers: [:]))
    guard response.hasJoinRequest else { return nil }
    var record = DeviceJoinRequestRecord(response.joinRequest)
    record.connectedDaemonIDs = response.connectedDaemonIds
    return record
  }

  public func getDeviceJoinRequest(id: String) async throws -> DeviceJoinRequestRecord? {
    var req = Bossanova_V1_GetDeviceJoinRequestRequest()
    req.id = id
    let response = try call(await client.getDeviceJoinRequest(request: req, headers: [:]))
    return response.hasJoinRequest ? DeviceJoinRequestRecord(response.joinRequest) : nil
  }

  public func respondDeviceJoinRequest(id: String, requesterNonce: Data) async throws -> DeviceJoinRequestRecord? {
    var req = Bossanova_V1_RespondDeviceJoinRequestRequest()
    req.id = id
    var step = Bossanova_V1_DeviceJoinRequesterNonce()
    step.requesterNonce = requesterNonce
    req.requesterNonce = step
    let response = try call(await client.respondDeviceJoinRequest(request: req, headers: [:]))
    return response.hasJoinRequest ? DeviceJoinRequestRecord(response.joinRequest) : nil
  }
}
