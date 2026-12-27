import Foundation
import Testing

@testable import BossCore

@Suite struct ChatOutboxTests {
  func user(_ id: Int, _ text: String) -> ChatMessage { ChatMessage(id: id, role: .user, text: text) }
  func agent(_ id: Int, _ text: String) -> ChatMessage { ChatMessage(id: id, role: .assistant, text: text) }

  @Test func aReplyWaitsUntilTheTranscriptShowsItsTurn() {
    let before = [user(0, "hi"), agent(1, "hello")]
    let outbox = [OutboxEntry(text: "progress?", hasFiles: false, messages: before)]

    #expect(ChatOutbox.reconcile(outbox, with: before) == outbox, "the agent has not recorded it yet")
    #expect(ChatOutbox.reconcile(outbox, with: before + [user(2, " progress? ")]).isEmpty)
  }

  @Test func theSameWordsSentTwiceEachWaitForTheirOwnTurn() {
    let before = [user(0, "ok"), agent(1, "done")]
    let first = OutboxEntry(text: "ok", hasFiles: false, messages: before)
    let second = OutboxEntry(text: "ok", hasFiles: false, messages: before)
    #expect(ChatOutbox.reconcile([first], with: before) == [first], "the earlier ok was already there")

    let one = ChatOutbox.reconcile([first, second], with: before + [user(2, "ok")])
    #expect(one.map(\.id) == [second.id], "the oldest takes the new turn")
    #expect(ChatOutbox.reconcile(one, with: before + [user(2, "ok")]) == one, "reconciling again changes nothing")
    #expect(ChatOutbox.reconcile(one, with: before + [user(2, "ok"), user(3, "ok")]).isEmpty)
  }

  /// The daemon types the stored files' paths ahead of the words.
  @Test func aReplyWithFilesMatchesATurnThatStartsWithFiles() {
    let outbox = [OutboxEntry(text: "see this", hasFiles: true, messages: [])]
    let typed = "/tmp/bossd-chat-uploads-502/upload-1882.png see this"

    #expect(ChatOutbox.reconcile(outbox, with: [agent(0, typed)]) == outbox, "only the person's turns count")
    #expect(ChatOutbox.reconcile(outbox, with: [user(0, "see this")]) == outbox, "that turn has no file")
    #expect(ChatOutbox.reconcile(outbox, with: [user(0, typed)]).isEmpty)
    #expect(ChatOutbox.reconcile(outbox, with: [user(0, "[Image #2] see this")]).isEmpty, "a pasted image's own mark")
  }

  /// Claude records a file as its path, or an image sometimes as `[Image #1]`
  /// (`withAttachmentPaths` in `services/bossd/api/daemon/send_chat_message.go` types the paths).
  @Test(
    "A turn with files is its reply however the agent records them @chat.AC536004",
    arguments: [
      (["a.png"], "", "/t/upload-1.png", true), (["a.png"], "", "[Image #1]", true), (["a.txt"], "", "[Image #1]", false),
      (["a.png"], "look", "/t/upload-1.png look", true), (["a.png"], "look", "/t/upload-1.png\nlook", true),
      (["a.png"], "look", "[Image #3] look", true), (["a.png"], "look", "/t/upload-1.png look here", false),
      (["a.png", "b.txt"], "look", "/t/upload-1.png /t/upload-2.txt look", true),
      (["a.png", "b.txt"], "look", "[Image #1] /t/upload-2.txt look", true),
      (["a.png", "b.txt"], "look", "/t/upload-2.txt /t/upload-1.png look", false),
      (["a.png", "b.png"], "", "[Image #1] [Image #2]", true), (["a.png", "b.png"], "", "[Image #1]", false),
      (["a.png"], "", "/t/upload-1.png /t/upload-2.png", false),
    ])
  func aTurnWithUploadsIsItsReply(names: [String], words: String, turn: String, isIt: Bool) {
    let files = names.map { ReplyFile.upload(id: $0, name: $0) }
    let outbox = [OutboxEntry(text: words, hasFiles: true, messages: [], original: .init(words: words, files: files))]
    #expect(ChatOutbox.reconcile(outbox, with: [user(0, turn)]).isEmpty == isIt)
  }

