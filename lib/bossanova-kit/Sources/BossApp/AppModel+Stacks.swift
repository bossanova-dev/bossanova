import BossClient
import BossCore
import Foundation
import Sharing

/// Stacks, the merge order, and moving a session to another computer.
extension AppModel {
  /// Whether a stack or a merge order can be changed from here.
  public var canChangeStacks: Bool { capabilities.contains([.sessionActions, .machineContent]) }

  public func isChangingStack(_ id: String) -> Bool { changingStacks.contains(id) }

  public func changeStack(of s: Session, _ change: StackChange) {
    let backend = router.current
    let said: String? = if case .sameCode(_, false) = change { s.sameCode.map { "It moves onto #\($0.prNumber) as soon as its agent lets it" } } else { nil }
    whileChanging(s.id) {
      try await backend.changeStack(sessionID: s.id, change)
      if let said { self.banner = Banner(text: said, isError: false) }
      await self.refreshSessions()
    }
  }

  public func askMergeStack(_ stack: SessionStack, of s: Session) {
    confirm = Confirmation(title: stack.mergeQuestion, message: stack.mergeDetail, actionTitle: "Merge", isDestructive: false) { [weak self] in
      self?.startMerging(MergePlace(of: s), stack.picks)
    }
  }

  /// Merges `picks`, and says how it ended whichever page is open by then.
  public func startMerging(_ place: MergePlace, _ picks: [MergePick]) {
    let backend = router.current
    whileChanging(place.id) {
      try await backend.startMerging(place, picks)
      Task { await self.followRun(place, on: backend) }
    }
  }

  public func stopMerging(_ place: MergePlace) {
    let backend = router.current
    whileChanging(place.id) { try await backend.stopMerging(place) }
  }

  /// Reads missed in a row, five minutes of them, before nobody is told how a run ended.
  private static let runMisses = 60

  private func followRun(_ place: MergePlace, on backend: any BossBackend) async {
    guard followedRuns.insert(place.id).inserted else { return }
    defer { followedRuns.remove(place.id) }
    var misses = 0
    while misses < Self.runMisses {
      try? await Task.sleep(for: mergeRunPoll)
      guard let now = try? await backend.mergeOrder(place) else {
        misses += 1
        continue
      }
      misses = 0
      guard !now.order.isRunning else { continue }
      if let ended = now.lastRun?.summary {
        var told = Banner(text: ended.text, isError: !ended.isWhole)
        told.isKept = true
        banner = told
      }
      return await refreshSessions()
    }
  }

  /// Starts the move, or says why it could not start.
  public func move(_ s: Session, to machine: Machine) async throws {
    try await router.current.move(s, to: machine.id)
    banner = Banner(text: "Moving to \(machine.hostname)", isError: false)
    await refreshSessions()
  }

  private func whileChanging(_ id: String, _ body: @escaping @MainActor () async throws -> Void) {
    guard changingStacks.insert(id).inserted else { return }
    Task {
      do { try await body() } catch { banner = Banner(text: error.localizedDescription, isError: true) }
      changingStacks.remove(id)
    }
  }
}
