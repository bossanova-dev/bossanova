import Testing

@testable import BossCore

/// Three tabs in a row, 4 apart: a at 0 to 50, b at 54 to 154, c at 158 to 188.
@Suite struct TabOrderTests {
  static let slots = [TabSlot(id: "a", left: 0, width: 50), TabSlot(id: "b", left: 54, width: 100), TabSlot(id: "c", left: 158, width: 30)]

  @Test("a tab takes a place once its edge is past the middle of the one there @web-dashboard.AC557702")
  func aTabTakesAPlaceOnceItsEdgeIsPastTheMiddleOfTheOneThere() throws {
    let a = try #require(TabOrder(slots: Self.slots, dragged: "a"))
    #expect(a.ids(at: 54) == ["a", "b", "c"], "its right edge is at b's middle")
    #expect(a.ids(at: 55) == ["b", "a", "c"])
    #expect(a.shifts(at: 55) == ["b": -54], "b closes up by a's width and the gap")
    #expect(a.ids(at: 900) == ["b", "c", "a"])
    #expect(a.within(900) == 138, "it stops where the last tab ends")
    let c = try #require(TabOrder(slots: Self.slots, dragged: "c"))
    #expect(c.ids(at: -900) == ["c", "a", "b"])
    #expect(c.shifts(at: -900) == ["a": 34, "b": 34])
    #expect(TabOrder(slots: Self.slots, dragged: "gone") == nil)
  }
}
