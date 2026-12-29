import BossCrypto
import BossProto
import Foundation

/// What the cloud holds about devices joining by sign-in: the policy a device signed, which the
/// caller checks against the roster, and the cloud's own record of the devices let in that way.
public struct NewDevicesPage: Sendable, Equatable {
  /// Nil while nobody ever changed it.
  public var policy: NewDevicePolicy?
  public var letInDeviceIDs: Set<String>

  public init(policy: NewDevicePolicy? = nil, letInDeviceIDs: Set<String> = []) {
    self.policy = policy
    self.letInDeviceIDs = letInDeviceIDs
  }
}

extension NewDevicePolicy {
  init(_ proto: Bossanova_V1_NewDevicePolicy) {
    self.init(
      revision: proto.revision, letsIn: proto.isLettingIn, setAt: proto.setAtUnix, signerDeviceID: proto.signerDeviceID,
      signature: proto.signature)
  }
}

extension CloudBackend {
  /// Reads the policy and the let-in devices, asking for no roster entries before `sinceSeq`.
  public func newDevices(sinceSeq: UInt64) async throws -> NewDevicesPage {
    var req = Bossanova_V1_ListDeviceRosterRequest()
    req.sinceSeq = sinceSeq
    let response = try call(await client.listDeviceRoster(request: req, headers: [:]))
    return NewDevicesPage(
      policy: response.hasNewDevicePolicy ? NewDevicePolicy(response.newDevicePolicy) : nil, letInDeviceIDs: Set(response.letInDeviceIds))
  }

  public func setNewDevicePolicy(_ policy: NewDevicePolicy) async throws {
    var req = Bossanova_V1_SetNewDevicePolicyRequest()
    req.policy.revision = policy.revision
    req.policy.isLettingIn = policy.letsIn
    req.policy.setAtUnix = policy.setAt
    req.policy.signerDeviceID = policy.signerDeviceID
    req.policy.signature = policy.signature
    _ = try call(await client.setNewDevicePolicy(request: req, headers: [:]))
  }
}
