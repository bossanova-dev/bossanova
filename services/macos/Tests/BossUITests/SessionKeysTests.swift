import AppKit
import BossClient
import BossCore
import SwiftTerm
import SwiftUI
import Testing

@testable import BossApp
@testable import BossUI

extension KeyboardFocusTests {
  /// The web's single keys on an open session work when no view holds the keyboard, as after
  /// leaving a field, rather than the window beeping at them, and never while a field holds it.
  @MainActor
  @Suite struct SessionKeysTests {
    func open(_ sessionID: String, _ body: (SessionPageHost) async throws -> Void) async throws {
      try await SessionPageHost.open(sessionID, { _, m in RootView(model: m, showsFirstRun: false) }, body)
    }

    /// Presses ? and reports whether the shortcuts opened.
    func question(in page: SessionPageHost) async throws -> Bool {
      ChatListKeysTests.key(44, "?", modifiers: .shift, in: page.window)
      for _ in 0..<40 where !page.model.isShortcutsShown { try await Task.sleep(for: .milliseconds(25)) }
      return page.model.isShortcutsShown
    }

    @Test func keysTypedInTheReplyBoxStayInIt() async throws {
      try await open("s-question") { page in
        let ran = try await question(in: page)
        #expect(!ran, "? is typed, not run")
        #expect(SessionPageHost.editor(in: page.window)?.string == "?")
      }
    }

    /// An `e` meant for the chat used to rename the session, and the rest was its new name.
    @Test func typingWithNothingHoldingTheKeyboardGoesToTheReplyBox() async throws {
      try await open("s-question") { page in
        for (code, character) in [(UInt16(14), "e"), (7, "x")] {
          page.window.makeFirstResponder(nil)
          ChatListKeysTests.key(code, character, in: page.window)
        }

        #expect(SessionPageHost.editor(in: page.window)?.string == "ex", "each goes after the words already there")
        #expect(page.model.renamingSessionID == nil)
      }
    }

    @Test("Letters are shortcuts once Escape leaves the reply box @chat.AC566302")
    func escapingTheReplyBoxLetsTheLettersRun() async throws {
      try await open("s-question") { page in
        ChatListKeysTests.key(53, "\u{1b}", in: page.window)
        for _ in 0..<40 where SessionPageHost.editor(in: page.window) != nil { try await Task.sleep(for: .milliseconds(25)) }
        ChatListKeysTests.key(14, "e", in: page.window)

        #expect(page.model.renamingSessionID == "s-question")
      }
    }

    /// Presses at `x` and `y` from the page's top left, as the app hands a click on.
    func press(_ x: CGFloat, _ y: CGFloat, in window: NSWindow) throws {
      for type in [NSEvent.EventType.leftMouseDown, .leftMouseUp] {
        NSApp.sendEvent(
          try #require(
            NSEvent.mouseEvent(
              with: type, location: CGPoint(x: x, y: window.frame.height - y), modifierFlags: [],
              timestamp: ProcessInfo.processInfo.systemUptime, windowNumber: window.windowNumber, context: nil, eventNumber: 0,
              clickCount: 1, pressure: 1)))
      }
    }

    @Test("Letters are shortcuts once a click on the page or its words leaves the reply box @chat.AC566302", arguments: [500.0, 278])
    func clickingThePageLetsTheLettersRun(y: CGFloat) async throws {
      try await open("s-question") { page in
        try await Task.sleep(for: .milliseconds(400))
        try press(640, y, in: page.window)
        for _ in 0..<40 where SessionPageHost.editor(in: page.window)?.isEditable == true { try await Task.sleep(for: .milliseconds(25)) }
        #expect(SessionPageHost.editor(in: page.window)?.isEditable != true, "the click takes the keyboard out of the box")
        let opened = try await question(in: page)
        #expect(opened, "? opens the shortcuts")
      }
    }

