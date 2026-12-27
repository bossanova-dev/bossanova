import BossApp
import BossClient
import BossCore
import Dependencies
import Foundation
import Testing

/// What the person does from Catch up moves its pass on, and an undone send back counts as skipped.
@Suite struct CatchUpPassTests {
  @Test @MainActor func answeringATaskMovesOnToTheNext() async throws {
    var world = FakeBackend.World.preview
    let i = try #require(world.sessions.firstIndex { $0.id == "s-question" })
    let tasks = ["t1", "t2", "t3"].map { HumanTask(id: $0, chatID: "c-q1", title: $0) }
    world.sessions[i].humanTasks = Array(tasks.prefix(2))
    world.sessions[i].attention.humanTaskID = "t1"
    let session = world.sessions[i]
    let fake = FakeBackend(world)
    await withDependencies { $0.backend = BackendRouter(fake) } operation: {
      let model = AppModel()
      model.beginCatchUp(session.needs.map(\.id) + ["s-question/t3"])
      model[draft: .task("t1")] = "Pro"
      #expect(await model.closeTask(tasks[0], of: session, answer: "Pro"))
      #expect(model.catchUp?.currentID == "s-question/t2" && model[draft: .task("t1")].isEmpty)
      #expect(await model.closeTask(tasks[1], of: session, answer: nil))
      // One closed elsewhere is not counted as answered here.
      #expect(await model.closeTask(tasks[2], of: session, answer: "Free"))
      #expect(model.catchUp?.summary == "1 answered, 1 dismissed, 1 settled elsewhere.")
      #expect(fake.calls.filter { $0.contains("task") } == ["answer task t1 Pro", "dismiss task t2", "answer task t3 Free"])
    }
  }

  /// @human-tasks.AC544101
  @Test @MainActor func aTaskHandedToAMemberIsTheirsToAnswer() async throws {
    var world = FakeBackend.World.preview
    world.askTasks(of: "s-question")
    let fake = FakeBackend(world)
    let session = try #require(world.sessions.first { $0.id == "s-question" })
    await withDependencies { $0.backend = BackendRouter(fake) } operation: {
      let model = AppModel()
      model.beginCatchUp(session.needs.map(\.id))
      let takers = await model.taskTakers(in: world.organizations.first { $0.id == session.organizationID })
      #expect(takers.map(\.displayName) == ["Dana Whitlock", "Sam Ortiz"])
      #expect(await model.assignTask(session.humanTasks[0], of: session, to: takers[1]))
      #expect(model.catchUp?.currentID == "s-question/task-pay")
    }
    var now = try #require(fake.world.sessions.first { $0.id == "s-question" })
    #expect(now.needs.map(\.id) == ["s-question/task-pay"] && now.waitingLine(now.humanTasks[0]) == "Waiting for Sam Ortiz")
    now.callerUserID = "u2"
    #expect(now.needs.count == 2)
  }

  @Test @MainActor func answeringMergingAndSendingBackMoveThePassOn() async throws {
    let fake = FakeBackend.preview()
    let router = BackendRouter(fake)
    try await withDependencies { $0.backend = router } operation: {
      let model = AppModel()
      model.sendBackHold = .seconds(60)
      model.mergedShown = .milliseconds(20)
      model.catchUp = CatchUp(ids: ["s-question", "s-fix", "s-merge"])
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
