import BossCore
import Connect
import Dependencies
import Foundation
import Synchronization
import Testing

@testable import BossApp
@testable import BossClient

/// The composer's send, take back and dismiss, as both apps' chats call them.
@MainActor
@Suite struct ReplySendingTests {
  static let session = Session(id: "s1", title: "Work")

  @MainActor
  struct Chat {
    let fake: FakeBackend
    let model = AppModel(preferences: UserDefaults(suiteName: "replies-\(UUID().uuidString)")!)

    var shown: [String] {
      model.shownReplies("c1").map { entry in
        [entry.bubbleText, entry.note(isAnswerableHere: false)?.status].compactMap { $0 }.joined(separator: " | ")
      }
    }

    var draft: String { model.replyDrafts["c1", default: ""] }
    var files: ReplyFiles { model.replyFiles(for: ReplySendingTests.session, chatID: "c1") }

    func read() async throws {
      let askedAt = ContinuousClock.now
      model.readReplies(try await fake.transcript(sessionID: "s1", chatID: "c1"), chatID: "c1", askedAt: askedAt)
    }

    /// Types `words` and sends them, then lets the read that follows a hold land.
    func send(_ words: String) async throws {
      model.replyDrafts["c1"] = words
      let sending = try #require(
        model.sendReply(
          session: ReplySendingTests.session, chatID: "c1",
          transcript: try await fake.transcript(sessionID: "s1", chatID: "c1")))
      await sending.value
      let end = ContinuousClock.now.advanced(by: .seconds(30))
      // The daemon's reason comes only with a read.
      while model.shownReplies("c1").contains(where: { if case .held(let reply) = $0.stage { reply.reason.isEmpty } else { false } }),
        ContinuousClock.now < end
      {
        try await Task.sleep(for: .milliseconds(5))
      }
    }

