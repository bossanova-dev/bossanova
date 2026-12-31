import AppKit
import BossClient
import Testing

@testable import BossUI

@MainActor @Suite struct TerminalScrollTests {
  static func event(_ points: Int32) throws -> NSEvent {
    let cg = try #require(CGEvent(scrollWheelEvent2Source: nil, units: .pixel, wheelCount: 1, wheel1: points, wheel2: 0, wheel3: 0))
    return try #require(NSEvent(cgEvent: cg))
  }

  @Test("A scroll over the terminal goes to the chat @chat.AC569601") func scrollsGoToTheChat() throws {
    let host = RemoteTerminal(channel: FakeTerminalChannel(greeting: ""), report: { _ in })
    host.terminal.frame = NSRect(x: 0, y: 0, width: 600, height: 400)
    var sent: [Data] = []
    let scroll = TerminalScroll(host.terminal) { sent.append($0) }
    scroll.scroll(48)
    scroll.scroll(-24)
    let words = sent.map { String(decoding: $0, as: UTF8.self) }
    #expect(words.count == 2)
    #expect(words[0].components(separatedBy: "\u{1b}[<64;").count == 3)
    #expect(words[1].hasPrefix("\u{1b}[<65;"))
  }

  @Test("A slow notch of a mouse wheel is a click @chat.AC569601") func aSlowNotchIsAClick() {
    #expect(TerminalScroll.points(ofNotch: 0.1) == 24)
    #expect(TerminalScroll.points(ofNotch: -0.1) == -24)
    #expect(TerminalScroll.points(ofNotch: 3) == 72)
    #expect(TerminalScroll.points(ofNotch: 0) == 0)
  }

  @Test("A scroll elsewhere is left alone @chat.AC569601") func aScrollElsewhereIsLeftAlone() throws {
    let host = RemoteTerminal(channel: FakeTerminalChannel(greeting: ""), report: { _ in })
    let scroll = TerminalScroll(host.terminal) { _ in Issue.record("sent a scroll that was not over the terminal") }
    #expect(try scroll.take(Self.event(100)) == false)
  }
}
