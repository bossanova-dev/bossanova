import Testing

@testable import BossCore

@Suite struct SessionNameTests {
  @Test(arguments: [
    ("Make the retry limit a setting, and show it on the webhook page", "Make the retry limit a setting"),
    ("\n## Fix the login page\nIt fails on Safari.", "Fix the login page"),
    ("Hi, please fix the flaky resize test. It fails once a day", "Hi, please fix the flaky resize test"),
    ("Bump v1.2.3 to v1.3.0 everywhere", "Bump v1.2.3 to v1.3.0 everywhere"),
    ("  ", ""),
  ])
  func aNameIsTheMessagesFirstClause(message: String, name: String) { #expect(SessionName.from(message) == name) }

  @Test func aLongClauseStopsAtAWholeWord() {
    let name = SessionName.from("Move every delivery worker onto the new queue without dropping any message that is already in flight")
    #expect(name == "Move every delivery worker onto the new queue without")
  }
}
