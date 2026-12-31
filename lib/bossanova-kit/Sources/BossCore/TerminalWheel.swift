import Foundation

/// Turns a scroll into the wheel clicks a terminal understands. A chat's history is kept by tmux
/// and its agent, not by the view that draws it, so a scroll only shows more once it is sent there
/// (services/web/src/features/chat/lib/touchScroll.ts does the same for touch).
public struct TerminalWheel: Sendable {
  /// How far a finger travels for one click.
  public static let step = 24.0
  /// The most clicks one movement sends, so a jump doesn't flood the agent.
  static let most = 8

  private var rest = 0.0

  public init() {}

  /// What to send for a movement of `points`, positive towards what was said earlier.
  public mutating func scroll(_ points: Double, cols: Int, rows: Int) -> Data? {
    rest += points
    let clicks = Int(rest / Self.step)
    guard clicks != 0 else { return nil }
    rest -= Double(clicks) * Self.step
    let click = "\u{1b}[<\(clicks > 0 ? 64 : 65);\(max(1, cols / 2));\(max(1, rows / 2))M"
    return Data(String(repeating: click, count: min(abs(clicks), Self.most)).utf8)
  }

  /// A new movement starts from nothing.
  public mutating func begin() { rest = 0 }
}
