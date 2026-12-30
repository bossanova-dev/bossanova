import BossCore

/// Stacks, merge orders and moves in the preview world.
extension FakeBackend {
  public func changeStack(sessionID: String, _ change: StackChange) async throws {
    switch change {
    case .unstack:
      record("unstack \(sessionID)")
      try mutate { w in
        w.change(sessionID) { ($0.prTargetBranch, $0.stackedOn, $0.sameCode) = ("main", [], nil) }
      }
    case .fold:
      record("fold \(sessionID)")
      try mutate { w in w.sessions.removeAll { $0.splitFromSessionID == sessionID } }
    case .sameCode(let other, let shouldIgnore):
      record("\(shouldIgnore ? "ignore" : "stack on") \(sessionID) \(other)")
      try mutate { w in
        w.change(sessionID) { if shouldIgnore { $0.sameCode = nil } else { $0.sameCode?.state = .stacking } }
      }
    }
  }

  public func mergeOrder(_ place: MergePlace) async throws -> MergeOrderReading {
    try read { w in w.mergeOrders[place.id] ?? MergeOrderReading(order: MergeOrder()) }
  }

  public func startMerging(_ place: MergePlace, _ picks: [MergePick]) async throws {
    record("merge order \(place.id) \(picks.map(\.sessionID).joined(separator: " "))")
    try mutate { w in w.mergeOrders[place.id]?.order.isRunning = true }
  }

  public func stopMerging(_ place: MergePlace) async throws {
    record("stop merging \(place.id)")
    try mutate { w in w.mergeOrders[place.id]?.order.isRunning = false }
  }

  public func moveRefusal(_ session: Session, to machineID: String) async throws -> String? {
    try read { w in w.moveRefusals[session.id] }
  }

  public func move(_ session: Session, to machineID: String) async throws {
    record("move \(session.id) \(machineID)")
    try mutate { w in
      let name = w.machines.first { $0.id == machineID }?.hostname ?? machineID
      w.change(session.id) { $0.move = SessionMove(state: .moving, computerName: name) }
    }
  }
}

extension FakeBackend.World {
  fileprivate mutating func change(_ id: String, _ change: (inout Session) -> Void) {
    if let i = sessions.firstIndex(where: { $0.id == id }) { change(&sessions[i]) }
  }
}
