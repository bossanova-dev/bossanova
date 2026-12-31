import AppKit
import BossClient
import BossCore
import SwiftUI
import Testing

@testable import BossApp
@testable import BossUI

extension KeyboardFocusTests {
  /// What is typed in a chat's own reply box answers what the chat asked the person for.
  @MainActor
  @Suite struct AnswerFromReplyBoxTests {
    /// The chat asked two tasks and stopped, with no prompt of its agent's own.
    static var world: FakeBackend.World {
      var w = FakeBackend.World.preview
      w.askTasks(of: "s-question")
      let asking = w.sessions.first { $0.id == "s-question" }?.attention.targetChatID
      w.chats["s-question"]?.removeAll { $0.id != asking }
      w.chats["s-question"]?[0].status = .idle
      w.transcripts[asking ?? ""]?.messages.removeAll { $0.question != nil }
      return w
    }

    /// Types `words` in the reply box, which is under the task's own field, and presses Return.
    func send(_ words: String, isAnswer: Bool = true) async throws -> [String] {
      var calls: [String] = []
      try await SessionPageHost.open("s-question", width: 1100, world: Self.world, { s, m in ChatsView(session: s, model: m) }) { page in
        let focusBox = { _ = page.window.makeFirstResponder(page.window.contentView.flatMap { SessionPageHost.editableFields(in: $0).last }) }
        focusBox()
        let editor = try #require(SessionPageHost.editor(in: page.window))
        editor.insertText(words, replacementRange: editor.selectedRange())
        if !isAnswer {
          #expect(try await page.pressButton("Send as the answer"))
          focusBox()
        }
        ChatListKeysTests.key(36, "\r", in: page.window)
        // A view built after the press sits outside the test's dependency scope.
        page.window.contentView?.layoutSubtreeIfNeeded()
        let isSent = { page.fake.calls.contains { $0.hasPrefix("send ") || $0.hasPrefix("answer ") } }
        for _ in 0..<80 where !isSent() { try await Task.sleep(for: .milliseconds(25)) }
        calls = page.fake.calls.filter { $0.hasPrefix("send ") || $0.hasPrefix("answer ") }
      }
      return calls
    }

    @Test("A typed reply answers the open task @human-tasks.AC553201")
    func aTypedReplyAnswersTheTask() async throws {
      #expect(try await send("Free, please") == ["answer task task-plan Free, please"])
    }

    @Test("With its line off, a reply is an ordinary message @human-tasks.AC553201")
    func withTheLineOffItIsAMessage() async throws {
      let calls = try await send("Also fix the title", isAnswer: false)
      #expect(calls.count == 1)
      #expect(calls.first?.hasPrefix("send ") == true)
    }

    @Test("What another chat asks is one line over the reply box, and a number answers it there @human-tasks.AC555301")
    func anotherChatsQuestionIsAnsweredHere() async throws {
      var w = FakeBackend.World.preview
      w.askTasks(of: "s-question")
      let sent = try await openLine(w) { page in press("2", 19, in: page.window) }
      #expect(sent.calls == ["answer task task-plan Free"])
      #expect(sent.banner == "Sent to boss-build")
    }

    @Test("Typing in the opened card writes the answer, not a message to the chat shown @human-tasks.AC555301")
    func typingGoesToTheCard() async throws {
      var w = FakeBackend.World.preview
      w.askTasks(of: "s-question")
      let sent = try await openLine(w) { page in
        press("h", 4, in: page.window)
        let editor = try #require(SessionPageHost.editor(in: page.window))
        editor.insertText("alf", replacementRange: editor.selectedRange())
        ChatListKeysTests.key(36, "\r", in: page.window)
      }
      #expect(sent.calls == ["answer task task-plan half"])
    }

    @Test("Opening the card takes typing back from the shortcuts Escape began @human-tasks.AC555301 @chat.AC566302")
    func openingTheCardEndsTheShortcuts() async throws {
      var w = FakeBackend.World.preview
      w.askTasks(of: "s-question")
      try await SessionPageHost.open(
        "s-question", width: 1100, world: w, { s, m in ChatsView(session: s, model: m).onAppear { m.selectedChatID = "c-q2" } }
      ) { page in
        try await Task.sleep(for: .milliseconds(400))
        page.model.hasLeftReply = true
        #expect(try await page.pressButton("boss-build asks: Which plan do we show first?"))
        #expect(!page.model.hasLeftReply)
      }
    }

    @Test("A number typed as the shown chat changes by itself answers no task @chat.AC566302")
    func aStrayDigitAnswersNoTask() async throws {
      var w = FakeBackend.World.preview
      w.askTasks(of: "s-question")
      let sent = try await openLine(w) { page in
        page.model.dropStrayTyping()
        press("2", 19, in: page.window)
      }
      #expect(sent.calls == [])
    }

    @Test("A number typed after leaving the reply box answers no task @chat.AC566302")
    func aShortcutDigitAnswersNoTask() async throws {
      var w = FakeBackend.World.preview
      w.askTasks(of: "s-question")
      let sent = try await openLine(w) { page in
        page.model.hasLeftReply = true
        press("2", 19, in: page.window)
      }
      #expect(sent.calls == [])
    }

