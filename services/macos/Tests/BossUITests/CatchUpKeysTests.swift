import AppKit
import BossClient
import BossCore
import Dependencies
import Sharing
import SwiftUI
import Testing

@testable import BossApp
@testable import BossUI

extension KeyboardFocusTests {
  /// Catch up is worked from the keyboard, so a key does what its button says and nothing else.
  @MainActor
  @Suite struct CatchUpKeysTests {
    /// SwiftUI draws the next card outside the test's task, where a new read would find the empty
    /// test backend, so the panel is given the list this test opened.
    struct Host: View {
      let model: AppModel
      let sessions: SharedReader<SessionList>
      let keys: CardKeys

      var body: some View {
        if let pass = model.catchUp { CatchUpPanel(pass: pass, model: model, list: sessions, keys: keys) }
      }
    }

    /// SwiftUI may also draw a card again outside the test's task, and its reads then go through
    /// another router with readers of its own. That one is given the test's backend too, and the
    /// card's reads are open on it before the card shows, so a redraw changes nothing on it.
    @MainActor
    struct Redraws {
      let router: BackendRouter
      let transcript: SharedReader<Transcript>
      let chats: SharedReader<ChatList>

      static func open(on fake: FakeBackend, showing expected: Transcript) async throws -> Redraws {
        // A detached task has none of the test's task-local values, as SwiftUI's own redraws.
        let redraws = await Task.detached { @MainActor in
          @Dependency(\.backend) var router
          router.set(fake)
          return Redraws(
            router: router, transcript: SharedReader(.transcript("s-question", "c-q1")), chats: SharedReader(.chats("s-question")))
        }.value
        for _ in 0..<160 where redraws.transcript.wrappedValue.messages != expected.messages || redraws.chats.wrappedValue.chats.isEmpty {
          try await Task.sleep(for: .milliseconds(25))
        }
        return redraws
      }

      func close() { router.set(FakeBackend()) }
    }

    @MainActor
    struct Page {
      let model: AppModel
      let fake: FakeBackend
      let window: NSWindow
      let keys: CardKeys

      func press(_ character: String, _ code: UInt16 = 0) {
        let event = NSEvent.keyEvent(
          with: .keyDown, location: .zero, modifierFlags: [], timestamp: 0, windowNumber: window.windowNumber, context: nil,
          characters: character, charactersIgnoringModifiers: character, isARepeat: false, keyCode: code)!
        _ = window.contentView.flatMap(Self.ear)?.hears(event)
      }

      static func ear(in view: NSView) -> TakesKeys.Ear? {
        view as? TakesKeys.Ear ?? view.subviews.lazy.compactMap(ear).first
      }

      func until(_ done: () -> Bool) async throws -> Bool {
        for _ in 0..<160 where !done() { try await Task.sleep(for: .milliseconds(25)) }
        return done()
      }
    }

    func begin(
      _ ids: [String], tasks: [HumanTask] = [], isAnswer: Bool = false, change: (inout FakeBackend.World) -> Void = { _ in }, _ body: (Page) async throws -> Void
    ) async throws {
      var world = FakeBackend.World.preview
      for i in world.sessions.indices {
        world.sessions[i].attention.actions = ["s-merge": [.merge], "s-question": [.answer]][world.sessions[i].id] ?? []
      }
      if let i = world.sessions.firstIndex(where: { $0.id == "s-question" }), let first = tasks.first {
        world.sessions[i].humanTasks = tasks
        world.sessions[i].attention.humanTaskID = first.id
      }
      change(&world)
      let fake = FakeBackend(world)
      try await withDependencies {
        $0.backend = BackendRouter(fake)
        $0.date = .constant(FakeBackend.previewNow)
      } operation: {
        let model = AppModel(preferences: UserDefaults(suiteName: "catch-\(UUID().uuidString)")!)
        model.mergedShown = .milliseconds(100)
        let sessions = SharedReader(.sessions)
        let transcript = SharedReader(.transcript("s-question", "c-q1"))
        let chats = SharedReader(.chats("s-question"))
        for _ in 0..<160 where sessions.wrappedValue.sessions != world.sessions || transcript.wrappedValue.messages != world.transcripts["c-q1"]?.messages || chats.wrappedValue.chats.isEmpty {
          try await Task.sleep(for: .milliseconds(25))
        }
        let redraws = try await Redraws.open(on: fake, showing: transcript.wrappedValue)
        defer { redraws.close() }
        let window = OffscreenWindow(width: 1100, height: 800)
        let keys = CardKeys()
        if isAnswer { model.catchUp = CatchUp(ids: ids, isAnswer: true) } else { model.beginCatchUp(ids) }
        window.contentView = NSHostingView(rootView: Host(model: model, sessions: sessions, keys: keys))
        window.orderFront(nil)
        defer {
          window.contentView = nil
          window.close()
        }
        window.contentView?.layoutSubtreeIfNeeded()
        let page = Page(model: model, fake: fake, window: window, keys: keys)
        let isUp = try await page.until { window.contentView.flatMap(Page.ear) != nil && !keys.actions.isEmpty }
        try #require(isUp)
        try await body(page)
        withExtendedLifetime((sessions, transcript, chats)) {}
      }
    }

