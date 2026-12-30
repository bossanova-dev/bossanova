import BossClient
import BossCore
import BossProto

extension LocalDaemonBackend: MachineAdmission {
  public func freePlanRefusal() async throws -> FreePlanRefusal? {
    let r = try call(await client.getAuthState(request: .init(), headers: [:]))
    return r.isOverDaemonLimit ? FreePlanRefusal(maxComputers: Int(r.maxDaemonCount), holder: r.placeHolderHostname) : nil
  }

  public func takeFreePlace() async throws {
    _ = try call(await client.takeFreePlace(request: .init(), headers: [:]))
  }
}
