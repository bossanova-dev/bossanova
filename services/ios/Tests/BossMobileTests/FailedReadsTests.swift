import BossApp
import BossClient
import Testing

@testable import BossMobile

/// What could not be read is never called missing or empty.
@MainActor
@Suite struct FailedReadsTests {
  let offline = BackendError(.offline, "Bossanova Cloud is unreachable")

  @Test("only a session that does not exist is called missing @sessions.AC547001") func onlyAMissingSessionIsCalledMissing() {
    let model = AppModel()
    #expect(!SessionMissing(error: offline, model: model).isGone)
    #expect(SessionMissing(error: BackendError(.notFound, "gone"), model: model).isGone)
  }

  @Test("a list says it is empty only once it was read @sessions.AC547001") func aListIsEmptyOnlyOnceRead() {
    #expect(NoRowsReason(isEmpty: true, isLoading: false, error: offline) == .unread("Bossanova Cloud is unreachable"))
    #expect(NoRowsReason(isEmpty: true, isLoading: true, error: nil) == .loading)
    #expect(NoRowsReason(isEmpty: true, isLoading: false, error: nil) == NoRowsReason.none)
    // A search that hides every row read earlier.
    #expect(NoRowsReason(isEmpty: false, isLoading: false, error: offline) == NoRowsReason.none)
  }
}
