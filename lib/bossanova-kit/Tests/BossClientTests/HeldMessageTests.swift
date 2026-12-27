import BossCore
import Dependencies
import Foundation
import Testing

@testable import BossApp
@testable import BossClient

/// A message that cannot go waits, goes once when its reason clears, and never goes twice.
@Suite struct HeldMessageTests {
  static func message(_ text: String, reason: HeldMessage.Reason = .prompt, session: String = "s-question", chat: String = "c-q1") -> HeldMessage {
    HeldMessage(
      entry: OutboxEntry(text: text, hasFiles: false, messages: []), sessionID: session, chatID: chat, heldAt: Date(), reason: reason)
  }

  @Test func onlyAFailureThatDeliveredNothingWaits() {
    #expect(HeldMessage.Reason(BackendError(.failed, "send: (delivery state: blocked by modal) screen: …")) == .prompt)
    #expect(HeldMessage.Reason(BackendError(.offline, "stream: daemon \"d-1\" not connected")) == .machineOffline)
    #expect(HeldMessage.Reason(BackendError(.offline, "The Internet connection appears to be offline.", neverLeft: true)) == .phoneOffline)
    // The request may have arrived before the answer was lost.
    #expect(HeldMessage.Reason(BackendError(.offline, "The request timed out.")) == nil)
  }

  @Test @MainActor func waitingMessagesGoInOrderOnceTheQuestionIsAnswered() async throws {
    let fake = FakeBackend.preview()
    await withDependencies { $0.backend = BackendRouter(fake) } operation: {
      let model = AppModel()
      model.hold(Self.message("First"))
      model.hold(Self.message("Second"))
      let asking = SessionList(sessions: fake.world.sessions)
      await model.sendHeld(in: asking)
      #expect(model.held.count == 2)
      #expect(!fake.calls.contains { $0.hasPrefix("send") })

      var answered = asking
      for i in answered.sessions.indices { answered.sessions[i].attention.targetChatID = "" }
      await model.sendHeld(in: answered)
      #expect(fake.calls.filter { $0.hasPrefix("send") } == ["send c-q1 First", "send c-q1 Second"])
      #expect(model.held.isEmpty)
      #expect(model.outbox["c-q1"]?.map(\.text) == ["First", "Second"])
    }
  }

  /// A permission prompt as the claude plugin reads one from a background agent's tool call.
  static let permission = ChatQuestion(
    id: "q-permission", title: "Bash command · from the general-purpose agent · Run shell command", text: "Do you want to proceed?",
    options: ["Yes", "No"], kind: "permission", detail: "rm $url", warning: "Dangerous rm operation on possibly-empty variable path: $url")

  @Test("sends a message held behind a permission prompt once it is answered @chat.AC535903") @MainActor func aMessageBehindAPermissionPromptGoesOnceItIsAnswered() async throws {
    let fake = FakeBackend.preview()
    fake.update { $0.transcripts["c-q1"] = Transcript(messages: [ChatMessage(id: 0, role: .assistant, text: "", question: Self.permission)]) }
    try await withDependencies { $0.backend = BackendRouter(fake) } operation: {
      let model = AppModel()
      model.hold(Self.message("Ok"))
      let asking = SessionList(sessions: fake.world.sessions)
      await model.sendHeld(in: asking)
      #expect(model.held.map(\.text) == ["Ok"])

      let prompt = try #require(fake.world.transcripts["c-q1"]?.lastQuestion)
      let session = try #require(fake.world.sessions.first { $0.id == "s-question" })
      #expect(await model.submit(.option(0), to: prompt, session: session, chatID: "c-q1"))
      var answered = asking
      for i in answered.sessions.indices { answered.sessions[i].attention.targetChatID = "" }
      await model.sendHeld(in: answered)
      #expect(fake.calls.filter { $0.hasPrefix("answer") || $0.hasPrefix("send") } == ["answer c-q1 q-permission 0", "send c-q1 Ok"])
      #expect(model.held.isEmpty)
    }
  }