  /// A file on this Mac goes as its path in the words.
  @Test(
    "A turn with this Mac's files is its reply however the agent records them @chat.AC536004",
    arguments: [
      (["/Users/d/My Shot.png"], "", "/Users/d/My\\ Shot.png", true), (["/Users/d/My Shot.png"], "", "[Image #1]", true),
      (["/t/a.PNG"], "look", "[Image #1] look", true), (["/t/a.png"], "look", "[Image #1]\nlook", true),
      (["/t/a.png"], "look", "[Image #1] look here", false), (["/t/a.png"], "look", "/t/b.png look", false),
      (["/t/a.log"], "", "[Image #1]", false), (["/t/b.log", "/t/a.png"], "look", "/t/b.log [Image #1] look", true),
      (["/t/a.png", "/t/b.png"], "", "[Image #1] [Image #2]", true), (["/t/a.png", "/t/b.png"], "", "[Image #1]", false),
      ([], "[Image #1]", "[Image #1]", true), ([], "look", "[Image #1] look", false),
    ])
  func aTurnWithLocalFilesIsItsReply(paths: [String], words: String, turn: String, isIt: Bool) {
    let text = LocalAttachments.message(paths: paths, text: words)
    let outbox = [
      OutboxEntry(text: text, hasFiles: false, messages: [], original: .init(words: words, files: paths.map(ReplyFile.path)))
    ]
    #expect(ChatOutbox.reconcile(outbox, with: [user(0, turn)]).isEmpty == isIt)
  }

  @Test func aTurnThatOnlyEndsInTheWordsOfAReplyWithFilesIsNotThatReply() {
    let outbox = [OutboxEntry(text: "yes", hasFiles: true, messages: [])]
    #expect(ChatOutbox.reconcile(outbox, with: [user(0, "I think yes")]) == outbox)
  }

  /// Codex takes a skill as `$name`, so the daemon types it that way and the transcript has it so.
  @Test("A skill command settles however the agent writes it @chat.AC536004", arguments: ["$boss-repair 12", "/boss-repair  12"])
  func aSkillCommandSettlesOnTheAgentsOwnSpelling(turn: String) {
    let outbox = [OutboxEntry(text: "/boss-repair 12", hasFiles: false, messages: [])]
    #expect(ChatOutbox.reconcile(outbox, with: [user(0, "$boss-review 12")]) == outbox, "another command")
    #expect(ChatOutbox.reconcile(outbox, with: [user(0, turn)]).isEmpty)
  }

  /// A read brings only the newest messages, so a new turn pushes the oldest one out.
  @Test("Repeated words settle in a chat at the read limit @chat.AC536004")
  func repeatedWordsSettleInAChatAtTheReadLimit() {
    func said(_ id: Int, _ role: ChatMessage.Role, _ text: String) -> ChatMessage {
      ChatMessage(id: id, role: role, text: text, timestamp: "2026-12-26T10:00:00.\(String(format: "%03d", id))Z")
    }
    let before = [said(0, .user, "continue")] + (1..<Transcript.readLimit).map { said($0, .assistant, "step") }
    let outbox = [OutboxEntry(text: "continue", hasFiles: false, messages: before)]
    #expect(ChatOutbox.reconcile(outbox, with: before) == outbox)

    let after = Array((before + [said(Transcript.readLimit, .user, "continue")]).suffix(Transcript.readLimit))
    #expect(ChatOutbox.reconcile(outbox, with: after).isEmpty)
  }
}

@Suite struct HeldReplyOutboxTests {
  func user(_ id: Int, _ text: String) -> ChatMessage { ChatMessage(id: id, role: .user, text: text) }

  func reply(_ id: String, _ state: HeldReply.State = .waiting, _ text: String = "go on") -> HeldReply {
    HeldReply(id: id, state: state, text: text, reason: "The agent is waiting on a prompt in its terminal")
  }

  func transcript(_ replies: [HeldReply], _ messages: [ChatMessage] = []) -> Transcript {
    Transcript(messages: messages, heldReplies: replies, canHoldReplies: true)
  }

  func read(_ outbox: [OutboxEntry], _ transcript: Transcript, askedAt: ContinuousClock.Instant = .now) -> [OutboxEntry] {
    ChatOutbox.read(outbox, transcript, askedAt: askedAt)
  }

  /// What the chat draws: each shown entry's words and status line.
  func drawn(_ outbox: [OutboxEntry]) -> [String] {
    outbox.filter(\.isShown).map { entry in
      [entry.bubbleText, entry.note(isAnswerableHere: false)?.status].compactMap { $0 }.joined(separator: " | ")
    }
  }

