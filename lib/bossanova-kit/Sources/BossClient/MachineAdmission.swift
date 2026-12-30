import BossCore

/// What this machine's own bossd says about it: whether the cloud refuses it under the free plan, and
/// the fingerprint of its key.
public protocol MachineAdmission: Sendable {
  /// Why the cloud refuses this machine; nil while it does not.
  func freePlanRefusal() async throws -> FreePlanRefusal?
  /// Connects this machine to the cloud in place of the one that has the Free plan's place.
  func takeFreePlace() async throws
  /// This machine's own fingerprint, which a person compares when they confirm it on another device.
  /// Nil from a bossd too old to say, or one that is not signed in.
  func ownFingerprint() async throws -> String?
}

extension UnconfiguredBackend: MachineAdmission {
  public func freePlanRefusal() async throws -> FreePlanRefusal? { throw Self.error }
  public func takeFreePlace() async throws { throw Self.error }
  public func ownFingerprint() async throws -> String? { throw Self.error }
}

extension FakeBackend: MachineAdmission {
  public func freePlanRefusal() async throws -> FreePlanRefusal? { try read(\.freePlanRefusal) }
  public func takeFreePlace() async throws {
    record("take the free place")
    try mutate { $0.freePlanRefusal = nil }
  }
  public func ownFingerprint() async throws -> String? { "K7QN-W2FD-6XHB-M4TR" }
}
