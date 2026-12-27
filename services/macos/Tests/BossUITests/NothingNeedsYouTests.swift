import Testing

@testable import BossUI

@Suite struct NothingNeedsYouTests {
  @Test func itSaysHowManyAgentsWork() {
    #expect(NothingNeedsYou.message(working: 0) == "The next question, review or merge shows up here.")
    #expect(NothingNeedsYou.message(working: 1).hasPrefix("One agent is working."))
    #expect(NothingNeedsYou.message(working: 12).hasPrefix("12 agents are working."))
  }
}