  func sending(_ text: String = "go on") -> OutboxEntry { OutboxEntry(text: text, hasFiles: false, messages: []) }

  /// Sent, answered as held, then read back.
  func accepted(_ id: String = "h1") -> [OutboxEntry] {
    let entry = sending()
    return read(ChatOutbox.held([entry], entry: entry.id, as: id), transcript([reply(id)]))
  }

  @Test("A reply listed before its send answers shows once @chat.AC536004")
  func aReadThatListsTheReplyBeforeItsSendAnswersShowsItOnce() {
    let entry = sending()
    let listed = read([entry], transcript([reply("h1")]))
    #expect(drawn(listed) == ["go on | Waiting"])

    let answered = ChatOutbox.held(listed, entry: entry.id, as: "h1")
    #expect(drawn(answered) == ["go on | Waiting"])
    #expect(answered.map(\.id) == [entry.id])
  }

  /// The daemon reads its queue last, so a read asked for before the send can list the reply.
  @Test("A read asked for just before a send does not draw the reply twice @chat.AC536004", arguments: [true, false])
  func aReadThatOverlapsTheSendDrawsTheReplyOnce(isAnswerLost: Bool) {
    let before = ContinuousClock.now
    let entry = sending()
    var outbox = ChatOutbox.read([entry], transcript([reply("h1")]), askedAt: before)
    #expect(outbox.map(\.id) == [entry.id])

    outbox = isAnswerLost ? ChatOutbox.lostSend(outbox, entry: entry.id) : ChatOutbox.held(outbox, entry: entry.id, as: "h1")
    outbox = read(outbox, transcript([reply("h1")]))
    #expect(drawn(outbox) == ["go on | Waiting"])
    #expect(outbox.map(\.id) == [entry.id])
  }

  @Test func aReplyWithTheSameWordsFromAnotherDeviceShowsAtTheNextRead() {
    let before = ContinuousClock.now
    let entry = sending()
    var outbox = ChatOutbox.read([entry], transcript([reply("h9")]), askedAt: before)
    outbox = ChatOutbox.held(outbox, entry: entry.id, as: "h1")
    outbox = read(outbox, transcript([reply("h9"), reply("h1")]))
    #expect(drawn(outbox) == ["go on | Waiting", "go on | Waiting"])
  }

  @Test func anIdTheReadAdoptedOnItsOwnJoinsTheEntryThatSentIt() {
    let entry = sending()
    // The daemon's words differ from what was typed, so the read cannot tell they are the same.
    let listed = read([entry], transcript([reply("h1", .waiting, "go on, trimmed")]))
    #expect(listed.count == 2)

    let answered = ChatOutbox.held(listed, entry: entry.id, as: "h1")
    #expect(drawn(answered) == ["go on | Waiting"])
    #expect(answered.map(\.id) == [entry.id])
  }

  @Test func aReplyHeldOnAnotherDeviceShowsOnceHoweverOftenItIsRead() {
    let once = read([], transcript([reply("h9")]))
    let twice = read(once, transcript([reply("h9")]))
    #expect(drawn(twice) == ["go on | Waiting"])
  }

  @Test func theSameWordsTypedInTheTerminalDoNotRemoveAWaitingReply() {
    let waiting = accepted()
    let typed = read(waiting, transcript([reply("h1")], [user(0, "go on")]))
    #expect(drawn(typed) == ["go on | Waiting"])

    let sent = read(typed, transcript([], [user(0, "go on")]))
    #expect(drawn(sent) == ["go on"], "the earlier turn was not this reply's")
    #expect(drawn(read(sent, transcript([], [user(0, "go on"), user(1, "go on")]))) == [])
  }

  @Test("A delivered reply neither vanishes nor doubles @chat.AC536004")
  func aDeliveredReplyNeitherVanishesNorDoublesOnTheWayIntoTheTranscript() {
    let waiting = accepted()
    let delivering = read(waiting, transcript([reply("h1", .delivering)]))
    #expect(drawn(delivering) == ["go on | Sending…"])

    let gone = read(delivering, transcript([]))
    #expect(drawn(gone) == ["go on"], "delivered, not yet a turn")

    let recorded = read(gone, transcript([], [user(0, "go on")]))
    #expect(drawn(recorded) == [])
  }

