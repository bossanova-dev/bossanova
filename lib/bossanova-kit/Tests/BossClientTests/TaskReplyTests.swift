import BossApp
import BossCore
import Dependencies
import Testing

@testable import BossClient

@MainActor @Suite struct TaskReplyTests {
  let mine = HumanTask(id: "t1", chatID: "c1", title: "Show “Pro”?")

  @Test("a reply answers the chat's open task, unless a prompt takes the words or the task is someone else's @human-tasks.AC553101") func whichTask() {
    var s = Session(id: "s1", title: "Plans")
    s.callerUserID = "u-me"
    s.humanTasks = [HumanTask(id: "t0", chatID: "c1", title: "Sam's", assigneeUserID: "u-sam"), mine, HumanTask(id: "t2", chatID: "c1", title: "Later")]
    #expect(s.taskForReply(in: "c1", isPrompted: false) == mine)
    #expect(s.taskForReply(in: "c1", isPrompted: true) == nil)
    #expect(s.taskForReply(in: "c2", isPrompted: false) == nil)
    s.humanTasks = [s.humanTasks[0]]
    #expect(s.taskForReply(in: "c1", isPrompted: false) == nil)
  }

  @Test("a chat that asked and stopped is marked as asking @human-tasks.AC553102") func marked() {
    var s = Session(id: "s1", title: "Plans")
    s.humanTasks = [mine]
    #expect(s.isAsking(Chat(id: "c1", sessionID: "s1", title: "build", status: .idle)))
    #expect(!s.isAsking(Chat(id: "c2", sessionID: "s1", title: "review", status: .idle)))
    #expect(s.isAsking(Chat(id: "c2", sessionID: "s1", title: "review", status: .question)))
  }

  @Test("what the other chats ask leaves out the one shown, tasks first @human-tasks.AC555301 @human-tasks.AC553202") func others() {
    var s = Session(id: "s1", title: "Plans")
    s.humanTasks = [HumanTask(id: "t0", chatID: "c1", title: "Sam's", assigneeUserID: "u-sam"), mine]
    s.attention = Attention(kind: .question, sentence: "“Which plan?”", targetChatID: "c2")
    let chats = ["c1", "c2", "c3"].map { Chat(id: $0, sessionID: "s1", title: $0, status: $0 == "c2" ? .question : .idle) }
    #expect(s.asks(beside: "c3", in: chats).map(\.words) == ["Show “Pro”?", "Which plan?"])
    #expect(s.asks(beside: "c1", in: chats) == [ChatAsk(chatID: "c2", words: "Which plan?")])
    #expect(chats.map(s.question(of:)) == ["Show “Pro”?", "Which plan?", ""])
  }

  @Test("files and very long words go as a message, since an answer can't carry them @human-tasks.AC553101") func whatFits() {
    #expect(HumanTask.isAnswer("Yes", hasFiles: false))
    #expect(!HumanTask.isAnswer("Yes", hasFiles: true))
    #expect(!HumanTask.isAnswer("", hasFiles: false))
    #expect(!HumanTask.isAnswer(String(repeating: "a", count: HumanTask.maxAnswer + 1), hasFiles: false))
    #expect(!HumanTask.isAnswer(String(repeating: "\r\n", count: HumanTask.maxAnswer / 2 + 1), hasFiles: false), "counted as the machine counts")
  }

  @Test("the turn that brings an answer shows the person's words alone @human-tasks.AC553101") func shownWords() {
    let turn = "Answer to your task \"Show \\\"Pro\\\" (now)?\" (df79cf2e0a107108), from a person:\n\nYes\n\nand soon"
    #expect(HumanTask.words(ofAnswer: turn) == "Yes\n\nand soon")
    #expect(HumanTask.words(ofAnswer: "I sent an " + turn) == nil)
    let blocks = TranscriptFolding.blocks([ChatMessage(id: 1, role: .user, text: turn)], role: .person)
    #expect(TranscriptFolding.turns(blocks).map(\.text) == ["Yes\n\nand soon"])
  }

  @Test("a task somebody closed first leaves the words to go as a message @human-tasks.AC553101") func closedFirst() async throws {
    let fake = FakeBackend.preview()
    fake.update { $0.askTasks(of: "s-question") }
    let s = try #require(fake.world.sessions.first { $0.id == "s-question" })
    let model = withDependencies { $0.backend = BackendRouter(fake) } operation: { AppModel() }
    #expect(await model.answerTask(s.humanTasks[0], of: s, reply: "Pro") == true)
    #expect(fake.calls.contains("answer task task-plan Pro"))
    #expect(await model.answerTask(s.humanTasks[0], of: s, reply: "Pro") == false)
  }
}