    @Test("The card's own field takes typing back from the shortcuts @chat.AC566302")
    func theCardsFieldEndsTheShortcuts() async throws {
      var w = FakeBackend.World.preview
      w.askTasks(of: "s-question")
      _ = try await openLine(w) { page in
        page.model.hasLeftReply = true
        let field = try #require(page.window.contentView.flatMap { SessionPageHost.editableFields(in: $0).first })
        #expect(page.window.makeFirstResponder(field))
        for _ in 0..<40 where page.model.hasLeftReply { try await Task.sleep(for: .milliseconds(25)) }
        #expect(!page.model.hasLeftReply)
      }
    }

    /// The words would leave the reply box anywhere else on the page.
    @Test("A press on the card's words leaves what is typed the answer's @chat.AC566302", arguments: [true, false])
    func pressingTheCardsWordsKeepsTypingTheAnswers(isTyping: Bool) async throws {
      var w = FakeBackend.World.preview
      w.askTasks(of: "s-question")
      _ = try await openLine(w, { s, m in PressedPage(session: s, model: m, root: RootView(model: m, showsFirstRun: false)) }) { page in
        let field = try #require(page.window.contentView.flatMap { SessionPageHost.editableFields(in: $0).first })
        if isTyping {
          try #require(page.window.makeFirstResponder(field))
          let editor = try #require(SessionPageHost.editor(in: page.window))
          editor.insertText("hal", replacementRange: editor.selectedRange())
          try await Task.sleep(for: .milliseconds(200))
        } else {
          page.model.hasLeftReply = true
        }
        let words = try #require(cardWords(in: page.window), "the card has words to press")
        // A press is heard before the view under it gets it, and words that can be selected then
        // take the keyboard. Not sent as a click: they would follow the mouse, which is not there.
        StrayTyping.leave(
          try #require(
            NSEvent.mouseEvent(
              with: .leftMouseDown, location: words.point, modifierFlags: [], timestamp: 0, windowNumber: page.window.windowNumber,
              context: nil, eventNumber: 0, clickCount: 1, pressure: 1)), model: page.model)
        page.window.makeFirstResponder(words.view)
        ChatListKeysTests.key(14, "e", in: page.window)

        #expect(!page.model.hasLeftReply)
        #expect(page.model.renamingSessionID == nil, "no shortcut runs")
        #expect(field.stringValue == (isTyping ? "hale" : "e"))
      }
    }

    /// The chats with the page's keys.
    struct PressedPage: View {
      let session: Session
      let model: AppModel
      /// Built by the test, inside the fake's dependencies.
      let root: RootView

      var body: some View {
        ChatsView(session: session, model: model).onAppear { model.selectedChatID = "c-q2" }
          .background(UnclaimedKeys { root.sessionKey($0, id: session.id) } cancel: {})
      }
    }

    /// Words on the unfolded card that take no typing, and a point that presses them.
    func cardWords(in window: NSWindow) -> (view: NSView, point: CGPoint)? {
      guard let root = window.contentView, let card = CatchUpKeysTests.Page.ear(in: root) else { return nil }
      let frame = card.convert(card.bounds, to: nil)
      for y in stride(from: frame.maxY - 2, to: frame.minY, by: -4) {
        for x in stride(from: frame.minX + 24, to: frame.maxX, by: 16) {
          let point = CGPoint(x: x, y: y)
          let hit = root.hitTest(root.superview?.convert(point, from: nil) ?? point)
          if let hit, hit is NSClipView || (hit as? NSTextField)?.isEditable == false { return (hit, point) }
        }
      }
      return nil
    }

    @Test("The next question opens by itself once one is answered @human-tasks.AC560302")
    func theNextQuestionOpensByItself() async throws {
      var w = FakeBackend.World.preview
      w.askTasks(of: "s-question")
      let shown = Shown()
      let sent = try await openLine(w, { s, m in VStack { LiveLine(session: s, model: m, shown: shown) } }) { page in
        press("2", 19, in: page.window)
        for _ in 0..<80 where page.fake.calls.allSatisfy({ !$0.hasPrefix("answer ") }) { try await Task.sleep(for: .milliseconds(25)) }
        // Laid out here: a view built later sits outside the test's dependency scope.
        shown.session = page.fake.world.sessions.first { $0.id == "s-question" }
        page.window.contentView?.layoutSubtreeIfNeeded()
        // Nothing is pressed: the next card opens with the keyboard in its field, its only answer.
        // The reply box can have it for a moment first, once the answered card is gone.
        var next: NSTextView? { SessionPageHost.editor(in: page.window).flatMap { ($0.delegate as? NSTextField)?.placeholderString == "Reply" ? nil : $0 } }
        for _ in 0..<120 where next == nil { try await Task.sleep(for: .milliseconds(25)) }
        let editor = try #require(next)
        editor.insertText("done", replacementRange: editor.selectedRange())
        // It takes no answer until a double click on the last one is over.
        try await Task.sleep(for: .seconds(NSEvent.doubleClickInterval))
        ChatListKeysTests.key(36, "\r", in: page.window)
        for _ in 0..<80 where page.fake.calls.filter({ $0.hasPrefix("answer ") }).count < 2 { try await Task.sleep(for: .milliseconds(25)) }
      }
      #expect(sent.calls == ["answer task task-plan Free", "answer task task-pay done"])
    }

