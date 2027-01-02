import Foundation
import Testing

@testable import BossCore

/// After services/web/src/features/chat/lib/transcript.test.ts.
@Suite struct TranscriptBlocksTests {
  func m(_ id: Int, _ role: ChatMessage.Role, _ text: String, at: String = "", kind: String? = nil, verb: String? = nil) -> ChatMessage {
    ChatMessage(id: id, role: role, text: text, timestamp: at, stepVerb: verb, stepObject: verb == nil ? nil : "a.go", kind: kind)
  }

  func kinds(_ blocks: [TranscriptBlock]) -> [String] {
    blocks.map {
      switch $0 {
      case .user(_, let t): "user \(t)"
      case .prose(_, let t, let isComment): "\(isComment ? "comment" : "prose") \(t)"
      case .work(_, let rows, _): "work \(rows.count)"
      case .event(_, _, let actor, let t, _, _): "event \(actor) \(t)"
      case .handover(_, let h, _): "handover \(h.to)"
      case .sent(_, let messages): "sent \(messages.map { "\($0.from): \($0.text)" })"
      case .agents(_, let turns, _, _): "agents \(turns.messageCount)"
      }
    }
  }

  /// Only the newest messages are read, so a growing chat drops its oldest: what is left keeps its
  /// names, or the page would be drawn again and lose the reader's place.
  @Test func blocksKeepTheirNamesAsTheChatMovesOn() {
    let messages = (0..<12).map { i in
      m(i, i % 4 == 0 ? .user : .assistant, "Message \(i)", at: "2026-11-30T10:\(10 + i / 2):00Z")
    }
    let before = TranscriptFolding.blocks(Array(messages.prefix(10)), role: .person)
    let after = TranscriptFolding.blocks(Array(messages.dropFirst(2)), role: .person)
    #expect(Set(before.map(\.id)).count == before.count)
    #expect(before.dropFirst(2).map(\.id) == after.dropLast(2).map(\.id))
  }

  @Test("All the agent says shows, and the calls between fold @chat.AC569801")
  func everyCommentShowsAndTheCallsFold() {
    let messages = [
      m(0, .user, "Fix it", at: "2026-11-30T10:00:00Z"),
      m(1, .assistant, "On it.", at: "2026-11-30T10:00:05Z"),
      m(2, .tool, "Read", at: "2026-11-30T10:01:00Z", kind: "step", verb: "Read"),
      m(3, .assistant, "Found it.", at: "2026-11-30T10:02:00Z"),
      m(4, .tool, "Edited", at: "2026-11-30T10:03:00Z", kind: "step", verb: "Edited"),
      m(5, .assistant, "Done.", at: "2026-11-30T10:41:00Z"),
    ]
    let blocks = TranscriptFolding.blocks(messages, role: .person)
    #expect(kinds(blocks) == ["user Fix it", "comment On it.", "work 1", "comment Found it.", "work 1", "prose Done."])
  }