  @Test func aTurnRecordedWhileStillBeingDeliveredIsNotDrawnTwice() {
    let delivering = read(accepted(), transcript([reply("h1", .delivering)]))
    let both = read(delivering, transcript([reply("h1", .delivering)], [user(0, "go on")]))
    #expect(drawn(both) == [])
    #expect(drawn(read(both, transcript([reply("h1", .delivering)], [user(0, "go on")]))) == [])
  }

  @Test("A read asked for before a reply was held says nothing about it @chat.AC536004")
  func onlyAReadAskedForAfterTheHoldSaysAReplyHasLeft() {
    let first = sending("one")
    let second = sending("two")
    var outbox = ChatOutbox.held([first, second], entry: first.id, as: "a")
    let askedAfterTheFirst = ContinuousClock.now
    outbox = ChatOutbox.held(outbox, entry: second.id, as: "b")

    let late = transcript([reply("a", .waiting, "one")], [user(0, "two")])
    outbox = read(outbox, late, askedAt: askedAfterTheFirst)
    #expect(drawn(outbox) == ["one | Waiting", "two | Waiting"], "it could not have known of the second")

    #expect(drawn(read(outbox, transcript([reply("a", .waiting, "one")]))) == ["one | Waiting", "two"])
  }

  @Test func aReplyAStaleReadLeftOutIsWaitingAgainOnceListed() {
    let gone = read(accepted(), transcript([]))
    #expect(drawn(read(gone, transcript([reply("h1")]))) == ["go on | Waiting"])
  }

  /// The daemon then leaves the replies out and does not say that it can hold any.
  @Test("A read that could not see the queue says nothing about it @chat.AC536008")
  func aReadThatCouldNotSeeTheQueueSaysNothingAboutIt() {
    let waiting = accepted()
    #expect(drawn(read(waiting, Transcript(messages: [user(0, "go on")]))) == ["go on | Waiting"])
  }

  @Test func aChatStillBeingReadForgetsNothing() {
    let waiting = accepted()
    #expect(read(waiting, .awaitingAnswer) == waiting)
  }

  @Test("A reply that left the queue without a turn keeps its words @chat.AC536008")
  func aReplyThatLeftAndNeverShowedIsKeptAsUnaccounted() {
    let gone = read(accepted(), transcript([]))
    let kept = ChatOutbox.forget(gone, released: ["h1"])
    #expect(drawn(kept) == ["go on | Not confirmed"])
    #expect(kept[0].note(isAnswerableHere: true)?.actions == [.edit, .dismiss])

    #expect(drawn(read(kept, transcript([reply("h1")]))) == ["go on | Waiting"], "it was still queued")
    #expect(drawn(read(kept, transcript([], [user(0, "go on")]))) == [], "it was delivered late")
  }

  /// An account switch stops the chat and moves its waiting replies to the one that replaces it.
  @Test("A reply that left a stopped chat says so at once @chat.AC536012")
  func aReplyThatLeftAStoppedChatSaysSoAtOnce() {
    let left = ChatOutbox.forget(read(accepted(), transcript([])), released: ["h1"], hasStopped: true)
    #expect(drawn(left) == ["go on | No longer waiting here"])
    #expect(drawn(read(left, transcript([reply("h1")]))) == ["go on | Waiting"], "the switch did not happen")

    let resent = sending()
    let both = ChatOutbox.sent(left + [resent], entry: resent.id)
    #expect(drawn(read(both, transcript([], [user(0, "go on")]))) == ["go on | No longer waiting here"], "the turn is the later one's")

    let delivering = read(read(accepted(), transcript([reply("h1", .delivering)])), transcript([]))
    let typed = ChatOutbox.forget(delivering, released: ["h1"], hasStopped: true)
    #expect(drawn(typed) == ["go on | Not confirmed"], "the agent may have had it before it stopped")
  }

  /// A daemon that briefly cannot read the queue lists nothing.
  @Test("A queued reply first seen on another device comes back once listed again @chat.AC536008")
  func anAdoptedReplyDroppedForNotBeingListedReturnsWithTheNextListing() {
    let unlisted = read(read([], transcript([reply("h9")])), transcript([]))
    let dropped = ChatOutbox.forget(unlisted, released: ["h9"])
    #expect(drawn(dropped) == [])
    #expect(drawn(read(dropped, transcript([reply("h9")]))) == ["go on | Waiting"])
  }

