import BossApp
import BossClient
import Dependencies
import Foundation
import Testing

/// Leaving the app and coming back keeps the open session; another account's sessions do not.
@Suite struct ComingBackTests {
  @Test @MainActor func comingBackKeepsTheOpenSession() async throws {
    let router = BackendRouter(FakeBackend.preview())
    try await withDependencies { $0.backend = router } operation: {
      let model = AppModel()
      model.startFollowingBackend()
      try await Task.sleep(for: .milliseconds(50))
      model.selectedSessionID = "s-question"
      router.readAgain()
      try await Task.sleep(for: ResumeSignal.settle * 2)
      #expect(model.selectedSessionID == "s-question")
      router.set(FakeBackend.preview())
      for _ in 0..<200 where model.selectedSessionID != nil { try await Task.sleep(for: .milliseconds(10)) }
      #expect(model.selectedSessionID == nil)
    }
  }
}
