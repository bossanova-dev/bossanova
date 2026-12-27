import BossCore
import SwiftUI

/// The web's dark colours (lib/ui-tokens/app.css). A watch is always dark, and BossApp's own palette
/// needs UIKit's changing colours, which watchOS has none of.
enum Ink {
  static let accent = hex(0x4B9DF8), onAccent = hex(0x0A1220), green = hex(0x4CB782), red = hex(0xEB5757)
  static let yellow = hex(0xF2C94C), violet = hex(0x9B8AFB), dim = hex(0xA9AFB9), plain = Color.white.opacity(0.18)

  private static func hex(_ v: UInt32) -> Color {
    Color(red: Double(v >> 16 & 255) / 255, green: Double(v >> 8 & 255) / 255, blue: Double(v & 255) / 255)
  }
}

extension WatchItem.Kind {
  var color: Color {
    switch self {
    case .question, .permission: Ink.accent
    case .fix: Ink.red
    case .merge: Ink.green
    case .review: Ink.violet
    case .working: Ink.yellow
    }
  }

  /// Each shape differs, so none is told by its colour alone.
  var symbol: String {
    switch self {
    case .question: "questionmark.circle.fill"
    case .permission: "lock.circle.fill"
    case .fix: "slash.circle"
    case .merge: "checkmark.circle.fill"
    case .review: "eye.circle.fill"
    case .working: "circle.lefthalf.filled"
    }
  }

  var label: String {
    switch self {
    case .question: "Question"
    case .permission: "Permission"
    case .fix: "Fix"
    case .merge: "Merge"
    case .review: "Review"
    case .working: "Working"
    }
  }
}

extension WatchItem {
  /// A merge or a review is known by its title, and anything else by what it says.
  private var isTitled: Bool { kind == .merge || kind == .review }
  /// The small line over it.
  var over: String { isTitled ? text : session }
  /// The words shown large.
  var main: String {
    if isTitled { return session }
    if text.isEmpty { return "At work" }
    // A command reads wrong when a line ends inside "--env".
    return isCode ? text.replacingOccurrences(of: "-", with: "-\u{2060}") : text
  }

  /// All of it in a line, for a list or a watch face.
  var line: String { [kind == .permission ? lead : "", main].filter { !$0.isEmpty }.joined(separator: " ").replacingOccurrences(of: "\n", with: " ") }
}
