import BossCore
import Testing

@testable import BossClient

@Suite struct QuestionAnsweringTests {
  static let warning = "It can't rule out a dangerous removal. Read the command. ⚠ Claude Code will automatically block this request in "

  static func prompt(_ id: String, command: String = "rm -rf build", left: String = "1:44") -> ChatQuestion {
    ChatQuestion(
      id: id, text: "Do you want to proceed?", options: ["Yes", "No"], kind: "permission", detail: command,
      warning: warning + "\(left), to avoid holding up an unattended session")
  }

  static func backend(showing q: ChatQuestion, moved: Int) -> FakeBackend {
    let fake = FakeBackend()
    fake.update { w in
      w.transcripts["c1"] = Transcript(messages: [ChatMessage(id: 0, role: .assistant, text: "", question: q)])
      w.movedPrompts = moved
    }
    return fake
  }

  @Test("a prompt that only counted down is still answered @chat.AC544501") func aPromptThatOnlyCountedDownIsStillAnswered() async throws {
    let fake = Self.backend(showing: Self.prompt("p2", left: "1:41"), moved: 2)
    try await fake.answer(Self.prompt("p1"), .option(0), sessionID: "s1", chatID: "c1")
    #expect(fake.calls.filter { $0.hasPrefix("answer") } == ["answer c1 p1 0", "answer c1 p2' 0", "answer c1 p2'' 0"])
  }

  @Test("a different prompt is never answered @chat.AC544501") func aDifferentPromptIsNeverAnswered() async throws {
    let fake = Self.backend(showing: Self.prompt("p2", command: "rm -rf /"), moved: 1)
    await #expect(throws: BackendError.questionMovedOn) {
      try await fake.answer(Self.prompt("p1"), .option(0), sessionID: "s1", chatID: "c1")
    }
    #expect(fake.calls.filter { $0.hasPrefix("answer") } == ["answer c1 p1 0"])
  }

  @Test("the countdown is apart from the warning @chat.AC544502") func theCountdownIsApartFromTheWarning() {
    let caution = Self.prompt("p").caution
    #expect(caution.text == "It can't rule out a dangerous removal. Read the command.")
    #expect(caution.secondsLeft == 104)
    #expect(QuestionCaution("Claude Code will automatically block this request in 45s").secondsLeft == 45)
    #expect(QuestionCaution("This removes 12 files.") == QuestionCaution("This removes 12 files. "))
    #expect(QuestionCaution("This removes 12 files.").secondsLeft == nil)
    #expect(QuestionCaution.clock(64) == "1:04")
  }
}
