import BossApp
import BossClient
import BossCore
import Dependencies
import Foundation
import Testing

@testable import BossMobile

@MainActor
private final class Wrist: WatchBridge.Watch {
  var hasApp = true
  var shown: [WatchState] = []
  func show(_ state: WatchState, isUrgent: Bool) { shown.append(state) }
}

@MainActor
private func withBridge(_ backend: FakeBackend = .preview(), _ body: (WatchBridge, FakeBackend, Wrist) async throws -> Void) async rethrows {
  try await withDependencies {
    $0.backend = BackendRouter(backend)
  } operation: {
    let wrist = Wrist()
    try await body(WatchBridge(model: AppModel(), watch: wrist, isSignedIn: { true }, warn: { _, _, _, _ in }), backend, wrist)
  }
}

extension WatchReply {
  fileprivate func item(_ id: String) throws -> WatchItem { try #require(state?.item(id)) }
}

@Test("the watch lists what needs the person @chat.AC546001") @MainActor func theWatchSeesWhatNeedsThePerson() async throws {
  try await withBridge { bridge, _, wrist in
    let reply = await bridge.handle(WatchRequest(.refresh))
    let question = try reply.item("s-question")
    #expect(question.text == "Which retry policy should deliveries use?")
    #expect(question.choices.count == 3)
    #expect(question.agent == "Claude")
    #expect(try reply.item("s-working").text == "Wiring WatchChats through the unix-socket transport.")
    #expect(reply.state?.needsCount == 4 && reply.state?.workingCount == 2)
    #expect(wrist.shown == [reply.state])
  }
}

@Test("a choice on the watch answers once @chat.AC546001") @MainActor func aChoiceOnTheWatchAnswersTheQuestionOnce() async throws {
  try await withBridge { bridge, backend, _ in
    let question = try await bridge.handle(WatchRequest(.refresh)).item("s-question")
    let request = WatchRequest(.answer(question, .choice(1)))
    #expect(await bridge.handle(request).result == .done)
    #expect(await bridge.handle(request).result == .done)
    #expect(backend.calls.filter { $0.hasPrefix("answer") }.count == 1)
  }
}

@Test("an answer to a question that changed is not sent @chat.AC546002") @MainActor func anAnswerToAQuestionThatChangedIsNotSent() async throws {
  try await withBridge { bridge, backend, _ in
    let question = try await bridge.handle(WatchRequest(.refresh)).item("s-question")
    backend.update { w in
      let last = w.transcripts["c-q1"]!.messages.count - 1
      w.transcripts["c-q1"]!.messages[last].question = ChatQuestion(id: "q-2", text: "Delete the old deliveries?", options: ["Yes", "No"])
    }
    #expect(await bridge.handle(WatchRequest(.answer(question, .choice(0)))).result == .movedOn)
    #expect(!backend.calls.contains { $0.hasPrefix("answer") })
  }
}

@Test @MainActor func wordsGoToTheSessionsChat() async throws {
  try await withBridge { bridge, backend, _ in
    let working = try await bridge.handle(WatchRequest(.refresh)).item("s-working")
    #expect(await bridge.handle(WatchRequest(.answer(working, .words("Add a test too")))).result == .done)
    #expect(backend.calls.contains("send c-w1 Add a test too"))
  }
}

@Test("a merge goes only at the commit the watch showed @chat.AC546002") @MainActor func aMergeGoesOnlyAtTheCommitTheWatchShowed() async throws {
  try await withBridge { bridge, backend, _ in
    backend.update { w in
      let i = w.sessions.firstIndex { $0.id == "s-merge" }!
      w.sessions[i].prHeadSHA = "abc"
      w.sessions[i].attention.actions = [.merge]
    }
    let ready = try await bridge.handle(WatchRequest(.refresh)).item("s-merge")
    backend.update { w in w.sessions[w.sessions.firstIndex { $0.id == "s-merge" }!].prHeadSHA = "def" }
    #expect(await bridge.handle(WatchRequest(.answer(ready, .merge))).result == .movedOn)
    backend.update { w in w.sessions[w.sessions.firstIndex { $0.id == "s-merge" }!].prHeadSHA = "abc" }
    #expect(await bridge.handle(WatchRequest(.answer(ready, .merge))).result == .done)
    #expect(backend.calls.filter { $0.hasPrefix("merge") } == ["merge s-merge abc"])
  }
}

@Test @MainActor func aTaskIsAnsweredOrDismissedFromTheWatch() async throws {
  try await withBridge { bridge, backend, _ in
    backend.update { $0.askTasks(of: "s-question") }
    let tasks = try #require(await bridge.handle(WatchRequest(.refresh)).state).needs.filter { $0.sessionID == "s-question" }
    #expect(tasks.map(\.taskID) == ["task-plan", "task-pay"])
    #expect(await bridge.handle(WatchRequest(.answer(tasks[0], .choice(1)))).result == .done)
    #expect(await bridge.handle(WatchRequest(.answer(tasks[0], .choice(0)))).result == .movedOn)
    #expect(await bridge.handle(WatchRequest(.answer(tasks[1], .merge))).result == .movedOn)
    #expect(await bridge.handle(WatchRequest(.answer(tasks[1], .dismiss))).result == .done)
    #expect(backend.calls.filter { $0.contains("task") } == ["answer task task-plan Free", "dismiss task task-pay"])
    #expect(!backend.calls.contains { $0.hasPrefix("merge") || $0.hasPrefix("send") })
  }
}

@Test @MainActor func signingOutEmptiesTheWatch() async {
  await withBridge { bridge, _, wrist in
    _ = await bridge.handle(WatchRequest(.refresh))
    bridge.signedOut()
    #expect(wrist.shown.last?.isSignedIn == false)
    #expect(wrist.shown.last?.needs.isEmpty == true)
  }
}