  @Test("A send that was never answered keeps its words until a read says @chat.AC536009")
  func aLostSendIsClaimedByTheReadThatListsItOrItsTurn() {
    let entry = sending()
    let lost = ChatOutbox.lostSend([entry], entry: entry.id)
    #expect(drawn(lost) == ["go on | Not confirmed"])
    #expect(lost[0].note(isAnswerableHere: false)?.actions == [.edit, .dismiss])
    #expect(lost[0].note(isAnswerableHere: false, isAgentWorking: true)?.actions == [.dismiss], "it may have it queued")
    #expect(drawn(read(lost, transcript([reply("h1")]))) == ["go on | Waiting"])
    #expect(drawn(read(lost, transcript([], [user(0, "go on")]))) == [])

    let claimed = read([entry], transcript([reply("h1")]))
    #expect(drawn(ChatOutbox.lostSend(claimed, entry: entry.id)) == ["go on | Waiting"], "the read knows better")
  }

  /// The read that follows a lost answer can fail, and a poll already on its way then lands after it.
  @Test("A read asked for while a send was out lists it, not a second reply @chat.AC536009")
  func aReadAskedForWhileASendWasOutListsThatSend() {
    let entry = sending()
    let askedAt = ContinuousClock.now
    let lost = ChatOutbox.lostSend([entry], entry: entry.id)

    let listed = read(lost, transcript([reply("h1")]), askedAt: askedAt)
    #expect(drawn(listed) == ["go on | Waiting"])
    #expect(drawn(read(listed, transcript([], [user(0, "go on")]))) == [], "nothing is left to send again")
  }

  @Test("A read asked for before a lost send began says nothing about it @chat.AC536009")
  func aReadAskedForBeforeALostSendBeganDoesNotSettleIt() {
    let askedAt = ContinuousClock.now
    let entry = sending()
    let lost = ChatOutbox.lostSend([entry], entry: entry.id)

    let other = read(lost, transcript([], [user(0, "go on")]), askedAt: askedAt)
    #expect(drawn(other) == ["go on | Not confirmed"], "someone typed the same words at the terminal")
    let listed = read(lost, transcript([reply("h1")]), askedAt: askedAt)
    #expect(drawn(listed) == ["go on | Not confirmed"], "it may be this reply or another device's, so the next read says")
  }

  @Test("A read older than the one that found a reply's turn does not draw it again @chat.AC536004")
  func aReadOlderThanTheOneThatFoundTheTurnStillListsTheSameReply() {
    let entry = sending()
    let askedAt = ContinuousClock.now
    let done = transcript([], [user(0, "go on")])
    let found = ChatOutbox.lostSend(ChatOutbox.track([entry], done, askedAt: .now), entry: entry.id)
    #expect(drawn(found) == ["go on"], "drawn until the chat shows its turn")

    let listed = read(found, transcript([reply("h1")]), askedAt: askedAt)
    #expect(listed.map(\.id) == [entry.id])
    #expect(drawn(read(listed, done)) == [])
  }

  @Test func aReplyTypedAtOnceIsNotTakenForAnotherDevicesWithTheSameWords() {
    let entry = sending()
    let askedAt = ContinuousClock.now
    let outbox = ChatOutbox.sent([entry], entry: entry.id)
    #expect(drawn(read(outbox, transcript([reply("h9")]), askedAt: askedAt)) == ["go on", "go on | Waiting"])
  }

  @Test("A turn goes to the reply that was sent before one that may not have been @chat.AC536009")
  func aTurnGoesToTheReplyKnownToBeSent() {
    let first = sending()
    let second = sending()
    var outbox = ChatOutbox.lostSend([first, second], entry: first.id)
    outbox = read(ChatOutbox.sent(outbox, entry: second.id), transcript([], [user(0, "go on")]))
    #expect(drawn(outbox) == ["go on | Not confirmed"])
    #expect(outbox.map(\.id) == [first.id])
    #expect(drawn(read(outbox, transcript([], [user(0, "go on"), user(1, "go on")]))) == [], "the first came after all")
  }

