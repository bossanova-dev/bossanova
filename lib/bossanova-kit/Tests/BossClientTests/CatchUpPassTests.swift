import BossApp
import BossClient
import BossCore
import Dependencies
import Foundation
import Testing

/// What the person does from Catch up moves its pass on, and an undone send back counts as skipped.
@Suite struct CatchUpPassTests {
  @Test @MainActor func answeringMergingAndSendingBackMoveThePassOn() async throws {
    let fake = FakeBackend.preview()
    let router = BackendRouter(fake)
    try await withDependencies { $0.backend = router } operation: {
      let model = AppModel()
      model.sendBackHold = .seconds(60)
      model.mergedShown = .milliseconds(20)
      model.catchUp = CatchUp(sessionIDs: ["s-question", "s-fix", "s-merge"])
      func session(_ id: String) throws -> Session { try #require(fake.world.sessions.first { $0.id == id }) }
      let question = try #require(fake.world.transcripts["c-q1"]?.lastQuestion)

      #expect(await model.submit(.option(2), to: question, session: try session("s-question"), chatID: "c-q1"))
      #expect(model.catchUp?.currentID == "s-fix")

      model.sendBack(try session("s-fix"), note: "Look at the PTY")
      #expect(model.catchUp?.currentID == "s-merge")
      model.banner?.undo?()
      #expect(model.catchUp?.outcomes["s-fix"] == .skipped)

      // Opening a session hides the pass, and closing it brings the pass back.
      model.selectedSessionID = "s-merge"
      #expect(!model.isCatchUpShown)
      model.selectedSessionID = nil
      #expect(model.isCatchUpShown)

      model.merge(MergeRequest(try session("s-merge")))
      for _ in 0..<200 where model.catchUp?.isDone == false { try await Task.sleep(for: .milliseconds(10)) }
      #expect(model.catchUp?.outcomes["s-merge"] == .merged)
    }
  }
}