    func perform(_ action: ReplyNote.Action) async throws {
      let entry = try #require(model.shownReplies("c1").first)
      await model.perform(action, on: entry.id, session: ReplySendingTests.session, chatID: "c1")
    }
  }

  /// `isRemote` is a chat on another machine, whose files go as uploads.
  private func chat(
    _ outcome: SendOutcome, isRemote: Bool = false, _ body: @MainActor (Chat) async throws -> Void
  ) async throws {
    let fake = FakeBackend(capabilities: isRemote ? .all : BackendCapabilities.all.union(.localFiles))
    fake.update {
      $0.sendOutcome = outcome
      $0.transcripts["c1"] = Transcript(canHoldReplies: true)
    }
    try await withDependencies {
      $0.backend = BackendRouter(fake)
    } operation: {
      try await body(Chat(fake: fake))
    }
  }

  @Test("A held reply leaves the composer and waits in the chat @chat.AC536001")
  func aHeldReplyLeavesTheComposerAndShowsAsWaiting() async throws {
    try await chat(.held(id: "h1")) { chat in
      try await chat.send("go on")

      #expect(chat.draft == "")
      #expect(chat.shown == ["go on | Waiting"])
      #expect(chat.model.banner == nil, "held is success")
      #expect(chat.fake.calls.filter { $0.hasPrefix("send ") } == ["send c1 go on"], "sent once")
    }
  }

  @Test("Taking a reply back restores its words and files ahead of a draft @chat.AC536002")
  func takingBackReturnsWordsAndFilesAheadOfANewDraft() async throws {
    try await chat(.held(id: "h1")) { chat in
      let files = chat.files
      files.add([URL(fileURLWithPath: "/tmp/notes dir/a.txt")])
      try await chat.send("see this")
      #expect(files.items.isEmpty)
      chat.model.replyDrafts["c1"] = "half typed"

      try await chat.perform(.takeBack)

      #expect(chat.draft == "see this\n\nhalf typed")
      #expect(files.items.map(\.name) == ["a.txt"])
      #expect(files.items.map(\.phase) == [.ready("/tmp/notes dir/a.txt")], "the path itself, not the typed form")
      #expect(chat.shown == [])
      try await chat.read()
      #expect(chat.shown == [])
    }
  }

  @Test func aReplyHeldElsewhereComesBackWithItsUploadsNamedAgain() async throws {
    try await chat(.delivered, isRemote: true) { chat in
      chat.fake.update {
        $0.transcripts["c1"] = Transcript(heldReplies: [
          HeldReply(id: "h7", state: .failed, text: "from the phone", attachments: [.init(uploadID: "up_1", name: "a.png")])
        ])
      }
      try await chat.read()

      try await chat.perform(.edit)
      await chat.model.confirm?.action()

      #expect(chat.draft == "from the phone")
      #expect(chat.files.items.map(\.name) == ["a.png"])
      #expect(chat.files.items.map(\.phase) == [.ready("up_1")])
    }
  }

  @Test func anUploadThisMacCannotNameShowsAsFailedRatherThanVanishing() async throws {
    let files = ReplyFiles(route: .paths)
    files.restore([.upload(id: "up_1", name: "a.png")])
    #expect(files.items.map(\.name) == ["a.png"])
    #expect(files.items.map(\.phase) == [.failed("Attach it again", canRetry: false)])
  }

  @Test("Dismissing a reply leaves the composer alone @chat.AC536003")
  func dismissingClearsTheReplyWithoutTouchingTheComposer() async throws {
    try await chat(.delivered) { chat in
      chat.fake.update {
        $0.transcripts["c1"] = Transcript(heldReplies: [HeldReply(id: "h1", state: .unconfirmed, text: "maybe")])
      }
      try await chat.read()

      try await chat.perform(.dismiss)

      #expect(chat.draft == "")
      #expect(chat.shown == [])
      #expect(chat.fake.calls.contains("withdraw c1 h1"))
    }
  }

  @Test("Dismissing a reply the daemon no longer has keeps it dismissed @chat.AC536003")
  func dismissingAReplyAlreadyGoneKeepsItDismissed() async throws {
    try await chat(.held(id: "h1")) { chat in
      try await chat.send("go on")
      chat.fake.update { $0.transcripts["c1"]?.heldReplies[0].state = .unconfirmed }
      try await chat.read()
      chat.fake.update { $0.transcripts["c1"]?.heldReplies = [] }

      try await chat.perform(.dismiss)
      chat.model.forgetReplies(released: ["h1"], chatID: "c1")

      #expect(chat.shown == [])
      #expect(chat.draft == "")
    }
  }

  @Test("A reply already gone is not put back @chat.AC536002")
  func aReplyAlreadyGoneIsNotPutBack() async throws {
    try await chat(.held(id: "h1")) { chat in
      try await chat.send("go on")
      chat.fake.update { $0.transcripts["c1"]?.heldReplies = [] }

      try await chat.perform(.takeBack)

      #expect(chat.draft == "", "it may have been delivered")
      #expect(chat.model.banner == nil)
      chat.model.forgetReplies(released: ["h1"], chatID: "c1")
      #expect(chat.shown == ["go on | Not confirmed"], "it may have been taken back elsewhere")

      try await chat.perform(.edit)
      #expect(chat.draft == "go on")
      #expect(chat.shown == [])
    }
  }

  @Test("A refused withdrawal keeps the reply waiting @chat.AC536002")
  func aRefusedWithdrawalKeepsTheReplyWaiting() async throws {
    try await chat(.held(id: "h1")) { chat in
      try await chat.send("go on")
      chat.fake.update { $0.transcripts["c1"]?.heldReplies[0].state = .delivering }

      try await chat.perform(.takeBack)

      #expect(chat.draft == "")
      #expect(chat.shown == ["go on | Sending…"], "what the daemon now lists")
      #expect(chat.model.banner?.isError == true)
    }
  }

  /// A daemon older than holding refuses, as the send always has: words and files come back.
  @Test("A send the daemon refuses gives the words and files back @chat.AC536001")
  func aRefusedSendGivesWordsAndFilesBack() async throws {
    try await chat(.held(id: "h1")) { chat in
      chat.fake.update { $0.transcripts["c1"]?.canHoldReplies = false }
      chat.files.add([URL(fileURLWithPath: "/tmp/a.txt")])
      try await chat.send("go on")

      #expect(chat.draft == "go on")
      #expect(chat.files.items.map(\.name) == ["a.txt"])
      #expect(chat.shown == [])
      #expect(chat.model.banner?.isError == true)
    }
  }

  @Test("A take back whose answer is lost keeps the words in the bubble @chat.AC536009")
  func aLostTakeBackKeepsTheWordsInTheBubble() async throws {
    try await chat(.held(id: "h1")) { chat in
      let files = chat.files
      files.add([URL(fileURLWithPath: "/tmp/a.txt")])
      try await chat.send("go on")
      chat.fake.update { $0.lostCall = .answer }

      try await chat.perform(.takeBack)

      #expect(chat.draft == "", "the client does not know")
      #expect(chat.shown == ["/tmp/a.txt go on | Not confirmed"])
      #expect(chat.model.banner?.isError == true)
      try await chat.read()
      #expect(chat.shown == ["/tmp/a.txt go on | Not confirmed"])

      chat.fake.update { $0.lostCall = nil }
      try await chat.perform(.edit)
      #expect(chat.draft == "go on")
      #expect(files.items.map(\.name) == ["a.txt"])
      #expect(chat.shown == [])
    }
  }

  @Test("A take back that never arrived leaves the reply waiting @chat.AC536009")
  func aTakeBackThatNeverArrivedLeavesTheReplyWaiting() async throws {
    try await chat(.held(id: "h1")) { chat in
      try await chat.send("go on")
      chat.fake.update { $0.lostCall = .request }

      try await chat.perform(.takeBack)

      #expect(chat.draft == "")
      #expect(chat.shown == ["go on | Waiting"])
      #expect(chat.model.banner?.isError == true)
    }
  }

  @Test("A send whose answer is lost shows the held reply, not a second copy to send @chat.AC536009")
  func aLostSendOfAHeldReplyShowsItWaiting() async throws {
    try await chat(.held(id: "h1")) { chat in
      chat.fake.update { $0.lostCall = .answer }
      try await chat.send("go on")

      #expect(chat.draft == "")
      #expect(chat.shown == ["go on | Waiting"])
      #expect(chat.model.banner == nil)
    }
  }

  @Test("A send that never arrived keeps words and files until the person asks for them @chat.AC536009")
  func aLostSendThatNeverArrivedIsKeptInTheBubble() async throws {
    try await chat(.held(id: "h1")) { chat in
      chat.fake.update { $0.lostCall = .request }
      let files = chat.files
      files.add([URL(fileURLWithPath: "/tmp/a.txt")])
      try await chat.send("go on")

      #expect(chat.draft == "")
      #expect(chat.shown == ["/tmp/a.txt go on | Not confirmed"])
      chat.fake.fail(with: BackendError(.offline, "offline"))
      try await chat.perform(.edit)
      #expect(chat.draft == "", "words do not move without a read")
      #expect(chat.shown == ["/tmp/a.txt go on | Not confirmed"])

      chat.fake.fail(with: nil)
      try await chat.perform(.edit)
      #expect(chat.draft == "go on")
      #expect(files.items.map(\.name) == ["a.txt"])
      #expect(chat.shown == [])
    }
  }

  @Test("Files taken back stay with the chat whether or not it is open @chat.AC536010")
  func filesTakenBackStayWithTheChat() async throws {
    try await chat(.held(id: "h1")) { chat in
      chat.files.add([URL(fileURLWithPath: "/tmp/a.txt")])
      #expect(chat.model.holdsUnsavedReply)
      try await chat.send("see this")
      #expect(!chat.model.holdsUnsavedReply, "the daemon has it now")
      chat.files.leave()

      try await chat.perform(.takeBack)

      #expect(chat.files.items.map(\.name) == ["a.txt"])
      #expect(chat.model.replyFiles(for: Self.session, chatID: "c2").items.isEmpty)
      chat.files.add([URL(fileURLWithPath: "/tmp/a.txt")])
      #expect(chat.files.items.count == 1, "picking it again adds no second chip")
    }
  }

  @Test("Signing out empties every reply box @chat.AC536010")
  func signingOutForgetsFiles() async throws {
    try await chat(.delivered) { chat in
      chat.files.add([URL(fileURLWithPath: "/tmp/a.txt")])
      chat.model.forgetDrafts()
      #expect(chat.files.items.isEmpty)
      #expect(!chat.model.holdsUnsavedReply)
    }
  }

  @Test("A change of route names the files the new one cannot send @chat.AC536010")
  func filesOutliveTheirRoute() async throws {
    try await chat(.delivered) { chat in
      chat.files.add([URL(fileURLWithPath: "/tmp/a.txt")])
      chat.model.router.set(FakeBackend())
      #expect(chat.files.items.map(\.name) == ["a.txt"])
      #expect(chat.files.items.map(\.phase) == [.failed("Attach it again", canRetry: false)])
    }
  }

  @Test("A chat opened again asks a machine that refused files once more @chat.AC536010")
  func aChatOpenedAgainAsksAMachineThatRefusedFiles() async throws {
    let isUpdated = Mutex(false)
    try await chat(.delivered, isRemote: true) { chat in
      chat.fake.onUploadChannel { _ in
        AttachUploadChannel {
          ChatUploadsTests.Peer { peer, frame in
            if !isUpdated.withLock({ $0 }) { return peer.shut(4005) }
            guard frame[0] == AttachFrame.Kind.start.rawValue else { return }
            let id = frame[4...(4 + Int(frame[4]))]
            peer.deliver(.binary(AttachFrame.frame(.result, id + Data([1]))))
          }
        }
      }
      let url = try temporaryFile()
      defer { try? FileManager.default.removeItem(at: url) }
      chat.files.add([url])
      try await until { !chat.files.isUploading }
      #expect(chat.files.items.map(\.phase) == [.failed("File attachments need a newer Bossanova on that computer.")])

      isUpdated.withLock { $0 = true }
      let refused = chat.files
      refused.leave()
      try await until {
        let files = chat.files
        if !files.isUploading, let item = files.items.first, case .failed = item.phase {
          files.remove(item.id)
          files.add([url])
        }
        return files.items.contains { if case .ready = $0.phase { true } else { false } }
      }
      #expect(chat.files.items.map(\.url) == [url])
    }
  }

  @Test("Files in the box follow a session to another machine @chat.AC536010")
  func filesFollowASessionToAnotherMachine() async throws {
    struct Machine: ChatUploadChannel {
      let id: String
      func upload(_ file: URL, progress: @escaping @Sendable (Double) -> Void) async -> UploadResult { .uploaded(id: "\(id)-1") }
      func close() async {}
    }
    try await chat(.delivered, isRemote: true) { chat in
      chat.fake.onUploadChannel { Machine(id: $0) }
      let old = Session(id: "s1", title: "Work", daemonID: "old")
      let new = Session(id: "s1", title: "Work", daemonID: "new")
      let url = try temporaryFile()
      defer { try? FileManager.default.removeItem(at: url) }
      let before = chat.model.replyFiles(for: old, chatID: "c1")
      before.add([url])
      before.restore([.upload(id: "phone-1", name: "phone.png")])
      try await until { !before.isUploading }
      #expect(before.items.map(\.phase) == [.ready("phone-1"), .ready("old-1")])

      let after = chat.model.replyFiles(for: new, chatID: "c1")
      try await until { !after.isUploading }
      #expect(after.items.map(\.name) == ["phone.png", url.lastPathComponent])
      #expect(after.items.map(\.phase) == [.failed("Attach it again", canRetry: false), .ready("new-1")], "the old machine keeps its uploads")
      #expect(chat.model.replyFiles(for: new, chatID: "c1") === after)
    }
  }

  @Test func filesOnThisMacStayReadyWhenItsMachineIsNamedAnew() async throws {
    try await chat(.delivered) { chat in
      chat.files.add([URL(fileURLWithPath: "/tmp/a.txt")])
      let moved = chat.model.replyFiles(for: Session(id: "s1", title: "Work", daemonID: "local"), chatID: "c1")
      #expect(moved.items.map(\.phase) == [.ready("/tmp/a.txt")])
    }
  }

  @Test("Files of a reply refused after its session moved have to be attached again @chat.AC536010")
  func filesRefusedByAMachineTheSessionLeftAreNamed() async throws {
    try await chat(.delivered, isRemote: true) { chat in
      let old = Session(id: "s1", title: "Work", daemonID: "old")
      chat.model.replyFiles(for: old, chatID: "c1").restore([.upload(id: "old-1", name: "a.png")])
      let (asked, ask) = AsyncStream.makeStream(of: Void.self)
      let sending = try #require(
        chat.model.sendReply(session: old, chatID: "c1", transcript: Transcript(), record: {
          for await _ in asked { return false }
          return false
        }))
      let new = chat.model.replyFiles(for: Session(id: "s1", title: "Work", daemonID: "new"), chatID: "c1")

      ask.yield()
      await sending.value

      #expect(new.items.map(\.name) == ["a.png"])
      #expect(new.items.map(\.phase) == [.failed("Attach it again", canRetry: false)])
    }
  }

  private func temporaryFile() throws -> URL {
    let url = FileManager.default.temporaryDirectory.appendingPathComponent("\(UUID().uuidString).txt")
    try Data("x".utf8).write(to: url)
    return url
  }

  private func until(_ isDone: () throws -> Bool) async throws {
    let end = ContinuousClock.now.advanced(by: .seconds(30))
    while try !isDone() {
      try #require(ContinuousClock.now < end)
      try await Task.sleep(for: .milliseconds(5))
    }
  }

  @Test("A file the daemon could not give back has to be attached again @chat.AC536002", arguments: [false, true])
  func aFileTheDaemonLostIsNamedInTheBox(isAdopted: Bool) async throws {
    try await chat(isAdopted ? .delivered : .held(id: "h1"), isRemote: true) { chat in
      if isAdopted {
        chat.fake.update {
          $0.transcripts["c1"]?.heldReplies = [
            HeldReply(
              id: "h1", text: "look",
              attachments: [.init(uploadID: "upload-a.png", name: "a.png"), .init(uploadID: "upload-b.png", name: "b.png")])
          ]
        }
        try await chat.read()
      } else {
        chat.files.restore([.upload(id: "upload-a.png", name: "a.png"), .upload(id: "upload-b.png", name: "b.png")])
        try await chat.send("look")
      }
      chat.fake.update { $0.transcripts["c1"]?.heldReplies[0].attachments.removeLast() }

      try await chat.perform(.takeBack)
      await chat.model.confirm?.action()

      #expect(chat.draft == "look")
      #expect(chat.files.items.map(\.name) == ["a.png", "b.png"])
      #expect(chat.files.items.map(\.phase) == [.ready("upload-a.png"), .failed("Attach it again", canRetry: false)])
    }
  }

  /// The organization's key can change between the read and the withdrawal.
  @Test("A take back whose answer cannot be opened returns the words already read @chat.AC536002")
  func aTakeBackThatCannotBeOpenedReturnsTheWordsAlreadyRead() async throws {
    try await chat(.delivered, isRemote: true) { chat in
      let file = HeldReply.Attachment(uploadID: "up_1", name: "a.png")
      chat.fake.update {
        $0.transcripts["c1"]?.heldReplies = [HeldReply(id: "h1", text: "from the phone", attachments: [file])]
      }
      try await chat.read()
      chat.fake.update { $0.transcripts["c1"]?.heldReplies = [HeldReply(id: "h1", text: "", isSealed: true)] }

      try await chat.perform(.takeBack)
      await chat.model.confirm?.action()

      #expect(chat.draft == "from the phone")
      #expect(chat.files.items.map(\.phase) == [.ready("up_1")])
      #expect(chat.shown == [])
    }
  }

  @Test("Dismiss clears a failed reply this Mac cannot open @chat.AC536003")
  func dismissClearsAFailedReplyThisMacCannotOpen() async throws {
    try await chat(.delivered) { chat in
      chat.fake.update {
        $0.transcripts["c1"]?.heldReplies = [HeldReply(id: "h1", state: .failed, text: "", isSealed: true)]
      }
      try await chat.read()

      try await chat.perform(.dismiss)

      #expect(chat.shown == [])
      #expect(chat.draft == "")
      #expect(chat.fake.calls.contains("withdraw c1 h1"))
    }
  }

  @Test("Taking back another device's file leaves a lost send's own file with it @chat.AC536009")
  func takingBackAnothersFilesOnlyReplyReturnsItsOwnFile() async throws {
    try await chat(.held(id: "x"), isRemote: true) { chat in
      chat.fake.update { $0.lostCall = .request }
      chat.files.restore([.upload(id: "mine", name: "mine.png")])
      try await chat.send("")
      #expect(chat.shown == ["mine.png | Not confirmed"])

      chat.fake.update {
        $0.lostCall = nil
        $0.transcripts["c1"]?.heldReplies = [
          HeldReply(id: "h2", text: "", attachments: [.init(uploadID: "phone", name: "phone.png")])
        ]
      }
      try await chat.read()
      #expect(chat.shown == ["mine.png | Not confirmed", "phone.png | Waiting"])

      let theirs = try #require(chat.model.shownReplies("c1").last)
      await chat.model.perform(.takeBack, on: theirs.id, session: Self.session, chatID: "c1", isConfirmed: true)
      #expect(chat.files.items.map(\.phase) == [.ready("phone")])
      #expect(chat.shown == ["mine.png | Not confirmed"])
    }
  }

  @Test("A delivered reply with a file gives way to its turn @chat.AC536004")
  func aDeliveredReplyWithAFileSettles() async throws {
    try await chat(.delivered, isRemote: true) { chat in
      chat.files.restore([.upload(id: "upload-shot.png", name: "shot.png")])
      try await chat.send("see this")
      #expect(chat.shown == ["shot.png\nsee this"])
      try await chat.read()
      #expect(chat.shown == [])
    }
  }

  /// Only an answer that says the daemon did not take the reply may give its words back.
  @Test(
    "An answer that does not prove a refusal keeps the words in the bubble @chat.AC536009",
    arguments: [
      (Code.unknown, "stream reset", true), (.internalError, "store unavailable", true), (.canceled, "canceled", true),
      (.aborted, "relay stopped", true), (.unavailable, "gone", true), (.deadlineExceeded, "slow", true),
      (.internalError, "DELIVERY_NOT_SUBMITTED: not typed", false), (.failedPrecondition, "blocked", false),
      (.invalidArgument, "too long", false), (.notFound, "no such chat", false), (.permissionDenied, "no", false),
      (.unavailable, "stream: daemon \"d1\" not connected", false),
      (.failedPrecondition, "this chat moved to a new chat while your message waited, so it was not sent", false),
    ])
  func onlyAnAnswerThatProvesARefusalGivesTheWordsBack(code: Code, message: String, isLost: Bool) async throws {
    try await chat(.delivered) { chat in
      chat.fake.fail(with: CloudBackend.map(ConnectError(code: code, message: message)))
      chat.model.replyDrafts["c1"] = "go on"
      let sending = try #require(
        chat.model.sendReply(session: Self.session, chatID: "c1", transcript: Transcript(canHoldReplies: true)))
      await sending.value

      #expect(chat.shown == (isLost ? ["go on | Not confirmed"] : []))
      #expect(chat.draft == (isLost ? "" : "go on"))
      #expect(chat.model.banner?.text == (isLost ? nil : UndeliveredReason.text(message)), "a refusal says why")
    }
  }

  @Test("A send from a Mac with no network gives the words back @chat.AC536009")
  func aSendWithNoNetworkGivesTheWordsBack() async throws {
    try await chat(.delivered) { chat in
      let offline = ConnectError(
        code: .unavailable, message: "The Internet connection appears to be offline.", exception: URLError(.notConnectedToInternet))
      chat.fake.fail(with: CloudBackend.map(offline))
      chat.model.replyDrafts["c1"] = "go on"
      let sending = try #require(
        chat.model.sendReply(session: Self.session, chatID: "c1", transcript: Transcript(canHoldReplies: true)))
      await sending.value

      #expect(chat.shown == [])
      #expect(chat.draft == "go on")
      #expect(chat.model.banner?.text == "The Internet connection appears to be offline.")
    }
  }

  @Test("A reply the machine could not confirm is not drawn as sent @chat.AC536009")
  func anUnconfirmedSendIsNotDrawnAsSent() async throws {
    try await chat(.unconfirmed) { chat in
      try await chat.send("go on")

      #expect(chat.shown == ["go on | Not confirmed"])
      #expect(chat.draft == "")
      #expect(chat.model.banner == nil, "the reply says it")

      chat.fake.update { $0.transcripts["c1"]?.messages.append(ChatMessage(id: 0, role: .user, text: "go on")) }
      try await chat.read()
      #expect(chat.shown == [], "it had arrived")
    }
  }

  @Test("A reply that left a stopped chat keeps its words in sight until dismissed @chat.AC536012")
  func aReplyThatLeftAStoppedChatKeepsItsWords() async throws {
    let words = String(repeating: "go on with every one of these words ", count: 9) + "to the end"
    try await chat(.held(id: "h1")) { chat in
      try await chat.send(words)
      chat.fake.update { $0.transcripts["c1"]?.heldReplies = [] }
      try await chat.read()
      chat.model.forgetReplies(released: ["h1"], chatID: "c1", hasStopped: true)

      let left = try #require(chat.model.shownReplies("c1").first)
      #expect(left.bubbleText == words)
      let note = try #require(left.note(isAnswerableHere: false))
      // It may also have been typed into an agent stopped by hand, so the line says neither.
      #expect(note.status == "No longer waiting here")
      #expect(note.actions == [.dismiss], "sending it again could say it twice")
      try await chat.read()
      #expect(chat.shown == ["\(words) | No longer waiting here"])

      chat.fake.update { $0.transcripts["c1"]?.heldReplies = [HeldReply(id: "h1", text: words)] }
      try await chat.read()
      #expect(chat.shown == ["\(words) | Waiting"], "the switch failed")

      chat.fake.update { $0.transcripts["c1"]?.heldReplies = [] }
      try await chat.read()
      chat.model.forgetReplies(released: ["h1"], chatID: "c1", hasStopped: true)
      try await chat.perform(.dismiss)
      #expect(chat.shown == [])
      #expect(chat.draft == "")
    }
  }

  @Test("Words asked back from a stopped chat stay in sight @chat.AC536012")
  func wordsAskedBackFromAStoppedChatStayInSight() async throws {
    try await chat(.held(id: "h1")) { chat in
      try await chat.send("go on")
      chat.fake.update { $0.transcripts["c1"]?.heldReplies = [] }
      try await chat.perform(.takeBack)

      chat.model.forgetReplies(released: ["h1"], chatID: "c1", hasStopped: true)

      #expect(chat.shown == ["go on | Not confirmed"])
      #expect(chat.draft == "")
    }
  }

  @Test("A lost reply is not taken for the same words sent before it @chat.AC536009", arguments: [false, true])
  func aLostReplyIsNotTakenForTheSameWordsSentBefore(isTurnReadAtOnce: Bool) async throws {
    try await chat(.handled("")) { chat in
      // The agent has the first, but records its turn only once it is free.
      try await chat.send("continue")
      let before = Transcript(canHoldReplies: true)
      let turn = { chat.fake.update { $0.transcripts["c1"]?.messages = [ChatMessage(id: 0, role: .user, text: "continue")] } }
      if isTurnReadAtOnce { turn() }
      chat.fake.update { $0.lostCall = .request }
      chat.model.replyDrafts["c1"] = "continue"
      let sending = try #require(chat.model.sendReply(session: Self.session, chatID: "c1", transcript: before))
      await sending.value
      chat.fake.update { $0.lostCall = nil }
      if !isTurnReadAtOnce { turn() }
      #expect(chat.shown == ["continue", "continue | Not confirmed"])

      let lost = try #require(chat.model.shownReplies("c1").last)
      await chat.model.perform(.edit, on: lost.id, session: Self.session, chatID: "c1")
      #expect(chat.draft == "continue")
      try await chat.read()
      #expect(chat.shown == [])
    }
  }

  @Test("Words taken back for good are not returned while the agent is working @chat.AC536009")
  func editWaitsForAWorkingAgent() async throws {
    try await chat(.held(id: "h1")) { chat in
      chat.fake.update { $0.lostCall = .request }
      try await chat.send("go on")
      chat.fake.update { $0.lostCall = nil }
      @MainActor func agent(is status: ChatStatus) {
        let agent = BossCore.Chat(id: "c1", sessionID: "s1", title: "", status: status)
        chat.model.router.answered(
          ResourceID("chats", "s1"), ChatList(chats: [agent]), askedAt: .now, generation: chat.model.router.generation)
      }

      agent(is: .working)
      try await chat.perform(.edit)
      #expect(chat.draft == "", "the agent may have it and not have recorded it")
      #expect(chat.shown == ["go on | Not confirmed"])
      #expect(chat.model.banner?.isError == true)

      agent(is: .idle)
      try await chat.perform(.edit)
      #expect(chat.draft == "go on")
      #expect(chat.shown == [])
    }
  }

  @Test("A reply is not sent without a file it should carry @chat.AC536010", arguments: ["", "see this"])
  func aReplyIsNotSentWithoutAFileItShouldCarry(words: String) async throws {
    try await chat(.delivered) { chat in
      chat.files.restore([.missing(name: "a.png")])
      chat.model.replyDrafts["c1"] = words

      #expect(chat.model.sendReply(session: Self.session, chatID: "c1", transcript: Transcript()) == nil)

      #expect(chat.files.items.map(\.name) == ["a.png"])
      #expect(chat.draft == words)
      #expect(chat.model.banner?.text.contains("a.png") == true)
      #expect(chat.fake.calls.filter { $0.hasPrefix("send ") } == [])
    }
  }

  @Test("A withdrawal refused before it was tried leaves the reply waiting @chat.AC536002")
  func aRefusedWithdrawalLeavesTheReplyAsItWasWithoutARead() async throws {
    try await chat(.held(id: "h1")) { chat in
      try await chat.send("go on")
      chat.fake.fail(with: BackendError(.failed, "The request timed out"))

      try await chat.perform(.takeBack)

      #expect(chat.shown == ["go on | Waiting"])
      #expect(chat.model.banner?.text == "The request timed out")
    }
  }

  @Test("A send pressed right after a take back carries the files @chat.AC536010")
  func aSendRightAfterATakeBackCarriesTheFiles() async throws {
    try await chat(.held(id: "h1")) { chat in
      let files = chat.files
      files.add([URL(fileURLWithPath: "/tmp/a.txt")])
      try await chat.send("see this")
      let entry = try #require(chat.model.shownReplies("c1").first)
      await chat.model.perform(.takeBack, on: entry.id, session: Self.session, chatID: "c1")

      let sending = try #require(
        chat.model.sendReply(
          session: Self.session, chatID: "c1", transcript: Transcript(canHoldReplies: true)))
      await sending.value

      let sends = chat.fake.calls.filter { $0.hasPrefix("send ") }
      #expect(sends.count == 2 && sends.first == sends.last, "\(sends)")
    }
  }

  @Test("Taking a reply with someone's files asks first @chat.AC536011")
  func takingAReplyWithSomeonesFilesAsksFirst() async throws {
    try await chat(.delivered) { chat in
      chat.fake.update {
        $0.transcripts["c1"] = Transcript(heldReplies: [
          HeldReply(id: "h7", state: .waiting, text: "from them", attachments: [.init(uploadID: "up_1", name: "a.png")])
        ])
      }
      try await chat.read()

      try await chat.perform(.takeBack)

      #expect(chat.fake.calls.filter { $0.hasPrefix("withdraw") } == [])
      #expect(chat.shown == ["a.png\nfrom them | Waiting"])
      await chat.model.confirm?.action()
      #expect(chat.fake.calls.contains("withdraw c1 h7"))
      #expect(chat.draft == "from them")
      #expect(chat.shown == [])
    }
  }

  @Test func aRefusedSendGoesAheadOfWordsTypedMeanwhile() async throws {
    try await withDependencies {
      $0.backend = BackendRouter(UnconfiguredBackend())
    } operation: {
      let chat = Chat(fake: FakeBackend())
      chat.model.replyDrafts["c1"] = "go on"
      let sending = try #require(
        chat.model.sendReply(
          session: Self.session, chatID: "c1", transcript: Transcript()))
      chat.model.replyDrafts["c1"] = "and then"
      await sending.value

      #expect(chat.draft == "go on\n\nand then")
    }
  }

  @Test("An account switch is never held @chat.AC536006")
  func anAccountSwitchIsSentWithoutAskingToHold() async throws {
    try await chat(.held(id: "h1")) { chat in
      chat.model.replyDrafts["c1"] = "/boss switch work"
      let sending = try #require(
        chat.model.sendReply(
          session: Self.session, chatID: "c1",
          transcript: Transcript(canHoldReplies: true)))
      await sending.value

      // The fake refuses a blocked send that did not ask to hold, as the daemon does.
      #expect(chat.draft == "/boss switch work")
      #expect(chat.shown == [])
    }
  }

  /// The iPhone's composer calls `send`, which does not draw held replies, so it does not ask.
  @Test("A send that is not from the composer is never held @chat.AC536006")
  func thePlainSendDoesNotAskToHold() async throws {
    try await chat(.held(id: "h1")) { chat in
      let isSent = await chat.model.send("go on", session: Self.session, chatID: "c1")
      #expect(!isSent)
    }
  }
}
