import AppKit
import BossClient
import BossCore
import Dependencies
import Sharing
import SwiftUI
import Testing

@testable import BossUI

/// The review page's chat as the pane shows it: the chat to start until the chat list names it, then
/// the listed chat, whose conversation the pane reads.
@Suite struct ProofChatTests {
  let id = "proof-chat"
  let row = Chat(id: "proof-chat", sessionID: "s1", title: "Review page replies · 8c41d2a", agentName: "claude", status: .working)

  @Test func beforeTheChatIsListedThePaneOffersToStartIt() {
    let shown = ProofChat(id: id, sessionID: "s1", listed: [], isRecordedHere: false, agentName: "codex")
    #expect(!shown.isRecorded && !shown.isListed)
    #expect(shown.chat.id == id && shown.chat.agentName == "codex" && shown.chat.status == .stopped)
  }

  @Test func aFirstSendCountsAsRecordedUntilTheListCatchesUp() {
    #expect(ProofChat(id: id, sessionID: "s1", listed: [], isRecordedHere: true, agentName: "claude").isRecorded)
  }

  @Test func onceListedThePaneShowsTheListedChat() {
    let other = Chat(id: "other", sessionID: "s1", title: "chat")
    let shown = ProofChat(id: id, sessionID: "s1", listed: [other, row], isRecordedHere: false, agentName: "codex")
    #expect(shown.isRecorded && shown.isListed)
    #expect(shown.chat == row)
  }
}

extension KeyboardFocusTests {
  /// Sending from the replies pane and from the Chats tab, through the reply box's Return.
  @MainActor
  @Suite struct ProofChatSendTests {
    static func editableFields(in view: NSView) -> [NSTextField] {
      ((view as? NSTextField).map { $0.isEditable ? [$0] : [] } ?? []) + view.subviews.flatMap(editableFields)
    }

    /// The chat calls the fake saw, in order.
    static func chatCalls(_ fake: FakeBackend) -> [String] {
      fake.calls.filter { $0.hasPrefix("recordChat ") || $0.hasPrefix("send ") }
    }

    /// Hosts `view` off-screen, puts the keyboard in its one reply box, presses Return and waits
    /// for a message to go out. Returns the chat calls the fake saw.
    func pressReturn(in view: some View, fake: FakeBackend, when ready: () -> Bool = { true }) async throws -> [String] {
      let window = NSWindow(
        contentRect: CGRect(x: -20000, y: -20000, width: 420, height: 800), styleMask: [.titled], backing: .buffered, defer: false)
      window.isReleasedWhenClosed = false
      window.contentView = NSHostingView(rootView: view.defaultAppStorage(UserDefaults(suiteName: "proof-chat-\(UUID().uuidString)")!))
      window.orderFront(nil)
      defer { window.close() }
      var box: NSTextField?
      for _ in 0..<120 where box == nil {
        try await Task.sleep(for: .milliseconds(25))
        box = window.contentView.flatMap { Self.editableFields(in: $0).first }
      }
      let field = try #require(box, "the reply box appears")
      for _ in 0..<120 where !ready() { try await Task.sleep(for: .milliseconds(25)) }
      window.makeFirstResponder(field)
      let editor = try #require((window.firstResponder as? NSTextView).flatMap { $0.isFieldEditor ? $0 : nil })
      editor.doCommand(by: #selector(NSResponder.insertNewline(_:)))
      for _ in 0..<120 where !Self.chatCalls(fake).contains(where: { $0.hasPrefix("send ") }) {
        try await Task.sleep(for: .milliseconds(25))
      }
      return Self.chatCalls(fake)
    }

    func session(_ world: FakeBackend.World) throws -> Session {
      try #require(world.sessions.first { $0.id == "s12680" })
    }

    func model(_ name: String) -> AppModel {
      AppModel(preferences: UserDefaults(suiteName: "\(name)-\(UUID().uuidString)")!)
    }

    @Test func theFirstSendRecordsTheChatThenSends() async throws {
      let world = FakeBackend.design.world
      let s = try session(world)
      let fake = FakeBackend(world)
      let chat = ProofReply.chatID(sessionID: s.id, proofKey: s.prProofHeadSHA)
      try await withDependencies {
        $0.backend = BackendRouter(fake)
        $0.date = .constant(FakeBackend.designNow)
      } operation: {
        let m = model("proof-first-send")
        m.replyDrafts[chat] = "Keep UTC as the fallback."
        let calls = try await pressReturn(
          in: RepliesPane(session: s, model: m, proofKey: s.prProofHeadSHA, replies: ProofReplies()), fake: fake)
        #expect(calls == ["recordChat s12680 \(chat) Review page replies · 8c41d2a", "send \(chat) Keep UTC as the fallback."])
      }
    }

    @Test func aListedChatIsSentToWithoutRecordingItAgain() async throws {
      var world = FakeBackend.design.world
      world.addProofChat(sessionID: "s12680", now: FakeBackend.designNow)
      let s = try session(world)
      let fake = FakeBackend(world)
      let chat = ProofReply.chatID(sessionID: s.id, proofKey: s.prProofHeadSHA)
      try await withDependencies {
        $0.backend = BackendRouter(fake)
        $0.date = .constant(FakeBackend.designNow)
      } operation: {
        let m = model("proof-listed-send")
        m.replyDrafts[chat] = "Also cover refunds in a second currency."
        // The pane reads the same chat list, so once it names the chat here it does there.
        @SharedReader(.chats(s.id)) var list
        let calls = try await pressReturn(
          in: RepliesPane(session: s, model: m, proofKey: s.prProofHeadSHA, replies: ProofReplies()), fake: fake
        ) { list.chats.contains { $0.id == chat } }
        #expect(calls == ["send \(chat) Also cover refunds in a second currency."])
      }
    }

    /// The Chats tab's reply box sends what was typed to its chat, and records nothing.
    @Test func theChatsTabSendsTheTypedWordsAsBefore() async throws {
      let world = FakeBackend.design.world
      let s = try session(world)
      let chat = try #require(world.chats["s12680"]?.first)
      let fake = FakeBackend(world)
      try await withDependencies {
        $0.backend = BackendRouter(fake)
        $0.date = .constant(FakeBackend.designNow)
      } operation: {
        let m = model("chats-tab-send")
        m.replyDrafts[chat.id] = "Ship it."
        let calls = try await pressReturn(in: TranscriptView(session: s, chat: chat, model: m), fake: fake)
        #expect(calls == ["send \(chat.id) Ship it."])
        #expect(m.replyDrafts[chat.id] == nil)
      }
    }
  }
}
