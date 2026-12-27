import BossCore

/// A preview computer's software: an update or a restart is over at the next look.
extension FakeBackend {
  public func software(machineID: String) async throws -> MachineSoftware {
    let isAway = try mutate { w in
      guard w.looksAway > 0, w.software[machineID]?.isBusy == true else { return false }
      w.looksAway -= 1
      if let i = w.machines.firstIndex(where: { $0.id == machineID }) { w.machines[i].isOnline = w.looksAway == 0 }
      return true
    }
    if isAway { throw BackendError(.offline, "The computer is offline") }
    return try mutate { w in
      var s = w.software[machineID] ?? .preview
      let shown = s
      if s.state == .updating { s.version = s.latest }
      if s.isBusy { (s.state, s.interruptedRuns) = (s.version == s.latest ? .current : .updateAvailable, 0) }
      w.software[machineID] = s
      return shown
    }
  }

  public func updateSoftware(machineID: String) async throws -> MachineSoftware { try begin(.updating, machineID) }
  public func restartMachine(id: String) async throws -> MachineSoftware { try begin(.restarting, id) }

  private func begin(_ state: MachineSoftware.State, _ machineID: String) throws -> MachineSoftware {
    try mutate { w in
      var s = w.software[machineID] ?? .preview
      s.state = state
      w.software[machineID] = s
      return s
    }
  }
}

extension MachineSoftware {
  static let preview = MachineSoftware(version: "1.236.0", latest: "1.237.0", state: .updateAvailable, interruptedRuns: 1)
}
