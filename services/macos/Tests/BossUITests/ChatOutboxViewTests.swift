import AppKit
import BossClient
import BossCore
import SwiftUI
import Testing

@testable import BossApp
@testable import BossUI

extension KeyboardFocusTests {
  /// A reply shows the moment it is sent, before any read brings the person's turn back; the
  /// ChatOutbox tests cover it giving way to that turn.
  @MainActor
  @Suite struct ChatOutboxViewTests {
    @Test func aSentReplyShowsBeforeTheTranscriptHasIt() async throws {
      try await SessionPageHost.open("s-question", width: 1100, { s, m in ChatsView(session: s, model: m) }) { page in
        let words = "show me straight away \(UUID().uuidString.prefix(6))"
        let editor = try #require(SessionPageHost.editor(in: page.window))
        editor.insertText(words, replacementRange: NSRange(location: 0, length: editor.string.utf16.count))
        ChatListKeysTests.key(36, "\r", in: page.window)

        var shown: [OutboxEntry] = []
        for _ in 0..<20 where shown.isEmpty {
          try await Task.sleep(for: .milliseconds(10))
          shown = page.model.outbox.values.flatMap { $0 }
        }
        #expect(shown.map(\.text) == [words], "the reply shows before any read brings it back")
      }
    }

    /// The read already open may be held until something changes, and was asked for too early to say
    /// where the reply stands.
    @Test("A sent reply asks for the chat again at once @chat.AC556302")
    func aSentReplyReadsTheChatAfresh() async throws {
      try await SessionPageHost.open("s-question", width: 1100, { s, m in ChatsView(session: s, model: m) }) { page in
        try await settle()
        page.model.replyDrafts["c-q1"] = "see this"
        let sentAt = ContinuousClock.now
        try await press(#require(SessionPageHost.editor(in: page.window)), in: page) {
          let read = page.model.router.latest(.transcript("s-question", "c-q1"), as: Transcript.self)
          return read.map { $0.askedAt > sentAt } ?? false
        }
        #expect(sentAt.duration(to: .now) < .seconds(3), "a poll would have come after four")
      }
    }

    /// The daemon holding a reply is success: it leaves the box and waits in the chat.
    @Test("A reply the terminal cannot take yet leaves the box and shows as waiting @chat.AC536001")
    func aHeldReplyLeavesTheBoxAndWaits() async throws {
      var world = FakeBackend.World.preview
      world.sendOutcome = .held(id: "h1")
      world.transcripts["c-q1"]?.canHoldReplies = true
      try await SessionPageHost.open("s-question", width: 1100, world: world, { s, m in ChatsView(session: s, model: m) }) {
        page in
        let editor = try #require(SessionPageHost.editor(in: page.window))
        editor.insertText("go on", replacementRange: NSRange(location: 0, length: editor.string.utf16.count))
        ChatListKeysTests.key(36, "\r", in: page.window)

        var shown: [OutboxEntry] = []
        for _ in 0..<100 where shown.first?.heldReplyID == nil {
          try await Task.sleep(for: .milliseconds(10))
          shown = page.model.shownReplies("c-q1")
        }
        #expect(shown.map(\.heldReplyID) == ["h1"])
        #expect(shown.first?.note(isAnswerableHere: false)?.status == "Waiting")
        #expect(page.model.replyDrafts["c-q1", default: ""].isEmpty)
        #expect(page.model.banner == nil)
      }
    }

    @Test("A reply held from another device shows in the chat @chat.AC536004")
    func aReplyHeldElsewhereShows() async throws {
      var world = FakeBackend.World.preview
      world.transcripts["c-q1"]?.heldReplies = [HeldReply(id: "h9", text: "from the phone")]
      try await SessionPageHost.open("s-question", width: 1100, world: world, { s, m in ChatsView(session: s, model: m) }) {
        page in
        var shown: [OutboxEntry] = []
        for _ in 0..<100 where shown.isEmpty {
          try await Task.sleep(for: .milliseconds(10))
          shown = page.model.shownReplies("c-q1")
        }
        #expect(shown.map(\.text) == ["from the phone"])
      }
    }

