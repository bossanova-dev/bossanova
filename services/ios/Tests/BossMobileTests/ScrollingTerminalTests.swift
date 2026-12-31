import Foundation
import Testing
import UIKit

@testable import BossMobile

@MainActor @Suite struct ScrollingTerminalTests {
  @Test("A drag scrolls the chat @chat.AC569601") func aDragScrollsTheChat() {
    let terminal = ScrollingTerminal(frame: CGRect(x: 0, y: 0, width: 390, height: 700))
    var sent: [String] = []
    terminal.sendsScrolls { sent.append(String(decoding: $0, as: UTF8.self)) }
    terminal.scroll(30)
    terminal.scroll(-30)
    #expect(sent.count == 2)
    #expect(sent.first?.hasPrefix("\u{1b}[<64;") == true)
    #expect(sent.last?.hasPrefix("\u{1b}[<65;") == true)
    #expect(!terminal.panGestureRecognizer.isEnabled)
  }

  @Test("The agent's mouse mode adds no second drag @chat.AC569601") func theAgentsMouseModeAddsNoSecondDrag() {
    let terminal = ScrollingTerminal(frame: CGRect(x: 0, y: 0, width: 390, height: 700))
    terminal.sendsScrolls { _ in }
    let before = terminal.gestureRecognizers?.count
    terminal.feed(text: "\u{1b}[?1002h\u{1b}[?1006h")
    #expect(terminal.gestureRecognizers?.count == before)
  }
}
