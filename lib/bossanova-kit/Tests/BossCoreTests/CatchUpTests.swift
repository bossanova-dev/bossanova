import Foundation
import Testing

@testable import BossCore

@Suite struct CatchUpTests {
  @Test func aPassGoesThroughEverySessionAndSaysWhatCameOfEach() {
    var pass = CatchUp(ids: ["a", "b", "c", "d"])
    pass.finish("a", .answered)
    #expect(pass.currentID == "b" && pass.index == 1)
    pass.finish("b", .skipped)
    // One settled ahead of its turn is not shown when its turn comes.
    pass.finish("d", .merged)
    #expect(pass.currentID == "c")
    pass.finish("c", .sentBack)
    #expect(pass.isDone)
    #expect(pass.summary == "1 answered, 1 merged, 1 being fixed.\nYou skipped 1. It still needs you.")
    pass.undo("c")
    #expect(pass.isDone)
    #expect(pass.summary == "1 answered, 1 merged.\nYou skipped 2. They still need you.")
  }

  @Test func whatWasPutAsideOrResumedIsNotCountedAsStillWaiting() {
    var pass = CatchUp(ids: ["a", "b", "c"])
    pass.finish("a", .later)
    pass.finish("b", .resumed)
    pass.finish("c", .merged)
    #expect(pass.summary == "1 merged, 1 resumed, 1 for later." && !pass.canGoBack)
  }

  @Test func goingBackStopsOnlyAtWhatWasSkipped() {
    var pass = CatchUp(ids: ["a", "b", "c"])
    #expect(!pass.canGoBack)
    pass.finish("a", .skipped)
    pass.finish("b", .merged)
    pass.goBack()
    #expect(pass.currentID == "a" && !pass.canGoBack)
    // Skipped again, it passes over what is already done.
    pass.finish("a", .skipped)
    #expect(pass.currentID == "c")
    pass.finish("c", .skipped)
    #expect(pass.isDone)
    pass.goBack()
    #expect(pass.currentID == "c" && pass.count(.skipped) == 1)
  }

  @Test func aPassHoldsOnlyWhatAsksInTheListsOrder() {
    func session(_ id: String, _ kind: AttentionKind) -> Session { Session(id: id, title: id, attention: Attention(kind: kind)) }
    let needs = ListGroup(id: "needs", label: "Needs you", sessions: [session("q", .question), session("f", .fix)])
    let working = ListGroup(id: "working", label: "Working", sessions: [session("w", .inProgress), session("q", .question)])
    #expect(CatchUp([needs, working]).ids == ["q", "f"])
  }

  @Test("a pass has a card for each task, and Not now takes the whole session @human-tasks.AC543101")
  func aPassHasACardForEachTask() {
    var asks = Session(id: "s", title: "s", attention: Attention(kind: .question, sentence: "Which plan?", humanTaskID: "t1"))
    asks.humanTasks = [HumanTask(id: "t1", chatID: "c", title: "Which plan?"), HumanTask(id: "t2", chatID: "c", title: "Pay once")]
    #expect(asks.needs.map(\.id) == ["s/t1", "s/t2"] && asks.needLine == "Which plan? · 1 more")
    let toCome = "The review found 1 problem. An agent starts fixing it in a few minutes."
    let soon = Session(id: "f", title: "F", attention: Attention(kind: .inProgress, sentence: toCome, progressLabel: "fixing soon"))
    #expect(soon.needs.isEmpty && soon.needLine == toCome && !soon.status.spinner && soon.status.intent == .muted)
    // Under Working, and never with a spinner, also while its chat waits for something.
    var waits = soon
    waits.hasActiveChat = true
    #expect(soon.group == .working && waits.group == .working && !waits.status.spinner)
    // Where the server counts what runs, only a running chat does.
    #expect(LiveCard(sessions: [soon]).isEmpty && WatchState.sorted([soon]).working.isEmpty)
    var fix = asks
    fix.id = "f"
    fix.attention = Attention(kind: .fix, sentence: "Two checks fail.")
    #expect(fix.needs.map(\.id) == ["f", "f/t1", "f/t2"])
    // One this device cannot open has the ask, but none of its tasks.
    asks.humanTasks = []
    #expect(asks.needs.map(\.id) == ["s"])

    var pass = CatchUp(ids: ["s/t1", "f", "s/t2", "g"])
    pass.finish("s/t1", .dismissed)
    pass.putAside("f")
    pass.putAside("s")
    #expect(pass.currentID == "g" && pass.outcomes["s/t2"] == .later)
    pass.undoPutAside("s")
    #expect(pass.outcomes["s/t2"] == .skipped && pass.outcomes["s/t1"] == .dismissed && pass.outcomes["f"] == .later)
  }

  @Test func theLastWordsAreTheAgentsBeforeItsQuestion() {
    func said(_ id: Int, _ role: ChatMessage.Role, _ text: String) -> ChatMessage { ChatMessage(id: id, role: role, text: text) }
    let question = ChatMessage(
      id: 9, role: .assistant, text: "Which one?", question: ChatQuestion(id: "q", title: "", text: "Which one?", options: ["A"]))
    let asked = Transcript(messages: [said(0, .user, "Go"), said(1, .assistant, "Reading it."), said(2, .assistant, "Two ways fit."), question])
    #expect(asked.lastSaid == "Two ways fit." && asked.lastQuestion?.id == "q")
    // Words from before the person last spoke are not what led to the question.
    #expect(Transcript(messages: [said(0, .assistant, "Old news"), said(1, .user, "Go"), question]).lastSaid == "")
    // Nor are those from before a stretch between agents, which says its own last words.
    var agents = ChatMessage(id: 1, role: .system, text: "")
    agents.agentTurns = AgentTurns(id: "t", messageCount: 2, senderCount: 1, lastText: "Both are green.")
    #expect(Transcript(messages: [said(0, .assistant, "Merge it?"), agents, question]).lastSaid == "Both are green.")
    #expect(Transcript(messages: [said(0, .assistant, "Merge it?"), agents]).askedInWords == nil)
  }
}
