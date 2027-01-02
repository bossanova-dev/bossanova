import BossApp
import BossCore
import Foundation

/// The marked picture of the App Store set: `BOSS_DEMO=store/markup`, with the picture's path in
/// `BOSS_DEMO_PICTURE`.
enum MarkupDemo {
  static func picture() -> MarkedPicture? {
    #if DEBUG
      let environment = ProcessInfo.processInfo.environment
      guard environment["BOSS_DEMO"] == "store/markup", let path = environment["BOSS_DEMO_PICTURE"] else { return nil }
      let file = URL(filePath: path)
      guard let data = try? Data(contentsOf: file) else { return nil }
      var markup = Markup()
      markup.draw(ring(x: 0.5, y: 0.722, width: 0.465, height: 0.073))
      markup.setNote(1, "Say the day first: Friday, 18 December")
      markup.drop(at: Markup.Spot(x: 0.84, y: 0.864))
      markup.setNote(2, "Keep the total in the button")
      return MarkedPicture(picture: ProofPicture(data: data, caption: "After"), markup: markup, file: file)
    #else
      return nil
    #endif
  }

  /// A ring as a finger draws it: not quite closed, and not quite round.
  private static func ring(x: Double, y: Double, width: Double, height: Double) -> [Markup.Spot] {
    stride(from: 0.0, through: 1.06, by: 0.02).map { turn in
      let angle = (turn - 0.3) * 2 * .pi
      let drift = 1 + 0.05 * turn
      return Markup.Spot(x: x + width * drift * cos(angle), y: y + height * drift * sin(angle))
    }
  }
}
