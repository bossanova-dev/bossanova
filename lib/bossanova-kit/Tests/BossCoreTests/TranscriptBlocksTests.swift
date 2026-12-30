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
      case .prose(_, let t): "prose \(t)"
      case .work(_, let rows, _, _): "work \(rows.count)"
      case .event(_, _, let actor, let t, _, _): "event \(actor) \(t)"
      case .handover(_, let h, _): "handover \(h.to)"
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

  @Test func theFirstAnswerShowsTheCallsFoldAndTheReplyFollows() {
    let messages = [
      m(0, .user, "Fix it", at: "2026-11-30T10:00:00Z"),
      m(1, .assistant, "On it.", at: "2026-11-30T10:00:05Z"),
      m(2, .tool, "Read", at: "2026-11-30T10:01:00Z", kind: "step", verb: "Read"),
      m(3, .assistant, "Found it.", at: "2026-11-30T10:02:00Z"),
      m(4, .tool, "Edited", at: "2026-11-30T10:03:00Z", kind: "step", verb: "Edited"),
      m(5, .assistant, "Done.", at: "2026-11-30T10:41:00Z"),
    ]
    let blocks = TranscriptFolding.blocks(messages, role: .person)
    #expect(kinds(blocks) == ["user Fix it", "prose On it.", "work 3", "prose Done."])
    if case .work(_, _, let start, let end) = blocks[2] {
      #expect(TranscriptFolding.workLabel(startedAt: start, endedAt: end, live: false, now: .now) == "Worked for 40m 55s", "from the words before it to the reply after it")
    }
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
