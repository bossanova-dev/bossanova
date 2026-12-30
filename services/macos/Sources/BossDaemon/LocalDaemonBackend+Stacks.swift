import BossClient
import BossCore
import BossProto

/// Stacks and merge orders of this Mac's own bossd, over its socket. It knows no other computer, so
/// moving a session needs the account.
extension LocalDaemonBackend {
  public func changeStack(sessionID: String, _ change: StackChange) async throws {
    var req = Bossanova_V1_UpdateSessionRequest()
    req.id = sessionID
    switch change {
    case .unstack: req.stackOn = .init()
    case .fold: req.fold = .init()
    case .sameCode(let other, let shouldIgnore): req.sameCode = .init(otherSessionID: other, shouldIgnore: shouldIgnore)
    }
    _ = try call(await client.updateSession(request: req, headers: [:]))
  }

  public func mergeOrder(_ place: MergePlace) async throws -> MergeOrderReading {
    var req = Bossanova_V1_GetMergeOrderRequest()
    req.repoID = place.repoID
    let r = try call(await client.getMergeOrder(request: req, headers: [:]))
    return MergeOrderReading(order: MergeOrder(r.order), lastRun: r.hasLastRun ? MergeOrder(r.lastRun) : nil)
  }

  public func startMerging(_ place: MergePlace, _ picks: [MergePick]) async throws {
    var req = Bossanova_V1_RunMergeOrderRequest()
    (req.repoID, req.picks) = (place.repoID, picks.map(Bossanova_V1_MergePick.init))
    _ = try call(await client.runMergeOrder(request: req, headers: [:]))
  }

  public func stopMerging(_ place: MergePlace) async throws {
    var req = Bossanova_V1_RunMergeOrderRequest()
    (req.repoID, req.shouldStop) = (place.repoID, true)
    _ = try call(await client.runMergeOrder(request: req, headers: [:]))
  }
}
