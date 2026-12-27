import BossCore
import BossProto
import Connect

/// Updating and restarting a computer's own Bossanova.
extension CloudBackend {
  public func software(machineID: String) async throws -> MachineSoftware {
    var req = Bossanova_V1_ProxyGetDaemonSoftwareRequest()
    req.daemonID = machineID
    return MachineSoftware(try software(await client.proxyGetDaemonSoftware(request: req, headers: [:])).software)
  }

  public func updateSoftware(machineID: String) async throws -> MachineSoftware {
    var req = Bossanova_V1_ProxyUpdateDaemonSoftwareRequest()
    req.daemonID = machineID
    let headers = try await signed(ViewerCommand.updateDaemonSoftware(req), for: .machine(machineID))
    return MachineSoftware(try software(await client.proxyUpdateDaemonSoftware(request: req, headers: headers)).software)
  }

  public func restartMachine(id: String) async throws -> MachineSoftware {
    var req = Bossanova_V1_ProxyRestartDaemonRequest()
    req.daemonID = id
    let headers = try await signed(ViewerCommand.restartDaemon(req), for: .machine(id))
    return MachineSoftware(try software(await client.proxyRestartDaemon(request: req, headers: headers)).software)
  }
}

extension CloudBackend {
  /// A computer, or a Bossanova Cloud, from before these calls says it does not have them.
  fileprivate func software<T>(_ response: ResponseMessage<T>) throws -> T {
    if response.error?.code == .unimplemented { throw BackendError.unsupported("Updating a computer") }
    return try call(response)
  }
}

extension MachineSoftware {
  public init(_ s: Bossanova_V1_DaemonSoftware) {
    let state: State
    switch s.state {
    case .current: state = .current
    case .updateAvailable: state = .updateAvailable
    case .updating: state = .updating
    case .restarting: state = .restarting
    case .failed: state = .failed(s.failure)
    case .managedElsewhere: state = .managedElsewhere
    default: state = .unknown
    }
    func number(_ tag: String) -> String { tag.hasPrefix("v") ? String(tag.dropFirst()) : tag }
    self.init(version: number(s.version), latest: number(s.latestVersion), state: state, interruptedRuns: Int(s.interruptedRunCount))
  }
}
