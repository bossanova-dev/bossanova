import BossCore
import Foundation
import Testing

@testable import BossApp
@testable import BossUI

@MainActor
@Suite struct ProofRepliesModelTests {
  func quote(_ id: String) -> ProofFrameMessage { .quote(ProofQuote(id: id, text: "text \(id)", anchor: "Plan")) }

  @Test func aPageCannotPushQuotesWhileTheReaderIsElsewhere() {
    let r = ProofReplies()
    r.receive(quote("q1"), focused: false)
    #expect(r.draft.quotes.isEmpty && r.notice == ProofReplies.unfocused)
    r.receive(.open(id: "q1"), focused: false)
    #expect(r.draft.active == nil)
  }

  @Test func quotesFasterThanAPersonCanHighlightAreRefused() {
    let r = ProofReplies()
    let t = Date(timeIntervalSince1970: 1_000)
    r.receive(quote("q1"), focused: true, now: t)
    r.receive(quote("q2"), focused: true, now: t.addingTimeInterval(0.1))
    #expect(r.draft.quotes.map(\.id) == ["q1"] && r.notice == ProofReplies.burst)
    r.receive(quote("q3"), focused: true, now: t.addingTimeInterval(0.5))
    #expect(r.draft.quotes.map(\.id) == ["q3"])  // q1 had no reply, so its box closed
  }

  @Test func theHelpersHelloIsAnsweredWithTheMarks() {
    let r = ProofReplies()
    var posted: [[String: Any]] = []
    r.post = { posted.append($0) }
    r.receive(.ready, focused: false)
    #expect(r.helper == .ready)
    #expect(posted.last?["type"] as? String == "proof:quote:marks")
  }
}
