/// What this machine's own bossd says about it: whether the cloud refuses it under the free plan, and
/// the fingerprint of its key.
public protocol MachineAdmission: Sendable {
  /// The plan's machine limit while this machine is refused; nil otherwise.
  func refusedMachineLimit() async throws -> Int?
  /// This machine's own fingerprint, which a person compares when they confirm it on another device.
  /// Nil from a bossd too old to say, or one that is not signed in.
  func ownFingerprint() async throws -> String?
}

extension UnconfiguredBackend: MachineAdmission {
  public func refusedMachineLimit() async throws -> Int? { throw Self.error }
  public func ownFingerprint() async throws -> String? { throw Self.error }
}

extension FakeBackend: MachineAdmission {
  public func refusedMachineLimit() async throws -> Int? { try read(\.refusedMachineLimit) }
  public func ownFingerprint() async throws -> String? { "K7QN-W2FD-6XHB-M4TR" }
}
