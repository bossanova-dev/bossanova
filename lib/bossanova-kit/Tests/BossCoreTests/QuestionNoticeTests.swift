import Testing

@testable import BossCore

@Test func aQuestionOffersItsAnswersAndAReply() {
  let question = ChatQuestion(id: "q", text: "Which policy?", options: ["Exponential", "Fixed"], hasFreeText: true)
  let notice = QuestionNotice(question, agent: "Claude")
  #expect(notice.body == "Which policy?")
  #expect(notice.actions.map(\.title) == ["Exponential", "Fixed", "Reply…"])
  #expect(notice.actions.allSatisfy { !$0.needsUnlock })
  #expect(QuestionNotice.answer(actionID: notice.actions[1].id, reply: nil) == .option(1))
  #expect(QuestionNotice.answer(actionID: "reply", reply: " Linear ") == .text("Linear"))
  #expect(QuestionNotice.answer(actionID: "open", reply: nil) == nil)
}

@Test func onlySomeoneWhoSeesTheWholeCommandCanApproveIt() {
  var question = ChatQuestion(
    id: "q", title: "Bash command", text: "Do you want to proceed?",
    options: ["Yes", "Yes, and don’t ask again for make migrate", "No, and tell Claude what to do"], kind: "permission",
    detail: "make migrate ENV=staging")
  let notice = QuestionNotice(question, agent: "Claude")
  #expect(notice.body == "Claude wants to run make migrate ENV=staging")
  #expect(notice.actions.map(\.title) == ["Yes", "No", "Open in Bossanova"])
  #expect(notice.actions.map(\.needsUnlock) == [true, false, false])
  #expect(notice.actions[1].kind == .option(2))

  question.isDetailTruncated = true
  #expect(QuestionNotice(question, agent: "Claude").actions.map(\.kind) == [.open])

  // iOS would show only the start of it.
  question.isDetailTruncated = false
  for detail in [String(repeating: "make migrate && ", count: 20), String(repeating: "ls\n", count: 20) + "make migrate"] {
    question.detail = detail
    let notice = QuestionNotice(question, agent: "Claude")
    #expect(notice.actions.map(\.kind) == [.open] && notice.body.hasSuffix("…"))
  }
}

@Test func aPlanIsReadInTheAppBeforeItIsApproved() {
  let question = ChatQuestion(
    id: "q", title: "Claude's plan", text: "Would you like to proceed?", options: ["Yes, and use auto mode", "Yes, manually approve edits"],
    hasFreeText: true, kind: "permission", detail: "1. Add the **line**.")
  let notice = QuestionNotice(question, agent: "Claude")
  #expect(notice.body == "Claude has a plan ready")
  #expect(notice.actions.map(\.kind) == [.open])
}

@Test func aQuestionWithSeveralChoicesOpensTheApp() {
  let question = ChatQuestion(id: "q", text: "Which?", options: ["A", "B"], isMultiSelect: true)
  #expect(QuestionNotice(question, agent: "Claude").actions.isEmpty)
}

@Test("a task shows its details and takes an answer @human-tasks.AC554001") func aTaskShowsItsDetailsAndTakesAnAnswer() {
  let task = HumanTask(id: "t", chatID: "c", title: "Which plan?", body: "**Pro** costs more.", options: ["Pro", "Free"])
  let notice = QuestionNotice(task, isCut: false)
  #expect(notice.body == "Which plan?\n\nPro costs more.")
  #expect(notice.actions.map(\.title) == ["Pro", "Free", "Reply…"] && notice.actions.allSatisfy { !$0.needsUnlock })
  #expect(QuestionNotice(task, isCut: true).actions.map(\.title) == ["Read it all", "Pro", "Free", "Reply…"])
  let long = QuestionNotice(HumanTask(id: "t", chatID: "c", title: "Which plan?", body: String(repeating: "Pro costs more. ", count: 30)), isCut: false)
  #expect(long.body.hasSuffix("…") && long.body.utf16.count <= 256 && long.actions.map(\.title) == ["Read it all", "Reply…"])
  #expect(QuestionAnswer.option(1).words(from: task.options) == "Free" && QuestionAnswer.option(2).words(from: task.options) == nil)
  #expect(QuestionAnswer.text("Neither").words(from: task.options) == "Neither")

  let whole = WatchItem(task, sessionID: "s", session: "S", agent: "Claude")
  let part = WatchItem(task, sessionID: "s", session: "S", agent: "Claude", isCut: true)
  #expect(whole.takesWords && whole.choices.count == 2 && whole.phoneOnly.isEmpty)
  #expect(!part.takesWords && part.choices.isEmpty && !part.phoneOnly.isEmpty && part.id == whole.id)
}
