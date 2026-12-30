import BossCore
import BossProto
import Connect
import Foundation

/// Stacks, the merge order, and moving a session to another of the person's computers.
public protocol StackBackend: Sendable {
  func changeStack(sessionID: String, _ change: StackChange) async throws
  func mergeOrder(_ place: MergePlace) async throws -> MergeOrderReading
  /// Merges `picks` in their order, one after the other. The run goes on in the daemon.
  func startMerging(_ place: MergePlace, _ picks: [MergePick]) async throws
  /// Ends the run after the merge it is making.
  func stopMerging(_ place: MergePlace) async throws
  /// Why `session` can't move to a computer, or nil when it can.
  func moveRefusal(_ session: Session, to machineID: String) async throws -> String?
  /// Starts the move, which goes on by itself between the two computers.
  func move(_ session: Session, to machineID: String) async throws
}

extension StackBackend {
  public func changeStack(sessionID: String, _ change: StackChange) async throws { throw BackendError.unsupported("Stacks") }
  public func mergeOrder(_ place: MergePlace) async throws -> MergeOrderReading { throw BackendError.unsupported("The merge order") }
  public func startMerging(_ place: MergePlace, _ picks: [MergePick]) async throws { throw BackendError.unsupported("The merge order") }
  public func stopMerging(_ place: MergePlace) async throws { throw BackendError.unsupported("The merge order") }
  public func moveRefusal(_ session: Session, to machineID: String) async throws -> String? {
    throw BackendError.unsupported("Moving a session")
  }
  public func move(_ session: Session, to machineID: String) async throws { throw BackendError.unsupported("Moving a session") }
}

extension CloudBackend {
  public func changeStack(sessionID: String, _ change: StackChange) async throws {
    var req = Bossanova_V1_ProxyUpdateSessionRequest()
    req.id = sessionID
    switch change {
    case .unstack: req.stackOnPrNumber = 0
    case .fold: req.shouldFold = true
    case .sameCode(let other, let shouldIgnore): req.sameCode = .init(otherSessionID: other, shouldIgnore: shouldIgnore)
    }
    let headers = try await signed(ViewerCommand.updateSession(req), for: .session(sessionID))
    _ = try call(await client.proxyUpdateSession(request: req, headers: headers))
  }

  public func mergeOrder(_ place: MergePlace) async throws -> MergeOrderReading {
    var req = Bossanova_V1_ProxyGetMergeOrderRequest()
    (req.daemonID, req.repoID) = (place.machineID, place.repoID)
    let r = try call(await client.proxyGetMergeOrder(request: req, headers: [:]))
    return MergeOrderReading(order: MergeOrder(r.order), lastRun: r.hasLastRun ? MergeOrder(r.lastRun) : nil)
  }

  public func startMerging(_ place: MergePlace, _ picks: [MergePick]) async throws {
    try await runMergeOrder(place) { $0.picks = picks.map(Bossanova_V1_MergePick.init) }
  }

  public func stopMerging(_ place: MergePlace) async throws { try await runMergeOrder(place) { $0.shouldStop = true } }

  private func runMergeOrder(_ place: MergePlace, _ fill: (inout Bossanova_V1_ProxyRunMergeOrderRequest) -> Void) async throws {
    var req = Bossanova_V1_ProxyRunMergeOrderRequest()
    (req.daemonID, req.repoID) = (place.machineID, place.repoID)
    fill(&req)
    let headers = try await signed(ViewerCommand.runMergeOrder(req), for: .machine(place.machineID))
    _ = try call(await client.proxyRunMergeOrder(request: req, headers: headers))
  }

  public func moveRefusal(_ session: Session, to machineID: String) async throws -> String? {
    var req = Bossanova_V1_ProxyCheckSessionMovesRequest()
    (req.daemonID, req.targetDaemonID, req.sessionIds) = (session.daemonID, machineID, [session.id])
    let response = await client.proxyCheckSessionMoves(request: req, headers: [:])
    if response.error?.code == .unimplemented {
      return "Update Bossanova on both computers to move sessions between them."
    }
    let refusal = try call(response).checks.first?.refusal ?? ""
    return refusal.isEmpty ? nil : refusal
  }

  public func move(_ session: Session, to machineID: String) async throws {
    var req = Bossanova_V1_TransferSessionRequest()
    (req.sessionID, req.sourceDaemonID, req.targetDaemonID) = (session.id, session.daemonID, machineID)
    let headers = try await signed(ViewerCommand.transferSession(req), for: .machine(session.daemonID))
    _ = try call(await client.transferSession(request: req, headers: headers))
  }
}

extension Bossanova_V1_SameCodeRequest {
  public init(otherSessionID: String, shouldIgnore: Bool) {
    self.init()
    (self.otherSessionID, self.shouldIgnore) = (otherSessionID, shouldIgnore)
  }
}

extension Bossanova_V1_MergePick {
  public init(_ pick: MergePick) {
    self.init()
    (sessionID, expectedHeadSha) = (pick.sessionID, pick.headSHA)
  }
}

extension MergeOrder {
  public init(_ p: Bossanova_V1_MergeOrder) { self.init(groups: p.groups.map(Group.init), isRunning: p.isRunning) }
}

extension MergeOrder.Group {
  init(_ p: Bossanova_V1_MergeOrderGroup) {
    let kind: Kind
    switch p.kind {
    case .independent: kind = .independent
    case .stack: kind = .stack
    case .overlapping: kind = .overlapping
    default: kind = .unspecified
    }
    self.init(kind: kind, items: p.items.map(MergeOrder.Item.init))
  }
}

extension MergeOrder.Item {
  init(_ p: Bossanova_V1_MergeOrderItem) {
    let state: State
    switch p.state {
    case .waiting: state = .waiting
    case .merging: state = .merging
    case .merged: state = .merged
    case .skipped: state = .skipped(SkipReason(p.skipReason))
    default: state = .none
    }
    self.init(
      sessionID: p.sessionID, prNumber: Int(p.prNumber), headSHA: p.headSha, needsPR: Int(p.needsPrNumber),
      rebaseAfter: p.rebaseAfterPrNumbers.map(Int.init), state: state)
  }
}

extension MergeOrder.Item.SkipReason {
  init(_ p: Bossanova_V1_MergeSkipReason) {
    switch p {
    case .failed: self = .failed
    case .needsPerson: self = .needsPerson
    case .needsSkipped: self = .needsSkipped
    case .closed: self = .closed
    case .timedOut: self = .timedOut
    case .refused: self = .refused
    case .stopped: self = .stopped
    default: self = .unspecified
    }
  }
}
