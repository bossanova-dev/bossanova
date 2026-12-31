import Foundation
import Testing

@testable import BossCore

@Suite struct TerminalWheelTests {
  @Test("A click goes out for each step @chat.AC569601") func sendsAClickForEachStep() {
    var wheel = TerminalWheel()
    let up = Data("\u{1b}[<64;50;20M".utf8)
    #expect(wheel.scroll(20, cols: 100, rows: 40) == nil)
    #expect(wheel.scroll(5, cols: 100, rows: 40) == up)
    #expect(wheel.scroll(47, cols: 100, rows: 40) == up + up)
    #expect(wheel.scroll(-24, cols: 100, rows: 40) == Data("\u{1b}[<65;50;20M".utf8))
  }

  @Test("A jump does not flood the agent @chat.AC569601") func aJumpDoesNotFloodTheAgent() {
    var wheel = TerminalWheel()
    #expect(wheel.scroll(24 * 500, cols: 2, rows: 0) == Data(String(repeating: "\u{1b}[<64;1;1M", count: 8).utf8))
    #expect(wheel.scroll(1, cols: 2, rows: 0) == nil)
  }
}
