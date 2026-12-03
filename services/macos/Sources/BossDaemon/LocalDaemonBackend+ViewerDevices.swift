import BossClient
import BossCore
import BossProto
import Foundation

/// Browser approvals over bossd's own socket, as `boss viewer` makes them. Only something on this
/// Mac can reach the socket and read its token, so only someone here approves.
extension LocalDaemonBackend: ViewerApprovals {
  public func viewerDeviceStatus() async throws -> ViewerDeviceStatus {
    let r = try call(await client.getViewerDeviceStatus(request: .init(), headers: [:]))
    return ViewerDeviceStatus(daemonFingerprint: r.daemonFingerprint, isAvailable: r.isAvailable)
  }

  public func localViewerDevices() async throws -> [LocalViewerDevice] {
    try call(await client.listViewerDevices(request: .init(), headers: [:])).devices.map {
      LocalViewerDevice(
        id: $0.viewerDeviceID, label: $0.label, fingerprint: $0.fingerprint, isApproved: $0.isApproved,
        approvedAt: $0.hasApprovedAt ? $0.approvedAt.dateValue : nil, hasSigningKey: $0.hasSigningKey_p)
    }
  }

  public func approveViewerDevice(id: String, fingerprint: String) async throws {
    var req = Bossanova_V1_ApproveViewerDeviceRequest()
    req.viewerDeviceID = id
    req.fingerprint = fingerprint
    _ = try call(await client.approveViewerDevice(request: req, headers: [:]))
  }

  public func revokeViewerDevice(id: String) async throws {
    var req = Bossanova_V1_RevokeViewerDeviceRequest()
    req.viewerDeviceID = id
    _ = try call(await client.revokeViewerDevice(request: req, headers: [:]))
  }
}