  @Test("A held reply goes to the send still out before one that was lost @chat.AC536009")
  func aListingGoesToTheSendStillOut() {
    let first = sending()
    let second = sending()
    let listed = read(ChatOutbox.lostSend([first, second], entry: first.id), transcript([reply("h2")]))
    #expect(drawn(listed) == ["go on | Not confirmed", "go on | Waiting"])
    let answered = ChatOutbox.held(listed, entry: second.id, as: "h2")
    #expect(drawn(answered) == ["go on | Not confirmed", "go on | Waiting"])
    #expect(drawn(read(answered, transcript([reply("h1"), reply("h2")]))) == ["go on | Waiting", "go on | Waiting"])
  }

  @Test("A lost send that took another's held reply gives it up, not its words @chat.AC536009")
  func aLostSendGivesUpAHeldReplyThatWasNotItsOwn() {
    let lost = sending()
    let claimed = read(ChatOutbox.lostSend([lost], entry: lost.id), transcript([reply("h2")]))
    let second = sending()
    let answered = ChatOutbox.held(claimed + [second], entry: second.id, as: "h2")
    #expect(drawn(answered) == ["go on | Not confirmed", "go on | Waiting"])
    #expect(answered.map(\.id) == [lost.id, second.id])
  }

  @Test func aTurnReadBeforeAReplyWasSentGoesToTheLostOne() {
    let lost = sending()
    let askedAt = ContinuousClock.now
    let again = sending()
    let outbox = read(
      ChatOutbox.lostSend([lost], entry: lost.id) + [again], transcript([], [user(0, "go on")]), askedAt: askedAt)
    #expect(outbox.map(\.id) == [again.id], "it was not sent yet")
  }

  @Test func anUnconfirmedReplyThatArrivedDoesNotStrandTheSameWordsSentAgain() {
    let arrived = transcript([reply("h1", .unconfirmed, "continue")], [user(0, "continue")])
    let again = OutboxEntry(text: "continue", hasFiles: false, messages: arrived.messages)
    var outbox = read([], arrived) + [again]
    outbox = ChatOutbox.sent(outbox, entry: again.id)
    let both = transcript([reply("h1", .unconfirmed, "continue")], [user(0, "continue"), user(1, "continue")])
    for _ in 0..<3 { outbox = read(outbox, both) }
    #expect(drawn(outbox) == ["continue | Not confirmed"], "still there to dismiss, and no Sent bubble")
  }

  @Test func twoQueuedRepliesWithTheSameWordsEachTakeOneTurn() {
    let first = reply("h1", .delivering, "continue")
    let second = reply("h2", .waiting, "continue")
    var outbox = read([], transcript([reply("h1", .waiting, "continue"), second]))
    for _ in 0..<2 { outbox = read(outbox, transcript([first, second], [user(0, "continue")])) }
    #expect(drawn(outbox) == ["continue | Waiting"])

    var delivering = second
    delivering.state = .delivering
    for _ in 0..<2 { outbox = read(outbox, transcript([delivering], [user(0, "continue")])) }
    #expect(drawn(outbox) == ["continue | Sending…"])
    outbox = read(outbox, transcript([], [user(0, "continue"), user(1, "continue")]))
    #expect(drawn(outbox) == [])
  }

  @Test("A reply first seen after its turn was recorded is not drawn beside it @chat.AC536004")
  func aReplyAdoptedAfterItsTurnIsRecordedShowsOnce() {
    let turn = ChatMessage(id: 1, role: .user, text: "go on", timestamp: "2026-12-26T10:00:05Z")
    let old = ChatMessage(id: 0, role: .user, text: "go on", timestamp: "2026-12-26T09:00:00Z")
    var held = reply("h1", .delivering)
    held.createdAt = ISO8601DateFormatter().date(from: "2026-12-26T10:00:00Z")

    #expect(drawn(read([], transcript([held], [old, turn]))) == [])
    #expect(drawn(read([], transcript([held], [old]))) == ["go on | Sending…"], "the old turn is not it")
  }

  @Test func readingTheSameTranscriptAgainChangesNothing() {
    let waiting = accepted()
    let lost = sending("other")
    let mixed = waiting + ChatOutbox.lostSend([lost], entry: lost.id) + [sending()]
    let seen = transcript([reply("h1", .delivering), reply("h2")], [user(0, "go on")])

    let once = read(mixed, seen)
    #expect(read(once, seen) == once)
    #expect(ChatOutbox.reconcile(once, with: seen.messages) == once)
  }

