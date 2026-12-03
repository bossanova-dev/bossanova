import Testing

@testable import BossCore

/// The board's keys: ↑ and ↓ within a column, ← and → to the nearest column with a session.
@Suite struct BoardNavigationTests {
  let board = [["a1", "a2", "a3"], [], ["c1"], ["d1", "d2"]]

  func step(_ from: String?, _ move: GridMove, in columns: [[String]]? = nil) -> String? {
    BoardNavigation.step(columns ?? board, from: from, move)
  }

  @Test func upAndDownStayInTheColumnHeldAtItsEnds() {
    #expect(step("a1", .down) == "a2")
    #expect(step("a3", .down) == "a3")
    #expect(step("a2", .up) == "a1")
    #expect(step("a1", .up) == "a1")
    #expect(step("c1", .down) == "c1", "a one-card column never spills into the next")
  }

  @Test func sidewaysSkipsEmptyColumnsAndKeepsTheRowWhereItCan() {
    #expect(step("a1", .right) == "c1", "the empty column is passed over")
    #expect(step("a3", .right) == "c1", "the row clamps to the shorter column")
    #expect(step("c1", .right) == "d1")
    #expect(step("d2", .left) == "c1")
    #expect(step("c1", .left) == "a1")
    #expect(step("d2", .right) == "d2", "nothing past the last column")
    #expect(step("a2", .left) == "a2", "nothing before the first column")
    #expect(step("a2", .right, in: [["a1", "a2"], ["b1", "b2", "b3"]]) == "b2")
  }

  @Test func aSingleColumnMovesOnlyUpAndDown() {
    let list = [["x", "y", "z"]]
    #expect(step("y", .down, in: list) == "z")
    #expect(step("y", .left, in: list) == "y")
    #expect(step("y", .right, in: list) == "y")
  }

  @Test func aSelectionNotDrawnStartsAtTheFirstSession() {
    for move in GridMove.allCases {
      #expect(step(nil, move) == "a1")
      #expect(step("gone", move) == "a1")
    }
    #expect(step(nil, .down, in: [[], ["b1"]]) == "b1")
  }

  @Test func anEmptyBoardHasNothingToSelect() {
    #expect(step(nil, .down, in: []) == nil)
    #expect(step("a1", .right, in: [[], []]) == nil)
  }
}
