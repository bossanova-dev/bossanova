/// Whether the cloud is refusing this machine under the free plan, as its own bossd last heard.
public protocol MachineAdmission: Sendable {
  /// The plan's machine limit while this machine is refused; nil otherwise.
  func refusedMachineLimit() async throws -> Int?
}

extension UnconfiguredBackend: MachineAdmission {
  public func refusedMachineLimit() async throws -> Int? { throw Self.error }
}

extension FakeBackend: MachineAdmission {
  public func refusedMachineLimit() async throws -> Int? { try read(\.refusedMachineLimit) }
}