  @Test func aWithdrawnReplyIsNotBroughtBackByAnEarlierRead() {
    let waiting = accepted()
    let taking = ChatOutbox.takingBack(waiting, entry: waiting[0].id)
    #expect(drawn(read(taking, transcript([reply("h1")]))) == ["go on | Waiting"])
    #expect(taking[0].note(isAnswerableHere: false)?.actions == [], "one take back at a time")

    let earlier = ContinuousClock.now
    let done = ChatOutbox.removing(taking, entry: waiting[0].id)
    #expect(drawn(read(done, transcript([reply("h1")]), askedAt: earlier)) == [])
  }

  @Test func aSettledReplyIsForgottenOnceNoEarlierReadCanAnswer() {
    let waiting = accepted()
    let settled = ChatOutbox.removing(waiting, entry: waiting[0].id)
    let soon = read(settled, transcript([]))
    #expect(soon.count == 1, "a read asked for before may still list it")
    #expect(read(soon, transcript([]), askedAt: .now.advanced(by: ChatOutbox.longestRead + .seconds(1))).isEmpty)
  }

  /// The words of a files-only reply are empty, which every turn ends with.
  @Test("Another turn does not hide a reply that is only a file @chat.AC536004")
  func aFilesOnlyReplyStaysWhileAnotherTurnLands() {
    func file(_ state: HeldReply.State) -> HeldReply {
      var held = reply("f1", state, "")
      held.attachments = [.init(uploadID: "u1", name: "shot.png")]
      return held
    }
    var outbox = read([], transcript([reply("h1"), file(.waiting)]))
    outbox = read(outbox, transcript([file(.delivering)], [user(0, "go on")]))
    #expect(drawn(outbox) == ["shot.png | Sending…"])
    outbox = read(outbox, transcript([file(.unconfirmed)], [user(0, "go on")]))
    #expect(drawn(outbox) == ["shot.png | Not confirmed"], "the person is asked to check it")
    let another = [user(0, "go on"), user(1, "/tmp/bossd-chat-uploads/upload-7.txt")]
    outbox = read(read(outbox, transcript([file(.delivering)], another)), transcript([], another))
    #expect(drawn(outbox) == ["shot.png"], "a text file is not the picture")
    #expect(drawn(read(outbox, transcript([], another + [user(2, "/tmp/bossd-chat-uploads/upload-8.png")]))) == [])
  }

  @Test("A lost send does not claim another device's file @chat.AC536009")
  func aLostFilesOnlySendClaimsOnlyItsOwnUpload() {
    let mine = OutboxEntry(
      text: "", hasFiles: true, messages: [],
      original: .init(words: "", files: [.upload(id: "mine", name: "mine.png")]))
    let lost = ChatOutbox.lostSend([mine], entry: mine.id)
    var theirs = reply("h2", .waiting, "")
    theirs.attachments = [.init(uploadID: "phone", name: "phone.png")]
    #expect(drawn(read(lost, transcript([theirs]))) == ["mine.png | Not confirmed", "phone.png | Waiting"])

    var ours = reply("h1", .waiting, "")
    ours.attachments = [.init(uploadID: "mine", name: "mine.png")]
    #expect(drawn(read(lost, transcript([ours]))) == ["mine.png | Waiting"])
  }

  /// The daemon never sends a reply it gave up on, so one that left was cleared by a person.
  @Test("A failed reply that leaves the queue is not shown as sent @chat.AC536008")
  func aFailedReplyThatLeavesTheQueueIsNotShownAsSent() {
    let failed = read(accepted(), transcript([reply("h1", .failed)]))
    #expect(drawn(read(failed, transcript([]))) == ["go on | Not confirmed"])

    let theirs = read([], transcript([reply("h9", .failed)]))
    #expect(drawn(read(theirs, transcript([]))) == [])
  }

  @Test func aWithdrawalThatFindsNothingLeavesTheReplyToTheTranscript() {
    let waiting = accepted()
    let taking = ChatOutbox.takingBack(waiting, entry: waiting[0].id)
    let done = ChatOutbox.withdrewNothing(taking, entry: waiting[0].id)
    #expect(drawn(done) == ["go on"])
    #expect(drawn(read(done, transcript([], [user(0, "go on")]))) == [])
  }

