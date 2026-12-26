import BossClient
import BossProto

extension LocalDaemonBackend: MachineAdmission {
  public func refusedMachineLimit() async throws -> Int? {
    let r = try call(await client.getAuthState(request: .init(), headers: [:]))
    return r.isOverDaemonLimit ? Int(r.maxDaemonCount) : nil
  }
}