    @Test func aMergeAsksInTheCardAndEscapeKeepsIt() async throws {
      try await begin(["s-merge", "s-fix"]) { page in
        func merged() -> Bool { page.fake.calls.contains { $0.hasPrefix("merge") } }
        page.press("m")
        try await Task.sleep(for: .milliseconds(100))
        page.press("\u{1b}", 53)
        try await Task.sleep(for: .milliseconds(100))
        #expect(!merged() && page.model.catchUp?.currentID == "s-merge", "Esc answers the card, not the pass")

        page.press("m")
        try await Task.sleep(for: .milliseconds(100))
        page.press("\r", 36)
        let isNext = try await page.until { page.model.catchUp?.currentID == "s-fix" }
        #expect(isNext && merged())
        #expect(page.model.catchUp?.outcomes["s-merge"] == .merged)
      }
    }

    @Test("a number answers a task, and Return begins an answer in words @human-tasks.AC543102")
    func aNumberAnswersATask() async throws {
      let tasks = [
        HumanTask(id: "t1", chatID: "c-q1", title: "Which plan?", body: "Both are **live**.", options: ["Pro", "Free"]),
        HumanTask(id: "t2", chatID: "c-q1", title: "Pay once with a real card"),
      ]
      try await begin(["s-question/t1", "s-question/t2"], tasks: tasks) { page in
        page.press("2")
        let isNext = try await page.until { page.model.catchUp?.currentID == "s-question/t2" }
        #expect(isNext && page.fake.calls.contains("answer task t1 Free"))

        try await Task.sleep(for: .milliseconds(400))
        page.press("\r", 36)
        let isTyping = try await page.until { AppModel.isTextEntry(page.window.firstResponder) }
        #expect(isTyping)
      }
    }

    @Test("One session's answer closes by itself with a line, and has nothing to skip to @human-tasks.AC555302")
    func oneAnswerClosesByItself() async throws {
      try await begin(["s-question"], isAnswer: true) { page in
        page.press("j")
        #expect(page.model.catchUp?.currentID == "s-question")
        page.press("1")
        let isOver = try await page.until { page.model.catchUp == nil }
        #expect(isOver && page.model.banner?.text == "Answer sent")
      }
    }

    @Test("A question asked in plain words is answered on its card @human-tasks.AC555302")
    func aQuestionInWordsIsAnsweredOnItsCard() async throws {
      func ask(_ w: inout FakeBackend.World) {
        w.transcripts["c-q1"] = Transcript(messages: [ChatMessage(id: 1, role: .assistant, text: "Both work.\n\nWhich one first?")], exists: true)
      }
      try await begin(["s-question"], isAnswer: true, change: ask) { page in
        let isTyping = try await page.until { AppModel.isTextEntry(page.window.firstResponder) }
        try #require(isTyping, "with nothing to pick, the field is ready to type in")
        let editor = try #require(page.window.firstResponder as? NSTextView)
        editor.insertText("The small one", replacementRange: editor.selectedRange())
        ChatListKeysTests.key(36, "\r", in: page.window)
        let isOver = try await page.until { page.model.catchUp == nil }
        #expect(isOver && page.fake.calls.contains { $0.hasPrefix("send ") && $0.contains("The small one") })
      }
    }

    @Test func aNumberAnswersAndSkippingLeadsToTheEnd() async throws {
      try await begin(["s-question", "s-fix"]) { page in
        page.press("1")
        let isNext = try await page.until { page.model.catchUp?.currentID == "s-fix" }
        #expect(isNext && page.model.catchUp?.outcomes["s-question"] == .answered)

        try await Task.sleep(for: .milliseconds(400))
        page.press("j")
        #expect(page.model.catchUp?.isDone == true)
        try await Task.sleep(for: .milliseconds(100))
        page.press("k", 40)
        #expect(page.model.catchUp?.currentID == "s-fix")
        page.press("\u{1b}", 53)
        #expect(page.model.catchUp == nil)
      }
    }
  }
}
