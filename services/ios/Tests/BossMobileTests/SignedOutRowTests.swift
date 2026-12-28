import BossCore
import Testing

@testable import BossMobile

@Suite struct SignedOutRowTests {
  func offered(after answer: String, hasUnsent: Bool = false) -> String? {
    let said = [ChatMessage(id: 1, role: .user, text: "Add a test."), ChatMessage(id: 2, role: .assistant, text: answer)]
    return UnansweredMessage.text(in: TranscriptFolding.blocks(said, role: .person, running: false), hasUnsent: hasUnsent)
  }

  @Test("the sign-in is offered only under a signed-out answer, with nothing newer on its way @accounts.AC552801") func offer() {
    #expect(offered(after: "Login expired · Please run /login") == "Add a test.")
    #expect(offered(after: "Login expired · Please run /login", hasUnsent: true) == nil)
    #expect(offered(after: "Done. Users who see “Please run /login” now get a link.") == nil)
  }
}
