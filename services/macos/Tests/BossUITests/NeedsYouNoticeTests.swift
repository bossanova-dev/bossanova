import BossClient
import BossCore
import Dependencies
import Foundation
import Sharing
import Testing

@testable import BossApp
@testable import BossUI

@MainActor
@Suite(.serialized) struct NeedsYouNoticeTests {
  @MainActor
  final class Posted { var notices: [NeedsYouNotice] = [] }

  func open(
    _ change: (inout FakeBackend.World) -> Void = { _ in },
    _ body: (NeedsYouNotifier, FakeBackend, Posted) async throws -> Void
  ) async throws {
    var world = FakeBackend.World.preview
    for i in world.sessions.indices {
      world.sessions[i].attention.actions = ["s-merge": [.merge], "s-question": [.answer]][world.sessions[i].id] ?? []
    }
    change(&world)
    let fake = FakeBackend(world)
    try await withDependencies {
      $0.backend = BackendRouter(fake)
      $0.date = .constant(FakeBackend.previewNow)
    } operation: {
      let model = AppModel(preferences: UserDefaults(suiteName: "notice-\(UUID().uuidString)")!)
      let posted = Posted()
      let notifier = NeedsYouNotifier(model: model, questionWait: .milliseconds(200)) { posted.notices.append($0) }
      for _ in 0..<160 where notifier.list.sessions != world.sessions { try await Task.sleep(for: .milliseconds(25)) }
      try await body(notifier, fake, posted)
    }
  }

  func session(_ id: String, _ fake: FakeBackend) throws -> Session { try #require(fake.world.sessions.first { $0.id == id }) }

  @Test func aQuestionIsAnsweredFromItsNotification() async throws {
    try await open { notifier, fake, posted in
      let notice = await notifier.notice(about: try session("s-question", fake))
      guard case .answers(let words, _, _) = notice.offer else { return #expect(Bool(false), "offers no answers") }
      #expect(notice.body == "Which retry policy should deliveries use?" && words.actions.count == 3)

      await notifier.act("option:1", reply: nil, info: notice.userInfo)
      #expect(fake.calls.contains("answer c-q1 q-1 1"))
      #expect(notifier.model.selectedSessionID == nil && posted.notices.isEmpty, "the app stays where it was")
    }
  }

  @Test func aCommandTooLongToReadThereIsApprovedInTheApp() async throws {
    let ask = { (command: String) in
      ChatQuestion(id: "p", title: "Bash command", text: "Allow?", options: ["Yes", "No"], kind: "permission", detail: command)
    }
    for (command, isOffered) in [("ls", true), (String(repeating: "a", count: 200), false), ("ls\nrm -r x", false)] {
      try await open({ $0.transcripts["c-q1"]?.messages.append(ChatMessage(id: 9, role: .assistant, text: "", question: ask(command))) }) { notifier, fake, _ in
        let notice = await notifier.notice(about: try session("s-question", fake))
        #expect((notice.offer != .nothing) == isOffered)
      }
    }
  }

  @Test func aMergeAsksInTheAppAndNotNowDoesNotOpenIt() async throws {
    try await open { notifier, fake, _ in
      let notice = await notifier.notice(about: try session("s-merge", fake))
      #expect(notice.offer == .merge)

      await notifier.act(NeedsYouNotice.notNowAction, reply: nil, info: notice.userInfo)
      #expect(fake.calls.contains("snooze s-merge") && notifier.model.selectedSessionID == nil)

      await notifier.act(NeedsYouNotice.mergeAction, reply: nil, info: notice.userInfo)
      #expect(notifier.model.selectedSessionID == "s-merge" && notifier.model.confirm?.actionTitle == "Merge")
      #expect(!fake.calls.contains { $0.hasPrefix("merge") })
    }
  }

  @Test func eachNewTaskIsANoticeOfItsOwn() async throws {
    try await open { notifier, fake, posted in
      notifier.model.notifyWhenNeeded = true
      notifier.update(fake.world.sessions)
      var sessions = fake.world.sessions
      let at = try #require(sessions.firstIndex { $0.id == "s-question" })
      sessions[at].humanTasks += [HumanTask(id: "new-1", chatID: "c-q1", title: "Which plan?"), HumanTask(id: "new-2", chatID: "c-q1", title: "Which color?")]
      notifier.update(sessions)
      notifier.update(sessions)
      for _ in 0..<80 where posted.notices.count < 2 { try await Task.sleep(for: .milliseconds(25)) }
      #expect(posted.notices.map(\.body).sorted() == ["Which color?", "Which plan?"])
      #expect(posted.notices.allSatisfy { $0.sessionID == "s-question" && $0.offer == .nothing && !$0.taskID.isEmpty })
    }
  }
}