  @Test("What other agents sent gathers over the work, and a stretch between agents is one box @chat.AC572501")
  func whatOtherAgentsSentIsApart() {
    func sent(_ id: Int, _ name: String, _ text: String, at: String) -> ChatMessage {
      ChatMessage(id: id, role: .user, text: text, timestamp: at, kind: "text", sender: ChatSender(name: name))
    }
    let messages = [
      m(0, .user, "Is it out?", at: "2026-11-30T10:00:00Z"),
      m(1, .tool, "Ran", at: "2026-11-30T10:01:00Z", kind: "step", verb: "Ran"),
      sent(2, "Builder", "Done.", at: "2026-11-30T10:02:00Z"),
      m(3, .tool, "Ran", at: "2026-11-30T10:03:00Z", kind: "step", verb: "Ran"),
      sent(4, "", "Also done.", at: "2026-11-30T10:04:00Z"),
      m(5, .assistant, "Yes, since ten.", at: "2026-11-30T10:05:00Z"),
      ChatMessage(
        id: 6, role: .assistant, text: "", timestamp: "2026-11-30T10:06:00Z", kind: "agents",
        agentTurns: AgentTurns(id: "a", messageCount: 212, senderCount: 14, endedAt: "2026-11-30T12:00:00Z", lastText: "All merged.")),
    ]
    let blocks = TranscriptFolding.blocks(messages, role: .person)
    #expect(
      kinds(blocks) == [
        "user Is it out?", #"sent ["Builder: Done.", "Another agent: Also done."]"#, "work 2", "prose Yes, since ten.", "agents 212",
      ])
    #expect(TranscriptFolding.turns(blocks).map(\.text) == ["Is it out?"])
    #expect(TranscriptFolding.newestNews(blocks) == TranscriptFolding.time("2026-11-30T12:00:00Z"))
    #expect(AgentTurns.label(messages: 212, senders: 14) == "212 messages from 14 other agents")
  }

  @Test("What another agent sends after a reply begins a turn @chat.AC572501")
  func anotherAgentsMessageBeginsATurn() {
    let messages = [
      m(0, .assistant, "Ready.", at: "2026-11-30T09:00:00Z"),
      ChatMessage(
        id: 1, role: .user, text: "Green.", timestamp: "2026-11-30T12:00:00Z", kind: "text", sender: ChatSender(name: "Checks")),
      m(2, .tool, "Ran", at: "2026-11-30T12:01:00Z", kind: "step", verb: "Ran"),
      m(3, .assistant, "Pushed.", at: "2026-11-30T12:02:00Z"),
    ]
    let blocks = TranscriptFolding.blocks(messages, role: .person)
    #expect(kinds(blocks) == ["prose Ready.", #"sent ["Checks: Green."]"#, "work 1", "prose Pushed."])
    guard case .work(_, _, let startedAt) = blocks[2] else { return }
    #expect(startedAt == TranscriptFolding.time("2026-11-30T12:00:00Z"))
  }

  @Test("Only what the person said goes again after a sign-in @chat.AC572501")
  func anotherAgentsMessageIsNotSentAgain() {
    let signedOut = TranscriptBlock.prose(key: "e", text: SignedOutAgent.words, isComment: false)
    let asked = TranscriptBlock.user(key: "a", text: "Do X")
    let sent = TranscriptBlock.sent(key: "c", [])
    #expect(SignedOutAgent.unanswered([asked, sent, signedOut]) == "Do X")
    #expect(SignedOutAgent.unanswered([asked, .prose(key: "b", text: "Done.", isComment: false), sent, signedOut]) == nil)
  }

  @Test("A jump goes to the person's own message before or after what is on screen @chat.AC572502")
  func aJumpGoesToTheNextOwnMessage() {
    let own = ["a", "b", "c"]
    func go(_ isNext: Bool, last: String? = nil, _ places: [String: Double], isAtEnd: Bool = false) -> OwnMessageStep? {
      OwnMessageStep.from(last: last, own: own, places: places, isAtEnd: isAtEnd, isNext: isNext)
    }
    #expect(go(false, ["c": 300], isAtEnd: true) == .message("c"), "from the end, the last")
    #expect(go(false, last: "c", ["c": 300], isAtEnd: true) == .message("b"), "then the one before it")
    #expect(go(false, ["b": -50, "c": 300]) == .message("b"))
    #expect(go(false, ["b": 50, "c": 300]) == .message("a"), "one not drawn yet is over the page")
    #expect(go(true, ["b": -50, "c": 300]) == .message("c"))
    #expect(go(true, last: "c", ["c": 300]) == .end)
    #expect(OwnMessageStep.from(last: nil, own: [], places: [:], isAtEnd: true, isNext: false) == nil)
  }

  @Test("A fold says what it holds @chat.AC569801")
  func aFoldSaysWhatItHolds() {
    func label(_ calls: String...) -> String {
      TranscriptFolding.stepsLabel(calls.map { call in
        let words = call.split(separator: " ").map(String.init)
        return WorkRow(verb: words[0], object: words[1], result: "", isError: false)
      })
    }
    #expect(label("Read a.go", "Read b.go", "Read a.go", "Ran make") == "Read 2 files, ran 1 command")
    #expect(label("Ran a", "Searched b", "Asked c") == "Ran 1 command, ran 1 search, 1 other step")
    #expect(label("Used x", "Proposed y") == "2 steps")
    #expect(label("Edited files", "Ran make") == "Edited files, ran 1 command")
  }

  @Test func anAutomationsCommandOpensAsAnEventAndARepeatedLinkFolds() {
    let messages = [
      m(0, .user, "/boss-verify 12", kind: "command"),
      m(1, .event, "Linked PR #12", kind: "event"),
      m(2, .assistant, "Verifying."),
      m(3, .event, "Linked PR #12", kind: "event"),
    ]
    var withSource = messages
    withSource[1].eventSource = "github"
    withSource[3].eventSource = "github"
    #expect(kinds(TranscriptFolding.blocks(withSource, role: .verify)) == [
      "event Verify started /boss-verify 12", "event GitHub Linked PR #12", "prose Verifying.",
    ])
  }

  @Test func aQuestionStillWaitingIsLeftForTheDock() {
    let q = ChatQuestion(
      id: "q", title: "", text: "Which?", options: [], isAnswerable: true, isMultiSelect: false, hasFreeText: false, kind: "",
      detail: "", warning: "", isDetailTruncated: false, selectedOptionIndexes: [], freeText: "")
    var asked = m(1, .assistant, "Which?", kind: "question")
    asked.question = q
    #expect(kinds(TranscriptFolding.blocks([m(0, .user, "Go"), asked], role: .person)) == ["user Go"])
  }

  @Test func theStampSaysTodayYesterdayOrTheWeekday() {
    var calendar = Calendar(identifier: .gregorian)
    calendar.timeZone = TimeZone(identifier: "UTC")!
    let now = ISO8601DateFormatter().date(from: "2026-11-19T14:00:00Z")!
    let stamp = { (at: String) in TranscriptFolding.stamp([m(0, .user, "Go", at: at)], now: now, calendar: calendar) }
    #expect(stamp("2026-11-19T09:12:00Z") == "Today at 09:12")
    #expect(stamp("2026-11-18T22:40:00Z") == "Yesterday 22:40")
    #expect(stamp("2026-11-16T10:02:00Z") == "Mon 10:02")
    #expect(stamp("") == nil, "a conversation with no time has no stamp")
    #expect(TranscriptFolding.stamp([], now: now, calendar: calendar) == nil)
  }

  @Test func durationsReadAsTheWebsDo() {
    #expect(TranscriptFolding.duration(45) == "45s")
    #expect(TranscriptFolding.duration(190) == "3m 10s")
    #expect(TranscriptFolding.duration(41 * 60) == "41m")
    #expect(TranscriptFolding.duration(65 * 60) == "1h 05m")
  }
}

