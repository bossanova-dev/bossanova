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

  @Test("An answer over the longest one goes whole, as a message @chat.AC569702") @MainActor func aVeryLongAnswerIsNotCut() async throws {
    var world = FakeBackend.World.preview
    let i = try #require(world.sessions.firstIndex { $0.id == "s-question" })
    let task = HumanTask(id: "t1", chatID: "c-q1", title: "What does the log say?")
    world.sessions[i].humanTasks = [task]
    let session = world.sessions[i]
    let fake = FakeBackend(world)
    let log = String(repeating: "refreshing state\n", count: 600)
    await withDependencies { $0.backend = BackendRouter(fake) } operation: {
      let model = AppModel()
      model[draft: .task("t1")] = log
      fake.update { $0.sendOutcome = .unconfirmed }
      #expect(await !model.closeTask(task, of: session, answer: log), "nobody knows whether the agent has it")
      #expect(model[draft: .task("t1")] == log && model.banner?.text == SendOutcome.unconfirmedText)
      fake.update {
        $0.sendOutcome = .delivered
        $0.closeTaskError = BackendError(.failed, "the task could not be closed")
      }
      #expect(await !model.closeTask(task, of: session, answer: log))
      #expect(model[draft: .task("t1")] == log)
      fake.update { $0.closeTaskError = nil }
      #expect(await model.closeTask(task, of: session, answer: log))
      #expect(fake.calls.filter { $0.contains(log) }.count == 2, "once unconfirmed and once delivered, never again")
      let closing = "answer task t1 \(HumanTask.sentAsMessage)"
      #expect(fake.calls.filter { $0.contains("task") } == [closing, closing])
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

  /// The review said already what is wrong, so nobody is asked, and the agent still gets a note: the
  /// daemon refuses an empty one.
  @Test("Send to repair asks nothing and says what to do @sessions.AC567202") @MainActor
  func sendToRepairAsksNothing() async throws {
    let fake = FakeBackend.preview()
    try await withDependencies { $0.backend = BackendRouter(fake) } operation: {
      let model = AppModel()
      model.sendBackHold = .milliseconds(1)
      let fix = try #require(fake.world.sessions.first { $0.id == "s-fix" })
      let number = try #require(fix.prNumber)
      model.perform(.sendToRepair, on: fix)
      #expect(model.sendBackSession == nil)
      for _ in 0..<200 where !fake.calls.contains(where: { $0.hasPrefix("sendBack ") }) { try await Task.sleep(for: .milliseconds(10)) }
      #expect(fake.calls.contains("sendBack s-fix Sent back from review: address what verify flagged on #\(number), push, and rerun the gates."))
    }
  }

  /// A second press while the first is held would queue a second send-back, and Undo would call off
  /// only that one.
  @Test @MainActor
  func aHeldSendBackTakesNoSecondPress() async throws {
    let fake = FakeBackend.preview()
    try await withDependencies { $0.backend = BackendRouter(fake) } operation: {
      let model = AppModel()
      model.sendBackHold = .seconds(60)
      let fix = try #require(fake.world.sessions.first { $0.id == "s-fix" })
      model.perform(.sendToRepair, on: fix)
      let first = try #require(model.banner)
      #expect(!model.canPerform(.sendToRepair, on: fix))
      model.sendBack(fix, note: "And the migration")
      #expect(model.banner == first)
      // Undo frees it at once.
      first.undo?()
      #expect(model.canPerform(.sendToRepair, on: fix))
      model.sendBackHold = .milliseconds(1)
      model.perform(.sendToRepair, on: fix)
      for _ in 0..<200 where !model.canPerform(.sendToRepair, on: fix) { try await Task.sleep(for: .milliseconds(10)) }
      #expect(model.canPerform(.sendToRepair, on: fix))
      #expect(fake.calls.filter { $0.hasPrefix("sendBack ") }.count == 1)

      // Send back… is off the menus too, while a send from anywhere is held.
      let merge = try #require(fake.world.sessions.first { $0.id == "s-merge" })
      #expect(model.applies(.sendback, to: merge))
      model.sendBackHold = .seconds(60)
      model.sendBack(merge, note: "Rename it first")
      #expect(!model.applies(.sendback, to: merge))
      model.banner?.undo?()
      #expect(model.applies(.sendback, to: merge))
    }
  }

  @Test("Mark ready takes the draft out of draft once, however often it is pressed @sessions.AC568004") @MainActor
  func markReadyMarksOnce() async throws {
    let fake = FakeBackend.preview()
    try await withDependencies { $0.backend = BackendRouter(fake) } operation: {
      let model = AppModel()
      let fix = try #require(fake.world.sessions.first { $0.id == "s-fix" })
      let number = try #require(fix.prNumber)
      model.perform(.markReady, on: fix)
      #expect(!model.canPerform(.markReady, on: fix))
      model.perform(.markReady, on: fix)
      for _ in 0..<200 where model.banner == nil { try await Task.sleep(for: .milliseconds(10)) }
      #expect(model.banner?.text == "#\(number) is ready for review")
      #expect(fake.calls.filter { $0.hasPrefix("markReady ") } == ["markReady s-fix"])
    }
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
