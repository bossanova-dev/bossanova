import Foundation
import Testing

@testable import BossCore

private func session(_ kind: AttentionKind, _ change: (inout Session) -> Void = { _ in }) -> Session {
  var s = Session(id: "s", title: "Retry failed payments")
  s.agentName = "claude"
  s.attention = Attention(kind: kind, targetChatID: "c")
  change(&s)
  return s
}

@Test func aQuestionIsShownWithItsAnswersAndWhatWasSaidBefore() throws {
  let asked = ChatQuestion(id: "q", text: "Retry the **same day**?", options: ["Same day", "Next morning"], hasFreeText: true)
  let transcript = Transcript(messages: [
    ChatMessage(id: 0, role: .assistant, text: "Cards fail at 02:00."), ChatMessage(id: 1, role: .assistant, text: "", question: asked),
  ])
  let item = try #require(WatchItem(session(.question), transcript: transcript))
  #expect(item.kind == .question)
  #expect(item.text == "Retry the same day?")
  #expect(item.note == "Cards fail at 02:00.")
  #expect(item.choices.map(\.title) == ["Same day", "Next morning"])
  #expect(item.takesWords && item.phoneOnly.isEmpty)
  // A notification makes the same item from the question alone, so one is known for the other.
  let noticed = WatchItem(asked, sessionID: "s", chatID: "c", session: "Retry failed payments", agent: "Claude")
  #expect(noticed.mark == item.mark)
  #expect(WatchItem(notice: [WatchItem.noticeKey: noticed.noticeValue]) == noticed)
}

@Test func aQuestionAskedInWordsShowsTheQuestionItself() throws {
  let old = ChatQuestion(id: "old", text: "Which one?", options: ["A", "B"])
  let transcript = Transcript(messages: [
    ChatMessage(id: 0, role: .assistant, text: "", question: old), ChatMessage(id: 1, role: .user, text: "A"),
    ChatMessage(id: 2, role: .assistant, text: "Both pages load now.\n\nShould I open the pull request?"),
  ])
  let item = try #require(WatchItem(session(.question), transcript: transcript))
  #expect(item.text == "Should I open the pull request?")
  #expect(item.note == "Both pages load now.")
  #expect(item.choices.isEmpty && item.takesWords)
}

@Test("only a command shown in full is allowed from the watch @chat.AC546003") func onlyACommandShownInFullIsApprovedFromTheWatch() {
  func item(_ change: (inout ChatQuestion) -> Void = { _ in }) -> WatchItem {
    var q = ChatQuestion(
      id: "q", title: "Bash command", text: "Do you want to proceed?", options: ["Yes", "Yes, and don’t ask again", "No, and tell Claude what to do"],
      kind: "permission", detail: "pnpm db:migrate --env staging")
    change(&q)
    return WatchItem(q, sessionID: "s", chatID: "c", session: "Nightly backups", agent: "Claude")
  }
  #expect(item().lead == "Claude wants to run")
  #expect(item().text == "pnpm db:migrate --env staging")
  #expect(item().choices == [.init(index: 0, title: "Yes"), .init(index: 2, title: "No")])
  for unsafe in [item { $0.isDetailTruncated = true }, item { $0.detail = String(repeating: "x ", count: 500) }, item { $0.warning = "This deletes files." }] {
    #expect(unsafe.choices.isEmpty)
    #expect(!unsafe.phoneOnly.isEmpty)
  }
}

@Test func aMergeIsPinnedToTheCommitItWasOfferedAt() throws {
  let ready = session(.merge) {
    ($0.prNumber, $0.prURL, $0.prHeadSHA, $0.checks) = (7, "https://github.com/o/r/pull/7", "abc", .passed)
    ($0.prAddedLines, $0.prDeletedLines, $0.attention.actions) = (182, 47, [.merge])
  }
  let item = try #require(WatchItem(ready))
  #expect(item.phoneOnly.isEmpty)
  #expect(item.note == "Checks pass · +182 −47")
  #expect(item.head == "abc")
  var moved = ready
  moved.prHeadSHA = "def"
  #expect(WatchItem(moved)?.mark != item.mark)
  var unverified = ready
  unverified.attention.isUnverified = true
  #expect(WatchItem(unverified)?.phoneOnly.isEmpty == false)
}

@Test func anAnswerCanBeSpokenByItsNameOrPlace() {
  let asked = ChatQuestion(id: "q", text: "Which region?", options: ["eu-west-1", "us-east-1"], hasFreeText: true)
  let item = WatchItem(asked, sessionID: "s", chatID: "c", session: "Images", agent: "Codex")
  #expect(item.choice(spoken: "The second one.")?.index == 1)
  #expect(item.choice(spoken: "EU west 1")?.index == 0)
  #expect(item.choice(spoken: "Two")?.index == 1)
  #expect(item.choice(spoken: "The second one, but only for images") == nil)
}

