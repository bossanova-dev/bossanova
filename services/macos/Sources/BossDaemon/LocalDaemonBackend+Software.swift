import BossClient
import BossCore

/// Updating and restarting this Mac's own bossd, over its socket.
extension LocalDaemonBackend {
  public func software(machineID: String) async throws -> MachineSoftware {
    MachineSoftware(try call(await client.getDaemonSoftware(request: .init(), headers: [:])).software)
  }

  public func updateSoftware(machineID: String) async throws -> MachineSoftware {
    MachineSoftware(try call(await client.updateDaemonSoftware(request: .init(), headers: [:])).software)
  }

  public func restartMachine(id: String) async throws -> MachineSoftware {
    MachineSoftware(try call(await client.restartDaemon(request: .init(), headers: [:])).software)
  }
}