    @Test("A question that opens by itself leaves the keyboard to the shortcuts @chat.AC566302")
    func theNextQuestionLeavesTheShortcutsAlone() async throws {
      var w = FakeBackend.World.preview
      w.askTasks(of: "s-question")
      let shown = Shown()
      _ = try await openLine(w, { s, m in VStack { LiveLine(session: s, model: m, shown: shown) } }) { page in
        press("2", 19, in: page.window)
        for _ in 0..<80 where page.fake.calls.allSatisfy({ !$0.hasPrefix("answer ") }) { try await Task.sleep(for: .milliseconds(25)) }
        page.model.hasLeftReply = true
        shown.session = page.fake.world.sessions.first { $0.id == "s-question" }
        page.window.contentView?.layoutSubtreeIfNeeded()
        // As long as the next card takes to have the keyboard otherwise.
        try await Task.sleep(for: .seconds(1))
        #expect(SessionPageHost.editor(in: page.window) == nil)
        #expect(page.model.hasLeftReply)
      }
    }

    /// Presses a key as the window hears it: the opened card first, then the page.
    func press(_ character: String, _ code: UInt16, in window: NSWindow) {
      let event = NSEvent.keyEvent(
        with: .keyDown, location: .zero, modifierFlags: [], timestamp: 0, windowNumber: window.windowNumber, context: nil,
        characters: character, charactersIgnoringModifiers: character, isARepeat: false, keyCode: code)!
      if window.contentView.flatMap(CatchUpKeysTests.Page.ear)?.hears(event) != true { _ = StrayTyping.take(event) }
    }

    /// The line over a reply box, given the session anew once a question of it is answered. Without
    /// the transcript, which reads the date outside the test's dependency scope as it is built again.
    @Observable final class Shown { var session: Session? }

    struct LiveLine: View {
      let session: Session
      let model: AppModel
      let shown: Shown
      @State var text = ""

      var body: some View {
        OtherChatAsk(session: shown.session ?? session, shownChatID: "c-q2", model: model)
        TextField("Reply", text: $text)
      }
    }

    /// Opens the chat that asks nothing, presses the line over its reply box, then does `act`.
    func openLine(_ world: FakeBackend.World, _ act: (SessionPageHost) async throws -> Void) async throws -> (calls: [String], banner: String?) {
      try await openLine(world, { s, m in ChatsView(session: s, model: m).onAppear { m.selectedChatID = "c-q2" } }, act)
    }

    func openLine(
      _ world: FakeBackend.World, _ page: @escaping (Session, AppModel) -> some View, _ act: (SessionPageHost) async throws -> Void
    ) async throws -> (calls: [String], banner: String?) {
      var sent: (calls: [String], banner: String?) = ([], nil)
      try await SessionPageHost.open("s-question", width: 1100, world: world, page) { page in
        #expect(try await page.pressButton("boss-build asks: Which plan do we show first?"))
        for _ in 0..<80 where SessionPageHost.editableFields(in: page.window.contentView!).count < 2 { try await Task.sleep(for: .milliseconds(25)) }
        page.window.makeFirstResponder(nil)
        try await act(page)
        for _ in 0..<80 where page.model.banner == nil { try await Task.sleep(for: .milliseconds(25)) }
        sent = (page.fake.calls.filter { $0.hasPrefix("send ") || $0.hasPrefix("answer ") }, page.model.banner?.text)
      }
      return sent
    }

    struct Box: View {
      let files: ReplyFiles
      let onShow: (@escaping ([URL]) -> Void) -> Void
      @State var text = ""
      @FocusState var isFocused: Bool

      var body: some View {
        let box = ReplyBox(text: $text, files: files, focus: $isFocused) {}
        box.onAppear { onShow(box.attach) }
      }
    }

    @Test("Attached files put the cursor in the message @chat.AC553201")
    func attachingPutsTheCursorInTheMessage() async throws {
      let files = ReplyFiles(route: .paths)
      var attach: (([URL]) -> Void)?
      let window = OffscreenWindow(width: 500, height: 200)
      window.contentView = NSHostingView(rootView: Box(files: files) { attach = $0 })
      window.orderFront(nil)
      defer { window.close() }
      for _ in 0..<80 where attach == nil { try await Task.sleep(for: .milliseconds(25)) }
      window.makeFirstResponder(nil)
      try #require(SessionPageHost.editor(in: window) == nil)

      let give = try #require(attach)
      give([URL(fileURLWithPath: "/tmp/shot.png")])
      for _ in 0..<80 where SessionPageHost.editor(in: window) == nil { try await Task.sleep(for: .milliseconds(25)) }

      #expect(files.items.map(\.name) == ["shot.png"])
      #expect(SessionPageHost.editor(in: window) != nil)
    }
  }
}