@Test func anAnsweredItemLeavesAndANoticedOneJoins() throws {
  let first = WatchItem(ChatQuestion(id: "1", text: "One?"), sessionID: "a", chatID: "c", session: "A", agent: "Claude")
  let second = WatchItem(ChatQuestion(id: "2", text: "Two?"), sessionID: "b", chatID: "c", session: "B", agent: "Claude")
  let state = WatchState(needs: [first], needsCount: 14, asOf: Date())
  let now = Date()
  #expect(state.leaving([.init(first, at: now)]).needsCount == 13)
  // Its session can go on asking for a moment with no question left to show, until it asks anew.
  var stale = WatchItem(kind: .question, sessionID: "a", chatID: "c", session: "A", agent: "Claude", since: now.addingTimeInterval(-60))
  stale.text = "Has a question for you"
  #expect(WatchState(needs: [stale], asOf: now).leaving([.init(first, at: now)]).needs.isEmpty)
  stale.since = now.addingTimeInterval(5)
  #expect(WatchState(needs: [stale], asOf: now).leaving([.init(first, at: now)]).needs == [stale])
  let more = state.adding(second)
  #expect(more.needs.map(\.sessionID) == ["b", "a"])
  #expect(more.needsCount == 15)
  #expect(more.adding(second) == more)
}

@Test func eachTaskOfASessionIsAThingOfItsOwn() throws {
  var s = session(.question) { $0.attention.humanTaskID = "t1" }
  s.humanTasks = [
    HumanTask(id: "t1", chatID: "c", title: "Which plan first?", body: "**Pro** earns more.", options: ["Pro", "Free"]),
    HumanTask(id: "t2", chatID: "c", title: "Pay once with a real card"),
    HumanTask(id: "t3", chatID: "c", title: "Not theirs", assigneeUserID: "someone-else"),
  ]
  let items = WatchItem.all(s)
  #expect(items.map(\.id) == ["s/t1", "s/t2"])
  #expect(items[0].text == "Which plan first?" && items[0].note == "Pro earns more." && items[0].choices.map(\.title) == ["Pro", "Free"])
  #expect(items.allSatisfy { $0.takesWords })
  // An answer is given from the body, so none of it is left out.
  let long = HumanTask(id: "t4", chatID: "c", title: "Long", body: String(repeating: "word ", count: 399) + "last")
  #expect(WatchItem(long, sessionID: "s", session: "Paid plans", agent: "Claude").note.hasSuffix("last"))
  // One session, however much it asks.
  let state = WatchState(needs: items, needsCount: 3, asOf: Date())
  let left = state.leaving([.init(items[0], at: Date())])
  #expect(left.needs == [items[1]] && left.needsCount == 3 && left.needsLeftOut == 2)
  #expect(left.leaving([.init(items[1], at: Date())]).needsCount == 2)
  #expect(state.item("s/t2") == items[1] && state.item("s") == items[0])
  // An alert that names no question adds nothing to what is known.
  #expect(state.adding(WatchItem(.answer, sessionID: "s", session: "Retry failed payments", agent: "Claude")) == state)
}

@Test func anItemFromAnotherVersionIsStillShown() throws {
  let old = #"{"kind":"question","sessionID":"s","text":"Which region?","choices":[{"index":0,"title":"eu"}],"takesWords":true,"later":1}"#
  let item = try #require(WatchItem(notice: [WatchItem.noticeKey: old]))
  #expect(item.text == "Which region?" && item.choices.map(\.title) == ["eu"] && item.takesWords)
}

@Test func messagesSurviveTheTripBetweenWatchAndPhone() {
  let item = WatchItem(ChatQuestion(id: "1", text: "One?"), sessionID: "a", chatID: "c", session: "A", agent: "Claude")
  let request = WatchRequest(.answer(item, .words("Yes, go on")))
  #expect(WatchWire.open(WatchRequest.self, WatchWire.request, in: WatchWire.pack(request, as: WatchWire.request)) == request)
}

@Test func packedSpeechComesBackCloseToWhatWasSaid() throws {
  // A vowel's worth of tones, swelling and fading as speech does.
  let samples = (0..<16_001).map { i -> Int16 in
    let t = Double(i) / VoiceCodec.sampleRate
    let voice = sin(2 * .pi * 140 * t) + 0.6 * sin(2 * .pi * 710 * t) + 0.3 * sin(2 * .pi * 2200 * t)
    return Int16(voice * 7000 * (0.15 + 0.85 * abs(sin(2 * .pi * 3 * t))))
  }
  var step = 0
  let pieces = stride(from: 0, to: samples.count, by: 4000).map { VoiceCodec.pack(Array(samples[$0..<min($0 + 4000, samples.count)]), step: &step) }
  #expect(pieces.reduce(0) { $0 + $1.count } < samples.count * 2 / 3)
  let heard = pieces.flatMap(VoiceCodec.unpack)
  try #require(heard.count == samples.count)
  let signal = samples.reduce(0.0) { $0 + Double($1) * Double($1) }
  let noise = zip(samples, heard).reduce(0.0) { $0 + pow(Double($1.0) - Double($1.1), 2) }
  #expect(10 * log10(signal / noise) > 20)
  #expect(VoiceCodec.unpack(Data([1, 2])) == [])
}
