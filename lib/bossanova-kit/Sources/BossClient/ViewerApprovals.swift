import BossCore
import Foundation

/// Approving browsers for encrypted terminals on this machine's own daemon, over its local socket.
/// The cloud backend never conforms: approval is local to each daemon, and bosso only relays the
/// requests (docs/security/terminal-encryption.md, decisions 2 and 4).
public protocol ViewerApprovals: Sendable {
  func viewerDeviceStatus() async throws -> ViewerDeviceStatus
  /// The browsers asking for approval and those already approved, with the fingerprint the daemon
  /// computed for each.
  func localViewerDevices() async throws -> [LocalViewerDevice]
  /// The daemon recomputes the fingerprint from the registry and refuses one that differs.
  func approveViewerDevice(id: String, fingerprint: String) async throws
  /// Ends the approval and closes the browser's open encrypted terminals.
  func revokeViewerDevice(id: String) async throws
}

/// What the Viewer devices section does.
public enum ViewerDeviceActions {
  public static let mismatch = BackendError(
    .failed, "That isn’t the fingerprint this browser asked with. Don’t approve it: check you’re reading the right browser.")

  /// Approves a browser with the fingerprint the person typed from its own screen. A fingerprint
  /// that is not the one the daemon computed never reaches it, and what is sent is what was typed,
  /// never the daemon's own copy, so the daemon checks the person's reading too.
  public static func approve(_ device: LocalViewerDevice, typed: String, on machine: any ViewerApprovals) async throws {
    guard ViewerFingerprint.matches(typed: typed, expected: device.fingerprint) else { throw mismatch }
    try await machine.approveViewerDevice(id: device.id, fingerprint: ViewerFingerprint.grouped(typed))
  }

  /// Revokes this machine's approval first, so the browser loses access here even when the account
  /// cannot be reached, then deletes its registration, which may already be gone.
  public static func remove(_ row: ViewerDeviceRow, on machine: any ViewerApprovals, account: any BossBackend) async throws {
    if row.device.isApproved { try await machine.revokeViewerDevice(id: row.id) }
    guard row.isOnAccount else { return }
    do {
      try await account.deleteViewerDevice(id: row.id)
    } catch let e as BackendError where e.kind == .notFound {}
  }

  /// The section's browsers. The account's list only adds pairing dates and what can be removed,
  /// so a backend without one (signed out) still lists everything this machine knows.
  public static func list(on machine: any ViewerApprovals, account: any BossBackend) async throws -> ViewerDeviceList {
    async let registered = try? account.viewerDevices()
    let local = try await machine.localViewerDevices()
    return ViewerDeviceList(local: local, account: await registered)
  }
}

extension UnconfiguredBackend: ViewerApprovals {
  public func viewerDeviceStatus() async throws -> ViewerDeviceStatus { throw Self.error }
  public func localViewerDevices() async throws -> [LocalViewerDevice] { throw Self.error }
  public func approveViewerDevice(id: String, fingerprint: String) async throws { throw Self.error }
  public func revokeViewerDevice(id: String) async throws { throw Self.error }
}

/// The fake plays the daemon as bossd behaves: it refuses a fingerprint other than its own, and a
/// revoked browser the account still has goes back to asking.
extension FakeBackend: ViewerApprovals {
  public func viewerDeviceStatus() async throws -> ViewerDeviceStatus { try read(\.viewerStatus) }

  public func localViewerDevices() async throws -> [LocalViewerDevice] { try read(\.localViewerDevices) }

  /// Records every approval that reaches the daemon, matching or not.
  public func approveViewerDevice(id: String, fingerprint: String) async throws {
    record("approveViewer \(id) \(fingerprint)")
    let device = world.localViewerDevices.first { $0.id == id }
    guard let device, ViewerFingerprint.matches(typed: fingerprint, expected: device.fingerprint) else {
      throw BackendError(.failed, "viewer fingerprint does not match current request; do not approve")
    }
    update { w in
      guard let i = w.localViewerDevices.firstIndex(where: { $0.id == id }) else { return }
      w.localViewerDevices[i].isApproved = true
      w.localViewerDevices[i].approvedAt = Date()
    }
  }

  public func revokeViewerDevice(id: String) async throws {
    record("revokeViewer \(id)")
    update { w in
      let isRegistered = w.viewerDevices?.contains { $0.id == id } ?? false
      if isRegistered, let i = w.localViewerDevices.firstIndex(where: { $0.id == id }) {
        w.localViewerDevices[i].isApproved = false
        w.localViewerDevices[i].approvedAt = nil
      } else {
        w.localViewerDevices.removeAll { $0.id == id }
      }
    }
  }

  public func viewerDevices() async throws -> [ViewerDevice] {
    guard let devices = try read(\.viewerDevices) else { throw BackendError.unsupported("Viewer devices") }
    return devices
  }

  /// The daemon stops listing the request with it; an approval stays until revoked.
  public func deleteViewerDevice(id: String) async throws {
    record("deleteViewer \(id)")
    update { w in
      w.viewerDevices?.removeAll { $0.id == id }
      w.localViewerDevices.removeAll { $0.id == id && !$0.isApproved }
    }
  }
}
