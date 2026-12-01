import Testing

@testable import BossCore

@Suite struct ViewOrderTests {
  @Test func viewsReadInNameOrderIgnoringCaseWithNumbersByValue() {
    let names = ["Personal", "approved", "View 10", "FreshClaim", "View 2"]
    #expect(names.sortedByName { $0 } == ["approved", "FreshClaim", "Personal", "View 2", "View 10"])
  }
}