/// After services/web/src/features/chat/lib/chatActivity.test.ts.
@Suite struct ChatActivityTests {
  @Test func theLineFollowsTheSendThenTheStatus() {
    #expect(ChatActivity.of(status: .unknown, isSending: true, isRecorded: true) == .starting)
    #expect(ChatActivity.of(status: .idle, isSending: true, isRecorded: true) == .sending)
    #expect(ChatActivity.of(status: .idle, isSending: true, isRecorded: false) == .starting)
    #expect(ChatActivity.of(status: .working, isSending: false, isRecorded: true) == .working)
    #expect(ChatActivity.of(status: .stopped, isSending: false, isRecorded: true) == .asleep)
    #expect(ChatActivity.of(status: .idle, isSending: false, isRecorded: true) == nil)
    #expect(ChatActivity.of(status: .working, isSending: false, isRecorded: true)?.text(agent: "Claude") == "Claude is working.")
  }
}

@Test func aChatThatAsksNothingInWordsWaitsOnItsTerminal() {
  func said(_ text: String) -> Transcript { Transcript(messages: [ChatMessage(id: 0, role: .assistant, text: text)], exists: true) }
  #expect(said("Two ways to do it.\n\n**Which one?**\n\n- Merge now\n- Wait").asksInWords)
  let asked = said("Two ways to do it.\n\n**Which one?**\n\n- Merge now\n- Wait").askedInWords
  #expect(asked?.question == "Which one?" && asked?.rest == "Two ways to do it.\n\n\n- Merge now\n- Wait")
  #expect(!said("The Mac PR waits for its review, which is still running.").asksInWords)
  #expect(!Transcript(messages: [], exists: true).asksInWords)
}