    @Test("Words and files taken back stay in the box while other views are open @chat.AC536010")
    func wordsAndFilesTakenBackOutliveLookingElsewhere() async throws {
      var world = FakeBackend.World.preview
      world.sendOutcome = .held(id: "h1")
      world.transcripts["c-q1"]?.canHoldReplies = true
      try await SessionPageHost.open("s-question", width: 1100, world: world, { s, m in ChatsView(session: s, model: m) }) {
        page in
        page.model.replyFiles(for: page.session, chatID: "c-q1").restore([.upload(id: "upload-a.txt", name: "a.txt")])
        page.model.replyDrafts["c-q1"] = "see this"
        try await press(#require(SessionPageHost.editor(in: page.window)), in: page) { statuses(page) == ["Waiting"] }
        let held = try #require(page.model.shownReplies("c-q1").first)
        await page.model.perform(.takeBack, on: held.id, session: page.session, chatID: "c-q1")

        page.model.selectedChatID = "c-q2"
        try await settle()
        page.model.selectedChatID = "c-q1"
        try await settle()
        page.model.detailTab = .terminal
        try await settle()
        page.model.detailTab = .chats
        try await settle()

        let field = try #require(page.window.contentView.flatMap { SessionPageHost.editableFields(in: $0).first })
        page.window.makeFirstResponder(field)
        let sent = "send c-q1 see this files upload-a.txt"
        try await press(#require(SessionPageHost.editor(in: page.window)), in: page) {
          page.fake.calls.filter { $0.hasPrefix("send ") }.count == 2
        }
        #expect(page.fake.calls.filter { $0.hasPrefix("send ") } == [sent, sent])
      }
    }

    /// Every read after the network returns is the one before it dropped, so nothing changes.
    @Test("A reply still held reads Waiting once the network returns @chat.AC536009")
    func aReplyStillHeldReadsWaitingOnceTheNetworkReturns() async throws {
      var world = FakeBackend.World.preview
      world.transcripts["c-q1"]?.heldReplies = [HeldReply(id: "h9", text: "from the phone")]
      try await SessionPageHost.open("s-question", width: 1100, world: world, { s, m in ChatsView(session: s, model: m) }) {
        page in
        try await wait { statuses(page) == ["Waiting"] }
        let held = try #require(page.model.shownReplies("c-q1").first)
        page.fake.fail(with: BackendError(.offline, "offline"))
        await page.model.perform(.takeBack, on: held.id, session: page.session, chatID: "c-q1")
        #expect(statuses(page) == ["Not confirmed"])

        page.fake.fail(with: nil)
        try await wait(for: .seconds(30)) { statuses(page) == ["Waiting"] }
        #expect(statuses(page) == ["Waiting"])
      }
    }

    /// An account switch stops the chat and moves its waiting replies to the one that replaces it.
    @Test("A reply that leaves a stopped chat's queue says so without waiting for a turn @chat.AC536012")
    func aReplyThatLeavesAStoppedChatsQueueSaysSoAtOnce() async throws {
      let held = [HeldReply(id: "h9", text: "from the phone")]
      try await openChat(.stopped, { $0.transcripts["c-q1"]?.heldReplies = held }) { page in
        try await wait { statuses(page) == ["Waiting"] }
        #expect(statuses(page) == ["Waiting"])
        page.fake.update { $0.transcripts["c-q1"]?.heldReplies = [] }

        // Longer than the poll of the transcript and shorter than the grace a running agent has.
        try await wait(for: .seconds(15)) { statuses(page) == ["No longer waiting here"] }
        #expect(statuses(page) == ["No longer waiting here"])
        #expect(try await page.pressButton("Dismiss “from the phone”"))
        try await wait { page.model.shownReplies("c-q1") == [] }
        #expect(page.model.shownReplies("c-q1") == [])
      }
    }

    /// The machine is offline, or the chat list has only just connected.
    @Test("A chat with no status is not taken for a stopped one @chat.AC536012")
    func aReplyStaysInAChatWithNoStatus() async throws {
      let held = [HeldReply(id: "h9", text: "from the phone")]
      try await openChat(.unknown, { $0.transcripts["c-q1"]?.heldReplies = held }) { page in
        try await wait { statuses(page) == ["Waiting"] }
        #expect(statuses(page) == ["Waiting"])
        page.fake.update { $0.transcripts["c-q1"]?.heldReplies = [] }
        try await wait(for: .seconds(15)) { statuses(page) == [nil] }
        try await settle()

        #expect(page.model.shownReplies("c-q1").map(\.text) == ["from the phone"])
        #expect(statuses(page) == [nil])
      }
    }

    @Test("Edit is not offered while the agent is working @chat.AC536009", arguments: [ChatStatus.working, .idle])
    func editIsOfferedOnlyWhileTheAgentIsNotWorking(status: ChatStatus) async throws {
      try await openChat(status, { $0.sendOutcome = .unconfirmed }) { page in
        page.model.replyDrafts["c-q1"] = "see this"
        try await press(#require(SessionPageHost.editor(in: page.window)), in: page) { statuses(page) == ["Not confirmed"] }
        #expect(statuses(page) == ["Not confirmed"])

        #expect(try await page.pressButton("Edit “see this”") == (status == .idle))
        let isEdited = { page.model.replyDrafts["c-q1"] == "see this" && statuses(page) == [] }
        try await wait { isEdited() }
        #expect(isEdited() == (status == .idle))
        if status == .idle {
          #expect(try await page.goes("Dismiss “see this”"))
        } else {
          #expect(try await page.pressButton("Dismiss “see this”"))
        }
      }
    }

    @Test("Dismiss puts the keyboard back in the message box @chat.AC536003")
    func dismissReturnsTheKeyboardToTheMessageBox() async throws {
      var world = FakeBackend.World.preview
      world.transcripts["c-q1"]?.heldReplies = [
        HeldReply(id: "h1", state: .unconfirmed, text: "first"), HeldReply(id: "h2", state: .unconfirmed, text: "second"),
      ]
      try await SessionPageHost.open("s-question", width: 1100, world: world, { s, m in ChatsView(session: s, model: m) }) {
        page in
        try await wait { statuses(page).count == 2 }
        page.window.makeFirstResponder(nil)
        try await wait { SessionPageHost.editor(in: page.window) == nil }
        #expect(try await page.pressButton("Dismiss “second”"), "the button names its reply")

        try await wait { SessionPageHost.editor(in: page.window) != nil }
        #expect(page.model.shownReplies("c-q1").map(\.text) == ["first"])
        #expect(SessionPageHost.editor(in: page.window) != nil)
      }
    }

    private func statuses(_ page: SessionPageHost) -> [String?] {
      page.model.shownReplies("c-q1").map { $0.note(isAnswerableHere: false)?.status }
    }

    /// Opens the preview's chat `c-q1` alone with `status`, after `change` to it.
    private func openChat(
      _ status: ChatStatus, _ change: (inout FakeBackend.World) -> Void, _ body: (SessionPageHost) async throws -> Void
    ) async throws {
      var world = FakeBackend.World.preview
      world.transcripts["c-q1"]?.canHoldReplies = true
      change(&world)
      var chat = try #require(world.chats["s-question"]?.first { $0.id == "c-q1" })
      chat.status = status
      world.chats["s-question"] = [chat]
      try await SessionPageHost.open(
        "s-question", width: 1100, world: world, { TranscriptView(session: $0, chat: chat, model: $1) }, body)
    }

    private func wait(for limit: Duration = .seconds(5), until isMet: () -> Bool) async throws {
      let end = ContinuousClock.now.advanced(by: limit)
      while !isMet(), ContinuousClock.now < end { try await Task.sleep(for: .milliseconds(10)) }
    }

    /// Lets a view that was opened appear and the one it replaced go.
    private func settle() async throws { try await Task.sleep(for: .milliseconds(300)) }

    /// Presses Return in the message box and waits for what the send leads to.
    private func press(_ editor: NSTextView, in page: SessionPageHost, until isMet: () -> Bool) async throws {
      try await wait { editor.string == "see this" }
      ChatListKeysTests.key(36, "\r", in: page.window)
      try await wait(until: isMet)
    }

    /// Words typed at a permission prompt wait behind it, so the box does not offer to answer it.
    /// `canHold` false is a daemon that cannot hold, where the box reads as it did before.
    @Test(
      "The message box offers to answer only where typing answers @chat.AC536007",
      arguments: [
        ("claude", "permission", true, "Reply…"), ("claude", "permission", false, "Answer Claude…"),
        ("claude", "", true, "Answer Claude…"), ("codex", "", true, "Reply…"), ("codex", "", false, "Answer Codex…"),
      ])
    func theBoxSaysAnswerOnlyWhereTypingAnswers(agent: String, kind: String, canHold: Bool, placeholder: String) async throws {
      var world = FakeBackend.World.preview
      let chat = try #require(world.chats["s-question"]?.firstIndex { $0.id == "c-q1" })
      world.chats["s-question"]?[chat].agentName = agent
      let last = try #require(world.transcripts["c-q1"]?.messages.indices.last)
      world.transcripts["c-q1"]?.messages[last].question?.kind = kind
      world.transcripts["c-q1"]?.canHoldReplies = canHold
      try await SessionPageHost.open("s-question", width: 1100, world: world, { s, m in ChatsView(session: s, model: m) }) {
        page in
        var shown: String?
        for _ in 0..<100 where shown != placeholder {
          try await Task.sleep(for: .milliseconds(10))
          let field = page.window.contentView.flatMap { SessionPageHost.editableFields(in: $0).first }
          shown = field?.placeholderAttributedString?.string ?? field?.placeholderString
        }
        #expect(shown == placeholder)
      }
    }
  }
}