  @Test("Each held state says where the reply stands and what can be done @chat.AC536003")
  func eachStateSaysWhereTheReplyStandsAndWhatCanBeDone() {
    func note(_ state: HeldReply.State, answerable: Bool = false) -> ReplyNote? {
      read([], transcript([reply("h1", state)]))[0].note(isAnswerableHere: answerable)
    }
    let terminal = "The agent is waiting on a prompt in its terminal"
    #expect(note(.waiting) == ReplyNote(status: "Waiting", reason: terminal, actions: [.takeBack]))
    #expect(note(.delivering) == ReplyNote(status: "Sending…"))
    #expect(note(.failed) == ReplyNote(status: "Not sent", reason: terminal, actions: [.edit], isProblem: true))
    #expect(note(.unconfirmed) == ReplyNote(status: "Not confirmed", reason: terminal, actions: [.dismiss]))
    #expect(
      note(.waiting, answerable: true)
        == ReplyNote(status: "Waiting", reason: "Sends after you answer below", actions: [.takeBack]),
      "the prompt is in the chat, so nothing sends the reader to the terminal")
  }

  @Test func aReplyWithFilesNamesThemAndOneThisDeviceCannotOpenSaysSo() {
    var held = reply("h1", .waiting, "see these")
    held.attachments = [.init(uploadID: "u1", name: "a.png"), .init(uploadID: "u2", name: "log.txt")]
    #expect(read([], transcript([held]))[0].bubbleText == "a.png\nlog.txt\nsee these")
  }

  @Test(
    "A reply this Mac cannot open can be dismissed but not taken back @chat.AC536002",
    arguments: [(HeldReply.State.waiting, [ReplyNote.Action]()), (.failed, [.dismiss]), (.unconfirmed, [.dismiss])])
  func aReplyThisMacCannotOpenOffersOnlyDismiss(state: HeldReply.State, actions: [ReplyNote.Action]) {
    let unreadable = read([], transcript([reply("h2", state, "")]))[0]
    #expect(unreadable.bubbleText == "Encrypted reply")
    #expect(unreadable.note(isAnswerableHere: false)?.actions == actions)
  }

  @Test("Each button names its reply @chat.AC536003")
  func eachButtonNamesTheReplyItActsOn() {
    #expect(accepted()[0].accessibilityLabel(for: .takeBack) == "Take back “go on”")
    let long = sending(String(repeating: "word ", count: 30))
    #expect(long.accessibilityLabel(for: .edit).hasSuffix("…”"))
    #expect(long.accessibilityLabel(for: .edit).count < 80)
  }

  @Test func onlyAOneLineAccountSwitchIsNeverHeld() {
    #expect(ChatOutbox.isSwitchCommand("/boss switch work"))
    #expect(ChatOutbox.isSwitchCommand("  /switch "))
    #expect(!ChatOutbox.isSwitchCommand("/boss switch\nthen carry on"))
    #expect(!ChatOutbox.isSwitchCommand("please /boss switch"))
    #expect(!ChatOutbox.isSwitchCommand("/switchfoo"))
  }

  @Test func aHeldAnswerIsSuccessWithNothingToAnnounce() {
    let outcome = SendOutcome(delivered: false, deliveryState: 5, noticeText: "Kept.", heldReplyID: "h1")
    #expect(outcome == .held(id: "h1"))
    #expect(outcome.notice == nil)
  }

  @Test("Typed words queue behind a permission prompt or a waiting reply @chat.AC536007")
  func typedWordsAreAnAnswerUnlessTheyWouldQueue() {
    let permission = ChatQuestion(id: "p", text: "Proceed?", kind: "permission")
    let menu = ChatQuestion(id: "q", text: "Which policy?")
    let holds = Transcript(canHoldReplies: true)
    let waiting = accepted()
    let failed = read(waiting, transcript([reply("h1", .failed)]))

    #expect(holds.queuesReply(behind: permission, agentName: "claude", replies: []))
    #expect(!holds.queuesReply(behind: menu, agentName: "claude", replies: []))
    #expect(holds.queuesReply(behind: menu, agentName: "codex", replies: []), "bossd closes only Claude's questions")
    #expect(!holds.queuesReply(behind: nil, agentName: "claude", replies: []))
    #expect(holds.queuesReply(behind: menu, agentName: "claude", replies: waiting))
    #expect(!holds.queuesReply(behind: menu, agentName: "claude", replies: failed))
    // A daemon that cannot hold queues nothing.
    #expect(!Transcript().queuesReply(behind: permission, agentName: "claude", replies: waiting))
  }
}