  @Test("offers the terminal only for a prompt the chat cannot show @chat.AC535903") func onlyAPromptTheChatCannotShowNeedsTheTerminal() {
    #expect(Self.message("Ok").needsTerminal(asking: nil))
    #expect(!Self.message("Ok").needsTerminal(asking: Self.permission))
    #expect(!Self.message("Ok", reason: .machineOffline).needsTerminal(asking: nil))
    #expect(!Self.message("Ok", reason: .phoneOffline).needsTerminal(asking: nil))
  }

  @Test @MainActor func theMachinesNoticeOfAMessageIsShown() async {
    let fake = FakeBackend.preview()
    fake.update { $0.sendOutcome = .handled("Switched to Work") }
    await withDependencies { $0.backend = BackendRouter(fake) } operation: {
      let model = AppModel()
      #expect(await model.deliver("/boss switch work", session: Session(id: "s-question", title: ""), chatID: "c-q1") == .sent)
      #expect(model.banner?.text == "Switched to Work")

      model.banner = nil
      model.hold(Self.message("/boss switch work", reason: .machineOffline))
      await model.sendHeld(in: SessionList(sessions: fake.world.sessions))
      #expect(model.held.isEmpty)
      #expect(model.banner?.text == "Switched to Work")
    }
  }

  /// Written by the app as it was before `seen` named the turns it had counted.
  @Test func aFileSavedByAnEarlierVersionLoads() throws {
    let saved = """
      [{"uploadIDs":[],"sessionID":"s1","reason":"machineOffline","isComposed":false,"heldAt":820000000,"chatID":"c1",\
      "entry":{"hasFiles":false,"seen":1,"id":"448DC9DC-434E-45A6-9B6B-410B2A01C76B","text":"Later"}},\
      {"sessionID":"s1","reason":"prompt","uploadIDs":["up_1"],"isComposed":true,"heldAt":820000001,\
      "entry":{"text":"See this","id":"D20DD839-5874-47DC-970C-09DB64E37588","seen":0,"hasFiles":true},"chatID":"c1"}]
      """
    let store = HeldMessageStore(url: FileManager.default.temporaryDirectory.appendingPathComponent("\(UUID()).json"))
    defer { store.save([]) }
    try Data(saved.utf8).write(to: store.url)

    let held = try store.load(now: Date(timeIntervalSinceReferenceDate: 820_000_060))

    #expect(held.map(\.id.uuidString) == ["448DC9DC-434E-45A6-9B6B-410B2A01C76B", "D20DD839-5874-47DC-970C-09DB64E37588"])
    #expect(held.map(\.text) == ["Later", "See this"])
    #expect(held.map(\.uploadIDs) == [[], ["up_1"]])
    #expect(held.map(\.reason) == [.machineOffline, .prompt])
    let turns = ["Later", "/tmp/bossd-chat-uploads/upload-1.png See this"].enumerated().map { ChatMessage(id: $0, role: .user, text: $1) }
    #expect(ChatOutbox.reconcile(held.map(\.entry), with: turns) == [])
    #expect(ChatOutbox.reconcile(held.map(\.entry), with: [turns[0]]).map(\.text) == ["See this"])
  }

  @Test func aSavedMessageStillWaitsForItsOwnTurn() throws {
    let store = HeldMessageStore(url: FileManager.default.temporaryDirectory.appendingPathComponent("\(UUID()).json"))
    defer { store.save([]) }
    let earlier = ChatMessage(id: 0, role: .user, text: "continue", timestamp: "2026-12-26T10:00:00Z")
    let own = ChatMessage(id: 1, role: .user, text: "continue", timestamp: "2026-12-26T11:00:00Z")
    let entry = OutboxEntry(text: "continue", hasFiles: false, messages: [earlier])
    store.save([HeldMessage(entry: entry, sessionID: "s1", chatID: "c1", heldAt: Date(), reason: .prompt)])

    let loaded = try store.load().map(\.entry)

    #expect(ChatOutbox.reconcile(loaded, with: [earlier]).map(\.id) == [entry.id])
    #expect(ChatOutbox.reconcile(loaded, with: [earlier, own]) == [])
  }

