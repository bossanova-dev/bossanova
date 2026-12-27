import AppKit
import BossApp
import BossClient
import SwiftUI
import Testing

@testable import BossUI

@MainActor @Suite struct QuestionDockTests {
  func size(_ option: String) -> CGSize {
    let question = ChatQuestion(id: "q", text: "Do you want to proceed?", options: ["Yes", option, "No"], kind: "permission", detail: "ls")
    return NSHostingView(rootView: QuestionDock(question: question, canAnswer: true) { _ in }.frame(width: 360)).fittingSize
  }

  @Test("A long answer takes more lines, and stays on the card @chat.AC545001")
  func aLongAnswerTakesMoreLines() {
    let short = size("Yes, and do not ask again")
    let long = size("Yes, and switch to auto mode · auto mode handles these prompts for you from now on")
    #expect(long.width == 360)
    #expect(long.height > short.height + 8)
  }
}