    @Test("A click in the terminal ends the shortcuts that leaving it began @chat.AC566302")
    func clickingTheTerminalTakesTypingBack() throws {
      let window = OffscreenWindow(width: 400, height: 300)
      let terminal = TerminalView(frame: CGRect(x: 0, y: 0, width: 400, height: 300))
      window.contentView?.addSubview(terminal)
      defer { window.close() }
      let model = AppModel(preferences: UserDefaults(suiteName: "keys-\(UUID().uuidString)")!)
      model.hasLeftReply = true

      let press = try #require(
        NSEvent.mouseEvent(
          with: .leftMouseDown, location: CGPoint(x: 200, y: 150), modifierFlags: [], timestamp: 0,
          windowNumber: window.windowNumber, context: nil, eventNumber: 0, clickCount: 1, pressure: 1))
      StrayTyping.leave(press, model: model)

      #expect(!model.hasLeftReply)
    }

    @Test("Send ends the shortcuts that a click out of the reply box began @chat.AC566303")
    func sendingTakesTheKeyboardBackToTheReplyBox() async throws {
      try await open("s-question") { page in
        try await Task.sleep(for: .milliseconds(400))
        ChatListKeysTests.key(7, "x", in: page.window)
        try press(640, 500, in: page.window)
        // SwiftUI learns a moment later that the box lost the keyboard.
        try await Task.sleep(for: .milliseconds(400))
        try #require(page.model.hasLeftReply, "the click leaves the box")

        let pressed = try await page.pressButton("Send")
        try #require(pressed, "Send is pressed")
        for _ in 0..<80 where page.model.hasLeftReply || !page.fake.calls.contains("send c-q1 x") {
          try await Task.sleep(for: .milliseconds(25))
        }

        #expect(page.fake.calls.contains("send c-q1 x"))
        #expect(!page.model.hasLeftReply)
      }
    }

    /// The chats alone with the page's keys: the window would build them anew as the list changes,
    /// outside the test's dependency scope.
    func openChats(width: CGFloat = 1400, isNarrow: Bool = false, _ body: (SessionPageHost) async throws -> Void) async throws {
      try await SessionPageHost.open(
        "s-question", width: isNarrow ? 600 : width,
        { s, m in
          let root = RootView(model: m, showsFirstRun: false)
          return Group {
            if isNarrow { OnePaneSession(session: s, model: m) } else { ChatsView(session: s, model: m) }
          }
          .background(UnclaimedKeys { root.sessionKey($0, id: s.id) } cancel: {})
        }, body)
    }

    /// Changes which chat of s-question asks, so the shown one changes by itself, and waits for it.
    func swapChats(in page: SessionPageHost) async throws {
      page.fake.update { world in
        for i in world.chats["s-question"]!.indices {
          world.chats["s-question"]![i].status = world.chats["s-question"]![i].id == "c-q2" ? .question : .idle
        }
      }
      for _ in 0..<80 where page.model.swappedChatID == nil && !page.model.isDroppingStrayTyping {
        try await Task.sleep(for: .milliseconds(25))
      }
      // The new conversation appears, and would take the keyboard here, well inside the second in
      // which letters are dropped.
      try await Task.sleep(for: .milliseconds(200))
    }

    @Test("Letters typed as the shown chat changes by itself are dropped until a pause @chat.AC566302", arguments: [false, true])
    func lettersUnderAChatSwapAreDropped(isNarrow: Bool) async throws {
      try await openChats(isNarrow: isNarrow) { page in
        try await Task.sleep(for: .milliseconds(400))
        try await swapChats(in: page)
        #expect(SessionPageHost.editor(in: page.window)?.isEditable != true, "the new chat's box leaves the keyboard alone")

        ChatListKeysTests.key(14, "e", in: page.window)
        #expect(page.model.renamingSessionID == nil, "no shortcut runs")
        #expect(SessionPageHost.editor(in: page.window)?.isEditable != true, "and no box takes it")

        try await Task.sleep(for: .milliseconds(1100))
        ChatListKeysTests.key(7, "x", in: page.window)
        #expect(SessionPageHost.editor(in: page.window)?.string == "x", "typing after the pause is for the chat shown")
      }
    }

    @Test("In a narrow window, letters typed as the shown chat gives way to the chat list are dropped @chat.AC566302")
    func lettersUnderTheChatListAreDropped() async throws {
      try await openChats(isNarrow: true) { page in
        try await Task.sleep(for: .milliseconds(400))
        page.fake.update { world in
          for i in world.chats["s-question"]!.indices { world.chats["s-question"]![i].status = .idle }
        }
        for _ in 0..<80 where !page.model.isDroppingStrayTyping { try await Task.sleep(for: .milliseconds(25)) }
        #expect(page.model.isDroppingStrayTyping)
        ChatListKeysTests.key(14, "e", in: page.window)
        #expect(page.model.renamingSessionID == nil, "no shortcut runs")
      }
    }

    @Test("A chat that changes by itself after Escape leaves the letters shortcuts @chat.AC566302", arguments: [false, true])
    func aChatSwapKeepsTheShortcuts(isNarrow: Bool) async throws {
      try await openChats(isNarrow: isNarrow) { page in
        try await Task.sleep(for: .milliseconds(400))
        ChatListKeysTests.key(53, "\u{1b}", in: page.window)
        for _ in 0..<40 where SessionPageHost.editor(in: page.window) != nil { try await Task.sleep(for: .milliseconds(25)) }
        try await swapChats(in: page)
        #expect(page.model.hasLeftReply)
        #expect(SessionPageHost.editor(in: page.window)?.isEditable != true)

        ChatListKeysTests.key(14, "e", in: page.window)
        #expect(page.model.renamingSessionID == "s-question")
      }
    }

    @Test("The Escape that takes back an input method's composition stays in the reply box @chat.AC566302")
    func escapingACompositionStaysInTheReplyBox() async throws {
      try await openChats { page in
        try await Task.sleep(for: .milliseconds(400))
        let editor = try #require(SessionPageHost.editor(in: page.window))
        editor.setMarkedText("か", selectedRange: NSRange(location: 1, length: 0), replacementRange: NSRange(location: NSNotFound, length: 0))
        try #require(editor.hasMarkedText())
        ChatListKeysTests.key(53, "\u{1b}", in: page.window)
        try await Task.sleep(for: .milliseconds(200))
        #expect(!page.model.hasLeftReply)
        #expect(SessionPageHost.editor(in: page.window) != nil, "the box keeps the keyboard")
      }
    }

    @Test("Escape leaves the reply box where the chat list is folded away @chat.AC566302")
    func escapingTheReplyBoxWithTheChatListFolded() async throws {
      try await openChats(width: 450) { page in
        try await Task.sleep(for: .milliseconds(400))
        ChatListKeysTests.key(53, "\u{1b}", in: page.window)
        for _ in 0..<40 where SessionPageHost.editor(in: page.window) != nil { try await Task.sleep(for: .milliseconds(25)) }
        #expect(SessionPageHost.editor(in: page.window) == nil, "nothing holds the keyboard")
        ChatListKeysTests.key(14, "e", in: page.window)

        #expect(page.model.renamingSessionID == "s-question")
      }
    }

    /// The terminal does not take the keyboard as it opens, so a letter reaches it from the page.
    @Test("Picking a chat takes typing back from the shortcuts in the Terminal view @chat.AC566303")
    func pickingAChatEndsTheShortcutsInTheTerminal() throws {
      let window = OffscreenWindow(width: 400, height: 300)
      let terminal = TerminalView(frame: CGRect(x: 0, y: 0, width: 400, height: 300))
      window.contentView?.addSubview(terminal)
      defer { window.close() }
      let model = AppModel(preferences: UserDefaults(suiteName: "keys-\(UUID().uuidString)")!)
      model.detailTab = .terminal
      model.hasLeftReply = true
      // What a press on another chat's row does.
      model.selectedChatID = "c-q2"

      let typed = try #require(
        NSEvent.keyEvent(
          with: .keyDown, location: .zero, modifierFlags: [], timestamp: 0, windowNumber: window.windowNumber, context: nil,
          characters: "e", charactersIgnoringModifiers: "e", isARepeat: false, keyCode: 14))

      #expect(RootView(model: model, showsFirstRun: false).sessionKey(typed, id: "s-question"))
      #expect(window.firstResponder === terminal, "the letter is the terminal's")
      #expect(model.renamingSessionID == nil, "no shortcut runs")
    }

    @Test("Moving along the chat list leaves the letters shortcuts @chat.AC566303")
    func arrowsOnTheChatListKeepTheShortcuts() async throws {
      try await openChats { page in
        try await Task.sleep(for: .milliseconds(400))
        ChatListKeysTests.key(53, "\u{1b}", in: page.window)
        try await Task.sleep(for: .milliseconds(100))
        let start = page.model.selectedChatID
        ChatListKeysTests.key(125, "\u{F701}", in: page.window)
        for _ in 0..<40 where page.model.selectedChatID == start { try await Task.sleep(for: .milliseconds(25)) }

        #expect(page.model.selectedChatID != start, "↓ moves to another chat")
        #expect(page.model.hasLeftReply)
      }
    }

    @Test("A question's own field takes typing back from the shortcuts @chat.AC566302")
    func theQuestionsFieldEndsTheShortcuts() async throws {
      var w = FakeBackend.World.preview
      let asked = try #require(w.transcripts["c-q1"]?.messages.lastIndex { $0.question != nil })
      w.transcripts["c-q1"]?.messages[asked].question?.hasFreeText = true
      try await SessionPageHost.open("s-question", world: w, { s, m in ChatsView(session: s, model: m) }) { page in
        let fields = SessionPageHost.editableFields(in: try #require(page.window.contentView))
        try #require(fields.count == 2, "the question's field, over the reply box")
        #expect(page.window.makeFirstResponder(fields.last))
        try await Task.sleep(for: .milliseconds(400))
        page.model.hasLeftReply = true
        #expect(page.window.makeFirstResponder(fields.first))
        for _ in 0..<40 where page.model.hasLeftReply { try await Task.sleep(for: .milliseconds(25)) }
        #expect(!page.model.hasLeftReply)
      }
    }

    @Test func anActionKeyWorksWithNothingHoldingTheKeyboard() async throws {
      try await open("s-question") { page in
        page.model.detailTab = .proof
        for _ in 0..<80 where SessionPageHost.editor(in: page.window) != nil { try await Task.sleep(for: .milliseconds(25)) }
        page.window.makeFirstResponder(nil)
        let opened = try await question(in: page)

        #expect(opened, "? opens the shortcuts")
      }
    }

    @Test func escapeWithNothingHoldingTheKeyboardGoesBackToTheList() async throws {
      try await open("s-question") { page in
        page.window.makeFirstResponder(nil)
        ChatListKeysTests.key(53, "\u{1b}", in: page.window)
        for _ in 0..<40 where page.model.selectedSessionID != nil { try await Task.sleep(for: .milliseconds(25)) }

        #expect(page.model.selectedSessionID == nil)
      }
    }

    /// Esc from the reply box, then Esc again, as the operator leaves a chat for the sessions; the
    /// arrows then walk the sessions without a click first.
    @Test(arguments: [SessionsLayout.board, .list])
    func theArrowsMoveThroughTheSessionsAfterEscapingAChat(layout: SessionsLayout) async throws {
      try await open("s-question") { page in
        page.model.layout = layout
        for _ in 0..<4 where page.model.selectedSessionID != nil {
          ChatListKeysTests.key(53, "\u{1b}", in: page.window)
          for _ in 0..<12 where page.model.selectedSessionID != nil { try await Task.sleep(for: .milliseconds(25)) }
        }
        // Builds the sessions here, inside the fake's dependencies, so they read its sessions.
        page.window.contentView?.layoutSubtreeIfNeeded()
        try #require(page.model.selectedSessionID == nil, "Esc leads back to the sessions")
        let before = page.model.highlightedSessionID

        for _ in 0..<40 where page.model.highlightedSessionID == before {
          ChatListKeysTests.key(125, "\u{F701}", in: page.window)
          try await Task.sleep(for: .milliseconds(25))
        }

        #expect(page.model.highlightedSessionID != before, "↓ moves the highlight")
      }
    }
  }
}