  /// The app's store in a folder of its own.
  @MainActor
  private func inFolder(_ body: @MainActor (HeldMessageStore, _ files: @MainActor () throws -> [URL]) async throws -> Void) async throws {
    let folder = FileManager.default.temporaryDirectory.appendingPathComponent("held-\(UUID())")
    try FileManager.default.createDirectory(at: folder, withIntermediateDirectories: true)
    defer { try? FileManager.default.removeItem(at: folder) }
    try await body(HeldMessageStore(url: folder.appendingPathComponent("held-messages.json"))) {
      try FileManager.default.contentsOfDirectory(at: folder, includingPropertiesForKeys: nil)
    }
  }

  private static let undecodable = Data(#"[{"entry":{"text":"words nobody sent"}}]"#.utf8)

  @Test @MainActor func aFileThatCannotBeDecodedIsKept() async throws {
    try await inFolder { store, files in
      try Self.undecodable.write(to: store.url)

      let model = AppModel()
      model.heldStore = store
      model.hold(Self.message("Later"))

      #expect(try store.load().map(\.text) == ["Later"])
      #expect(try files().map { try Data(contentsOf: $0) }.contains(Self.undecodable))
    }
  }

  @Test @MainActor func onlyTheNewestFileThatCannotBeDecodedIsKept() async throws {
    try await inFolder { store, files in
      for words in ["older", "newer"] {
        try Data(words.utf8).write(to: store.url)
        #expect(try store.load().isEmpty)
      }
      #expect(try files().map { try String(contentsOf: $0, encoding: .utf8) } == ["newer"])
    }
  }

  /// iOS keeps the file unreadable while the phone is locked, which is how a background launch finds it.
  @Test @MainActor func aFileThatCannotBeReadNowIsReadOnceItCan() async throws {
    try await inFolder { store, _ in
      store.save([Self.message("Saved", reason: .machineOffline)])
      let saved = try Data(contentsOf: store.url)
      try FileManager.default.setAttributes([.posixPermissions: 0], ofItemAtPath: store.url.path)

      let model = AppModel()
      model.heldStore = store
      model.hold(Self.message("Held meanwhile", reason: .machineOffline))
      #expect(model.held.map(\.text) == ["Held meanwhile"])

      try FileManager.default.setAttributes([.posixPermissions: 0o600], ofItemAtPath: store.url.path)
      #expect(try Data(contentsOf: store.url) == saved, "nothing is saved over it")
      let sending = Task { await model.sendHeldMessages(every: .milliseconds(1)) }
      let end = ContinuousClock.now.advanced(by: .seconds(30))
      while model.held.count < 2, ContinuousClock.now < end { try await Task.sleep(for: .milliseconds(1)) }
      sending.cancel()

      #expect(model.held.map(\.text) == ["Saved", "Held meanwhile"])
      #expect(try store.load().map(\.text) == ["Saved", "Held meanwhile"])
    }
  }

  @Test @MainActor func signingOutRemovesAFileThatCannotBeReadNow() async throws {
    try await inFolder { store, files in
      store.save([Self.message("Saved")])
      try FileManager.default.setAttributes([.posixPermissions: 0], ofItemAtPath: store.url.path)
      let model = AppModel()
      model.heldStore = store

      model.forgetHeld()
      model.hold(Self.message("The next person's"))

      #expect(try store.load().map(\.text) == ["The next person's"])
      #expect(try files().count == 1)
    }
  }

  @Test @MainActor func signingOutLeavesNoWordsOnDisk() async throws {
    try await inFolder { store, files in
      try Self.undecodable.write(to: store.url)
      let model = AppModel()
      model.heldStore = store
      model.hold(Self.message("Later"))
      #expect(try files().count == 2)

      model.forgetHeld()

      #expect(model.held.isEmpty)
      #expect(try files().isEmpty)
    }
  }

  @Test func heldMessagesOutliveTheAppAndOldOnesDoNot() throws {
    let store = HeldMessageStore(url: FileManager.default.temporaryDirectory.appendingPathComponent("\(UUID()).json"))
    defer { store.save([]) }
    store.save([Self.message("Later", reason: .machineOffline)])
    #expect(try store.load().map(\.text) == ["Later"])
    #expect(try store.load(now: Date().addingTimeInterval(HeldMessage.keptFor + 1)).isEmpty)
  }
}
