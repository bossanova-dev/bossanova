import BossCore
import SwiftUI
import Testing

@testable import BossMobile

@MainActor
@Suite struct PlanCardTests {
  func card(_ question: ChatQuestion, agent: String = "Claude") -> QuestionCard {
    QuestionCard(question: question, agent: agent, canAnswer: true, words: .constant(""), openTerminal: {}, answer: { _ in true })
  }
  func permission(detail: String, takesWords: Bool, isTruncated: Bool = false) -> ChatQuestion {
    ChatQuestion(id: "q", text: "Would you like to proceed?", options: ["Yes", "No"], hasFreeText: takesWords, kind: "permission", detail: detail, isDetailTruncated: isTruncated)
  }

  @Test("a plan is announced as a plan, and a command as a permission @chat.AC549401") func aPlanSaysItIsAPlan() {
    #expect(card(permission(detail: "1. Add it.", takesWords: true)).heading == "Claude has a plan ready")
    #expect(card(permission(detail: "ls", takesWords: false)).heading == "Claude needs your permission")
  }

  @Test("a plan that is not all here says where the rest is @chat.AC549402") func aMissingPlanSaysWhereItIs() {
    #expect(card(permission(detail: "1. Add it.", takesWords: true)).missingPart == nil)
    #expect(card(permission(detail: "1. Add it.", takesWords: true, isTruncated: true)).missingPart == "Only a part is shown")
    let bare = card(permission(detail: "", takesWords: true), agent: "Grok")
    #expect(bare.hasSubject && bare.isPlanInChat && bare.missingPart == nil)
  }
}
