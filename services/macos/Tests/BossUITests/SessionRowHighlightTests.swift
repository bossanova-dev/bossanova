import AppKit
import SwiftUI
import Testing

@testable import BossApp
@testable import BossUI

/// The highlighted row and a group's heading are told apart at a glance.
@MainActor @Suite struct SessionRowHighlightTests {
  func brightness(_ color: Color, _ look: NSAppearance.Name) -> CGFloat {
    var level: CGFloat = 0
    NSAppearance(named: look)!.performAsCurrentDrawingAppearance {
      level = NSColor(color).usingColorSpace(.sRGB)?.brightnessComponent ?? 0
    }
    return level
  }

  @Test("The highlighted row stands off from the headings, and a grey pill from the row @human-tasks.AC555303", arguments: [NSAppearance.Name.darkAqua, .aqua])
  func theHighlightStandsOff(_ look: NSAppearance.Name) {
    let row = brightness(SessionRow.highlight, look)
    let off = look == .darkAqua ? row - brightness(Token.band, look) : brightness(Token.band, look) - row
    #expect(off > 0.03)
    #expect(brightness(Token.ctl, look) - row > 0.03)
  }
}
