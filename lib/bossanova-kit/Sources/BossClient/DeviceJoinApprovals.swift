import BossCore
import Foundation

/// Approving a new device joining this account or organization on this machine's own daemon, over
/// its local socket. The cloud backend never conforms: approval runs through bossd, which signs
/// with this daemon's key (or signs an owner approval for another user's request).
public protocol DeviceJoinApprovals: Sendable {
  func pendingDeviceJoins() async throws -> [PendingDeviceJoin]
  /// Claims the request on this daemon and returns the 6-digit comparison code.
  func beginDeviceJoinApproval(id: String) async throws -> String
  func confirmDeviceJoinApproval(id: String) async throws
  func denyDeviceJoin(id: String) async throws
}

public typealias ThisMachine = ViewerApprovals & DeviceJoinApprovals & RecoveryPhraseSetup & MachineAdmission & RepositoryTrust

/// Admitting this machine's own device app through its daemon, with no comparison code. The local
/// socket is the trust anchor; the daemon refuses unless it is an active roster device and the
/// request is this account's own, still pending, and carries exactly `requesterPayload`.
public protocol LocalDeviceApprover: Sendable {
  func approveOwnDeviceJoin(id: String, requesterPayload: String) async throws
  /// This daemon's own roster device id (`dev_…`), or nil from a daemon too old to report one.
  func ownRosterDeviceID() async throws -> String?
}

public enum DeviceJoinApprovalError: Error, Sendable, Equatable, LocalizedError {
  case handledByAnotherDevice
  case notBegun

  public var errorDescription: String? {
    switch self {
    case .handledByAnotherDevice:
      "Another device is handling this request."
    case .notBegun:
      "Compare codes before confirming."
    }
  }
}

extension UnconfiguredBackend: DeviceJoinApprovals {
  public func pendingDeviceJoins() async throws -> [PendingDeviceJoin] { throw Self.error }
  public func beginDeviceJoinApproval(id: String) async throws -> String { throw Self.error }
  public func confirmDeviceJoinApproval(id: String) async throws { throw Self.error }
  public func denyDeviceJoin(id: String) async throws { throw Self.error }
}

public struct FakeDeviceJoinApprover: DeviceJoinApprovals, Sendable {
  private let backend: FakeBackend
  public let approverID: String

  init(backend: FakeBackend, approverID: String) {
    self.backend = backend
    self.approverID = approverID
  }

  public func pendingDeviceJoins() async throws -> [PendingDeviceJoin] {
    try await backend.pendingDeviceJoins()
  }

  public func beginDeviceJoinApproval(id: String) async throws -> String {
    try await backend.beginDeviceJoinApproval(id: id, approverID: approverID)
  }

  public func confirmDeviceJoinApproval(id: String) async throws {
    try await backend.confirmDeviceJoinApproval(id: id, approverID: approverID)
  }

  public func denyDeviceJoin(id: String) async throws {
    try await backend.denyDeviceJoin(id: id, approverID: approverID)
  }
}

extension FakeBackend: DeviceJoinApprovals {
  private static let defaultApproverID = "this-machine"

  public func deviceJoinApprover(id approverID: String) -> FakeDeviceJoinApprover {
    FakeDeviceJoinApprover(backend: self, approverID: approverID)
  }

  public func pendingDeviceJoins() async throws -> [PendingDeviceJoin] {
    try read(\.pendingDeviceJoins)
  }

  public func beginDeviceJoinApproval(id: String) async throws -> String {
    try await beginDeviceJoinApproval(id: id, approverID: Self.defaultApproverID)
  }

  public func confirmDeviceJoinApproval(id: String) async throws {
    try await confirmDeviceJoinApproval(id: id, approverID: Self.defaultApproverID)
  }

  public func denyDeviceJoin(id: String) async throws {
    try await denyDeviceJoin(id: id, approverID: Self.defaultApproverID)
  }

  func beginDeviceJoinApproval(id: String, approverID: String) async throws -> String {
    record("beginDeviceJoin \(id)")
    return try mutate { world in
      guard world.pendingDeviceJoins.contains(where: { $0.id == id }) else {
        throw DeviceJoinApprovalError.handledByAnotherDevice
      }
      if let existing = world.deviceJoinClaims[id], existing != approverID {
        throw DeviceJoinApprovalError.handledByAnotherDevice
      }
      world.deviceJoinClaims[id] = approverID
      if let preset = world.deviceJoinCodes[id], !preset.isEmpty {
        return preset
      }
      let generated = Self.deterministicJoinCode(for: id)
      world.deviceJoinCodes[id] = generated
      return generated
    }
  }

  func confirmDeviceJoinApproval(id: String, approverID: String) async throws {
    record("confirmDeviceJoin \(id)")
    try mutate { world in
      guard world.pendingDeviceJoins.contains(where: { $0.id == id }) else {
        throw DeviceJoinApprovalError.handledByAnotherDevice
      }
      guard let claimer = world.deviceJoinClaims[id] else {
        throw DeviceJoinApprovalError.notBegun
      }
      guard claimer == approverID else {
        throw DeviceJoinApprovalError.handledByAnotherDevice
      }
      world.pendingDeviceJoins.removeAll { $0.id == id }
      world.deviceJoinClaims[id] = nil
      world.deviceJoinCodes[id] = nil
    }
  }

  func denyDeviceJoin(id: String, approverID: String) async throws {
    record("denyDeviceJoin \(id)")
    try mutate { world in
      guard world.pendingDeviceJoins.contains(where: { $0.id == id }) else {
        throw DeviceJoinApprovalError.handledByAnotherDevice
      }
      world.pendingDeviceJoins.removeAll { $0.id == id }
      world.deviceJoinClaims[id] = nil
      world.deviceJoinCodes[id] = nil
    }
  }

  private static func deterministicJoinCode(for id: String) -> String {
    var hash: UInt64 = 14_695_981_039_346_656_037
    for byte in id.utf8 {
      hash ^= UInt64(byte)
      hash &*= 1_099_511_628_211
    }
    let digits = String(hash % 1_000_000)
    return String(repeating: "0", count: max(0, 6 - digits.count)) + digits
  }
}
